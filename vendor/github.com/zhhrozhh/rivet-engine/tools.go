package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"parametersJsonSchema"`
}
type Invocation struct {
	ID   string          `json:"id,omitempty"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}
type Result struct {
	Invocation
	Value json.RawMessage `json:"value"`
}
type ModelStep struct {
	Text  string
	Calls []Invocation
}

// Step starts a model turn with prompt, or continues it with all ordered tool results.
// Providers own wire-format conversation history, including opaque model signatures.
type Step func(context.Context, string, []Tool, []Result) (ModelStep, error)
type ToolLoop struct {
	BeforeFinish func() error
	StepContext  StepContextFunc
	Model        Step
	Catalog      []Tool
	Execute      func(context.Context, string, json.RawMessage) (json.RawMessage, error)
}

func (l *ToolLoop) Call(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	return l.Execute(ctx, name, args)
}
func (l *ToolLoop) Turn(ctx context.Context, t Turn) (string, error) {
	if d, ok := ctx.Deadline(); ok && t.Reserve > 0 {
		reserve := time.Duration(t.Reserve) * time.Second
		if quarter := time.Until(d) / 4; reserve > quarter && quarter > 0 {
			reserve = quarter
		}
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, d.Add(-reserve))
		defer stop()
	}
	if t.Timeout > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, time.Duration(t.Timeout)*time.Second)
		defer stop()
	}
	var tools []Tool
	if t.Tools {
		tools = l.Catalog
	}
	allowed := map[string]bool{}
	for _, tool := range tools {
		allowed[tool.Name] = true
	}
	prompt := t.Prompt
	var results []Result
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		step, err := l.Model(ctx, prompt, tools, results)
		if err != nil {
			return "", err
		}
		if len(step.Calls) == 0 {
			if step.Text == "" {
				return "", errors.New("model returned neither text nor a tool call")
			}
			return step.Text, nil
		}
		if !t.Tools {
			return "", errors.New("model requested a tool during a tool-free turn")
		}
		results = nil
		for _, call := range step.Calls {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			var value json.RawMessage
			if !allowed[call.Name] {
				err = fmt.Errorf("unknown tool %q", call.Name)
			} else {
				value, err = l.Execute(ctx, call.Name, call.Args)
			}
			if err != nil {
				value, _ = json.Marshal(map[string]string{"error": err.Error()})
			}
			results = append(results, Result{Invocation: call, Value: value})
		}
		prompt = ""
	}
}
