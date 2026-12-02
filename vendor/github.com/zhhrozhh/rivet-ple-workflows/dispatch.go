package pleworkflows

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	engine "github.com/zhhrozhh/rivet-engine"
	"github.com/zhhrozhh/rivet-engine/dispatch"
	"github.com/zhhrozhh/rivet-engine/workflow"
)

var validTaskID = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

type artifact struct {
	ID       string   `json:"id"`
	Path     string   `json:"path"`
	Contract string   `json:"contract"`
	Delivers []string `json:"delivers"`
}
type assignment struct {
	dispatch.Node
	Milestone                           string
	Policy                              *candidatePolicy `json:"candidate_policy"`
	CheckerProtocol                     string           `json:"checker_protocol"`
	Title, Goal, Worker                 string
	Apps, Inputs, Requirements, Sources []string
	Outputs                             []artifact
	Checks                              []json.RawMessage
	Scripts                             []acceptanceScript `json:"auto_verification_scripts"`
	Acceptance                          []acceptanceCheck  `json:"acceptance_checks"`
}
type sessionFactory func(context.Context, string) (engine.Step, error)

// Dispatch consumes the compiler's graph, including derived artifact edges and locks.
func Dispatch(ctx context.Context, plan, intake json.RawMessage, original engine.Task, dir string, base *engine.ToolLoop, session sessionFactory, limit int) (string, error) {
	return dispatchPlan(ctx, plan, intake, original, dir, base, session, limit, false)
}

func DispatchReady(ctx context.Context, plan, intake json.RawMessage, original engine.Task, dir string, base *engine.ToolLoop, session sessionFactory, limit int) (string, error) {
	return dispatchPlan(ctx, plan, intake, original, dir, base, session, limit, true)
}

func dispatchPlan(ctx context.Context, plan, intake json.RawMessage, original engine.Task, dir string, base *engine.ToolLoop, session sessionFactory, limit int, lazy bool) (string, error) {
	var graphHash string
	if lazy {
		var err error
		graphHash, err = artifactFingerprint(ctx, base, dir+"/final_task_plan.json")
		if err != nil {
			return "", err
		}
	}
	var graph struct{ Tasks []json.RawMessage }
	var brief struct {
		Summary      string `json:"task_summary"`
		Deliverables []struct{ Target string }
		Constraints  []json.RawMessage
		References   []struct {
			Claims  []string `json:"claims"`
			Source  string   `json:"source"`
			Locator string   `json:"locator"`
			Quote   string   `json:"quote"`
		}
	}
	if err := json.Unmarshal(plan, &graph); err != nil {
		return "", err
	}
	if err := json.Unmarshal(intake, &brief); err != nil {
		return "", err
	}
	library, err := workflow.ReadLibrary(files, "workflows")
	if err != nil {
		return "", err
	}
	workers := map[string]*workflow.Workflow{}
	for _, w := range library {
		workers[w.Name] = w
	}
	assignments := map[string]assignment{}
	nodes := make([]dispatch.Node, 0, len(graph.Tasks))
	artifacts := map[string]artifact{}
	owners := map[string]string{}
	authorized := map[string]bool{}
	for _, d := range brief.Deliverables {
		authorized[d.Target] = true
	}
	var runID [12]byte
	if _, err := rand.Read(runID[:]); err != nil {
		return "", err
	}
	candidateRoots := map[string]string{}
	var startedGroups sync.Map
	for _, raw := range graph.Tasks {
		var a assignment
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", err
		}
		if !validTaskID.MatchString(a.ID) {
			return "", fmt.Errorf("invalid task ID %q", a.ID)
		}
		if workers[a.Worker] == nil || len(a.Checks) == 0 || len(a.Outputs) == 0 {
			return "", fmt.Errorf("%s: missing worker, checks or outputs", a.ID)
		}
		if err := a.validateAcceptance(dir); err != nil && (!lazy || a.Scripts != nil) {
			return "", err
		}
		for _, out := range a.Outputs {
			if _, dup := artifacts[out.ID]; dup || out.ID == "" || path.Dir(out.Path) != path.Join(dir, "tasks", a.ID) {
				return "", fmt.Errorf("%s: invalid compiled artifact %q", a.ID, out.ID)
			}
			artifacts[out.ID] = out
			owners[out.ID] = a.ID
		}
		if a.Policy != nil {
			group, err := a.candidateDirectory(dir, authorized)
			if err != nil {
				return "", err
			}
			candidateRoots[a.ID] = path.Join(dir, "candidates", fmt.Sprintf("%x", runID), group)
		}
		assignments[a.ID] = a
		nodes = append(nodes, a.Node)
	}
	prompts := map[string]string{}
	ancestors := map[string]map[string]bool{}
	for i, n := range nodes {
		a := assignments[n.ID]
		inputs := map[string]artifact{}
		for _, id := range a.Inputs {
			v, ok := artifacts[id]
			if !ok || !contains(n.DependsOn, owners[id]) {
				return "", fmt.Errorf("%s: missing producer dependency for %s", a.ID, id)
			}
			inputs[id] = v
		}
		constraints := map[string]json.RawMessage{}
		for _, ref := range a.Requirements {
			index, e := strconv.Atoi(strings.TrimPrefix(ref, "/constraints/"))
			if e != nil || ref != fmt.Sprintf("/constraints/%d", index) || index < 0 || index >= len(brief.Constraints) {
				return "", fmt.Errorf("%s: invalid constraint reference %s", a.ID, ref)
			}
			constraints[ref] = brief.Constraints[index]
		}
		parents := map[string]bool{}
		queue := append([]string{}, n.DependsOn...)
		for len(queue) > 0 {
			p := queue[0]
			queue = queue[1:]
			if !parents[p] {
				parents[p] = true
				queue = append(queue, assignments[p].DependsOn...)
			}
		}
		ancestors[n.ID] = parents
		var references []interface{}
		for _, r := range brief.References {
			relevant := contains(a.Sources, r.Source)
			for _, p := range r.Claims {
				if _, ok := constraints[p]; ok {
					relevant = true
					break
				}
			}
			if relevant {
				references = append(references, r)
			}
		}
		var view map[string]json.RawMessage
		if err := json.Unmarshal(graph.Tasks[i], &view); err != nil {
			return "", err
		}
		for _, key := range []string{"exclusive_locks", "depends_on", "after", "checker_protocol", "candidate_policy", "auto_verification_scripts"} {
			delete(view, key)
		}
		b, err := json.Marshal(map[string]interface{}{"ancestor_task_ids": parents, "assignment": view, "verified_input_artifacts": inputs, "constraints": constraints, "intake_references": references})
		if err != nil {
			return "", err
		}
		summary := brief.Summary
		if summary == "" {
			summary = original.Instruction
		}
		prompts[n.ID] = "Authoritative instruction: " + dir + "/instruction.md\nProject context:\n" + summary + "\nWork only on the following assignment. Use the exact private output paths and publish only its declared targets. Create parent directories as needed.\n" + string(b)
		if a.Policy != nil {
			prompts[n.ID] += "\nCandidate publication is managed by the scheduler. Write and verify only the declared private candidate files. Leave public targets at their incumbent versions; the scheduler publishes after verification. Record metrics from the actual candidate using the planned units and JSON pointers."
		}
	}
	makeLoop := func(id string, model engine.Step) *engine.ToolLoop {
		apps := assignments[id].Apps
		l := &engine.ToolLoop{Model: model}
		for _, tool := range base.Catalog {
			if len(apps) == 0 && (tool.Name == "find_app_tools" || tool.Name == "call_app_tool") {
				continue
			}
			l.Catalog = append(l.Catalog, tool)
		}
		readView := contextReader(base, dir)
		configureSteps(l, dir, readView)
		l.Catalog = append(l.Catalog, viewTool)
		l.Execute = func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
			if name == viewTool.Name {
				return readView(ctx, args)
			}
			if name == "call_app_tool" {
				var request struct{ Server string }
				if json.Unmarshal(args, &request) != nil || !contains(apps, request.Server) {
					return nil, fmt.Errorf("undeclared app server")
				}
			}
			if name == "find_app_tools" {
				var request map[string]interface{}
				if err := json.Unmarshal(args, &request); err != nil {
					return nil, err
				}
				if request == nil {
					request = map[string]interface{}{}
				}
				request["allowed_servers"] = apps
				args, _ = json.Marshal(request)
			}
			return base.Call(ctx, name, args)
		}
		return l
	}
	// Exercise every planned checker before allocating any delivery session.
	preflight := func(ctx context.Context, a assignment) error {
		if len(a.Scripts) > 0 && a.CheckerProtocol != "stub-v1" {
			return fmt.Errorf("%s: regenerate task_acceptance for the required stub-v1 checker preflight", a.ID)
		}
		for _, script := range a.Scripts {
			r, err := runChecker(ctx, base, script, checkerRevision{script.Path, script.SHA256}, "calibrate")
			if err != nil {
				return fmt.Errorf("%s checker preflight %s: %w", a.ID, script.Path, err)
			}
			if *r.Exit != 0 {
				return fmt.Errorf("%s checker preflight failed for %s (exit %d); repair task_acceptance: %s", a.ID, script.Path, *r.Exit, r.Output)
			}
		}
		return nil
	}
	// Old, fully prepared graphs retain their eager preflight behavior.
	if !lazy {
		for _, node := range nodes {
			if err := preflight(ctx, assignments[node.ID]); err != nil {
				return "", err
			}
		}
	}
	priority := map[string]bool{}
	for _, n := range nodes {
		a := assignments[n.ID]
		if a.Milestone != "baseline" {
			continue
		}
		for _, out := range a.Outputs {
			if len(out.Delivers) > 0 {
				priority[n.ID] = true
				for ancestor := range ancestors[n.ID] {
					priority[ancestor] = true
				}
				break
			}
		}
	}
	sort.SliceStable(nodes, func(i, j int) bool { return priority[nodes[i].ID] && !priority[nodes[j].ID] })
	var prepared sync.Map
	var firstWorker, firstDelivery sync.Once
	var deliveryMu sync.Mutex
	published := map[string]bool{}
	var workSessions sync.Map
	attempt := func(ctx context.Context, id string, notice dispatch.Feedback) (result string, failure error) {
		feedback := notice.Detail
		a := assignments[id]
		prompt := prompts[id]
		if lazy {
			if existing, ok := prepared.Load(id); ok {
				a = existing.(assignment)
			} else {
				if a.Scripts == nil {
					model, e := session(ctx, "acceptance-"+id)
					if e != nil {
						return "", e
					}
					evidence, e := verifierSources(ctx, base, dir, a)
					if e != nil {
						return "", e
					}
					a, e = prepareAssignment(ctx, base, model, dir, a, prompt+evidence, graphHash)
					if e != nil {
						return "", e
					}
				}
				if e := preflight(ctx, a); e != nil {
					return "", e
				}
				prepared.Store(id, a)
			}
			criteria, _ := json.Marshal(a.Acceptance)
			prompt += "\nAcceptance criteria: " + string(criteria)
		}
		root := candidateRoots[id]
		if root != "" {
			if _, err := candidateOp(ctx, base, root, a, "begin", "", nil); err != nil {
				return "", err
			}
			startedGroups.Store(root, true)
			defer func() {
				if failure == nil {
					return
				}
				cleanup, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				defer cancel()
				if _, err := candidateOp(cleanup, base, root, a, "restore", failure.Error(), nil); err != nil {
					failure = fmt.Errorf("candidate rollback failed: %v (attempt: %v)", err, failure)
				}
			}()
		}
		if _, err := intakeExec(ctx, base, "mkdir -p -- "+quote(path.Join(dir, "tasks", id))); err != nil {
			return "", err
		}
		value, exists := workSessions.Load(id)
		if !exists {
			firstWorker.Do(func() {
				log.Printf("rivet first_worker task=%s time=%s", id, time.Now().UTC().Format(time.RFC3339Nano))
			})
			model, err := session(ctx, "work-"+id)
			if err != nil {
				return "", err
			}
			value = &workerSession{model: model, revisions: map[string]checkerRevision{}}
			workSessions.Store(id, value)
		}
		worker := value.(*workerSession)
		l := makeLoop(id, worker.model)
		withReports(l, worker, ancestors[id])
		policy, err := loadReviewPolicy()
		if err != nil {
			return "", err
		}
		lessonDir := path.Join(policy.dir, "task-lessons")
		description, _ := json.Marshal(map[string]interface{}{"worker": a.Worker, "title": a.Title, "goal": a.Goal, "outputs": a.Outputs})
		choice, guidance, err := prepareTaskLessons(ctx, l, lessonDir, strings.TrimSpace(string(description)+"\n"+feedback))
		if err != nil {
			return "", err
		}
		log.Printf("rivet task_tags task=%s tags=%v read=%v", id, choice.TaskTags, choice.ReadTags)
		workPrompt := prompt + guidance
		disposition := ""
		if feedback == "" {
			doc := workers[a.Worker]
			guide := "Complete the assigned outputs. Report defects in upstream artifacts with report_upstream_issue."
			if doc.Name == "project-review" {
				doc = policy.document(doc)
				guide += "\n" + policy.summary
			}
			if lazy {
				read := l.Execute
				onEnter := l.StepContext
				l.StepContext = func(ctx context.Context, flow, step string, args json.RawMessage) (engine.StepContext, error) {
					c, e := onEnter(ctx, flow, step, args)
					if e != nil || step != "0" {
						return c, e
					}
					q, _ := json.Marshal(map[string]interface{}{"artifact": "final_task_plan", "kind": "task", "selector": id, "include_sources": true, "passages_only": true})
					evidence, e := read(ctx, "read_context_view", q)
					if e != nil {
						return c, e
					}
					c.Evidence += "\nPrimary evidence query " + string(q) + " (page via offset): " + string(evidence)
					return c, nil
				}
			}
			answer, err := l.RunDocument(ctx, doc, engine.Task{Instruction: workPrompt, Tools: a.Apps}, guide)
			if err == nil && doc.Name == "project-review" {
				err = policy.reflect(ctx, l, answer, -1)
			}
			if err != nil {
				return "", err
			}
		} else {
			reviewGuide := ""
			if a.Worker == "project-review" {
				reviewGuide = policy.summary + "\n"
			}
			answer, err := l.Turn(ctx, engine.Turn{Tools: true, Prompt: reviewGuide + workPrompt + "\nScheduler rework notice:\n" + feedback + "\nInspect current inputs and outputs, repair as needed and explicitly confirm the impact. Return JSON {\"disposition\":\"modified or unchanged\",\"evidence\":\"specific change or reason no change was needed\"}."})
			if err != nil {
				return "", err
			}
			var reply struct{ Disposition, Evidence string }
			if json.Unmarshal([]byte(engine.JSONText(answer)), &reply) != nil || (reply.Disposition != "modified" && reply.Disposition != "unchanged") || strings.TrimSpace(reply.Evidence) == "" {
				return "", &dispatch.Rework{Detail: feedback + "\nMissing rework confirmation and evidence."}
			}
			if a.Worker == "project-review" {
				if err = policy.reflect(ctx, l, reply.Evidence, -1); err != nil {
					return "", err
				}
			}
			disposition = reply.Disposition + ": " + reply.Evidence + "\n"
			if policy.training {
				for _, defect := range notice.OwnDefects {
					if err := writeReworkLesson(ctx, l, lessonDir, choice.TaskTags, defect, disposition); err != nil {
						log.Printf("rivet task lesson not saved task=%s: %v", id, err)
					}
				}
			}
		}

		var paths []string
		for _, o := range a.Outputs {
			paths = append(paths, o.Path)
		}
		blob, _ := json.Marshal(map[string]interface{}{"paths": paths, "rules": map[string]interface{}{}})
		script, _ := files.ReadFile("validate_delivery.py")
		result, err = intakeExec(ctx, base, "python3 - "+quote(string(blob))+"<<'RIVET_CHECK'\n"+string(script)+"\nRIVET_CHECK")
		if err != nil {
			return "", err
		}
		var problems []string
		if err := json.Unmarshal([]byte(result), &problems); err != nil || problems == nil {
			return "", fmt.Errorf("invalid artifact check receipt: %s", result)
		}
		if len(problems) > 0 {
			return "", &dispatch.Rework{Detail: "Artifact checks failed: " + result}
		}
		if err := runPredicates(ctx, base, a, artifacts); err != nil {
			return "", err
		}
		if err := runScripts(ctx, base, a, prompt, dir, session, worker.revisions); err != nil {
			return "", err
		}
		metricEvidence := ""
		if root != "" {
			metrics, err := candidateOp(ctx, base, root, a, "measure", "", nil)
			if err != nil {
				return "", err
			}
			metricEvidence = "\nIndependently verify the measured candidate objectives, units and guard metrics against the private deliverables, evidence, and declared checks. Inspect the private candidate in place of the public incumbent. Measured values: " + metrics
		}
		model, err := session(ctx, "verify-"+id)
		if err != nil {
			return "", err
		}
		verifier := makeLoop(id, model)
		withReports(verifier, &workerSession{model: model}, ancestors[id])
		contextText, err := verifierSources(ctx, base, dir, a)
		if err != nil {
			return "", err
		}
		if len(worker.revisions) > 0 {
			manifest, _ := json.Marshal(worker.revisions)
			contextText += "\nReview the calibrated checker revisions and their adjacent .json diagnosis records against every original pass condition. Independently test any condition whose implementation changed. Active revisions: " + string(manifest)
		}
		visualPrompt, checked, err := visualChecks(ctx, base, verifier, a, dir)
		if err != nil {
			return "", err
		}
		detail, err := verifyChecks(ctx, verifier, policy.summary+"\n"+prompt+contextText+worker.ruling+metricEvidence+visualPrompt+"\nAutomated gates passed. Address every acceptance_checks.manual item. Use report_upstream_issue for defects in ancestor outputs.", len(a.Checks))
		var delivery *dispatch.Rework
		if errors.As(err, &delivery) && detail != "" {
			if detail == worker.lastFailure {
				err = &specificationIssue{"Repeated rejection with the same failed command and observation; independently locate the defect. " + delivery.Detail}
			}
			worker.lastFailure = detail
		}
		var issue *specificationIssue
		if errors.As(err, &issue) {
			adjudicator, e := session(ctx, "adjudicate-"+id)
			if e != nil {
				return "", e
			}
			reviewer := makeLoop(id, adjudicator)
			ruling, e := reviewer.Turn(ctx, engine.Turn{Tools: true, Prompt: "Independently adjudicate the reported specification conflict. Inspect the cited primary sources. Return JSON with interpretation (precise corrected acceptance instruction or reason to retain the original), source (locator and supporting passage). Preserve delivery requirements, automatic checks and artifact contracts. Leave outputs untouched.\n" + prompt + contextText + "\nReported issue: " + issue.detail})
			if e != nil {
				return "", e
			}
			var decision struct{ Interpretation, Source string }
			if json.Unmarshal([]byte(engine.JSONText(ruling)), &decision) != nil || strings.TrimSpace(decision.Interpretation) == "" || strings.TrimSpace(decision.Source) == "" {
				return "", fmt.Errorf("specification adjudication lacks a sourced ruling")
			}
			worker.ruling = ruling
			if _, e = intakeExec(ctx, base, "printf '%s' "+quote(ruling)+" > "+quote(path.Join(dir, "tasks", id, "acceptance-ruling.json"))); e != nil {
				return "", e
			}
			next, e := session(ctx, "reverify-"+id)
			if e != nil {
				return "", e
			}
			recheck := makeLoop(id, next)
			withReports(recheck, &workerSession{model: next}, ancestors[id])
			vp, done, e := visualChecks(ctx, base, recheck, a, dir)
			if e != nil {
				return "", e
			}
			checked = done
			detail, err = verifyChecks(ctx, recheck, prompt+contextText+metricEvidence+vp+"\nRead the sourced ruling and verify the existing outputs: "+ruling, len(a.Checks))
		}

		if err == nil {
			err = checked()
		}
		if policy.training && ctx.Err() == nil {
			outcome := detail
			if err != nil {
				outcome = err.Error()
			}
			if e := policy.reflect(ctx, verifier, outcome, -1); e != nil {
				log.Printf("rivet review lesson not saved task=%s: %v", id, e)
			}
		}
		if err == nil && root != "" {
			var receipt string
			receipt, err = candidateOp(ctx, base, root, a, "accept", detail, nil)
			detail += "\nCandidate selection: " + receipt
		}
		if err == nil && a.Milestone == "baseline" {
			deliveryMu.Lock()
			for _, out := range a.Outputs {
				for _, target := range out.Delivers {
					published[target] = true
				}
			}
			if len(authorized) > 0 && len(published) == len(authorized) {
				firstDelivery.Do(func() {
					log.Printf("rivet first_complete_delivery task=%s time=%s", id, time.Now().UTC().Format(time.RFC3339Nano))
				})
			}
			deliveryMu.Unlock()
		}
		return disposition + detail, err
	}
	states, err := dispatch.RunWithFeedback(ctx, nodes, limit, attempt)
	// Re-select after upstream invalidation; a formerly accepted but now blocked
	// candidate must not win just because its bytes still exist in the journal.
	eligible := []string{}
	for id, state := range states {
		if state.State == "succeeded" {
			eligible = append(eligible, id)
		}
	}
	visited := map[string]bool{}
	for _, n := range nodes {
		root := candidateRoots[n.ID]
		if _, started := startedGroups.Load(root); !started || visited[root] {
			continue
		}
		visited[root] = true
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		receipt, e := candidateOp(cleanup, base, root, assignments[n.ID], "reconcile", "", eligible)
		cancel()
		if e != nil {
			return "", fmt.Errorf("reconcile publication: %w (dispatch: %v)", e, err)
		}
		state := states[n.ID]
		state.Detail += "\nFinal publication: " + receipt
		states[n.ID] = state
	}
	report, _ := json.Marshal(states)
	if err != nil {
		return string(report), fmt.Errorf("dispatch: %w: %s", err, report)
	}
	log.Printf("rivet delivery_complete time=%s", time.Now().UTC().Format(time.RFC3339Nano))
	return string(report), nil
}
func contains(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}

func verifyChecks(ctx context.Context, l *engine.ToolLoop, prompt string, count int) (string, error) {
	passed := map[int]bool{}
	receipts := map[int]string{}
	original := l.Execute
	l.Catalog = append(l.Catalog, engine.Tool{Name: "run_check", Description: "Run one read-only acceptance test in the task container. Use the zero-based check index and a command that inspects the real artifacts and exits nonzero on failure.", Schema: json.RawMessage(`{"type":"object","properties":{"index":{"type":"integer"},"command":{"type":"string"}},"required":["index","command"]}`)})
	l.Execute = func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
		if name != "run_check" {
			return original(ctx, name, args)
		}
		var r struct {
			Index   *int
			Command string
		}
		if err := json.Unmarshal(args, &r); err != nil || r.Index == nil || *r.Index < 0 || *r.Index >= count || strings.TrimSpace(r.Command) == "" {
			return nil, fmt.Errorf("invalid acceptance test")
		}
		delete(passed, *r.Index)
		request, _ := json.Marshal(map[string]interface{}{"command": r.Command, "timeout_sec": 120})
		result, err := original(ctx, "exec", request)
		if err != nil {
			return nil, err
		}
		var receipt struct {
			Exit     *int `json:"exit_code"`
			TimedOut bool `json:"timed_out"`
		}
		if err := json.Unmarshal(result, &receipt); err != nil {
			return nil, err
		}
		if receipt.Exit != nil && !receipt.TimedOut {
			passed[*r.Index] = *receipt.Exit == 0
			receipts[*r.Index] = r.Command + " -> " + string(result)
		}
		return result, nil
	}
	query := "You are testing actual deliverables. Use run_check for each check; return JSON with passed, evidence and owner (delivery or specification). A delivery rejection requires a failing command receipt. Report a contradiction in the plan with owner=specification and cite the conflicting requirement.\n" + prompt
	var last string
	for n := 0; n < 3; n++ {
		answer, err := l.Turn(ctx, engine.Turn{Prompt: query, Tools: true})
		if err != nil {
			return "", err
		}
		last = answer
		var v struct {
			Passed          *bool
			Evidence, Owner string
		}
		if json.Unmarshal([]byte(engine.JSONText(answer)), &v) == nil && v.Passed != nil && strings.TrimSpace(v.Evidence) != "" {
			if !*v.Passed && v.Owner == "specification" {
				return "", &specificationIssue{v.Evidence}
			}
			if !*v.Passed && v.Owner == "delivery" {
				for i := 0; i < count; i++ {
					if ok, attempted := passed[i]; attempted && !ok {
						return receipts[i], &dispatch.Rework{Detail: fmt.Sprintf("Observed delivery failure at check %d: %s; receipt: %s", i, v.Evidence, receipts[i])}
					}
				}
			}
			if *v.Passed && len(passed) == count {
				all := true
				for _, ok := range passed {
					all = all && ok
				}
				if all {
					return v.Evidence, nil
				}
			}
		}
		query = fmt.Sprintf("Verifier response incomplete. Receipts by check index: %v. Inspect the actual outputs using run_check. Return JSON with passed, owner and evidence. For a specification conflict, identify the exact contradictory clause and evidence; the worker cannot revise the specification.", passed)
	}
	return "", &specificationIssue{"Unattributed verifier objection after three corrections. Determine whether the criterion requires clarification, then reverify the existing outputs. Last reply: " + last}
}

type specificationIssue struct{ detail string }

func (s *specificationIssue) Error() string { return s.detail }
