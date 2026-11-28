package workflow

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var wholeVarRe = regexp.MustCompile(`"\s*\$\{\{\s*([^{}]*?)\s*\}\}\s*"`)

func resolveAutoInput(template string, vars map[string]json.RawMessage) (json.RawMessage, error) {
	if strings.TrimSpace(template) == "" {
		return json.RawMessage(`{}`), nil
	}
	// 1. Whole-value placeholders → raw JSON value (type-preserving).
	out := wholeVarRe.ReplaceAllStringFunc(template, func(m string) string {
		body := wholeVarRe.FindStringSubmatch(m)[1]
		return string(exprToRaw(body, vars)) // type-preserving; missing/bad → ""
	})
	// 2. Remaining (embedded) placeholders sit inside a JSON string literal →
	// stringify AND escape, so a value carrying a quote or newline cannot
	// terminate the string it is being spliced into.
	out = resolveVariablesInJSON(out, vars)
	// 3. Validate + compact.
	var probe any
	if err := json.Unmarshal([]byte(out), &probe); err != nil {
		return nil, fmt.Errorf("resolved input is not valid JSON: %v (got %q)", err, out)
	}
	compact, err := json.Marshal(probe)
	if err != nil {
		return nil, err
	}
	return compact, nil
}

// resolveToolName resolves an [auto] tool id against the agent's registered
// tools, tolerating provider prefixes: exact match first, else a unique suffix
// match on a [_:/] boundary. Empty result = unresolved (zero or ambiguous).
func resolveToolName(want string, names func() []string) string {
	if names == nil {
		return want // no table → trust the authored name
	}
	all := names()
	for _, n := range all {
		if n == want {
			return n
		}
	}
	var matches []string
	for _, n := range all {
		if strings.HasSuffix(n, want) {
			// require a boundary char before the suffix (prefix separator)
			b := n[:len(n)-len(want)]
			if b == "" || strings.HasSuffix(b, "_") || strings.HasSuffix(b, ":") || strings.HasSuffix(b, "/") {
				matches = append(matches, n)
			}
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	return "" // zero or ambiguous → caller routes to err
}

// buildResult turns a tool's text output into the `result` root for path
// addressing. JSON output → parsed value; exec's "exit_code:/stdout:/stderr:"
// format → a structured object; otherwise the raw string.
func buildResult(tool, text string) any {
	var v any
	if json.Unmarshal([]byte(text), &v) == nil {
		return v
	}
	if strings.HasPrefix(strings.TrimSpace(text), "exit_code:") {
		return parseExecResult(text)
	}
	return text
}

// parseExecResult parses exec's "exit_code: N\nstdout:\n...\nstderr:\n..." body.
func parseExecResult(text string) map[string]any {
	out := map[string]any{"exit_code": "", "stdout": "", "stderr": ""}
	// exit_code
	if m := regexp.MustCompile(`(?m)^exit_code:\s*(-?\d+)`).FindStringSubmatch(text); m != nil {
		out["exit_code"] = m[1]
	}
	// stdout: between "stdout:\n" and "\nstderr:"
	if i := strings.Index(text, "stdout:\n"); i >= 0 {
		rest := text[i+len("stdout:\n"):]
		if j := strings.Index(rest, "\nstderr:"); j >= 0 {
			out["stdout"] = rest[:j]
			out["stderr"] = strings.TrimPrefix(rest[j+len("\nstderr:"):], "\n")
		} else {
			out["stdout"] = rest
		}
	}
	return out
}

// extractPath navigates a "result.<a>.<b>" path from the result root and returns
// the leaf stringified, plus whether the path resolved.
//
// A string that is itself valid JSON is parsed transparently before descending
// into it — the same rule navStep applies to ${{ }} expressions. That is what
// lets a result-map branch on, and a writeback capture, a field INSIDE a script's
// JSON output: exec hands back {exit_code, stdout, stderr}, so `result.stdout`
// is JSON text and `result.stdout.repo` reaches through it. Without this the two
// path syntaxes disagree — `${{ x.repo }}` would work where `result.stdout.repo`
// silently did not.
func extractPath(root any, path string) (string, bool) {
	parts := strings.Split(path, ".")
	if len(parts) == 0 || parts[0] != "result" {
		return "", false
	}
	cur := root
	for _, p := range parts[1:] {
		if s, ok := cur.(string); ok {
			var parsed any
			if json.Unmarshal([]byte(s), &parsed) == nil {
				cur = parsed
			}
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return "", false
		}
		cur, ok = m[p]
		if !ok {
			return "", false
		}
	}
	return stringifyAny(cur), true
}

func stringifyAny(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case nil:
		return ""
	default:
		b, _ := json.Marshal(t)
		return string(b)
	}
}

// evalResultMap evaluates the result-map paths in order; first matching case
// wins. Returns (target, matched).
func evalResultMap(a *AutoSpec, resultObj any) (string, bool) {
	for _, pth := range a.Paths {
		val, ok := extractPath(resultObj, pth.Path)
		if !ok {
			continue
		}
		for _, c := range pth.Cases {
			if c.Regex != nil {
				if c.Regex.MatchString(val) {
					return c.Target, true
				}
			} else if c.Literal == val {
				return c.Target, true
			}
		}
	}
	return "", false
}
