package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	engine "github.com/zhhrozhh/rivet-engine"
	workflows "github.com/zhhrozhh/rivet-ple-workflows"
	"strings"
)

func TestLearningAfterMainArchiveCompletion(t *testing.T) {
	t.Setenv("RIVET_TRAINING", "true")
	t.Setenv("RIVET_RUNS_DIR", t.TempDir())
	dir := t.TempDir()
	t.Setenv("RIVET_LESSONS_DIR", dir)
	archive, e := newTrainingArchive()
	if e != nil {
		t.Fatal(e)
	}
	model, e := archive.wrap("work-item", func(context.Context, string, []engine.Tool, []engine.Result) (engine.ModelStep, error) {
		return engine.ModelStep{Text: "delivered"}, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	if _, e = model(ctx, "make the deliverable", nil, nil); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(archive.dir, "completed.json")); !os.IsNotExist(e) {
		t.Fatal("premature completion")
	}
	if e = archive.complete("success"); e != nil {
		t.Fatal(e)
	}
	model = func(_ context.Context, p string, _ []engine.Tool, _ []engine.Result) (engine.ModelStep, error) {
		switch {
		case strings.Contains(p, "Inventory explicit"):
			return engine.ModelStep{Text: `{"negatives":[]}`}, nil
		case strings.Contains(p, "Inspect this session segment") && strings.Contains(p, "delivered"):
			return engine.ModelStep{Text: `{"observations":[]}`}, nil
		case strings.Contains(p, "Return JSON with decisions"):
			return engine.ModelStep{Text: `{"decisions":[],"limitations":""}`}, nil
		default:
			t.Fatal("unexpected model request")
			return engine.ModelStep{}, nil
		}
	}
	if _, e = workflows.LearnCompletedRun(ctx, archive.dir, "Everything passed.", model); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(dir, "task-lessons")); !os.IsNotExist(e) {
		t.Fatal("positive feedback produced lessons")
	}
}
