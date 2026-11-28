package workflow

// render.go — runtime substitution applied to every text block the workflow
// tools return to the agent (step disclosures, qna, transitions, …). Mirrors
// Meridian's plugin/core/render.ts, but resolves to the PLEXUM side.
//
// The agent-scripts path is no longer a bespoke render token: it is seeded into
// the per-run variable store on root workflow_start and referenced as
// ${{ agent-scripts-path }} through the normal variable mechanism (§resolveVariables).
//
// renderForRuntime handles the remaining transformation:
//
//   `workflow-expression {openclaw: X, plexum: Y} expression-end`  → Y
//     The expression may be wrapped in a backtick run (1 inline, 3 fenced,
//     5 when the body itself contains ```), all handled by the same matcher.
//     This {openclaw/plexum} switch is the only rule for now; future rules
//     reuse the same delimiters, so unknown bodies are left untouched.

import (
	"encoding/json"
	"regexp"
	"strings"
)

// varRe matches a ${{ ... }} placeholder and captures its body (non-greedy up to
// the first }}). The body is a workflow expression — see expr.go.
var varRe = regexp.MustCompile(`\$\{\{\s*([\s\S]*?)\s*\}\}`)

// resolveVariables replaces every ${{ key }} in text with the stringified value
// from vars (missing key → ""). For PLAIN TEXT only — step disclosures and
// workflow_render_template output. Substituting into JSON needs
// resolveVariablesInJSON.
func resolveVariables(text string, vars map[string]json.RawMessage) string {
	return substitute(text, vars, nil)
}

// resolveVariablesInJSON is resolveVariables for a placeholder sitting INSIDE a
// JSON string literal: the value is escaped so it cannot terminate that string.
//
// Splicing raw was a real fault, not a theoretical one. Any value carrying a
// quote, a backslash or a newline produced "resolved input is not valid JSON"
// and failed the step — which is how a task description, a comment body, or a
// script's own error text turned an [auto] step into an exception. On
// 2026-08-26 it took the whole fleet down when `${{ event_data }}` (an object)
// was embedded in a shell command.
//
// Values in an UNQUOTED position (`{"n": ${{ x }}}`) are unaffected in
// practice: numbers, booleans and arrays contain nothing that needs escaping.
// Anything that would be altered here was already invalid JSON when spliced raw.
func resolveVariablesInJSON(text string, vars map[string]json.RawMessage) string {
	return substitute(text, vars, jsonStringInner)
}

// substitute rewrites ${{ … }} placeholders, optionally passing each resolved
// value through esc before splicing it in.
func substitute(text string, vars map[string]json.RawMessage, esc func(string) string) string {
	if text == "" || len(vars) == 0 && !strings.Contains(text, "${{") {
		return text
	}
	return varRe.ReplaceAllStringFunc(text, func(m string) string {
		body := varRe.FindStringSubmatch(m)[1]
		v := exprToString(body, vars) // missing / bad path → ""
		if esc != nil {
			v = esc(v)
		}
		return v
	})
}

// jsonStringInner renders s as it must appear INSIDE a JSON string literal —
// i.e. json.Marshal's output with the surrounding quotes removed.
func jsonStringInner(s string) string {
	b, err := json.Marshal(s)
	if err != nil || len(b) < 2 {
		return s
	}
	return string(b[1 : len(b)-1])
}

// Optional backtick run + workflow-expression construct + optional backtick
// run. Body captured non-greedily up to the first " expression-end".
var exprRe = regexp.MustCompile("`*[ \\t]*workflow-expression\\s+([\\s\\S]*?)\\s+expression-end[ \\t]*`*")

// The single known rule: a {openclaw: X, plexum: Y} runtime switch.
var runtimeMapRe = regexp.MustCompile("^\\{\\s*openclaw:\\s*([\\s\\S]*?),\\s*plexum:\\s*([\\s\\S]*?)\\s*\\}$")

// resolveExpressions rewrites workflow-expression blocks for the given runtime
// ("openclaw" picks X, anything else picks Y).
func resolveExpressions(text, runtime string) string {
	return exprRe.ReplaceAllStringFunc(text, func(full string) string {
		sub := exprRe.FindStringSubmatch(full)
		if sub == nil {
			return full
		}
		m := runtimeMapRe.FindStringSubmatch(strings.TrimSpace(sub[1]))
		if m == nil {
			return full // unknown expression rule — leave as authored
		}
		if runtime == "openclaw" {
			return strings.TrimSpace(m[1])
		}
		return strings.TrimSpace(m[2])
	})
}

// renderForRuntime applies plexum-side substitutions to agent-facing text.
func renderForRuntime(text string) string {
	if text == "" {
		return text
	}
	return resolveExpressions(text, "plexum")
}
