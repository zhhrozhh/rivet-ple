package pleworkflows

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
	"github.com/zhhrozhh/rivet-engine/workflow"
)

type reviewPolicy struct {
	training, fast bool
	dir, summary   string
}
type lesson struct {
	Pattern  string `json:"pattern"`
	Check    string `json:"check"`
	Findings []int  `json:"findings"`
}
type lessonReport struct {
	Lessons []lesson `json:"lessons"`
}

var initialLessons = []lesson{
	{Pattern: "Loss of requirement scope", Check: "Trace each applicable exception, qualifier and boundary from source to downstream output."},
	{Pattern: "Unsupported acceptance rule", Check: "Test whether the source supports the units, threshold and boundary convention."},
	{Pattern: "Missing producer contract", Check: "Trace a required input to a verified producer and test whether its output supplies the needed fields."},
}

func reviewFlag(name string) (bool, error) {
	s := os.Getenv(name)
	if s == "" {
		return false, nil
	}
	v, err := strconv.ParseBool(s)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	return v, nil
}
func loadReviewPolicy() (reviewPolicy, error) {
	var p reviewPolicy
	var err error
	if p.training, err = reviewFlag("RIVET_TRAINING"); err != nil {
		return p, err
	}
	if p.fast, err = reviewFlag("RIVET_FAST"); err != nil {
		return p, err
	}
	p.dir = os.Getenv("RIVET_LESSONS_DIR")
	if p.dir == "" {
		root, e := os.UserCacheDir()
		if e != nil {
			return p, e
		}
		p.dir = filepath.Join(root, "rivet", "review-lessons")
	}
	counts := map[string]int{}
	checks := map[string]string{}
	for _, l := range initialLessons {
		counts[l.Pattern] = 0
		checks[l.Pattern] = l.Check
	}
	entries, e := os.ReadDir(p.dir)
	if e != nil && !os.IsNotExist(e) {
		return p, e
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "review-") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		b, e := os.ReadFile(filepath.Join(p.dir, entry.Name()))
		if e != nil {
			return p, e
		}
		var report lessonReport
		if e = json.Unmarshal(b, &report); e != nil {
			return p, fmt.Errorf("%s: %w", entry.Name(), e)
		}
		for _, l := range report.Lessons {
			counts[l.Pattern] += len(l.Findings)
			checks[l.Pattern] = l.Check
		}
	}
	keys := make([]string, 0, len(checks))
	for k := range checks {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if counts[a] != counts[b] {
			return counts[a] > counts[b]
		}
		return a < b
	})
	if p.fast && len(keys) > 5 {
		keys = keys[:5]
	}
	var s strings.Builder
	if p.fast {
		s.WriteString("Focused review: audit only applicable recurring patterns below. State the actual scope. ")
	} else {
		s.WriteString("Conduct the normal broad review, then challenge applicable recurring patterns more strictly. ")
	}
	s.WriteString("Required deliverables, adjudication of submitted issues and explicit release checks still apply. Use these data as hypotheses; verify against current sources. Zero counts are initial heuristics.\n")
	for _, k := range keys {
		fmt.Fprintf(&s, "%d | %s | %s\n", counts[k], k, checks[k])
	}
	p.summary = s.String()
	return p, nil
}
func (p reviewPolicy) reflect(ctx context.Context, h engine.Host, record string, n int) error {
	if !p.training {
		return nil
	}
	if e := p.saveReflection(ctx, h, record, n); e != nil {
		log.Printf("rivet review lesson not saved: %v", e)
	}
	return ctx.Err()
}
func (p reviewPolicy) saveReflection(ctx context.Context, h engine.Host, record string, n int) error {
	prompt := "After-action review. Summarize every distinct problem found into a transferable failure pattern and an actionable audit question. Group common causes; prefer existing pattern names when equivalent. Exclude source quotations, project identifiers, numbers, paths, answers and rejected allegations. Return JSON only: {\"lessons\":[{\"pattern\":\"generic name\",\"check\":\"diagnostic question\",\"findings\":[1]}]}. Map each finding exactly once using one-based indices. For no findings return an empty array.\n" + p.summary + "\nReview outcome:\n" + record
	for attempt := 0; attempt < 3; attempt++ {
		answer, e := h.Turn(ctx, engine.Turn{Prompt: prompt, Tools: true})
		if e != nil {
			return e
		}
		var r lessonReport
		e = json.Unmarshal([]byte(engine.JSONText(answer)), &r)
		if e == nil {
			e = r.validate(n)
		}
		if e != nil {
			prompt = "Correct the previous lesson summary: " + e.Error()
			continue
		}
		if e = os.MkdirAll(p.dir, 0700); e != nil {
			return e
		}
		f, e := os.CreateTemp(p.dir, ".review-*")
		if e != nil {
			return e
		}
		defer os.Remove(f.Name())
		e = json.NewEncoder(f).Encode(r)
		closeErr := f.Close()
		if e != nil {
			return e
		}
		if closeErr != nil {
			return closeErr
		}
		return os.Rename(f.Name(), filepath.Join(p.dir, "review-"+strings.TrimPrefix(filepath.Base(f.Name()), ".review-")+".json"))
	}
	return fmt.Errorf("invalid lesson summary after three attempts")
}
func (r lessonReport) validate(n int) error {
	if r.Lessons == nil {
		return fmt.Errorf("lessons array required")
	}
	seen := map[int]bool{}
	for _, l := range r.Lessons {
		if strings.TrimSpace(l.Pattern) == "" || strings.TrimSpace(l.Check) == "" || len(l.Pattern) > 160 || len(l.Check) > 700 || len(l.Findings) == 0 {
			return fmt.Errorf("each lesson needs a concise pattern, check and findings")
		}
		for _, i := range l.Findings {
			if i < 1 || (n >= 0 && i > n) || seen[i] {
				return fmt.Errorf("invalid or duplicate finding %d", i)
			}
			seen[i] = true
		}
	}
	if n >= 0 && len(seen) != n {
		return fmt.Errorf("cover all %d findings", n)
	}
	return nil
}
func (p reviewPolicy) document(doc *workflow.Workflow) *workflow.Workflow {
	if !p.fast {
		return doc
	}
	steps := map[string]string{
		"task_review":    "Inspect the draft only for applicable patterns in the supplied lesson summary. Open relevant source context. List only task IDs actually inspected, record the restricted scope in limitations, then call save_task_review even if there are no findings.",
		"task_finalize":  "Independently adjudicate every supplied finding using the affected fields and relevant primary passages. Also challenge applicable lesson patterns. Save all decisions and necessary edits with save_final_task_plan.",
		"project-review": "Inspect the assigned records for the supplied recurring patterns. Complete the requested deliverables and actions, using source evidence for each conclusion."}
	step, ok := steps[doc.Name]
	if !ok {
		return doc
	}
	copy := *doc
	copy.Body = "## Description\n\nFocused review.\n\n## Procedure\n\n0. [final] " + step + "\n"
	copy.Parsed = workflow.ParseSections(copy.Body, copy.Tags)
	return &copy
}
