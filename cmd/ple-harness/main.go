package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	engine "github.com/zhhrozhh/rivet-engine"
	workflows "github.com/zhhrozhh/rivet-ple-workflows"
)

type reply struct {
	Frame json.RawMessage
	Value json.RawMessage
	Error string
}
type host struct {
	mu      sync.Mutex
	input   *json.Encoder
	replies chan reply
}

func (h *host) send(v interface{}) error { h.mu.Lock(); defer h.mu.Unlock(); return h.input.Encode(v) }
func (h *host) Call(ctx context.Context, op string, args json.RawMessage) (json.RawMessage, error) {
	if err := h.send(map[string]interface{}{"op": op, "args": args}); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r, ok := <-h.replies:
		if !ok {
			return nil, io.ErrUnexpectedEOF
		}
		if r.Error != "" {
			return nil, errors.New(r.Error)
		}
		return r.Value, nil
	}
}
func (h *host) Turn(ctx context.Context, t engine.Turn) (string, error) {
	args, err := json.Marshal(t)
	if err != nil {
		return "", err
	}
	raw, err := h.Call(ctx, "turn", args)
	if err != nil {
		return "", err
	}
	var result string
	err = json.Unmarshal(raw, &result)
	return result, err
}

type server struct {
	registry       engine.Registry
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
	run := func() (string, error) {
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
		h := &host{input: json.NewEncoder(in), replies: make(chan reply, 1)}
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
			defer close(h.replies)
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
				} else {
					select {
					case h.replies <- m:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
		t := engine.Task{Instruction: *task.Instruction}
		for _, srv := range task.Servers {
			t.Tools = append(t.Tools, srv.Name)
		}
		return s.registry.Run(ctx, h, t)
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
	if err := workflows.Register(&s.registry); err != nil {
		log.Fatal(err)
	}
	l, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Rivet listening on ws://%s\n", l.Addr())
	log.Fatal(http.Serve(l, &s))
}
