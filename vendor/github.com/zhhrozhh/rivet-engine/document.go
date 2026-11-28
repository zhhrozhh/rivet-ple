package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/zhhrozhh/rivet-engine/workflow"
)

// RunDocument executes a workflow with task-local control tools. The caller
// supplies any application-specific handoff instructions.
func (l *ToolLoop) RunDocument(ctx context.Context, doc *workflow.Workflow, t Task, handoff string) (string, error) {
	local := *l
	local.Catalog = append([]Tool(nil), l.Catalog...)
	run := workflow.Run{Definition: doc, Dispatch: l.Call}
	for _, tool := range l.Catalog {
		run.Tools = append(run.Tools, tool.Name)
	}
	first, err := run.Start(ctx)
	if err != nil || run.Done {
		return first, err
	}
	controls := []Tool{
		{Name: "workflow_proceed", Description: "Complete the current step and enter an allowed next step.", Schema: json.RawMessage(`{"type":"object","properties":{"to_step":{"type":"string"},"prev_step_summary":{"type":"string"}},"required":["to_step"]}`)},
		{Name: "workflow_finish", Description: "Finish the current workflow with a summary.", Schema: json.RawMessage(`{"type":"object","properties":{"summary":{"type":"string"}}}`)},
	}
	for _, c := range controls {
		for _, name := range run.Tools {
			if name == c.Name {
				return "", fmt.Errorf("workflow control conflicts with tool %q", name)
			}
		}
	}
	local.Catalog = append(local.Catalog, controls...)
	local.Execute = func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
		if run.Done {
			return nil, fmt.Errorf("workflow ended")
		}
		switch name {
		case "workflow_proceed":
			var a struct {
				Step string `json:"to_step"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, err
			}
			msg, err := run.Proceed(ctx, a.Step)
			if err != nil {
				return nil, err
			}
			return json.Marshal(msg)
		case "workflow_finish":
			run.Done = true
			return json.Marshal("Workflow finished. Return the requested handoff.")
		default:
			return l.Call(ctx, name, args)
		}
	}
	guide := []string{t.Instruction, doc.Parsed.Description, first, "Use workflow_proceed to enter the next step and workflow_finish on completion.", handoff}
	if doc.Parsed.Appendix != "" {
		guide = append(guide, doc.Parsed.Appendix)
	}
	for _, q := range doc.Parsed.QnA {
		guide = append(guide, q.Question+"\n"+q.Answer)
	}
	prompt := strings.Join(guide, "\n\n")
	for {
		answer, err := local.Turn(ctx, Turn{Prompt: prompt, Tools: true, Reserve: 120})
		if err != nil {
			return "", err
		}
		if err := run.Err(); err != nil {
			return "", err
		}
		if run.Done {
			return answer, nil
		}
		prompt = "The workflow is still active. Continue with workflow_proceed or workflow_finish, then return the requested handoff."
	}
}
