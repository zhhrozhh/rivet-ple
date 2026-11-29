package pleworkflows

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
	"github.com/zhhrozhh/rivet-engine/workflow"
)

type documentRunner interface {
	RunDocument(context.Context, *workflow.Workflow, engine.Task, string) (string, error)
}

func intakeExec(ctx context.Context, h engine.Host, cmd string) (string, error) {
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

// Prepare runs once per task, before semantic routing. The scratch files live
// inside the task container and stay out of its deliverable directories.
func Prepare(ctx context.Context, h engine.Host, t engine.Task) (engine.Task, error) {
	runner, ok := h.(documentRunner)
	if !ok {
		return t, fmt.Errorf("host lacks workflow runtime")
	}
	docs, err := workflow.ReadLibrary(files, "preparation")
	if err != nil {
		return t, err
	}
	if len(docs) != 1 {
		return t, fmt.Errorf("expected one preparation workflow")
	}
	dir, err := intakeExec(ctx, h, "mktemp -d /tmp/rivet-intake.XXXXXXXX")
	if err != nil {
		return t, err
	}
	if !strings.HasPrefix(dir, "/tmp/rivet-intake.") || strings.ContainsAny(dir, " \t\r\n") {
		return t, fmt.Errorf("invalid intake directory")
	}
	contract := fmt.Sprintf(`Your scratch directory is %s. Write brief.md (requirements, deliverables, constraints, conflicts, unknowns, next reads) and sources.json (JSON object). In sources.json record scope (where you searched and why the search covers the instruction), list roots as absolute task input directories or files, and files as an array of objects with path, status, summary, importance, reason, use, evidence. Use absolute paths for local files; use parent.zip!member or an app URI for virtual records. Status is inspected, unreadable, or excluded. Importance is high, medium, low, or unknown. For unreadable/excluded records explain the reason and use "unknown" for unsupported claims. Include every regular file under the declared roots, even if excluded. Keep scratch files outside roots. Return a concise plain-text summary of the primary deliverable and governing inputs for routing.`, dir)
	summary, err := runner.RunDocument(ctx, docs[0], t, contract)
	if err != nil {
		return t, err
	}
	script, err := files.ReadFile("check_intake.py")
	if err != nil {
		return t, err
	}
	check := func() (string, error) {
		return intakeExec(ctx, h, "python3 - "+quote(dir)+"<<'RIVET_INTAKE'\n"+string(script)+"\nRIVET_INTAKE")
	}
	status, err := check()
	if err != nil {
		return t, err
	}
	if status != "OK" {
		_, err = h.Turn(ctx, engine.Turn{Tools: true, Prompt: "Correct the intake files in " + dir + " using the original task and these coverage findings:\n" + status})
		if err != nil {
			return t, err
		}
		status, err = check()
		if err != nil {
			return t, err
		}
	}
	t.Instruction += "\n\nPreparation notes (derived from the task):\n" + summary + "\nRequirements brief: " + dir + "/brief.md\nSource index: " + dir + "/sources.json\nCoverage check: " + status
	return t, nil
}
