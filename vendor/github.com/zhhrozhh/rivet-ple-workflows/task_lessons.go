package pleworkflows

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
)

type taskLesson struct {
	TaskTags  []string `json:"task_tags"`
	IssueTags []string `json:"issue_tags"`
	Pattern   string   `json:"pattern"`
	Check     string   `json:"check"`
}
type tagSelection struct {
	TaskTags []string `json:"task_tags"`
	ReadTags []string `json:"read_tags"`
}

var abstractTag = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

func checkTags(tags []string, min, max int) error {
	if tags == nil || len(tags) < min || len(tags) > max {
		return fmt.Errorf("expected an array of %d to %d tags", min, max)
	}
	seen := map[string]bool{}
	for _, t := range tags {
		if len(t) > 64 || !abstractTag.MatchString(t) || seen[t] {
			return fmt.Errorf("invalid or repeated tag %q; use distinct lowercase kebab-case tags", t)
		}
		seen[t] = true
	}
	return nil
}

func lessonAnswer(ctx context.Context, l *engine.ToolLoop, prompt string, validate func([]byte) error) error {
	original := prompt
	var err error
	for i := 0; i < 3; i++ {
		answer, e := l.Turn(ctx, engine.Turn{Prompt: prompt})
		if e != nil {
			return e
		}
		err = validate([]byte(engine.JSONText(answer)))
		if err == nil {
			return nil
		}
		prompt = original + "\nCorrect this invalid response: " + answer + "\nValidation: " + err.Error()
	}
	return fmt.Errorf("invalid task lesson response: %w", err)
}

func readTaskLessons(dir string) ([]taskLesson, []string, error) {
	entries, e := os.ReadDir(dir)
	if e != nil && !os.IsNotExist(e) {
		return nil, nil, e
	}
	lessons := []taskLesson{}
	catalog := map[string]bool{}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "lesson-") || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		b, e := os.ReadFile(filepath.Join(dir, entry.Name()))
		if e != nil {
			return nil, nil, e
		}
		var item taskLesson
		if e = json.Unmarshal(b, &item); e != nil {
			return nil, nil, fmt.Errorf("%s: %w", entry.Name(), e)
		}
		lessons = append(lessons, item)
		for _, group := range [][]string{item.TaskTags, item.IssueTags} {
			for _, tag := range group {
				catalog[tag] = true
			}
		}
	}
	tags := []string{}
	for tag := range catalog {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	return lessons, tags, nil
}

func prepareTaskLessons(ctx context.Context, l *engine.ToolLoop, dir, assignment string) (tagSelection, string, error) {
	var choice tagSelection
	lessons, catalog, e := readTaskLessons(dir)
	if e != nil {
		return choice, "", e
	}
	b, _ := json.Marshal(catalog)
	prompt := "Classify this assignment before execution. Return JSON only: {\"task_tags\":[5 to 8 distinct abstract task-category tags],\"read_tags\":[0 to 4 most relevant existing catalog tags]}. Use lowercase English kebab-case, reuse suitable tags, omit project identifiers. Select [] when none apply. Available task lesson tags: " + string(b) + "\nAssignment: " + assignment
	e = lessonAnswer(ctx, l, prompt, func(b []byte) error {
		choice = tagSelection{}
		if e := json.Unmarshal(b, &choice); e != nil {
			return e
		}
		if e := checkTags(choice.TaskTags, 5, 8); e != nil {
			return e
		}
		if e := checkTags(choice.ReadTags, 0, 4); e != nil {
			return e
		}
		for _, tag := range choice.ReadTags {
			if !contains(catalog, tag) {
				return fmt.Errorf("unknown read tag %q", tag)
			}
		}
		return nil
	})
	if e != nil {
		return choice, "", e
	}
	selected := []taskLesson{}
	for _, item := range lessons {
		for _, tag := range choice.ReadTags {
			if contains(item.TaskTags, tag) || contains(item.IssueTags, tag) {
				selected = append(selected, item)
				break
			}
		}
	}
	b, _ = json.Marshal(selected)
	return choice, "\nBefore acting, read these selected task lessons and apply applicable checks against the current evidence: " + string(b), nil
}

func writeReworkLesson(ctx context.Context, l *engine.ToolLoop, dir string, tags []string, defect, repair string) error {
	var item taskLesson
	taskTags, _ := json.Marshal(tags)
	prompt := "Reflect on this assigned defect and its rework. Return JSON only with issue_tags (1-8 distinct abstract lowercase kebab-case problem categories), pattern (transferable failure or diagnostic pitfall), and check (actionable prevention question). Reuse applicable tags. Describe verified causes; if unchanged explain how to distinguish a false alarm. Omit task identifiers, source quotations, paths and numerical answers. Task tags: " + string(taskTags) + "\nReported defect: " + defect + "\nRepair evidence: " + repair
	err := lessonAnswer(ctx, l, prompt, func(b []byte) error {
		item = taskLesson{}
		if e := json.Unmarshal(b, &item); e != nil {
			return e
		}
		if e := checkTags(item.IssueTags, 1, 8); e != nil {
			return e
		}
		if strings.TrimSpace(item.Pattern) == "" || strings.TrimSpace(item.Check) == "" {
			return fmt.Errorf("pattern and check are required")
		}
		return nil
	})
	if err != nil {
		return err
	}
	item.TaskTags = append([]string(nil), tags...)
	return publishAbstractLesson(ctx, l, dir, &item)
}

var concreteDetail = regexp.MustCompile(`[0-9\\` + "`" + `]|(?:^|[[:space:]"])(?:/|[.]{1,2}/)[[:alnum:]_.-]+|[[:alnum:]_-]+\.(?i:json|pdf|csv|md|py|xlsx|dxf)\b`)

// The semantic check also covers examples, domain-specific answers and names
// which cannot be reliably detected by matching paths and numbers.
func publishAbstractLesson(ctx context.Context, l *engine.ToolLoop, dir string, target *taskLesson) error {
	item := *target
	for attempt := 0; attempt < 3; attempt++ {
		data, _ := json.Marshal(item)
		var verdict struct {
			Abstract *bool
			Reason   string
		}
		err := lessonAnswer(ctx, l, "Audit the candidate reusable lesson, including all tags. Could a reader infer the specific problem, object, prescribed answer, dataset, project, or local implementation? Would the diagnostic apply in an unrelated problem domain? Return JSON {\"abstract\":true or false,\"reason\":\"why\"}. Reject restatements of the example. Candidate: "+string(data), func(b []byte) error {
			verdict.Abstract = nil
			if e := json.Unmarshal(b, &verdict); e != nil {
				return e
			}
			if verdict.Abstract == nil {
				return fmt.Errorf("expected abstract boolean")
			}
			return nil
		})
		if err != nil {
			return err
		}
		if *verdict.Abstract && !concreteDetail.Match(data) {
			if e := saveLesson(dir, item); e != nil {
				return e
			}
			*target = item
			return nil
		}
		if attempt == 2 {
			break
		}
		err = lessonAnswer(ctx, l, "Generalize this lesson across unrelated domains. Remove specific objects, proper names, identifiers, filenames, numerical values, source wording and answers. Keep the causal mechanism and an actionable diagnostic. Return only task_tags (5-8), issue_tags (1-8), pattern, check. Candidate: "+string(data)+"\nReview: "+verdict.Reason, func(b []byte) error {
			item = taskLesson{}
			if e := json.Unmarshal(b, &item); e != nil {
				return e
			}
			return item.validate()
		})
		if err != nil {
			return err
		}
	}
	return fmt.Errorf("lesson still contains problem-specific details after revision")
}
func (item taskLesson) validate() error {
	if e := checkTags(item.TaskTags, 5, 8); e != nil {
		return e
	}
	if e := checkTags(item.IssueTags, 1, 8); e != nil {
		return e
	}
	if strings.TrimSpace(item.Pattern) == "" || strings.TrimSpace(item.Check) == "" {
		return fmt.Errorf("pattern and check required")
	}
	return nil
}
func saveLesson(dir string, item taskLesson) error {
	sort.Strings(item.TaskTags)
	sort.Strings(item.IssueTags)
	b, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".lesson-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, fmt.Sprintf("lesson-%x.json", sha256.Sum256(b))))
}
