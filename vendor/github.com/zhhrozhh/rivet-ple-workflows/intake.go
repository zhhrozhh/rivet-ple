package pleworkflows

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
	"github.com/zhhrozhh/rivet-engine/workflow"
)

type documentRunner interface {
	RunDocument(context.Context, *workflow.Workflow, engine.Task, string) (string, error)
}

func intakeExec(ctx context.Context, h engine.Host, cmd string) (string, error) {
	// A full sourced intake can exceed Linux's single-shell-argument limit.
	if len(cmd) > 90000 {
		tmp, err := intakeExec(ctx, h, "mktemp /tmp/rivet-preparation.XXXXXXXX")
		if err != nil {
			return "", err
		}
		if !strings.HasPrefix(tmp, "/tmp/rivet-preparation.") || strings.ContainsAny(tmp, " \t\r\n") {
			return "", fmt.Errorf("invalid temporary script path")
		}
		defer intakeExec(ctx, h, "rm -f -- "+quote(tmp))
		for len(cmd) > 0 {
			n := len(cmd)
			if n > 32768 {
				n = 32768
			}
			_, err = intakeExec(ctx, h, "printf %s "+quote(base64.StdEncoding.EncodeToString([]byte(cmd[:n])))+"| base64 -d >> "+quote(tmp))
			if err != nil {
				return "", err
			}
			cmd = cmd[n:]
		}
		cmd = "sh " + quote(tmp)
	}
	args, _ := json.Marshal(map[string]interface{}{"command": cmd, "timeout_sec": 60})
	raw, err := h.Call(ctx, "exec", args)
	if err != nil {
		return "", err
	}
	var out struct {
		Output    string
		Exit      int `json:"exit_code"`
		Truncated bool
	}
	if err = json.Unmarshal(raw, &out); err != nil {
		return "", err
	}
	if out.Exit != 0 || out.Truncated {
		return "", fmt.Errorf("intake command failed (exit %d): %.500s", out.Exit, out.Output)
	}
	return strings.TrimSpace(out.Output), nil
}

// Prepare runs intake alone. PrepareExecution additionally compiles its task graph.
func Prepare(ctx context.Context, h *engine.ToolLoop, t engine.Task) (engine.Task, error) {
	t, _, err := prepareIntake(ctx, h, t)
	return t, err
}

func PrepareExecution(ctx context.Context, h *engine.ToolLoop, t engine.Task) (engine.Task, error) {
	t, dir, err := PlanExecution(ctx, h, t)
	if err == nil {
		t.Instruction += "\nUse the validated task graph at " + dir + "/task_plan.json."
	}
	return t, err
}

// PlanExecution also returns the task-local directory for independent review.
func PlanExecution(ctx context.Context, h *engine.ToolLoop, t engine.Task) (engine.Task, string, error) {
	t, dir, err := prepareIntake(ctx, h, t)
	if err != nil {
		return t, "", err
	}
	catalog, err := dispatchCatalog(t)
	if err != nil {
		return t, "", err
	}
	compiler, err := files.ReadFile("task_plan.py")
	if err != nil {
		return t, "", err
	}
	transform := string(compiler) + "\ncatalog=json.loads(base64.b64decode('" + base64.StdEncoding.EncodeToString(catalog) + "'))" + `
def prepare_plan(report):
    intake = json.loads((directory / 'intake.json').read_text())
    return compile_tasks(report, intake, directory, catalog['workers'], catalog['apps'])
prepare = prepare_plan
`
	guide := "Read " + dir + "/intake.json. Available dispatch targets: " + string(catalog)
	_, err = saveWorkflow(ctx, h, t, dir, "task-planning", "task_plan", guide, transform)
	if err != nil {
		return t, "", err
	}
	return t, dir, nil
}

func dispatchCatalog(t engine.Task) ([]byte, error) {
	docs, err := workflow.ReadLibrary(files, "workflows")
	if err != nil {
		return nil, err
	}
	var workers []string
	for _, doc := range docs {
		workers = append(workers, doc.Name)
	}
	// The same catalog is presented to the planner and checked at save time.
	catalog, err := json.Marshal(map[string][]string{"workers": workers, "apps": append([]string{}, t.Tools...)})
	return catalog, err
}

func FinalizeTaskPlan(ctx context.Context, h *engine.ToolLoop, t engine.Task, dir string) (string, error) {
	catalog, err := dispatchCatalog(t)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, name := range []string{"task_plan.py", "task_review.py", "finalize.py", "final_batches.py"} {
		b, err := files.ReadFile(name)
		if err != nil {
			return "", err
		}
		parts = append(parts, string(b))
	}
	schema, err := files.ReadFile("task_plan.schema.json")
	if err != nil {
		return "", err
	}
	hash, err := artifactFingerprint(ctx, h, dir+"/task_review.json")
	if err != nil {
		return "", err
	}
	transform := strings.Join(parts, "\n") + "\nplan_schema=json.loads(base64.b64decode('" + base64.StdEncoding.EncodeToString(schema) + "'))\ncatalog=json.loads(base64.b64decode('" + base64.StdEncoding.EncodeToString(catalog) + "'))\nreview_hash='" + hash + "'\ndef prepare(report):\n    return finalize(report,directory,'" + hash + "',plan_schema,catalog)\n"
	guide := "Read intake.json, task_plan.json and task_review.json in " + dir + ". Check the path to the first complete deliverable against the available evidence and the instruction."
	_, err = saveWorkflow(ctx, h, t, dir, "task_finalize", "final_task_plan", guide, transform)
	if err != nil {
		return "", err
	}
	return dir + "/final_task_plan.json", nil
}

// ReviewTaskPlan reads a saved plan in a separate session and writes only the review handoff.
func ReviewTaskPlan(ctx context.Context, h *engine.ToolLoop, original engine.Task, dir string) (string, error) {
	script, err := files.ReadFile("task_review.py")
	if err != nil {
		return "", err
	}
	hash, err := artifactFingerprint(ctx, h, dir+"/task_plan.json")
	if err != nil {
		return "", err
	}
	fast, e := reviewFlag("RIVET_FAST")
	if e != nil {
		return "", e
	}
	focused := "False"
	if fast {
		focused = "True"
	}
	transform := string(script) + "\ndef prepare(report):\n    return validate_review(report, directory, '" + hash + "', focused=" + focused + ")\n"
	guide := "Review " + dir + "/task_plan.json against " + dir + "/intake.json and the original instruction. Return only the issue-list handoff."
	_, err = saveWorkflow(ctx, h, original, dir, "task_review", "task_review", guide, transform)
	if err != nil {
		return "", err
	}
	return dir + "/task_review.json", nil
}

func artifactFingerprint(ctx context.Context, h *engine.ToolLoop, path string) (string, error) {
	hash, err := intakeExec(ctx, h, "python3 -c "+quote("import hashlib,sys; print(hashlib.sha256(open(sys.argv[1],'rb').read()).hexdigest())")+quote(path))
	if err != nil {
		return "", err
	}
	digest, err := hex.DecodeString(hash)
	if err != nil || len(digest) != 32 {
		return "", fmt.Errorf("invalid task plan fingerprint")
	}
	return hash, nil
}

func prepareIntake(ctx context.Context, h *engine.ToolLoop, t engine.Task) (engine.Task, string, error) {
	dir, err := intakeExec(ctx, h, "mktemp -d /tmp/rivet-intake.XXXXXXXX")
	if err != nil {
		return t, "", err
	}
	if !strings.HasPrefix(dir, "/tmp/rivet-intake.") || strings.ContainsAny(dir, " \t\r\n") {
		return t, "", fmt.Errorf("invalid intake directory")
	}
	helper, err := files.ReadFile("citations.py")
	if err != nil {
		return t, "", err
	}
	transform := string(helper) + `
def prepare(report):
    issues=list(coverage(directory, report["file_catalog"]))
    if issues: raise ValueError("; ".join(issues[:10]))
    citation_rows(directory, report, report["references"])
    return report
`
	raw, err := saveWorkflow(ctx, h, t, dir, "instruction-intake", "intake", "The exact user instruction is available at "+dir+"/instruction.md. Cite it as instruction.md.", transform)
	if err != nil {
		return t, "", err
	}
	var saved struct {
		Summary      string `json:"task_summary"`
		Objectives   []string
		Deliverables []struct{ Target string }
	}
	if err = json.Unmarshal(raw, &saved); err != nil {
		return t, "", err
	}
	var targets []string
	for _, d := range saved.Deliverables {
		targets = append(targets, d.Target)
	}
	t.Instruction += "\n\nPreparation notes (derived from the task):\n" + saved.Summary + "\nObjectives: " + strings.Join(saved.Objectives, "; ") + "\nDeliverables: " + strings.Join(targets, "; ") + "\nRead " + dir + "/intake.json for the plan, constraints, source catalog and open issues. Coverage check: OK"
	return t, dir, nil
}

func saveWorkflow(ctx context.Context, h *engine.ToolLoop, t engine.Task, dir, phase, artifact, guide, transform string, scope ...string) (json.RawMessage, error) {
	docs, err := workflow.ReadLibrary(files, "preparation")
	if err != nil {
		return nil, err
	}
	var doc *workflow.Workflow
	for _, candidate := range docs {
		if candidate.Name == phase {
			doc = candidate
			break
		}
	}
	if doc == nil {
		return nil, fmt.Errorf("missing preparation workflow %s", phase)
	}
	schema, err := files.ReadFile(artifact + ".schema.json")
	if err != nil {
		return nil, err
	}
	script, err := files.ReadFile("check_intake.py")
	if err != nil {
		return nil, err
	}
	var params map[string]interface{}
	if err = json.Unmarshal(schema, &params); err != nil {
		return nil, err
	}
	delete(params, "$schema")
	props := params["properties"].(map[string]interface{})
	if version, ok := props["schema_version"].(map[string]interface{})["const"]; ok {
		props["schema_version"] = map[string]interface{}{"type": "string", "enum": []interface{}{version}}
	}
	declaration, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	output := artifact + ".json"
	if len(scope) > 0 {
		output = "acceptance-" + scope[0] + ".json"
	}
	name := "save_" + artifact
	local := *h
	for _, tool := range local.Catalog {
		if tool.Name == name {
			return nil, fmt.Errorf("duplicate tool %s", name)
		}
	}
	local.Catalog = append(append([]engine.Tool(nil), local.Catalog...), engine.Tool{Name: name, Description: "Validate and atomically save " + artifact + ".json. Correct any issues and call again.", Schema: declaration})
	if len(scope) == 0 {
		if err := keepInstruction(ctx, h, dir, t.Instruction); err != nil {
			return nil, err
		}
	}
	var policy reviewPolicy
	reviewing := phase == "task_review" || phase == "task_finalize"
	if reviewing {
		policy, err = loadReviewPolicy()
		if err != nil {
			return nil, err
		}
		doc = policy.document(doc)
		guide += "\n" + policy.summary
		if phase == "task_review" && policy.fast {
			// The targeted audit may find no applicable tasks.
			props["reviewed_tasks"].(map[string]interface{})["minItems"] = 0
			declaration, err = json.Marshal(params)
			if err != nil {
				return nil, err
			}
			schema = declaration
			local.Catalog[len(local.Catalog)-1].Schema = declaration
		}
	}
	var gate *citationGate
	if artifact != "intake" && !policy.fast && len(scope) == 0 && phase != "task_finalize" {
		gate, err = newCitationGate(ctx, h, dir, phase)
		if err != nil {
			return nil, err
		}
		local.Catalog = append(local.Catalog, gate.tools()...)
		// A model must receive the actual passage before its verdict can count.
		// read + assess in a single pre-generated tool batch is insufficient.
		local.Model = func(ctx context.Context, prompt string, tools []engine.Tool, results []engine.Result) (engine.ModelStep, error) {
			for _, result := range results {
				if result.Name == "read_citation_context" && len(result.Value) > 0 && result.Value[0] == '[' {
					gate.delivered = true
				}
				if result.Name == "assess_citation_context" {
					var response struct {
						Candidates json.RawMessage `json:"supplemental_candidates"`
					}
					if json.Unmarshal(result.Value, &response) == nil && response.Candidates != nil {
						gate.delivered = true
					}
				}
			}
			return h.Model(ctx, prompt, tools, results)
		}
		guide += " Read and assess every source-context batch in order before saving. Explain which clauses each passage supports, conflicts with, or leaves implicit. Record material gaps in this stage’s handoff and avoid imposing unsupported rules. If using a legacy intake, first attach original citations via attach_intake_references."
	}
	useCases := phase == "task_acceptance" || phase == "task-planning"
	if useCases {
		local.Catalog = append(local.Catalog, caseTool)
	}
	if phase == "task_finalize" {
		batchSchema := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"batch_id": map[string]string{"type": "string"}, "replaces": map[string]string{"type": "string"}, "decisions": props["decisions"], "edits": props["edits"]}, "required": []string{"batch_id", "decisions", "edits"}}
		bs, _ := json.Marshal(batchSchema)
		for i := range local.Catalog {
			if local.Catalog[i].Name == name {
				local.Catalog[i].Schema = json.RawMessage(`{"type":"object","properties":{}}`)
				local.Catalog[i].Description = "Commit previously staged batches; takes no arguments."
			}
		}
		local.Catalog = append(local.Catalog, engine.Tool{Name: "list_final_batches", Schema: json.RawMessage(`{"type":"object","properties":{}}`), Description: "List checkpoint IDs, revisions, issues and edit paths to resume or revise a batch."})
		local.Catalog = append(local.Catalog, engine.Tool{Name: "stage_final_batch", Schema: bs, Description: "Validate and checkpoint a small batch. Repeat identical batches safely; use replaces for a revision."})
	}
	if artifact != "intake" && len(scope) == 0 {
		t.Instruction = "Authoritative original instruction: " + dir + "/instruction.md. Use read_context_view for scoped artifact fields and primary evidence; expand pages when needed."
	}
	readView := contextReader(h, dir)
	configureSteps(&local, dir, readView)
	if artifact != "intake" {
		local.Catalog = append(local.Catalog, viewTool)
	}
	var saved json.RawMessage
	if phase == "task_acceptance" {
		local.BeforeFinish = func() error {
			if saved == nil {
				return fmt.Errorf("save a calibrated acceptance plan before finishing")
			}
			return nil
		}
	}
	local.Execute = func(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
		if op == viewTool.Name {
			return readView(ctx, args)
		}
		if useCases && op == caseTool.Name {
			return findEngineeringCases(args)
		}
		if gate != nil {
			switch op {
			case "read_citation_context", "assess_citation_context", "attach_intake_references":
				return gate.call(ctx, op, args)
			case name:
				if gate.count < 1 || gate.next != gate.count {
					return nil, fmt.Errorf("source review incomplete: assessed %d of %d references", gate.next, gate.count)
				}
			}
		}
		if phase == "task_finalize" && op == "list_final_batches" {
			cmd := "python3 - " + quote(dir) + quote(string(schema)) + "<<'RIVET_STAGE'\n" + string(script) + "\n" + transform + "\nwith batch_store(directory,review_hash) as root:\n print(json.dumps(batch_index(root)))\nRIVET_STAGE"
			raw, e := intakeExec(ctx, h, cmd)
			return json.RawMessage(raw), e
		}
		if phase == "task_finalize" && op == "stage_final_batch" {
			cmd := "python3 - " + quote(dir) + quote(string(schema)) + "<<'RIVET_STAGE'\n" + string(script) + "\n" + transform + "\ntry:\n with batch_store(directory,review_hash) as root:\n  print(json.dumps(stage_batch(root,directory,json.loads(base64.b64decode('" + encodedJSON(args) + "')),schema)))\nexcept (ValueError,KeyError,TypeError) as error: print(json.dumps({'ok':False,'error':str(error)}))\nRIVET_STAGE"
			raw, e := intakeExec(ctx, h, cmd)
			return json.RawMessage(raw), e
		}
		if op != name {
			return h.Call(ctx, op, args)
		}
		if phase == "task_acceptance" {
			saved = nil
		}
		encoded := base64.StdEncoding.EncodeToString(args)
		cmd := "python3 - " + quote(dir) + quote(string(schema)) + "<<'RIVET_INTAKE'\n" + string(script) + "\n" + transform + "\nprint(json.dumps(save_encoded(directory, schema, '" + encoded + "', '" + output + "', prepare)))\nRIVET_INTAKE"
		if phase == "task_finalize" {
			var keys map[string]interface{}
			if json.Unmarshal(args, &keys) != nil || len(keys) != 0 {
				return nil, fmt.Errorf("stage batches first, then commit with {}")
			}
			cmd = "python3 - " + quote(dir) + quote(string(schema)) + "<<'RIVET_COMMIT'\n" + string(script) + "\n" + transform + "\nwith batch_store(directory,review_hash) as root:\n report=collect_batches(root)\n receipt=save_encoded(directory,schema,base64.b64encode(json.dumps(report).encode()),'final_task_plan.json',prepare)\n print(json.dumps(receipt))\nRIVET_COMMIT"
		}
		raw, err := intakeExec(ctx, h, cmd)
		if err != nil {
			return nil, err
		}
		var receipt struct {
			OK   bool
			Path string
		}
		if err = json.Unmarshal([]byte(raw), &receipt); err != nil {
			return nil, err
		}
		if receipt.OK {
			if receipt.Path != dir+"/"+output {
				return nil, fmt.Errorf("unexpected %s path", artifact)
			}
			saved = append(json.RawMessage(nil), args...)
		}
		return json.RawMessage(raw), nil
	}
	contract := "Call " + name + " with the complete fields as native arguments. Correct its issues until ok=true, then call workflow_finish."
	if phase == "task_finalize" {
		contract = "Stage independently assessed decisions and edits incrementally with stage_final_batch. Reuse a stable batch_id and replaces digest to revise. Call save_final_task_plan with {} to compile all staged batches. Repair only implicated batches."
	}
	if _, err = local.RunDocument(ctx, doc, t, guide+" "+contract); err != nil {
		return nil, err
	}
	if saved == nil {
		_, err = local.Turn(ctx, engine.Turn{Tools: true, Prompt: "The workflow ended without a validated save. " + contract + " End this correction turn after saving."})
		if err != nil {
			return nil, err
		}
		if saved == nil {
			return nil, fmt.Errorf("%s ended without a validated %s result", phase, name)
		}
	}
	if phase == "task_finalize" && policy.training {
		raw, e := intakeExec(ctx, h, "python3 -c "+quote("import json,sys;print(json.dumps({'decisions':json.load(open(sys.argv[1]))['adjudication']['decisions']}))")+quote(dir+"/final_task_plan.json"))
		if e != nil {
			return nil, e
		}
		saved = json.RawMessage(raw)
	}
	if reviewing && policy.training {
		var report struct {
			Issues    []json.RawMessage
			Decisions []json.RawMessage
		}
		if err = json.Unmarshal(saved, &report); err != nil {
			return nil, err
		}
		records := report.Issues
		count := len(records)
		if phase == "task_finalize" {
			records = nil
			for _, decision := range report.Decisions {
				var d struct{ Verdict string }
				if err = json.Unmarshal(decision, &d); err != nil {
					return nil, err
				}
				if d.Verdict == "confirmed" || d.Verdict == "partial" {
					records = append(records, decision)
				}
			}
			count = len(records)
		}
		data, _ := json.Marshal(records)
		if err = policy.reflect(ctx, h, string(data), count); err != nil {
			return nil, err
		}
	}
	return saved, nil
}

func PlanAcceptance(ctx context.Context, h *engine.ToolLoop, t engine.Task, dir string) (string, error) {
	script, err := files.ReadFile("acceptance.py")
	if err != nil {
		return "", err
	}
	hash, err := artifactFingerprint(ctx, h, dir+"/final_task_plan.json")
	if err != nil {
		return "", err
	}
	transform := "expected_graph_hash = '" + hash + "'\n" + "checker_runner = " + strconv.Quote(checkedPython) + "\nchecker_cli = " + strconv.Quote(checkerCLI) + "\n" + string(script)
	guide := "Read " + dir + "/final_task_plan.json and " + dir + "/intake.json. Create each test in " + dir + "/acceptance/<task-id>/ and attach its full path."
	_, err = saveWorkflow(ctx, h, t, dir, "task_acceptance", "acceptance_plan", guide, transform)
	return dir + "/acceptance_plan.json", err
}

func prepareAssignment(ctx context.Context, base *engine.ToolLoop, model engine.Step, dir string, a assignment, prompt, graphHash string) (assignment, error) {
	script, _ := files.ReadFile("acceptance.py")
	transform := "expected_graph_hash = " + strconv.Quote(graphHash) + "\nselected_task = " + strconv.Quote(a.ID) + "\nchecker_runner = " + strconv.Quote(checkedPython) + "\nchecker_cli = " + strconv.Quote(checkerCLI) + "\n" + string(script)
	local := *base
	local.Model = model
	guide := "For each checker use check(outputs) returning [] on success and a list of diagnostic strings on failure; make_fixture(outputs, valid) must return the expected diagnostic substring for its invalid case. Save calibrates the packaged checker. Repair any failing calibration in this session. Prepare acceptance only for " + a.ID + ". Write scripts in " + dir + "/acceptance/" + a.ID + "/ and save exactly its row. The supplied assignment is the complete scope of this invocation."
	if _, err := saveWorkflow(ctx, &local, engine.Task{Instruction: prompt}, dir, "task_acceptance", "acceptance_plan", guide, transform, a.ID); err != nil {
		return a, err
	}
	request, _ := json.Marshal(map[string]string{"path": dir + "/acceptance-" + a.ID + ".json"})
	raw, err := base.Call(ctx, "read_json", request)
	if err != nil {
		return a, err
	}
	var updated assignment
	if err = json.Unmarshal(raw, &updated); err != nil {
		return a, err
	}
	if updated.ID != a.ID {
		return a, fmt.Errorf("wrong acceptance assignment %q", updated.ID)
	}
	return updated, updated.validateAcceptance(dir)
}
