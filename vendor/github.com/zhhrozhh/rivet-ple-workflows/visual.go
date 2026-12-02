package pleworkflows

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
)

type visualView struct {
	Label  string `json:"label"`
	View   string `json:"view"`
	SHA256 string `json:"sha256"`
	Path   string `json:"path"`
}

// Render the current immutable outputs on each verification attempt. Images are
// loaded separately, so the model can inspect one sheet at a time.
func visualChecks(ctx context.Context, base, verifier *engine.ToolLoop, a assignment, dir string) (string, func() error, error) {
	var views []visualView
	for _, output := range a.Outputs {
		switch strings.ToLower(path.Ext(output.Path)) {
		case ".pdf", ".dxf", ".zip":
		default:
			continue
		}
		directory := path.Join(dir, "previews", a.ID)
		args, _ := json.Marshal(map[string]string{"path": output.Path, "directory": directory})
		raw, err := base.Call(ctx, "prepare_views", args)
		if err != nil {
			return "", nil, fmt.Errorf("render %s: %w", output.Path, err)
		}
		var receipt struct {
			Source string
			Views  []visualView
		}
		if err := json.Unmarshal(raw, &receipt); err != nil || receipt.Source != output.Path || receipt.Views == nil || (len(receipt.Views) == 0 && !strings.EqualFold(path.Ext(output.Path), ".zip")) {
			return "", nil, fmt.Errorf("missing visual manifest for %s", output.Path)
		}
		for _, v := range receipt.Views {
			h, err := hex.DecodeString(v.SHA256)
			if err != nil || len(h) != 32 || v.Path != path.Join(directory, v.SHA256+".png") || v.Label == "" || v.View == "" {
				return "", nil, fmt.Errorf("invalid visual manifest for %s", output.Path)
			}
			views = append(views, v)
		}
	}
	if len(views) == 0 {
		return "", func() error { return nil }, nil
	}
	seen := map[int]bool{}
	observations := map[int]string{}
	var list strings.Builder
	for i, v := range views {
		fmt.Fprintf(&list, "\n%d: %s (%s)", i, v.Label, v.View)
	}
	verifier.Catalog = append(verifier.Catalog, engine.Tool{Name: "inspect_view", Description: "Inspect the rendered PNG for this zero-based view index.", Schema: json.RawMessage(`{"type":"object","properties":{"index":{"type":"integer"}},"required":["index"]}`)})
	verifier.Catalog = append(verifier.Catalog, engine.Tool{Name: "record_view", Description: "After inspecting a rendered view, record a concrete observation about that view.", Schema: json.RawMessage(`{"type":"object","properties":{"index":{"type":"integer"},"observation":{"type":"string"}},"required":["index","observation"]}`)})
	call := verifier.Execute
	verifier.Execute = func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
		if name == "record_view" {
			var r struct {
				Index       *int
				Observation string
			}
			if json.Unmarshal(args, &r) != nil || r.Index == nil || !seen[*r.Index] || strings.TrimSpace(r.Observation) == "" {
				return nil, fmt.Errorf("inspect the image on an earlier turn before recording an observation")
			}
			observations[*r.Index] = strings.TrimSpace(r.Observation)
			return json.RawMessage(`{"recorded":true}`), nil
		}
		if name != "inspect_view" {
			return call(ctx, name, args)
		}
		var req struct{ Index *int }
		if json.Unmarshal(args, &req) != nil || req.Index == nil || *req.Index < 0 || *req.Index >= len(views) {
			return nil, fmt.Errorf("invalid visual index")
		}
		v := views[*req.Index]
		params, _ := json.Marshal(map[string]string{"path": v.Path})
		raw, err := base.Call(ctx, "read_file", params)
		if err != nil {
			return nil, err
		}
		var result struct {
			Content []struct{ Type, MimeType, Data string }
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			return nil, err
		}
		for _, b := range result.Content {
			if b.Type == "image" && b.MimeType == "image/png" {
				img, err := base64.StdEncoding.DecodeString(b.Data)
				if err == nil && fmt.Sprintf("%x", sha256.Sum256(img)) == v.SHA256 {
					return raw, nil
				}
			}
		}
		return nil, fmt.Errorf("missing or changed PNG for %s", v.Label)
	}
	model := verifier.Model
	verifier.Model = func(ctx context.Context, prompt string, tools []engine.Tool, results []engine.Result) (engine.ModelStep, error) {
		step, err := model(ctx, prompt, tools, results)
		if err == nil {
			for _, r := range results {
				if r.Name != "inspect_view" {
					continue
				}
				var ok struct{ Content []json.RawMessage }
				var req struct{ Index int }
				if json.Unmarshal(r.Value, &ok) == nil && len(ok.Content) > 0 && json.Unmarshal(r.Args, &req) == nil {
					seen[req.Index] = true
				}
			}
		}
		return step, err
	}
	check := func() error {
		for i, v := range views {
			if !seen[i] || observations[i] == "" {
				return fmt.Errorf("visual verification incomplete: view %d %s (%s) lacks an image receipt or a recorded observation", i, v.Label, v.View)
			}
		}
		record, _ := json.Marshal(map[string]interface{}{"views": views, "observations": observations})
		command := "python3 - " + quote(path.Join(dir, "previews", a.ID, "review.json")) + " <<'RIVET_VISUAL'\nimport base64,os,pathlib,sys,tempfile\np=pathlib.Path(sys.argv[1])\nwith tempfile.NamedTemporaryFile(dir=p.parent,delete=False) as f: f.write(base64.b64decode('" + base64.StdEncoding.EncodeToString(record) + "'))\nos.replace(f.name,p)\nRIVET_VISUAL"
		_, err := intakeExec(ctx, base, command)
		return err
	}
	return "\nUse inspect_view for every listed preview, then record_view with a page-specific observation after receiving the image. In verdict evidence cite the sheet/page and the observed condition (e.g. cropped label, illegible dimension or legible spacing). Check other pages/regions when the contract requires it." + list.String(), check, nil
}
