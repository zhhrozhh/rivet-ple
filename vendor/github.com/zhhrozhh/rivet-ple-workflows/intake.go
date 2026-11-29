package pleworkflows

import (
	"context"
	"encoding/base64"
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
func Prepare(ctx context.Context, h *engine.ToolLoop, t engine.Task) (engine.Task, error) {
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
	script, err := files.ReadFile("check_intake.py")
	if err != nil {
		return t, err
	}
	// Keep the provider declaration portable; the task-side validator applies
	// the canonical schema, including constraints the model API may not enforce.
	var params map[string]interface{}
	if err = json.Unmarshal(schema, &params); err != nil {
		return t, err
	}
	delete(params, "$schema")
	props := params["properties"].(map[string]interface{})
	props["schema_version"] = map[string]interface{}{"type": "string", "enum": []string{"1.0"}}

	const name = "save_intake"
	local := *h
	for _, tool := range local.Catalog {
		if tool.Name == name {
			return t, fmt.Errorf("duplicate tool %s", name)
		}
	}
	declaration, err := json.Marshal(params)
	if err != nil {
		return t, err
	}
	local.Catalog = append(append([]engine.Tool(nil), local.Catalog...), engine.Tool{Name: name, Description: "Validate the intake fields and file catalog in the task workspace, then atomically save intake.json. Correct any returned issues and call again.", Schema: declaration})
	type receipt struct {
		OK     bool     `json:"ok"`
		Path   string   `json:"path"`
		Issues []string `json:"issues"`
	}
	var saved struct {
		Summary      string `json:"task_summary"`
		Objectives   []string
		Deliverables []struct{ Target string }
	}
	local.Execute = func(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
		if op != name {
			return h.Call(ctx, op, args)
		}
		// The evaluator supports long exec scripts. Encode JSON as data, outside
		// shell arguments, so quotes, newlines and large catalogs round-trip.
		encoded := base64.StdEncoding.EncodeToString(args)
		cmd := "python3 - " + quote(dir) + quote(string(schema)) + "<<'RIVET_INTAKE'\n" + string(script) + "\nprint(json.dumps(save_encoded(directory, schema, '" + encoded + "')))\nRIVET_INTAKE"
		raw, err := intakeExec(ctx, h, cmd)
		if err != nil {
			return nil, err
		}
		var result receipt
		if err = json.Unmarshal([]byte(raw), &result); err != nil {
			return nil, err
		}
		if result.OK {
			if result.Path != dir+"/intake.json" {
				return nil, fmt.Errorf("unexpected intake output path")
			}
			if err = json.Unmarshal(args, &saved); err != nil {
				return nil, err
			}
		}
		return json.RawMessage(raw), nil
	}
	contract := "Call save_intake with the report fields as native arguments. Correct its issues until it returns ok=true, then call workflow_finish."
	if _, err = local.RunDocument(ctx, docs[0], t, contract); err != nil {
		return t, err
	}
	if saved.Summary == "" {
		_, err = local.Turn(ctx, engine.Turn{Tools: true, Prompt: "The workflow ended without a successful save_intake call. " + contract + " This correction turn can end immediately after a successful save."})
		if err != nil {
			return t, err
		}
		if saved.Summary == "" {
			return t, fmt.Errorf("intake ended without a validated save_intake result")
		}
	}
	var targets []string
	for _, d := range saved.Deliverables {
		targets = append(targets, d.Target)
	}
	t.Instruction += "\n\nPreparation notes (derived from the task):\n" + saved.Summary + "\nObjectives: " + strings.Join(saved.Objectives, "; ") + "\nDeliverables: " + strings.Join(targets, "; ") + "\nRead " + dir + "/intake.json for the plan, constraints, source catalog and open issues. Coverage check: OK"
	return t, nil
}
