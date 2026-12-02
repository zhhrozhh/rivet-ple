package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	engine "github.com/zhhrozhh/rivet-engine"
)

// Each training run has its own session archive and terminal status.
type trainingArchive struct {
	dir      string
	mu       sync.Mutex
	sessions []string
}

func newTrainingArchive() (*trainingArchive, error) {
	enabled, err := strconv.ParseBool(os.Getenv("RIVET_TRAINING"))
	if os.Getenv("RIVET_TRAINING") == "" {
		return nil, nil
	}
	if err != nil || !enabled {
		return nil, err
	}
	root := os.Getenv("RIVET_RUNS_DIR")
	if root == "" {
		cache, e := os.UserCacheDir()
		if e != nil {
			return nil, e
		}
		root = filepath.Join(cache, "rivet", "training-runs")
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(root, "run-")
	if err != nil {
		return nil, err
	}
	log.Printf("rivet training_archive=%s", dir)
	return &trainingArchive{dir: dir}, nil
}
func (a *trainingArchive) wrap(name string, step engine.Step) (engine.Step, error) {
	if a == nil {
		return step, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	filename := fmt.Sprintf("%04d.jsonl", len(a.sessions)+1)
	path := filepath.Join(a.dir, filename)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	a.sessions = append(a.sessions, name)
	return func(ctx context.Context, prompt string, tools []engine.Tool, results []engine.Result) (engine.ModelStep, error) {
		answer, modelErr := step(ctx, prompt, tools, results)
		clean, images := engine.PreviewResults(results)
		record := map[string]any{"prompt": prompt, "results": clean, "answer": answer}
		if len(images) > 0 {
			record["omitted_image_count"] = len(images)
		}
		if modelErr != nil {
			record["error"] = modelErr.Error()
		}
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return answer, err
		}
		err = json.NewEncoder(f).Encode(record)
		closeErr := f.Close()
		if err != nil {
			return answer, err
		}
		if closeErr != nil {
			return answer, closeErr
		}
		return answer, modelErr
	}, nil
}
func (a *trainingArchive) complete(outcome string) error {
	return a.terminal("completed", outcome)
}
func (a *trainingArchive) terminal(status, outcome string) error {
	if a == nil {
		return nil
	}
	data, err := json.Marshal(map[string]any{"version": 1, "status": status, "sessions": a.sessions, "outcome": outcome})
	if err != nil {
		return err
	}
	p := filepath.Join(a.dir, ".complete")
	if err = os.WriteFile(p, data, 0600); err != nil {
		return err
	}
	filename := "terminal.json"
	if status == "completed" {
		filename = "completed.json"
	}
	return os.Rename(p, filepath.Join(a.dir, filename))
}
