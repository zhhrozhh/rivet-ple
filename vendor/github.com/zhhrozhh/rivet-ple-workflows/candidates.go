package pleworkflows

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
)

//go:embed candidates.py
var candidatePython string

type candidateFile struct {
	Target string `json:"target"`
	Output string `json:"output"`
}
type candidateMetric struct {
	Name    string `json:"name"`
	Unit    string `json:"unit"`
	Role    string `json:"role"`
	Output  string `json:"output"`
	Pointer string `json:"pointer"`
}
type candidatePolicy struct {
	Files   []candidateFile   `json:"files"`
	Metrics []candidateMetric `json:"metrics"`
}

func (a assignment) candidateDirectory(dir string, authorized map[string]bool) (string, error) {
	outputs := map[string]artifact{}
	for _, o := range a.Outputs {
		outputs[o.ID] = o
	}
	var targets []string
	for _, f := range a.Policy.Files {
		o, ok := outputs[f.Output]
		if !ok || !authorized[f.Target] || !contains(o.Delivers, f.Target) || contains(targets, f.Target) || path.Clean(f.Target) != f.Target || f.Target == "." || f.Target == "/" || strings.HasPrefix(f.Target, "../") || strings.Contains(f.Target, "::") || strings.HasPrefix(f.Target, dir+"/") {
			return "", fmt.Errorf("invalid publication target %q for %s", f.Target, a.ID)
		}
		targets = append(targets, f.Target)
	}
	if len(targets) == 0 || !contains(a.Locks, "publication") {
		return "", fmt.Errorf("candidate publisher %s requires files and publication lock", a.ID)
	}
	sort.Strings(targets)
	names, _ := json.Marshal(targets)
	return fmt.Sprintf("%x", sha256.Sum256(names)), nil
}

func candidateOp(ctx context.Context, base *engine.ToolLoop, root string, a assignment, action, detail string, eligible []string) (string, error) {
	outputs := map[string]string{}
	for _, o := range a.Outputs {
		outputs[o.ID] = o.Path
	}
	args := map[string]interface{}{"action": action, "id": a.ID, "policy": a.Policy, "outputs": outputs, "milestone": a.Milestone, "evidence": detail}
	if action == "reconcile" {
		args["eligible"] = eligible
	}
	cmd := "python3 - " + quote(root) + " <<'RIVET_CANDIDATE'\n" + candidatePython + "\nimport base64,sys\nreq=json.loads(base64.b64decode('" + encodedJSON(args) + "'))\nprint(json.dumps(candidate_operation(Path(sys.argv[1]),req)))\nRIVET_CANDIDATE"
	return intakeExec(ctx, base, cmd)
}
