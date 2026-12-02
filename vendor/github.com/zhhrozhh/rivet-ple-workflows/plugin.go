package pleworkflows

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	engine "github.com/zhhrozhh/rivet-engine"
	"github.com/zhhrozhh/rivet-engine/workflow"
)

//go:embed workflows preparation postrun validate_delivery.py check_intake.py intake.schema.json task_plan.py task_plan.schema.json task_review.py task_review.schema.json finalize.py final_task_plan.schema.json context_view.py final_batches.py acceptance.py acceptance_plan.schema.json citations.py
var files embed.FS

func Register(r *engine.Registry) error {
	docs, err := workflow.ReadLibrary(files, "workflows")
	if err != nil {
		return err
	}
	for _, definition := range docs {
		doc := definition
		description := doc.Description
		if description == "" {
			description = doc.Parsed.Description
		}
		if len(doc.Tags) > 0 {
			description += " (" + strings.Join(doc.Tags, ", ") + ")"
		}
		err = r.Register(engine.Workflow{Name: doc.Name, Description: description, MetadataHint: "Include explicit output paths in metadata.paths.", Run: func(ctx context.Context, h engine.Host, t engine.Task, s engine.Selection) (string, error) {
			runner, ok := h.(documentRunner)
			if !ok {
				return "", fmt.Errorf("host lacks workflow runtime")
			}
			selected := doc
			guide := handoff
			var policy reviewPolicy
			if doc.Name == "project-review" {
				var e error
				policy, e = loadReviewPolicy()
				if e != nil {
					return "", e
				}
				selected = policy.document(doc)
				guide += "\n" + policy.summary
			}
			answer, err := runner.RunDocument(ctx, selected, t, guide)
			if err != nil {
				return "", err
			}
			for turn := 1; ; turn++ {
				transition, err := advance(ctx, h, s, turn, answer)
				if err != nil {
					return "", err
				}
				if transition.Next == nil {
					if doc.Name == "project-review" {
						if e := policy.reflect(ctx, h, transition.Final, -1); e != nil {
							return "", e
						}
					}
					return transition.Final, nil
				}
				answer, err = h.Turn(ctx, *transition.Next)
				if err != nil {
					return "", err
				}
			}
		}}, doc.Name == "general")
		if err != nil {
			return err
		}
	}
	return nil
}

const handoff = "Return JSON with paths (actual requested output paths, including top-level ZIPs), pdf_min_pages (basename to explicitly required page count), and summary (handoff). For app-only tasks use empty paths."

func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "' " }
func advance(ctx context.Context, h engine.Host, s engine.Selection, turn int, answer string) (engine.Transition, error) {
	var metadata struct{ Paths []string }
	_ = json.Unmarshal(s.Metadata, &metadata)
	var report struct {
		Paths   []string
		PDF     map[string]int `json:"pdf_min_pages"`
		Summary string
	}
	var issues []string
	if err := json.Unmarshal([]byte(engine.JSONText(answer)), &report); err != nil || strings.TrimSpace(report.Summary) == "" {
		issues = append(issues, "Return the requested JSON handoff with a summary.")
	}
	paths := append(append([]string{}, metadata.Paths...), report.Paths...)
	if len(paths) > 0 {
		rules := map[string]map[string]int{}
		for k, v := range report.PDF {
			if v >= 1 && v <= 200 {
				rules[k] = map[string]int{"min_pages": v}
			}
		}
		request, _ := json.Marshal(map[string]interface{}{"paths": paths, "rules": rules})
		script, _ := files.ReadFile("validate_delivery.py")
		args, _ := json.Marshal(map[string]interface{}{"command": "python3 - " + quote(string(request)) + "<<'RIVET_CHECK'\n" + string(script) + "\nRIVET_CHECK", "timeout_sec": 40})
		raw, err := h.Call(ctx, "exec", args)
		var result struct {
			Output   string
			ExitCode int `json:"exit_code"`
		}
		var findings []string
		if err != nil || json.Unmarshal(raw, &result) != nil || result.ExitCode != 0 || json.Unmarshal([]byte(result.Output), &findings) != nil {
			issues = append(issues, "Delivery validator did not return a usable result.")
		} else {
			issues = append(issues, findings...)
		}
	}
	deadline, limited := ctx.Deadline()
	if len(issues) == 0 || turn >= 2 || (limited && time.Until(deadline) < 65*time.Second) {
		summary := report.Summary
		if summary == "" {
			summary = answer
		}
		if len(issues) > 0 {
			summary += "\nDelivery checks: " + strings.Join(issues, "; ")
		}
		return engine.Transition{Final: summary}, nil
	}
	prompt := fmt.Sprintf("Inspect and fix these delivery issues: %s. Preserve completed work. %s", strings.Join(issues, "; "), handoff)
	return engine.Transition{Next: &engine.Turn{Prompt: prompt, Tools: true, Reserve: 25}}, nil
}
