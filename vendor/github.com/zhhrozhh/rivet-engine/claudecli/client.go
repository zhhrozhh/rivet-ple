// Package claudecli adapts a local Claude CLI subscription to Go-owned tool dispatch.
package claudecli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
)

type Client struct {
	Model, Directory string
	session          string
}

func (c *Client) Step(ctx context.Context, prompt string, tools []engine.Tool, results []engine.Result) (engine.ModelStep, error) {
	var step engine.ModelStep
	results, images := engine.PreviewResults(results)
	if len(tools) > 0 {
		if results != nil {
			b, err := json.Marshal(engine.ResultReceipts(results))
			if err != nil {
				return step, err
			}
			prompt += "\nTool results: " + string(b)
		} else {
			b, err := json.Marshal(tools)
			if err != nil {
				return step, err
			}
			prompt += "\nAvailable functions: " + string(b)
		}
		prompt += "\nRespond with a single JSON object: {\"calls\":[{\"name\":\"function\",\"args\":{}}]} or {\"text\":\"final answer\"}."
	}
	for attempt := 0; attempt < 5; attempt++ {
		multimodal := len(images) > 0 && attempt == 0
		format := "json"
		if multimodal {
			format = "stream-json"
		}
		args := []string{"-p", "--output-format", format, "--tools", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources", ""}
		if effort := engine.ThinkingLevel(ctx); effort != "" {
			if effort == "xhigh" {
				effort = "high"
			}
			args = append(args, "--effort", effort)
		}
		if c.Model != "" {
			args = append(args, "--model", c.Model)
		}
		if c.session != "" {
			args = append(args, "--resume", c.session)
		}
		input := prompt
		if multimodal {
			blocks := []interface{}{map[string]string{"type": "text", "text": prompt}}
			for _, img := range images {
				blocks = append(blocks, map[string]interface{}{"type": "image", "source": map[string]string{"type": "base64", "media_type": "image/png", "data": img}})
			}
			message, _ := json.Marshal(map[string]interface{}{"type": "user", "message": map[string]interface{}{"role": "user", "content": blocks}})
			input = string(message) + "\n"
			args = append(args, "--input-format", "stream-json", "--verbose")
		}
		cmd := exec.CommandContext(ctx, "claude", args...)
		cmd.Dir = c.Directory
		cmd.Stdin = strings.NewReader(input)
		b, err := cmd.Output()
		var r struct {
			Result  string
			Session string `json:"session_id"`
			IsError bool   `json:"is_error"`
		}
		if multimodal && err == nil {
			var last json.RawMessage
			for _, line := range strings.Split(string(b), "\n") {
				var event struct{ Type string }
				if json.Unmarshal([]byte(line), &event) == nil && event.Type == "result" {
					last = json.RawMessage(line)
				}
			}
			b = last
		}
		if err != nil || json.Unmarshal(b, &r) != nil || r.IsError || r.Session == "" {
			if ctx.Err() != nil {
				return step, ctx.Err()
			}
			return step, fmt.Errorf("Claude CLI failed or returned invalid session response (process error: %v)", err)
		}
		c.session = r.Session
		if len(tools) == 0 {
			return engine.ModelStep{Text: r.Result}, nil
		}
		step = engine.ModelStep{}
		err = json.Unmarshal([]byte(engine.JSONText(r.Result)), &step)
		if err == nil && (step.Text != "" || len(step.Calls) > 0) {
			return step, nil
		}
		if err == nil {
			err = errors.New("empty decision")
		}
		prompt = "Invalid decision: " + err.Error() + ". No calls executed. Resend the entire decision as JSON."
	}
	return step, errors.New("Claude CLI returned five invalid decisions")
}
