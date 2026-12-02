// Package gemini implements a task-scoped generateContent conversation.
package gemini

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	engine "github.com/zhhrozhh/rivet-engine"
)

type Usage struct {
	Input    int `json:"promptTokenCount"`
	Output   int `json:"candidatesTokenCount"`
	Thoughts int `json:"thoughtsTokenCount"`
	Cached   int `json:"cachedContentTokenCount"`
}
type Client struct {
	Base, Key, Model string
	Usage            func(Usage) error
	history          []json.RawMessage
}

func functionResponse(r engine.Result) interface{} {
	// Return MCP image blocks as inline media, keeping binary data out of text.
	var output map[string]json.RawMessage
	if json.Unmarshal(r.Value, &output) != nil || output == nil {
		output = map[string]json.RawMessage{"result": r.Value}
	}
	var blocks []json.RawMessage
	var media []interface{}
	if json.Unmarshal(output["content"], &blocks) == nil && len(blocks) > 0 {
		var kept []json.RawMessage
		for _, b := range blocks {
			var block struct{ Type, MimeType, Data string }
			json.Unmarshal(b, &block)
			if block.Type == "image" && block.Data != "" {
				media = append(media, map[string]interface{}{"inlineData": map[string]string{"mimeType": block.MimeType, "data": block.Data}})
			} else {
				kept = append(kept, b)
			}
		}
		output["content"], _ = json.Marshal(kept)
	}
	response := map[string]interface{}{"name": r.Name, "response": output}
	if r.ID != "" {
		response["id"] = r.ID
	}
	if len(media) > 0 {
		response["parts"] = media
	}
	return map[string]interface{}{"functionResponse": response}
}

func (c *Client) Step(ctx context.Context, prompt string, tools []engine.Tool, results []engine.Result) (engine.ModelStep, error) {
	var step engine.ModelStep
	if c.Key == "" || c.Model == "" {
		return step, fmt.Errorf("Gemini requires GEMINI_API_KEY and MODEL_NAME")
	}
	var parts []interface{}
	if prompt != "" {
		parts = append(parts, map[string]string{"text": prompt})
	}
	for _, r := range results {
		parts = append(parts, functionResponse(r))
	}
	user, err := json.Marshal(map[string]interface{}{"role": "user", "parts": parts})
	if err != nil {
		return step, err
	}
	history := c.history
	if len(tools) == 0 {
		history = nil
	}
	contents := append(history, user)
	body := map[string]interface{}{"contents": contents}
	if level := engine.ThinkingLevel(ctx); level != "" && (strings.Contains(c.Model, "gemini-3") || strings.Contains(c.Model, "gemini-4")) {
		if level == "xhigh" {
			level = "high"
		}
		body["generationConfig"] = map[string]interface{}{"thinkingConfig": map[string]string{"thinkingLevel": strings.ToUpper(level)}}
	}
	if len(tools) > 0 {
		body["tools"] = []interface{}{map[string]interface{}{"functionDeclarations": tools}}
	}
	data, err := json.Marshal(body)
	if err != nil {
		return step, err
	}
	base := strings.TrimRight(c.Base, "/")
	if base == "" {
		base = "https://generativelanguage.googleapis.com"
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/v1beta/models/"+url.PathEscape(c.Model)+":generateContent", bytes.NewReader(data))
	if err != nil {
		return step, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-goog-api-key", c.Key)
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return step, err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		var e struct{ Error struct{ Message string } }
		json.NewDecoder(res.Body).Decode(&e)
		return step, fmt.Errorf("Gemini HTTP %d: %s", res.StatusCode, strings.ReplaceAll(e.Error.Message, c.Key, "[redacted]"))
	}
	var answer struct {
		Candidates []struct {
			Content      json.RawMessage
			FinishReason string
		}
		UsageMetadata Usage
	}
	if err = json.NewDecoder(res.Body).Decode(&answer); err != nil {
		return step, err
	}
	if c.Usage != nil {
		if err = c.Usage(answer.UsageMetadata); err != nil {
			return step, err
		}
	}
	if len(answer.Candidates) == 0 {
		return step, fmt.Errorf("Gemini returned no candidates")
	}
	candidate := answer.Candidates[0]
	var content struct {
		Parts []struct {
			Text         string
			Thought      bool
			FunctionCall *engine.Invocation
		}
	}
	if err = json.Unmarshal(candidate.Content, &content); err != nil {
		return step, fmt.Errorf("Gemini content (%s): %w", candidate.FinishReason, err)
	}
	for _, p := range content.Parts {
		if p.FunctionCall != nil {
			step.Calls = append(step.Calls, *p.FunctionCall)
		} else if !p.Thought {
			step.Text += p.Text
		}
	}
	if len(tools) > 0 {
		c.history = append(contents, candidate.Content)
	}
	return step, nil
}
