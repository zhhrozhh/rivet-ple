package pleworkflows

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
)

type learningEvidence struct {
	Session     string `json:"session"`
	Chunk       int    `json:"chunk"`
	Observation string `json:"observation"`
	Quote       string `json:"quote"`
}
type learningDecision struct {
	FeedbackItems []int       `json:"feedback_items"`
	Finding       string      `json:"finding"`
	Status        string      `json:"status"`
	Cause         string      `json:"cause"`
	Evidence      []int       `json:"evidence"`
	Lesson        *taskLesson `json:"lesson,omitempty"`
}

// LearnCompletedRun is an explicit post-run entry point, never a dispatch node.
// Each request gets a fresh context so long transcripts do not evict earlier sessions.
func LearnCompletedRun(ctx context.Context, run, feedback string, model engine.Step) (string, error) {
	policy, err := loadReviewPolicy()
	if err != nil {
		return "", err
	}
	if !policy.training {
		return "", fmt.Errorf("learning requires RIVET_TRAINING=true")
	}
	if strings.TrimSpace(feedback) == "" {
		return "", fmt.Errorf("feedback or a reference answer is required")
	}
	b, err := os.ReadFile(filepath.Join(run, "completed.json"))
	failedArchive := os.IsNotExist(err)
	if failedArchive {
		b, err = os.ReadFile(filepath.Join(run, "terminal.json"))
	}
	if err != nil {
		return "", fmt.Errorf("completed training run required: %w", err)
	}
	var manifest struct {
		Version         int
		Status, Outcome string
		Sessions        []string
	}
	if err = json.Unmarshal(b, &manifest); err != nil || manifest.Version != 1 || (!failedArchive && manifest.Status != "completed") || (failedArchive && manifest.Status != "failed" && manifest.Status != "timed_out" && manifest.Status != "cancelled") || len(manifest.Sessions) == 0 {
		return "", fmt.Errorf("invalid completed run manifest")
	}
	if failedArchive {
		var scored struct {
			Measured bool
			Score    *float64
			Status   string
		}
		if json.Unmarshal([]byte(feedback), &scored) != nil || !scored.Measured || scored.Score == nil || scored.Status == "" {
			return "", fmt.Errorf("a terminal failure requires official measured feedback with score and status")
		}
	}
	guide, err := files.ReadFile("postrun/learning/flow.md")
	if err != nil {
		return "", err
	}
	// Requests contain their own evidence and schema, including on correction.
	ask := func(prompt string, validate func([]byte) error) error {
		query := string(guide) + "\n" + prompt
		var last error
		for i := 0; i < 3; i++ {
			response, e := model(ctx, query, nil, nil)
			if e != nil {
				return e
			}
			if len(response.Calls) > 0 {
				return fmt.Errorf("learning requires a tool-free model")
			}
			if e = validate([]byte(engine.JSONText(response.Text))); e == nil {
				return nil
			}
			last = e
			query = string(guide) + "\n" + prompt + "\nCorrect the previous invalid answer: " + e.Error()
		}
		return fmt.Errorf("invalid learning response: %w", last)
	}
	var inventory struct {
		Negatives []string `json:"negatives"`
	}
	err = ask("Inventory explicit negative observations in the feedback, preserving disputed or uncertain allegations as allegations. Return JSON with negatives (array of distinct nonempty strings). Positive-only feedback or a reference answer without explicit criticism can yield []. Discrepancies inferred by comparing a reference with the work are handled later. Feedback:\n"+feedback, func(b []byte) error {
		inventory.Negatives = nil
		if e := json.Unmarshal(b, &inventory); e != nil {
			return e
		}
		if inventory.Negatives == nil {
			return fmt.Errorf("negatives array required")
		}
		for _, n := range inventory.Negatives {
			if strings.TrimSpace(n) == "" {
				return fmt.Errorf("empty negative observation")
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	inventoryJSON, _ := json.Marshal(inventory.Negatives)
	evidence := []learningEvidence{}
	for idx, name := range manifest.Sessions {
		raw, e := os.ReadFile(filepath.Join(run, fmt.Sprintf("%04d.jsonl", idx+1)))
		if e != nil {
			return "", e
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			if failedArchive {
				continue
			}
			return "", fmt.Errorf("session %d (%s) has no recorded turns", idx+1, name)
		}
		// Keep identifiers stable even when multiple verifier sessions share a name.
		label := fmt.Sprintf("%04d/%s", idx+1, name)
		content := []rune(string(raw))
		for start, part := 0, 1; start < len(content); part++ {
			end := start + 80000
			if end > len(content) {
				end = len(content)
			}
			excerpt := string(content[start:end])
			prompt := "Inspect this session segment against the feedback. If supplied a reference answer, compare it with actual decisions and output evidence. Return JSON {\"observations\":[{\"observation\":\"potential cause, contradiction, propagation, or limitation\",\"quote\":\"short exact literal substring of segment\"}]}. Return an empty array when irrelevant.\nFeedback:\n" + feedback + "\nSession " + label + "\nSegment:\n" + excerpt
			var reply struct{ Observations []learningEvidence }
			e = ask(prompt, func(b []byte) error {
				reply.Observations = nil
				if e := json.Unmarshal(b, &reply); e != nil {
					return e
				}
				if reply.Observations == nil {
					return fmt.Errorf("observations array required")
				}
				for _, v := range reply.Observations {
					if strings.TrimSpace(v.Observation) == "" || strings.TrimSpace(v.Quote) == "" || !strings.Contains(excerpt, v.Quote) {
						return fmt.Errorf("observation needs an exact session excerpt")
					}
				}
				return nil
			})
			if e != nil {
				return "", fmt.Errorf("%s chunk %d: %w", label, part, e)
			}
			for _, v := range reply.Observations {
				v.Session = label
				v.Chunk = part
				evidence = append(evidence, v)
			}
			if end == len(content) {
				break
			}
			start = end - 512
		}
	}
	type indexedObservation struct {
		Index int `json:"index"`
		learningEvidence
	}
	indexed := make([]indexedObservation, len(evidence))
	for i, obs := range evidence {
		indexed[i] = indexedObservation{i, obs}
	}
	data, _ := json.Marshal(indexed)
	var report struct {
		Decisions   []learningDecision `json:"decisions"`
		Limitations string             `json:"limitations"`
	}
	err = ask("Return JSON with decisions and limitations. Cover every negative observation, including discrepancies inferred from a reference answer. Use an empty decisions array for positive-only feedback. Each decision has feedback_items (zero-based indices into the negative inventory; cover every index, [] for inferred discrepancies), finding, status (supported/unresolved/disputed), cause (causal chain or reason), evidence (zero-based indices into observations), and only for supported causes a lesson with task_tags (5-8), issue_tags (1-8), pattern, check. Tags must be distinct lowercase kebab-case. Require evidence of origin; a reported symptom alone is insufficient.\nFeedback:\n"+feedback+"\nFinal dispatch outcome:\n"+manifest.Outcome+"\nNegative inventory:\n"+string(inventoryJSON)+"\nObservations:\n"+string(data), func(b []byte) error {
		report.Decisions = nil
		if e := json.Unmarshal(b, &report); e != nil {
			return e
		}
		if report.Decisions == nil {
			return fmt.Errorf("decisions array required")
		}
		covered := map[int]bool{}
		for _, v := range report.Decisions {
			for _, index := range v.FeedbackItems {
				if index < 0 || index >= len(inventory.Negatives) {
					return fmt.Errorf("unknown feedback index")
				}
				covered[index] = true
			}
			if strings.TrimSpace(v.Finding) == "" || strings.TrimSpace(v.Cause) == "" {
				return fmt.Errorf("missing finding or reasoning")
			}
			for _, i := range v.Evidence {
				if i < 0 || i >= len(evidence) {
					return fmt.Errorf("unknown evidence index")
				}
			}
			switch v.Status {
			case "supported":
				if len(v.Evidence) == 0 || v.Lesson == nil {
					return fmt.Errorf("supported finding needs evidence and lesson")
				}
				if e := v.Lesson.validate(); e != nil {
					return e
				}
			case "unresolved", "disputed":
				if v.Lesson != nil {
					return fmt.Errorf("unconfirmed cause cannot produce a lesson")
				}
			default:
				return fmt.Errorf("invalid status")
			}
		}
		if len(covered) != len(inventory.Negatives) {
			return fmt.Errorf("adjudicate every negative feedback item")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	for _, v := range report.Decisions {
		if v.Lesson != nil {
			if err := publishAbstractLesson(ctx, &engine.ToolLoop{Model: model}, filepath.Join(policy.dir, "task-lessons"), v.Lesson); err != nil {
				return "", err
			}
		}
	}
	out, err := os.CreateTemp(run, "learning-report-*.json")
	if err != nil {
		return "", err
	}
	err = json.NewEncoder(out).Encode(map[string]any{"sessions": manifest.Sessions, "feedback": feedback, "negative_inventory": inventory.Negatives, "evidence": evidence, "decisions": report.Decisions, "limitations": report.Limitations})
	ce := out.Close()
	if err != nil {
		return "", err
	}
	return out.Name(), ce
}
