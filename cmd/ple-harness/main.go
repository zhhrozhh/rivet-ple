package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/zhhrozhh/rivet-engine/claudecli"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	engine "github.com/zhhrozhh/rivet-engine"
	"github.com/zhhrozhh/rivet-engine/gemini"
	workflows "github.com/zhhrozhh/rivet-ple-workflows"
)

type reply struct {
	ID    uint64
	Frame json.RawMessage
	Value json.RawMessage
	Error string
}
type host struct {
	mu      sync.Mutex
	input   *json.Encoder
	pending sync.Map
	seq     uint64
	closed  chan struct{}
}

func (h *host) send(v interface{}) error { h.mu.Lock(); defer h.mu.Unlock(); return h.input.Encode(v) }
func (h *host) Call(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	id := atomic.AddUint64(&h.seq, 1)
	replies := make(chan reply, 1)
	h.pending.Store(id, replies)
	defer h.pending.Delete(id)
	if err := h.send(map[string]interface{}{"id": id, "op": op, "args": args}); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-h.closed:
		return nil, io.ErrUnexpectedEOF
	case r := <-replies:
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
		return r.Value, nil
	}
}

// Subscription models return one decision with no local tools enabled.
func (h *host) subscriptionStep(session string) engine.Step {
	return func(ctx context.Context, prompt string, tools []engine.Tool, results []engine.Result) (engine.ModelStep, error) {
		var step engine.ModelStep
		results, images := engine.PreviewResults(results)
		agent := "router"
		if len(tools) > 0 {
			agent = "task-agent"
			if results != nil {
				for _, r := range results {
					log.Printf("rivet tool_result session=%s name=%s args_bytes=%d result_bytes=%d", session, r.Name, len(r.Args), len(r.Value))
				}
				data, err := json.Marshal(engine.ResultReceipts(results))
				if err != nil {
					return step, err
				}
				prompt += "\nTool results: " + string(data)
			} else {
				data, err := json.Marshal(tools)
				if err != nil {
					return step, err
				}
				prompt += "\nAvailable functions: " + string(data)
			}
			prompt += "\nReturn one JSON object: {\"calls\":[{\"name\":\"function name\",\"args\":{}}]} for actions, or {\"text\":\"final answer as a string\"} when finished."
		}
		for attempt := 0; ; attempt++ {
			if err := ctx.Err(); err != nil {
				return engine.ModelStep{}, err
			}
			request := map[string]interface{}{"agent": agent, "prompt": prompt, "session": session, "effort": engine.ThinkingLevel(ctx)}
			if attempt == 0 && len(images) > 0 {
				request["images"] = images
			}
			if attempt > 0 {
				request["require_resume"] = true
				request["effort"] = "low"
				if fixed := os.Getenv("RIVET_FIXED_EFFORT"); fixed != "" {
					request["effort"] = fixed
				}
			}
			args, err := json.Marshal(request)
			if err != nil {
				return engine.ModelStep{}, err
			}
			raw, err := h.Call(ctx, "model", args)
			if err != nil {
				return engine.ModelStep{}, err
			}
			var answer string
			if err = json.Unmarshal(raw, &answer); err != nil {
				return engine.ModelStep{}, err
			}
			if len(tools) == 0 {
				return engine.ModelStep{Text: answer}, nil
			}
			step = engine.ModelStep{}
			err = json.Unmarshal([]byte(engine.JSONText(answer)), &step)
			if err == nil && step.Text == "" && len(step.Calls) == 0 {
				err = errors.New("expected a nonempty text response or calls array")
			}
			if err == nil {
				return step, nil
			}
			if attempt == 4 {
				return engine.ModelStep{}, fmt.Errorf("invalid agy decision after four corrections: %w", err)
			}
			detail := err.Error()
			var syntax *json.SyntaxError
			if errors.As(err, &syntax) {
				detail = fmt.Sprintf("%s at byte %d", detail, syntax.Offset)
			}
			prompt = "Your previous response could not be parsed: " + detail + ". No tool from that batch was executed. Resend the complete intended batch as one valid JSON object, or a text decision if finished. Escape backslashes, quotes and newlines inside JSON strings."
		}
	}
}

type server struct {
	python, worker string
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	upgrade := websocket.Upgrader{}
	ws, err := upgrade.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(16 << 20)
	var writer sync.Mutex
	write := func(v interface{}) error {
		writer.Lock()
		defer writer.Unlock()
		ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return ws.WriteJSON(v)
	}
	var raw json.RawMessage
	var task struct {
		Type        string
		Instruction *string
		Servers     []struct{ Name string } `json:"mcp_servers"`
		Limits      struct {
			Seconds int `json:"agent_timeout_sec"`
		}
	}
	if ws.ReadJSON(&raw) != nil || json.Unmarshal(raw, &task) != nil || task.Type != "task" || task.Instruction == nil {
		write(map[string]string{"type": "error", "message": "expected a task"})
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if task.Limits.Seconds > 0 {
		var stop context.CancelFunc
		ctx, stop = context.WithTimeout(ctx, time.Duration(task.Limits.Seconds)*time.Second)
		defer stop()
	}
	run := func() (outcome string, runErr error) {
		cmd := exec.Command(s.python, s.worker)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Stderr = os.Stderr
		in, err := cmd.StdinPipe()
		if err != nil {
			return "", err
		}
		defer in.Close()
		out, err := cmd.StdoutPipe()
		if err != nil {
			return "", err
		}
		defer out.Close()
		if err = cmd.Start(); err != nil {
			return "", err
		}
		finished := make(chan struct{})
		go func() {
			select {
			case <-ctx.Done():
				cmd.Process.Signal(syscall.SIGTERM)
			case <-finished:
			}
		}()
		defer func() {
			close(finished)
			cmd.Process.Signal(syscall.SIGTERM)
			timer := time.AfterFunc(7*time.Second, func() { cmd.Process.Kill() })
			cmd.Wait()
			timer.Stop()
		}()
		h := &host{input: json.NewEncoder(in), closed: make(chan struct{})}
		if err = h.send(raw); err != nil {
			return "", err
		}
		go func() {
			for {
				var frame json.RawMessage
				if ws.ReadJSON(&frame) != nil {
					cancel()
					return
				}
				var m struct{ Type string }
				if json.Unmarshal(frame, &m) != nil {
					continue
				}
				if m.Type == "cancel" {
					cancel()
					return
				}
				if m.Type == "result" {
					if h.send(map[string]interface{}{"frame": frame}) != nil {
						return
					}
				}
			}
		}()
		go func() {
			defer close(h.closed)
			dec := json.NewDecoder(out)
			for {
				var m reply
				if dec.Decode(&m) != nil {
					return
				}
				if m.Frame != nil {
					if write(m.Frame) != nil {
						cancel()
						return
					}
				} else if waiter, ok := h.pending.Load(m.ID); ok {
					waiter.(chan reply) <- m
				}
			}
		}()
		t := engine.Task{Instruction: *task.Instruction}
		for _, srv := range task.Servers {
			t.Tools = append(t.Tools, srv.Name)
		}
		rawTools, err := h.Call(ctx, "catalog", json.RawMessage("{}"))
		if err != nil {
			return "", err
		}
		var loop engine.ToolLoop
		if err = json.Unmarshal(rawTools, &loop.Catalog); err != nil {
			return "", err
		}
		// The validator has a host-only exec operation. Model functions must always
		// pass through the tool allowlist and have their arguments wrapped for dispatch.
		loop.Execute = func(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
			if name == "read_json" || name == "exec" || name == "prepare_views" {
				return h.Call(ctx, name, args)
			}
			payload, err := json.Marshal(engine.Invocation{Name: name, Args: args})
			if err != nil {
				return nil, err
			}
			return h.Call(ctx, "tool", payload)
		}
		subscription := os.Getenv("RIVET_SUBSCRIPTION") == "1"
		claudeDir, err := os.MkdirTemp("", "rivet-model-")
		if err != nil {
			return "", err
		}
		defer os.RemoveAll(claudeDir)
		archive, err := newTrainingArchive()
		if err != nil {
			return "", err
		}
		defer func() {
			if runErr == nil && ctx.Err() == nil {
				runErr = archive.complete(outcome)
				return
			}
			status := "failed"
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				status = "timed_out"
			} else if ctx.Err() != nil {
				status = "cancelled"
			}
			if e := archive.terminal(status, fmt.Sprintf("%s\n%v", outcome, runErr)); e != nil {
				log.Printf("training archive: %v", e)
			}
		}()
		providerSession := func(ctx context.Context, stage string) (engine.Step, error) {
			if os.Getenv("RIVET_LOCAL_PROVIDER") == "claude-cli" {
				client := claudecli.Client{Model: os.Getenv("RIVET_CLAUDE_MODEL"), Directory: claudeDir}
				return client.Step, nil
			}
			if subscription {
				args, err := json.Marshal(map[string]string{"stage": stage, "session": stage})
				if err != nil {
					return nil, err
				}
				_, err = h.Call(ctx, "new_session", args)
				if err != nil {
					return nil, err
				}
				return h.subscriptionStep(stage), nil
			} else {
				client := gemini.Client{Base: os.Getenv("GOOGLE_GEMINI_BASE_URL"), Key: os.Getenv("GEMINI_API_KEY"), Model: os.Getenv("MODEL_NAME")}
				client.Usage = func(u gemini.Usage) error {
					return write(map[string]interface{}{"type": "usage", "model": client.Model, "input_tokens": u.Input, "cache_read_tokens": u.Cached, "output_tokens": u.Output + u.Thoughts})
				}
				return client.Step, nil
			}
		}
		makeSession := func(ctx context.Context, stage string) (engine.Step, error) {
			step, e := providerSession(ctx, stage)
			if e != nil {
				return nil, e
			}
			return archive.wrap(stage, step)
		}
		newSession := func(ctx context.Context, stage string) error {
			step, err := makeSession(ctx, stage)
			loop.Model = step
			return err
		}
		if err := newSession(ctx, "intake"); err != nil {
			return "", err
		}
		prepared, dir, err := workflows.PlanExecution(ctx, &loop, t)
		if err != nil {
			return "", fmt.Errorf("instruction intake: %w", err)
		}
		if err := newSession(ctx, "task_review"); err != nil {
			return "", err
		}
		_, err = workflows.ReviewTaskPlan(ctx, &loop, t, dir)
		if err != nil {
			return "", fmt.Errorf("task review: %w", err)
		}
		if err := newSession(ctx, "task_finalize"); err != nil {
			return "", err
		}
		finalPlan, err := workflows.FinalizeTaskPlan(ctx, &loop, t, dir)
		if err != nil {
			return "", fmt.Errorf("task finalization: %w", err)
		}
		limit := 4
		if v := os.Getenv("RIVET_MAX_PARALLEL"); v != "" {
			limit, err = strconv.Atoi(v)
			if err != nil || limit < 1 {
				return "", fmt.Errorf("invalid RIVET_MAX_PARALLEL")
			}
		}
		read := func(path string) (json.RawMessage, error) {
			args, _ := json.Marshal(map[string]string{"path": path})
			return h.Call(ctx, "read_json", args)
		}
		plan, err := read(finalPlan)
		if err != nil {
			return "", err
		}
		intake, err := read(dir + "/intake.json")
		if err != nil {
			return "", err
		}
		return workflows.DispatchReady(ctx, plan, intake, prepared, dir, &loop, makeSession, limit)

	}
	answer, err := run()
	if ctx.Err() != nil {
		write(map[string]string{"type": "done", "final_message": answer})
		return
	}
	if err != nil {
		write(map[string]string{"type": "error", "message": err.Error()})
		return
	}
	write(map[string]string{"type": "done", "final_message": answer})
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "learning" {
		if err := runLearning(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	addr := flag.String("listen", ":"+port, "listen address")
	python := flag.String("python", "/opt/harness/venv/bin/python", "agy adapter interpreter")
	worker := flag.String("worker", "agy_worker.py", "agy adapter path")
	flag.Parse()
	path, err := filepath.Abs(*worker)
	if err != nil {
		log.Fatal(err)
	}
	s := server{python: *python, worker: path}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Rivet listening on ws://%s\n", l.Addr())
	log.Fatal(http.Serve(l, &s))
}
