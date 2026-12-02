package pleworkflows

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
)

func encodedJSON(v interface{}) string {
	data, _ := json.Marshal(v)
	return base64.StdEncoding.EncodeToString(data)
}

// Materialize the incoming user message independently of the model-written intake.
func keepInstruction(ctx context.Context, h *engine.ToolLoop, dir, instruction string) error {
	cmd := "python3 - " + quote(dir) + "<<'RIVET_SOURCE'\nfrom pathlib import Path\nimport base64,sys\np=Path(sys.argv[1])/'instruction.md'\nif not p.exists(): p.write_bytes(base64.b64decode('" + base64.StdEncoding.EncodeToString([]byte(instruction)) + "'))\nRIVET_SOURCE"
	_, err := intakeExec(ctx, h, cmd)
	return err
}

const citationReader = `
import hashlib, json, os, sys, tempfile, base64
directory = Path(sys.argv[1])
raw = (directory/"intake.json").read_bytes()
digest = hashlib.sha256(raw).hexdigest()
report = json.loads(raw)
legacy = directory/"intake_references.json"
refs = report.get("references")
if refs is None and legacy.exists():
    old=json.loads(legacy.read_bytes())
    if old["intake_sha256"] == digest: refs=old["references"]

def atomic_json(path,value):
    with tempfile.NamedTemporaryFile(mode="w",dir=directory,delete=False) as tmp:
        json.dump(value,tmp,ensure_ascii=False,indent=2)
    os.replace(tmp.name,path)
`

type assessment struct {
	Index    *int            `json:"index"`
	Status   string          `json:"status"`
	Reason   string          `json:"reason"`
	Query    string          `json:"search_terms,omitempty"`
	Followup string          `json:"supplemental_assessment,omitempty"`
	Evidence json.RawMessage `json:"retrieval,omitempty"`
}

type citationGate struct {
	dir, phase, helper, hash string
	count, next              int
	batch                    int
	delivered                bool
	unreadable               map[int]bool
	searched                 map[int]json.RawMessage
	assessed                 []assessment
	host                     *engine.ToolLoop
}

func (g *citationGate) run(ctx context.Context, code string) (json.RawMessage, error) {
	script := g.helper + citationReader + "\n" + code
	raw, err := intakeExec(ctx, g.host, "python3 - "+quote(g.dir)+"<<'RIVET_SOURCE'\n"+script+"\nRIVET_SOURCE")
	if err != nil {
		return nil, err
	}
	if !json.Valid([]byte(raw)) {
		return nil, fmt.Errorf("invalid citation receipt")
	}
	return json.RawMessage(raw), nil
}

func newCitationGate(ctx context.Context, h *engine.ToolLoop, dir, phase string) (*citationGate, error) {
	src, err := files.ReadFile("citations.py")
	if err != nil {
		return nil, err
	}
	g := &citationGate{dir: dir, phase: phase, helper: string(src), host: h, searched: map[int]json.RawMessage{}}
	raw, err := g.run(ctx, `print(json.dumps({"count":-1 if refs is None else len(refs),"hash":digest}))`)
	if err != nil {
		return nil, err
	}
	var meta struct {
		Count int
		Hash  string
	}
	if err = json.Unmarshal(raw, &meta); err != nil {
		return nil, err
	}
	g.count, g.hash = meta.Count, meta.Hash
	return g, nil
}

func (g *citationGate) check(ctx context.Context, code string) (json.RawMessage, error) {
	return g.run(ctx, "if digest != '"+g.hash+"': raise ValueError('intake changed during review')\n"+code)
}

func (g *citationGate) tools() []engine.Tool {
	result := []engine.Tool{
		{Name: "read_citation_context", Description: "Read the next batch of cited passages directly from project sources, with nearby text and linked intake claims. Repeat after assessing the batch.", Schema: json.RawMessage(`{"type":"object","properties":{}}`)},
		{Name: "assess_citation_context", Description: "After reading a batch, assess whether each passage in context supports its linked claims. Explain any partial support, conditions, exceptions, or unsupported inference. For partial or unsupported references provide search_terms for the missing condition. Inspect the returned other-source candidates, then resubmit with supplemental_assessment identifying the source and locator or explaining the remaining gap. Keep the original passage verdict independent.", Schema: json.RawMessage(`{"type":"object","properties":{"reviews":{"type":"array","items":{"type":"object","properties":{"index":{"type":"integer"},"status":{"type":"string","enum":["supported","partial","unsupported"]},"reason":{"type":"string"},"search_terms":{"type":"string"},"supplemental_assessment":{"type":"string"}},"required":["index","status","reason"]}}},"required":["reviews"]}`)},
	}
	if g.count < 0 {
		schema, _ := files.ReadFile("intake.schema.json")
		var decl struct{ Properties map[string]json.RawMessage }
		json.Unmarshal(schema, &decl)
		result = append(result, engine.Tool{Name: "attach_intake_references", Description: "For a legacy intake, supply original quotes and locators for its claims. Preserves the legacy intake file.", Schema: json.RawMessage(`{"type":"object","properties":{"references":` + string(decl.Properties["references"]) + `},"required":["references"]}`)})
	}
	return result
}

func (g *citationGate) call(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	switch name {
	case "attach_intake_references":
		if g.count >= 0 {
			return nil, fmt.Errorf("intake already has references")
		}
		raw, err := g.check(ctx, "refs=json.loads(base64.b64decode('"+encodedJSON(args)+"'))['references']\ncitation_rows(directory,report,refs)\natomic_json(legacy,dict(intake_sha256=digest,references=refs))\nprint(len(refs))")
		if err != nil {
			return nil, err
		}
		err = json.Unmarshal(raw, &g.count)
		return raw, err
	case "read_citation_context":
		g.delivered = false
		if g.count < 0 {
			return nil, fmt.Errorf("legacy intake requires attach_intake_references first")
		}
		if g.next == g.count {
			return json.RawMessage(`{"complete":true}`), nil
		}
		raw, err := g.check(ctx, fmt.Sprintf(`rows=citation_rows(directory, report, refs, %d, 6, review=True)
while len(rows)>1 and len(json.dumps(rows,ensure_ascii=False).encode())>12000:
    rows.pop()
print(json.dumps(rows,ensure_ascii=False))`, g.next))
		if err == nil {
			var rows []struct {
				Index       int
				LookupError string `json:"lookup_error"`
			}
			err = json.Unmarshal(raw, &rows)
			g.unreadable = map[int]bool{}
			for _, r := range rows {
				g.unreadable[r.Index] = r.LookupError != ""
			}
			g.batch = len(rows)
		}
		return raw, err
	case "assess_citation_context":
		var input struct{ Reviews []assessment }
		if err := json.Unmarshal(args, &input); err != nil {
			return nil, err
		}
		if !g.delivered || g.batch == 0 || len(input.Reviews) != g.batch {
			return nil, fmt.Errorf("read and assess every reference in the current batch")
		}
		for i, r := range input.Reviews {
			if r.Index == nil || (g.unreadable[g.next+i] && r.Status != "unsupported") || *r.Index != g.next+i || strings.TrimSpace(r.Reason) == "" || (r.Status != "supported" && r.Status != "partial" && r.Status != "unsupported") {
				return nil, fmt.Errorf("expected index %d, support verdict and reasoning", g.next+i)
			}
		}
		newSearches := map[int]json.RawMessage{}
		var pending []int
		for i := range input.Reviews {
			r := &input.Reviews[i]
			r.Evidence = nil
			idx := *r.Index
			found, searched := g.searched[idx]
			if !searched && r.Status == "supported" {
				continue
			}
			if !searched {
				if strings.TrimSpace(r.Query) == "" {
					return nil, fmt.Errorf("reference %d: provide search_terms for the missing condition", idx)
				}
				raw, err := g.check(ctx, fmt.Sprintf("print(json.dumps(search_evidence(directory,report,refs[%d],json.loads(base64.b64decode('%s')))))", idx, encodedJSON(r.Query)))
				if err != nil {
					return nil, err
				}
				newSearches[idx] = raw
				pending = append(pending, idx)
			} else {
				if strings.TrimSpace(r.Followup) == "" {
					pending = append(pending, idx)
				}
				r.Evidence = found
			}
		}
		if len(pending) > 0 {
			for idx, raw := range newSearches {
				g.searched[idx] = raw
			}
			results := map[int]json.RawMessage{}
			for _, idx := range pending {
				results[idx] = g.searched[idx]
			}
			g.delivered = false
			return json.Marshal(map[string]interface{}{"supplemental_candidates": results, "action": "Review the passages, use a format-specific reader for relevant skipped sources, then resubmit the batch with supplemental_assessment. A search miss leaves the question open."})
		}
		updated := append(g.assessed, input.Reviews...)
		if g.next+g.batch == g.count {
			_, err := g.check(ctx, "atomic_json(directory/"+fmt.Sprintf("%q", g.phase+"_citation_review.json")+",dict(intake_sha256=digest,reviews=json.loads(base64.b64decode('"+encodedJSON(updated)+"'))))\nprint('true')")
			if err != nil {
				return nil, err
			}
		}
		g.assessed = updated
		g.next += g.batch
		g.batch = 0
		return json.Marshal(map[string]interface{}{"reviewed": g.next, "remaining": g.count - g.next})
	}
	return nil, fmt.Errorf("unknown citation tool")
}

// Supply the actual surrounding text to the manual verifier of each assignment.
// Filter by compiled constraint pointers and declared project sources.
func verifierSources(ctx context.Context, h *engine.ToolLoop, dir string, a assignment) (string, error) {
	indices := []string{}
	for _, raw := range a.Checks {
		var c struct {
			Rule struct {
				Sources  []string `json:"reference_indices"`
				Boundary []string `json:"boundary_reference_indices"`
			}
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			return "", err
		}
		indices = append(indices, c.Rule.Sources...)
		indices = append(indices, c.Rule.Boundary...)
	}
	if len(a.Requirements) == 0 && len(a.Sources) == 0 && len(indices) == 0 {
		return "", nil
	}
	g, err := newCitationGate(ctx, h, dir, "verify-"+a.ID)
	if err != nil {
		return "", err
	}
	if g.count < 0 {
		return "", fmt.Errorf("manual verification requires the legacy intake references from acceptance planning")
	}
	spec := map[string][]string{"requirements": a.Requirements, "sources": a.Sources, "indices": indices}
	query := "spec=json.loads(base64.b64decode('" + encodedJSON(spec) + "'))\n" + `
selected=[i for i,r in enumerate(refs) if str(i) in spec["indices"] or set(r["claims"]).intersection(spec["requirements"] or []) or r["source"] in (spec["sources"] or [])]
`
	var text strings.Builder
	text.WriteString("\nReview the following original source contexts against the assignment and its checks. Address material assumptions or contradictions in the verdict evidence.\n")
	for start := 0; ; start += 6 {
		raw, err := g.check(ctx, query+fmt.Sprintf("batch=selected[%d:%d]\nrows=citation_rows(directory,report,refs,review=True,selected=set(batch))\nreview_path=directory/'task_acceptance_citation_review.json'\nif review_path.is_file():\n    record=json.loads(review_path.read_bytes())\n    notes={r['index']:r for r in record['reviews'] if r.get('retrieval')} if record.get('intake_sha256')==digest else {}\n    for row in rows:\n        if row['index'] in notes: row['supplemental_review']=notes[row['index']]\nprint(json.dumps(rows,ensure_ascii=False))", start, start+6))
		if err != nil {
			return "", err
		}
		var batch []json.RawMessage
		if err = json.Unmarshal(raw, &batch); err != nil {
			return "", err
		}
		text.Write(raw)
		text.WriteByte('\n')
		if len(batch) < 6 {
			break
		}
	}
	return text.String(), nil
}
