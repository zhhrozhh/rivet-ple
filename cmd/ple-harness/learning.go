package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	engine "github.com/zhhrozhh/rivet-engine"
	"github.com/zhhrozhh/rivet-engine/claudecli"
	"github.com/zhhrozhh/rivet-engine/gemini"
	workflows "github.com/zhhrozhh/rivet-ple-workflows"
)

func runLearning(args []string) error {
	flags := flag.NewFlagSet("learning", flag.ContinueOnError)
	run := flags.String("run", "", "completed training archive directory")
	feedback := flags.String("feedback", "-", "feedback file or - for stdin")
	decode := flags.String("decoder", "", "optional executable converting the feedback file to UTF-8 on stdout")
	adapter := flags.String("agy-adapter", "learning_agy.py", "isolated agy adapter script")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *run == "" {
		return fmt.Errorf("-run is required")
	}
	var b []byte
	var err error
	switch {
	case *decode != "":
		cmd := exec.Command(*decode, *feedback)
		cmd.Stdin = os.Stdin
		cmd.Stderr = os.Stderr
		b, err = cmd.Output()
	case *feedback == "-":
		b, err = io.ReadAll(os.Stdin)
	case strings.EqualFold(filepath.Ext(*feedback), ".pdf"):
		b, err = exec.Command("pdftotext", "-layout", *feedback, "-").Output()
	default:
		b, err = os.ReadFile(*feedback)
	}
	if err != nil {
		return err
	}
	if !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
		return fmt.Errorf("binary feedback needs a -decoder or a UTF-8 rendering on stdin")
	}
	dir, err := os.MkdirTemp("", "rivet-learning-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	model := func(ctx context.Context, p string, tools []engine.Tool, r []engine.Result) (engine.ModelStep, error) {
		if os.Getenv("RIVET_LOCAL_PROVIDER") == "claude-cli" {
			c := claudecli.Client{Directory: dir, Model: os.Getenv("RIVET_CLAUDE_MODEL")}
			return c.Step(ctx, p, tools, r)
		}
		if os.Getenv("RIVET_SUBSCRIPTION") == "1" {
			script, e := filepath.Abs(*adapter)
			if e != nil {
				return engine.ModelStep{}, e
			}
			cmd := exec.CommandContext(ctx, "python3", script)
			cmd.Stdin = strings.NewReader(p)
			cmd.Stderr = os.Stderr
			out, e := cmd.Output()
			return engine.ModelStep{Text: string(out)}, e
		}
		c := gemini.Client{Base: os.Getenv("GOOGLE_GEMINI_BASE_URL"), Key: os.Getenv("GEMINI_API_KEY"), Model: os.Getenv("MODEL_NAME")}
		return c.Step(ctx, p, tools, r)
	}
	path, err := workflows.LearnCompletedRun(context.Background(), *run, string(b), model)
	if err == nil {
		fmt.Println(path)
	}
	return err
}
