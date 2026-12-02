package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

type Dispatch func(context.Context, string, json.RawMessage) (json.RawMessage, error)

// Run holds the current position and variables of one invocation. Definitions are immutable.
type Run struct {
	Definition *Workflow
	Variables  map[string]json.RawMessage
	Tools      []string
	Dispatch   Dispatch
	current    string
	Done       bool
	failure    error
}

func (r *Run) Start(ctx context.Context) (string, error) {
	r.current = r.Definition.Parsed.Steps[0].ID
	if r.Variables == nil {
		r.Variables = make(map[string]json.RawMessage)
	}
	return r.disclose(ctx)
}
func (r *Run) Proceed(ctx context.Context, target string) (string, error) {
	if r.Done {
		return "", fmt.Errorf("workflow ended")
	}
	for _, next := range OutgoingFrom(r.Definition.Parsed.Rules, r.current) {
		if next == target {
			r.current = target
			return r.disclose(ctx)
		}
	}
	return "", fmt.Errorf("step %s has no transition to %s", r.current, target)
}
func (r *Run) Err() error { return r.failure }
func (r *Run) disclose(ctx context.Context) (string, error) {
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		step := StepByID(r.Definition.Parsed.Steps, r.current)
		if step == nil {
			return "", fmt.Errorf("undefined step %q", r.current)
		}
		if step.Auto == nil {
			var b strings.Builder
			fmt.Fprintf(&b, "Step %s. %s", step.ID, renderForRuntime(resolveVariables(step.Text, r.Variables)))
			if step.Final {
				b.WriteString("\n[final] Call workflow_finish when done.")
			}
			if next := OutgoingFrom(r.Definition.Parsed.Rules, step.ID); len(next) > 0 {
				fmt.Fprintf(&b, "\nAllowed transitions: %s", strings.Join(next, ", "))
			}
			return b.String(), nil
		}
		target, err := r.auto(ctx, step.Auto)
		if err != nil || target == "" || target == "-1" || target == "-3" {
			if err == nil {
				err = fmt.Errorf("auto step ended with target %q", target)
			}
			r.Done = true
			r.failure = fmt.Errorf("workflow %s step %s: %w", r.Definition.Name, step.ID, err)
			return "", r.failure
		}
		if target == "-2" {
			r.Done = true
			return "Workflow finished.", nil
		}
		r.current = target
	}
}
func (r *Run) auto(ctx context.Context, a *AutoSpec) (string, error) {
	args, err := resolveAutoInput(a.InputTemplate, r.Variables)
	if err != nil {
		return "", err
	}
	tool := resolveToolName(a.Tool, func() []string { return r.Tools })
	if tool == "" {
		return a.Err, nil
	}
	result, err := r.Dispatch(ctx, tool, args)
	if err != nil {
		return a.Err, nil
	}
	obj := buildResult(tool, string(result))
	for _, w := range a.Writeback {
		v, _ := extractPath(obj, w.Path)
		r.Variables[w.Key], _ = json.Marshal(v)
	}
	if target, ok := evalResultMap(a, obj); ok {
		return target, nil
	}
	var status struct{ IsError bool }
	_ = json.Unmarshal(result, &status)
	if status.IsError {
		return a.Err, nil
	}
	return a.Default, nil
}

func (r *Run) Current() string { return r.current }
