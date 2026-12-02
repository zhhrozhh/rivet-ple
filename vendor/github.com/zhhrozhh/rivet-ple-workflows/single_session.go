package pleworkflows

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
	"github.com/zhhrozhh/rivet-engine/workflow"
)

//go:embed delivery/single-session/flow.md
var singleSessionFlow []byte

// RunSingleSession uses the supplied model session for both planning and delivery.
func RunSingleSession(ctx context.Context, loop *engine.ToolLoop, task engine.Task) (string, error) {
	doc, err := workflow.Parse("single-session", singleSessionFlow)
	if err != nil {
		return "", err
	}
	dir, err := intakeExec(ctx, loop, "mktemp -d /tmp/rivet-delivery.XXXXXXXX")
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(dir, "/tmp/rivet-delivery.") || strings.ContainsAny(dir, " \t\r\n") {
		return "", fmt.Errorf("invalid delivery workspace")
	}
	if err = keepInstruction(ctx, loop, dir, task.Instruction); err != nil {
		return "", err
	}
	instruction := dir + "/instruction.md"
	task.Instruction = "The authoritative task is at " + instruction + ". Relative paths in it resolve from the task's original working directory."
	local := *loop
	read, planned := false, false
	local.Execute = func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
		value, e := loop.Call(ctx, name, args)
		if e == nil && name == "read_file" {
			var request struct{ Path string }
			if json.Unmarshal(args, &request) == nil && request.Path == instruction {
				read = true
			}
		}
		return value, e
	}
	local.StepContext = func(_ context.Context, _ string, step string, args json.RawMessage) (engine.StepContext, error) {
		if step == "1" {
			var transition struct {
				Plan string `json:"prev_step_summary"`
			}
			if !read || json.Unmarshal(args, &transition) != nil || strings.TrimSpace(transition.Plan) == "" {
				return engine.StepContext{}, fmt.Errorf("read %s and supply your execution plan in prev_step_summary", instruction)
			}
			planned = true
		}
		return engine.StepContext{}, nil
	}
	local.BeforeFinish = func() error {
		if !planned {
			return fmt.Errorf("read the instruction and proceed with a plan before finishing")
		}
		return nil
	}
	return local.RunDocument(ctx, doc, task, "Carry the plan through to the requested delivery in this session.")
}
