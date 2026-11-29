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
	h := host{input: json.NewEncoder(writer), replies: make(chan reply)}
	go func() {
		dec := json.NewDecoder(reader)
		for i, answer := range []string{`{"calls":[{"name":"write","args":{}},{"name":"write","args":{"x":"\("}}]}`, `{"calls":[{"name":"write","args":{"x":"ok"}}]}`, `{"text":"done"}`} {
			var req struct {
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
			h.replies <- reply{Value: value}
		}
	}()
	count := 0
	l := engine.ToolLoop{Model: h.subscriptionStep, Catalog: []engine.Tool{{Name: "write", Schema: json.RawMessage(`{}`)}}, Execute: func(_ context.Context, _ string, args json.RawMessage) (json.RawMessage, error) {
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
