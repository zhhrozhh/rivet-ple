package pleworkflows

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"strconv"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
	"github.com/zhhrozhh/rivet-engine/dispatch"
)

type acceptanceCheck struct {
	Index, Manual string
	Scripts       []string
}
type acceptanceScript struct{ Path, SHA256 string }

func (a assignment) validateAcceptance(dir string) error {
	if a.Scripts == nil || len(a.Acceptance) != len(a.Checks) {
		return fmt.Errorf("%s needs an acceptance plan for every check", a.ID)
	}
	declared := map[string]bool{}
	for _, s := range a.Scripts {
		digest, err := hex.DecodeString(s.SHA256)
		if err != nil || len(digest) != 32 || path.Clean(s.Path) != s.Path || path.Dir(s.Path) != path.Join(dir, "acceptance", a.ID) || path.Ext(s.Path) != ".py" {
			return fmt.Errorf("%s: invalid script %s", a.ID, s.Path)
		}
		if _, ok := declared[s.Path]; ok {
			return fmt.Errorf("duplicate script %s", s.Path)
		}
		declared[s.Path] = false
	}
	for i, c := range a.Acceptance {
		if c.Index != strconv.Itoa(i) || strings.TrimSpace(c.Manual) == "" || c.Scripts == nil {
			return fmt.Errorf("%s: incomplete acceptance check %d", a.ID, i)
		}
		for _, p := range c.Scripts {
			if _, ok := declared[p]; !ok {
				return fmt.Errorf("missing script %s", p)
			}
			declared[p] = true
		}
	}
	for p, used := range declared {
		if !used {
			return fmt.Errorf("unassigned script %s", p)
		}
	}
	return nil
}

// Run the same bytes that were hashed at planning time, and reject changed files before execution.
// Retain native function-call receipts across a pause. The resumed producer
// receives them along with the new assignment in its original conversation.
type workerSession struct {
	ruling      string
	lastFailure string
	model       engine.Step
	pending     []engine.Result
	revisions   map[string]checkerRevision
}

func withReports(l *engine.ToolLoop, worker *workerSession, ancestors map[string]bool) {
	var issue *dispatch.UpstreamIssue
	execute := l.Execute
	l.Catalog = append(l.Catalog, engine.Tool{Name: "report_upstream_issue", Description: "Pause this assignment and request upstream rework. Identify an ancestor task, affected artifact, concrete evidence and required correction.", Schema: json.RawMessage(`{"type":"object","properties":{"task_id":{"type":"string"},"artifact":{"type":"string"},"evidence":{"type":"string"},"correction":{"type":"string"}},"required":["task_id","artifact","evidence","correction"]}`)})
	l.Execute = func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
		if issue != nil {
			return nil, fmt.Errorf("assignment paused")
		}
		if name != "report_upstream_issue" {
			return execute(ctx, name, args)
		}
		var r struct {
			ID                             string `json:"task_id"`
			Artifact, Evidence, Correction string
		}
		if json.Unmarshal(args, &r) != nil || !ancestors[r.ID] || strings.TrimSpace(r.Artifact) == "" || strings.TrimSpace(r.Evidence) == "" || strings.TrimSpace(r.Correction) == "" {
			return nil, fmt.Errorf("expected an ancestor task ID, affected artifact, evidence and correction")
		}
		issue = &dispatch.UpstreamIssue{Producer: r.ID, Detail: fmt.Sprintf("Artifact: %s. Evidence: %s. Requested correction: %s", r.Artifact, r.Evidence, r.Correction)}
		return json.RawMessage(`{"state":"pause"}`), nil
	}
	l.Model = func(ctx context.Context, prompt string, tools []engine.Tool, results []engine.Result) (engine.ModelStep, error) {
		if issue != nil {
			worker.pending = results
			return engine.ModelStep{}, issue
		}
		if worker.pending != nil {
			results = worker.pending
			worker.pending = nil
		}
		return worker.model(ctx, prompt, tools, results)
	}
}
