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

	var active StepContext
	enter := func(step string, selectors json.RawMessage) (string, error) {
		if local.StepContext == nil {
			return "", nil
		}
		config, e := local.StepContext(ctx, doc.Name, step, selectors)
		if e == nil {
			active = config
		}
		return config.Evidence, e
	}
	extra, e := enter(run.Current(), nil)
	if e != nil {
		return "", e
	}
	first += extra
	local.Model = func(ctx context.Context, prompt string, tools []Tool, results []Result) (ModelStep, error) {
		return l.Model(context.WithValue(ctx, effortKey{}, active.Effort), prompt, tools, results)
	}
	controls := []Tool{
		{Name: "workflow_proceed", Description: "Complete the current step and enter an allowed next step.", Schema: json.RawMessage(`{"type":"object","properties":{"to_step":{"type":"string"},"prev_step_summary":{"type":"string"},"subject_type":{"type":"string"},"subject_id":{"type":"string"}},"required":["to_step"]}`)},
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
			// Prepare transitions on a copy so a bad evidence selector can be
			// corrected in the same step without repeating the preceding work.
			next := run
			msg, err := next.Proceed(ctx, a.Step)
			if err != nil {
				return nil, err
			}
			if !next.Done {
				extra, e := enter(next.Current(), args)
				if e != nil {
					return nil, e
				}
				msg += extra
			}
			if next.Done && l.BeforeFinish != nil {
				if err := l.BeforeFinish(); err != nil {
					return nil, err
				}
			}
			run = next
			return json.Marshal(msg)
		case "workflow_finish":
			if l.BeforeFinish != nil {
				if err := l.BeforeFinish(); err != nil {
					return nil, err
				}
			}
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
