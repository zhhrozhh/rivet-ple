package pleworkflows

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
	"github.com/zhhrozhh/rivet-engine/dispatch"
)

//go:embed check_runner.py
var checkedPython string

//go:embed checker_cli.py
var checkerCLI string

type checkerRevision struct{ Path, SHA256 string }
type checkRun struct {
	Exit     *int   `json:"exit_code"`
	TimedOut bool   `json:"timed_out"`
	Output   string `json:"output"`
}

func runChecker(ctx context.Context, base *engine.ToolLoop, original acceptanceScript, active checkerRevision, mode string) (checkRun, error) {
	var r checkRun
	command := "PYTHONOPTIMIZE= python3 -c " + quote(checkedPython) + quote(active.Path) + quote(active.SHA256) + quote(original.Path) + quote(mode)
	args, _ := json.Marshal(map[string]interface{}{"command": command, "timeout_sec": 120})
	raw, err := base.Call(ctx, "exec", args)
	if err != nil {
		return r, err
	}
	if err = json.Unmarshal(raw, &r); err != nil {
		return r, err
	}
	if r.Exit == nil || r.TimedOut {
		return r, fmt.Errorf("checker execution incomplete %s: %s", original.Path, raw)
	}
	return r, nil
}

type diagnosis struct{ Owner, Evidence, Observed, Replacement string }

func diagnose(ctx context.Context, base *engine.ToolLoop, model engine.Step, prompt string) (diagnosis, error) {
	var d diagnosis
	l := &engine.ToolLoop{Model: model, Execute: base.Execute}
	for _, t := range base.Catalog {
		if t.Name == "read_file" {
			l.Catalog = append(l.Catalog, t)
		}
	}
	policy, err := loadReviewPolicy()
	if err != nil {
		return d, err
	}
	reply, err := l.Turn(ctx, engine.Turn{Tools: true, Prompt: policy.summary + "\n" + prompt + `
Investigate the exception against the written output contract, acceptance rule and observed artifact shape. Read the cited files as needed. Return JSON with owner ("delivery", "checker" or "undetermined"), evidence (specific contract clause and source), observed (actual value/type and location), replacement (Python source only for a checker defect). Choose delivery only for a demonstrated contract violation. Preserve every original acceptance condition in a replacement. Define check(outputs: dict[str, pathlib.Path]) returning a list of failures (empty for pass), and make_fixture(outputs, valid) creating minimal synthetic inputs. Return a nonempty expected diagnostic substring from the invalid fixture. The invalid fixture must exercise the actual violated rule; both fixtures run through the same check function. Do not edit files or copy historical answers.`})
	if err != nil {
		return d, err
	}
	if err = json.Unmarshal([]byte(engine.JSONText(reply)), &d); err != nil {
		return d, err
	}
	if strings.TrimSpace(d.Evidence) == "" || strings.TrimSpace(d.Observed) == "" {
		return d, fmt.Errorf("checker diagnosis lacks contract or observation")
	}
	return d, policy.reflect(ctx, l, d.Owner+"\n"+d.Evidence+"\n"+d.Observed, -1)
}

func writeRevision(ctx context.Context, base *engine.ToolLoop, dir string, original acceptanceScript, prior checkerRevision, d diagnosis, outputs map[string]string) (checkerRevision, error) {
	paths, _ := json.Marshal(outputs)
	d.Replacement += "\nRIVET_OUTPUTS = " + string(paths) + "\n" + checkerCLI
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(d.Replacement)))
	filename := path.Join(dir, path.Base(original.Path)+"."+digest+".py")
	// Keep revisions outside the planned test directory; the logical filename used
	// by Python still resolves the originally planned imports and relative paths.
	record, _ := json.Marshal(map[string]string{"original": original.Path, "previous_sha256": prior.SHA256, "sha256": digest, "contract_evidence": d.Evidence, "observed": d.Observed})
	cmd := "mkdir -p -- " + quote(dir) + " && python3 - " + quote(filename) + "<<'RIVET_REVISION'\nimport base64,pathlib,sys\np=pathlib.Path(sys.argv[1])\np.write_bytes(base64.b64decode('" + base64.StdEncoding.EncodeToString([]byte(d.Replacement)) + "'))\np.with_suffix('.json').write_bytes(base64.b64decode('" + base64.StdEncoding.EncodeToString(record) + "'))\nRIVET_REVISION"
	_, err := intakeExec(ctx, base, cmd)
	return checkerRevision{filename, digest}, err
}

// Revisions belong to one task's persistent execution session. They survive
// upstream invalidation without affecting concurrent consumers of shared helpers.
func runScripts(ctx context.Context, base *engine.ToolLoop, a assignment, prompt, dir string, session sessionFactory, revisions map[string]checkerRevision) error {
	outputs := map[string]string{}
	for _, out := range a.Outputs {
		outputs[out.ID] = out.Path
	}
	var failures []string
	for _, s := range a.Scripts {
		active, revised := revisions[s.Path]
		mode := "original"
		if a.CheckerProtocol == "stub-v1" {
			mode = "revised"
		}
		if revised {
			mode = "revised"
		} else {
			active = checkerRevision{s.Path, s.SHA256}
		}
		r, err := runChecker(ctx, base, s, active, mode)
		if err != nil {
			return err
		}
		switch *r.Exit {
		case 0:
			continue
		case 1:
			failures = append(failures, s.Path+": "+r.Output)
			continue
		case 78:
			return fmt.Errorf("checker integrity failure %s: %s", s.Path, r.Output)
		}
		// Unexpected Python errors carry no delivery verdict. An independent
		// diagnosis can still attribute a malformed artifact to its producer.
		model, err := session(ctx, "checker-"+a.ID)
		if err != nil {
			return err
		}
		d, err := diagnose(ctx, base, model, fmt.Sprintf("%s\nChecker: %s\nActive source: %s\nExit %d\n%s", prompt, s.Path, active.Path, *r.Exit, r.Output))
		if err != nil {
			return fmt.Errorf("diagnose %s: %w", s.Path, err)
		}
		switch d.Owner {
		case "delivery":
			failures = append(failures, fmt.Sprintf("%s: %s; observed %s", s.Path, d.Evidence, d.Observed))
		case "checker":
			if strings.TrimSpace(d.Replacement) == "" {
				return fmt.Errorf("%s checker repair missing: %s", s.Path, d.Evidence)
			}
			revision, err := writeRevision(ctx, base, path.Join(dir, "checker_revisions", a.ID), s, active, d, outputs)
			if err != nil {
				return err
			}
			for _, phase := range []string{"calibrate", "revised"} {
				result, err := runChecker(ctx, base, s, revision, phase)
				if err != nil {
					return err
				}
				if *result.Exit == 0 {
					continue
				}
				if phase == "revised" && *result.Exit == 1 {
					failures = append(failures, s.Path+": "+result.Output)
					continue
				}
				return fmt.Errorf("%s checker repair failed during %s: %s", revision.Path, phase, result.Output)
			}
			revisions[s.Path] = revision
		default:
			return fmt.Errorf("unresolved checker incident %s: %s; observed %s", s.Path, d.Evidence, d.Observed)
		}
	}
	if len(failures) > 0 {
		return &dispatch.Rework{Detail: "Automatic acceptance failed. Repair the outputs.\n" + strings.Join(failures, "\n")}
	}
	return nil
}

func runPredicates(ctx context.Context, base *engine.ToolLoop, a assignment, artifacts map[string]artifact) error {
	var checks []map[string]interface{}
	paths := map[string]string{}
	for _, out := range a.Outputs {
		paths[out.ID] = out.Path
	}
	for i, raw := range a.Checks {
		var c struct {
			Output string
			Rule   struct {
				Predicates []json.RawMessage
				BasisKind  string `json:"basis_kind"`
			}
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			return err
		}
		if len(c.Rule.Predicates) > 0 {
			if paths[c.Output] == "" || c.Rule.BasisKind == "unresolved" {
				return fmt.Errorf("invalid predicate binding in %s check %d", a.ID, i)
			}
			peers := map[string]string{}
			for _, pred := range c.Rule.Predicates {
				var spec struct {
					Operator string
					Expected string `json:"expected_json"`
				}
				if err := json.Unmarshal(pred, &spec); err != nil {
					return err
				}
				if spec.Operator != "equals_artifact" {
					continue
				}
				var rhs struct{ Artifact string }
				if err := json.Unmarshal([]byte(spec.Expected), &rhs); err != nil {
					return err
				}
				id := rhs.Artifact
				if id == c.Output || (paths[id] == "" && !contains(a.Inputs, id)) || artifacts[id].Path == "" {
					return fmt.Errorf("invalid peer artifact %q in %s check %d", id, a.ID, i)
				}
				peers[id] = artifacts[id].Path
			}
			checks = append(checks, map[string]interface{}{"index": i, "path": paths[c.Output], "peers": peers, "predicates": c.Rule.Predicates})
		}
	}
	if len(checks) == 0 {
		return nil
	}
	checker, err := files.ReadFile("task_plan.py")
	if err != nil {
		return err
	}
	command := "python3 - <<'RIVET_RULES'\n" + string(checker) + "\nimport base64\nchecks=json.loads(base64.b64decode('" + encodedJSON(checks) + "'))\n" + `
problems=[]
for check in checks:
    try:
        with open(check["path"], encoding="utf-8") as f:
            data=json.load(f)
        peers={}
        for artifact,path in check["peers"].items():
            with open(path, encoding="utf-8") as f:
                peers[artifact]=json.load(f)
    except (ValueError, FileNotFoundError) as e:
        problems.append(f"{check['path']}: {e}")
        continue
    for p in check["predicates"]:
        failure=check_predicate(data,p,peers)
        if failure:
            problems.append(f"check {check['index']} {check['path']} {p['pointer']} expected {p['operator']} {p['expected_json']}: {failure}")
print(json.dumps(problems))
RIVET_RULES`
	raw, err := intakeExec(ctx, base, command)
	if err != nil {
		return err
	}
	var findings []string
	if err = json.Unmarshal([]byte(raw), &findings); err != nil {
		return err
	}
	if len(findings) > 0 {
		return &dispatch.Rework{Detail: strings.Join(findings, "\n")}
	}
	return nil
}
