package pleworkflows

import (
	"context"
	"encoding/json"

	"os"

	engine "github.com/zhhrozhh/rivet-engine"
)

var viewTool = engine.Tool{Name: "read_context_view", Description: "Expand a role view by JSON Pointer, exact file path, task/issue ID, or source reference indices with neighboring original text. Page via offset. Use refresh to retrieve an already delivered page.", Schema: json.RawMessage(`{"type":"object","properties":{"artifact":{"type":"string","enum":["intake","task_plan","task_review","final_task_plan","acceptance_plan"]},"kind":{"type":"string","enum":["overview","pointer","file","task","issue","evidence"]},"selector":{"type":"string"},"indices":{"type":"array","items":{"type":"integer"}},"offset":{"type":"integer"},"refresh":{"type":"boolean"},"include_sources":{"type":"boolean"},"passages_only":{"type":"boolean"}}}`)}

func contextReader(h *engine.ToolLoop, dir string) func(context.Context, json.RawMessage) (json.RawMessage, error) {
	seen := map[string]string{}
	return func(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
		var q map[string]interface{}
		if err := json.Unmarshal(args, &q); err != nil {
			return nil, err
		}
		refresh, _ := q["refresh"].(bool)
		delete(q, "refresh")
		helper, _ := files.ReadFile("context_view.py")
		src := ""
		if q["kind"] == "evidence" || q["include_sources"] == true {
			b, _ := files.ReadFile("citations.py")
			src = string(b)
		}
		cmd := "python3 - " + quote(dir) + "<<'RIVET_VIEW'\nimport base64,sys\n" + src + "\n" + string(helper) + "\nprint(json.dumps(project_view(Path(sys.argv[1]),json.loads(base64.b64decode('" + encodedJSON(q) + "'))),ensure_ascii=False))\nRIVET_VIEW"
		raw, e := intakeExec(ctx, h, cmd)
		if e != nil {
			return nil, e
		}
		var v struct {
			Version     string
			ViewVersion string `json:"view_version"`
		}
		if e = json.Unmarshal([]byte(raw), &v); e != nil {
			return nil, e
		}
		// Include the returned text in the comparison: primary evidence can change independently of intake.
		key := encodedJSON(q)
		if !refresh && seen[key] == v.ViewVersion {
			return json.Marshal(map[string]string{"version": v.Version, "status": "already delivered; use refresh=true to replay"})
		}
		seen[key] = v.ViewVersion
		return json.RawMessage(raw), nil
	}
}
func configureSteps(local *engine.ToolLoop, dir string, read func(context.Context, json.RawMessage) (json.RawMessage, error)) {
	data, err := files.ReadFile("preparation/step_policy.json")
	var policies map[string]map[string]struct{ Effort, Overview string }
	if err == nil {
		err = json.Unmarshal(data, &policies)
	}
	local.StepContext = func(ctx context.Context, flow, step string, selection json.RawMessage) (engine.StepContext, error) {
		var out engine.StepContext
		if err != nil {
			return out, err
		}
		policy := policies[flow][step]
		out.Effort = policy.Effort
		if override := os.Getenv("RIVET_FIXED_EFFORT"); override != "" {
			out.Effort = override
		}
		var sel struct {
			Kind string `json:"subject_type"`
			ID   string `json:"subject_id"`
		}
		if len(selection) > 0 {
			if e := json.Unmarshal(selection, &sel); e != nil {
				return out, e
			}
		}
		var queries []map[string]interface{}
		if policy.Overview != "" {
			queries = append(queries, map[string]interface{}{"artifact": policy.Overview, "kind": "overview"})
		}
		if sel.Kind == "issue" && sel.ID != "" {
			queries = append(queries, map[string]interface{}{"artifact": "task_review", "kind": "issue", "selector": sel.ID, "include_sources": true})
		}
		if sel.Kind == "task" && sel.ID != "" {
			queries = append(queries, map[string]interface{}{"artifact": "task_plan", "kind": "task", "selector": sel.ID, "include_sources": true})
		}
		for _, q := range queries {
			b, _ := json.Marshal(q)
			v, e := read(ctx, b)
			if e != nil {
				return out, e
			}
			out.Evidence += "\nContext query " + string(b) + "; use the same query with next_offset to page or refresh=true to replay.\n" + string(v)
		}
		return out, nil
	}
}
