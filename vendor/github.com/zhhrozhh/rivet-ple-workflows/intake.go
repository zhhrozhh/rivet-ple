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
	schema, err := files.ReadFile("intake.schema.json")
	if err != nil {
		return t, err
	}
	contract := fmt.Sprintf("Write %s/intake.json as one UTF-8 JSON object matching this JSON Schema. Use empty arrays for absent optional content. Include all required keys. Keep the primary deliverable in task_summary. Use absolute task-container paths for files and roots, parent.zip!member for archive members and app URIs for records. State how you searched in file_catalog.scope. Include every regular file below declared roots; explain exclusions and unreadable items. Goals and plan steps must be nonempty. Reference instruction or source locators for constraints. Mark assumptions and conflicts in open_issues. End with a short completion message. Schema:\n%s", dir, schema)
	if _, err = runner.RunDocument(ctx, docs[0], t, contract); err != nil {
		return t, err
	}
	script, err := files.ReadFile("check_intake.py")
	if err != nil {
		return t, err
	}
	type reportCheck struct {
		Issues              []string `json:"issues"`
		Summary             string
		Objectives, Targets []string
	}
	check := func() (reportCheck, error) {
		var result reportCheck
		raw, err := intakeExec(ctx, h, "python3 - "+quote(dir)+quote(string(schema))+"<<'RIVET_INTAKE'\n"+string(script)+"\nRIVET_INTAKE")
		if err != nil {
			return result, err
		}
		err = json.Unmarshal([]byte(raw), &result)
		return result, err
	}
	result, err := check()
	if err != nil {
		return t, err
	}
	if len(result.Issues) > 0 {
		_, err = h.Turn(ctx, engine.Turn{Tools: true, Prompt: "Correct intake.json. " + contract + "\nValidation findings:\n" + strings.Join(result.Issues, "\n")})
		if err != nil {
			return t, err
		}
		result, err = check()
		if err != nil {
			return t, err
		}
	}
	if result.Summary == "" {
		return t, fmt.Errorf("intake.json failed schema validation: %s", strings.Join(result.Issues, "; "))
	}
	status := "OK"
	if len(result.Issues) > 0 {
		status = strings.Join(result.Issues, "; ")
	}
	t.Instruction += "\n\nPreparation notes (derived from the task):\n" + result.Summary + "\nObjectives: " + strings.Join(result.Objectives, "; ") + "\nDeliverables: " + strings.Join(result.Targets, "; ") + "\nRead " + dir + "/intake.json for the plan, constraints, source catalog and open issues. Coverage check: " + status
	return t, nil
}
