package main

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	engine "github.com/zhhrozhh/rivet-engine"
)

func TestMalformedBatchIsResentBeforeDispatch(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	h := host{input: json.NewEncoder(writer), closed: make(chan struct{})}
	go func() {
		dec := json.NewDecoder(reader)
		for i, answer := range []string{`{"calls":[{"name":"write","args":{}},{"name":"write","args":{"x":"\("}}]}`, `{"calls":[{"name":"write","args":{"x":"ok"}}]}`, `{"text":"done"}`} {
			var req struct {
				ID   uint64
				Args struct {
					Agent, Prompt string
					Resume        bool `json:"require_resume"`
				}
			}
			if err := dec.Decode(&req); err != nil {
				t.Error(err)
				return
			}
			if i == 1 && (!req.Args.Resume || req.Args.Agent != "task-agent" || !strings.Contains(req.Args.Prompt, "invalid character") || !strings.Contains(req.Args.Prompt, "at byte")) {
				t.Error("missing same-session correction", req)
			}
			value, _ := json.Marshal(answer)
			ch, _ := h.pending.Load(req.ID)
			ch.(chan reply) <- reply{Value: value}
		}
	}()
	count := 0
	l := engine.ToolLoop{Model: h.subscriptionStep("test"), Catalog: []engine.Tool{{Name: "write", Schema: json.RawMessage(`{}`)}}, Execute: func(_ context.Context, _ string, args json.RawMessage) (json.RawMessage, error) {
		count++
		if string(args) != `{"x":"ok"}` {
			t.Errorf("executed rejected batch: %s", args)
		}
		return json.RawMessage(`{}`), nil
	}}
	answer, err := l.Turn(context.Background(), engine.Turn{Tools: true, Prompt: "test"})
	if err != nil || answer != "done" || count != 1 {
		t.Fatal(answer, err, count)
	}
}

func TestOutOfOrderSessionReplies(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	h := host{input: json.NewEncoder(writer), closed: make(chan struct{})}
	dec := json.NewDecoder(reader)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan bool, 2)
	for _, stage := range []string{"work-left", "work-right"} {
		go func(stage string) {
			step, err := h.subscriptionStep(stage)(ctx, "synthetic", nil, nil)
			done <- err == nil && step.Text == stage
		}(stage)
	}
	type request struct {
		ID   uint64
		Args struct{ Session string }
	}
	var requests [2]request
	for i := range requests {
		if err := dec.Decode(&requests[i]); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i >= 0; i-- {
		r := requests[i]
		ch, ok := h.pending.Load(r.ID)
		if !ok {
			t.Fatal(r.ID)
		}
		data, _ := json.Marshal(r.Args.Session)
		ch.(chan reply) <- reply{Value: data}
	}
	if !<-done || !<-done {
		t.Fatal("session reply mismatch")
	}
}
