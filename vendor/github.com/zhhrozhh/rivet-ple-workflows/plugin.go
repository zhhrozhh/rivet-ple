package pleworkflows

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	engine "github.com/zhhrozhh/rivet-engine"
)

//go:embed workflows/*.md validate_delivery.py
var files embed.FS

func Register(r *engine.Registry) error {
	for _, name := range []string{"cad-model", "calculation-package", "general", "project-review"} {
		b, err := files.ReadFile("workflows/" + name + ".md")
		if err != nil {
			return err
		}
		guide := string(b)
		lines := strings.Split(guide, "\n")
		if err = r.Register(engine.Workflow{Name: name, Description: lines[2], MetadataHint: "Include explicit output paths in metadata.paths.", Start: func(t engine.Task, _ engine.Selection) engine.Turn {
			return engine.Turn{Prompt: "Task:\n" + t.Instruction + "\nWorkflow:\n" + guide + "\n" + handoff, Tools: true, Reserve: 120}
		}, Advance: advance}, name == "general"); err != nil {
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
