package workflow

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A workflow expression is the body of a ${{ ... }} placeholder. It is a small,
// deliberately NON-Turing-complete construct: a base variable, zero or more
// path accessors (`.field` / `[index]`) navigating into the stored JSON value,
// then zero or more pure pipe functions (`| func` / `| func('arg')`).
//
//	${{ base ( .field | [index] )* ( | func(arg?) )* }}
//
// Examples:
//	${{ csw-pick }}                         → the whole value
//	${{ csw-pick-json.description }}        → a field (parses a JSON-string value transparently)
//	${{ csw-available-works[0].code }}      → array index then field
//	${{ agent-name | default('unknown') }}  → fallback when missing/empty
//	${{ tasks | len }}                      → array length
//
// Missing base / failed navigation / parse error → "not found", which renders as
// "" (or `default('x')` if piped). Keep the function set frozen (see pipeFuncs).

type exprAccessor struct {
	field   string // map field (isIndex == false)
	index   int    // array index (isIndex == true)
	isIndex bool
}

type exprPipe struct {
	name   string
	arg    string
	hasArg bool
}

type workflowExpr struct {
	base      string
	accessors []exprAccessor
	pipes     []exprPipe
}

// pipeFuncs is the frozen v1 whitelist. Adding one is a deliberate change.
var pipeFuncs = map[string]struct{ wantArg bool }{
	"default": {wantArg: true},
	"json":    {wantArg: false},
	"len":     {wantArg: false},
	"upper":   {wantArg: false},
	"lower":   {wantArg: false},
	"trim":    {wantArg: false},
	"sh":      {wantArg: false},
}

func isIdentByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}

// parseWorkflowExpr parses a ${{ ... }} body. Returns an error (→ resolves to "")
// on malformed input or an unknown pipe function.
func parseWorkflowExpr(body string) (*workflowExpr, error) {
	s := strings.TrimSpace(body)
	if s == "" {
		return nil, fmt.Errorf("empty expression")
	}
	i := 0
	readIdent := func() string {
		start := i
		for i < len(s) && isIdentByte(s[i]) {
			i++
		}
		return s[start:i]
	}

	base := readIdent()
	if base == "" {
		return nil, fmt.Errorf("expression must start with a variable name")
	}
	e := &workflowExpr{base: base}

	// accessors: .field | [index]
	for i < len(s) {
		switch s[i] {
		case '.':
			i++
			f := readIdent()
			if f == "" {
				return nil, fmt.Errorf("expected field name after '.'")
			}
			e.accessors = append(e.accessors, exprAccessor{field: f})
		case '[':
			i++
			start := i
			for i < len(s) && s[i] != ']' {
				i++
			}
			if i >= len(s) {
				return nil, fmt.Errorf("unterminated '['")
			}
			n, err := strconv.Atoi(strings.TrimSpace(s[start:i]))
			if err != nil {
				return nil, fmt.Errorf("array index must be an integer: %q", s[start:i])
			}
			i++ // consume ']'
			e.accessors = append(e.accessors, exprAccessor{index: n, isIndex: true})
		case ' ', '\t':
			i++
		case '|':
			goto pipes
		default:
			return nil, fmt.Errorf("unexpected %q in expression", s[i])
		}
	}

pipes:
	for i < len(s) {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] != '|' {
			return nil, fmt.Errorf("expected '|' before pipe, got %q", s[i])
		}
		i++ // consume '|'
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		name := readIdent()
		if name == "" {
			return nil, fmt.Errorf("expected pipe function name")
		}
		spec, ok := pipeFuncs[name]
		if !ok {
			return nil, fmt.Errorf("unknown pipe function %q", name)
		}
		p := exprPipe{name: name}
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i < len(s) && s[i] == '(' {
			i++
			arg, err := readArg(s, &i)
			if err != nil {
				return nil, err
			}
			p.arg, p.hasArg = arg, true
		}
		if spec.wantArg && !p.hasArg {
			return nil, fmt.Errorf("pipe %q requires an argument", name)
		}
		e.pipes = append(e.pipes, p)
	}
	return e, nil
}

// readArg reads a pipe argument up to the matching ')'. Accepts a single/double
// quoted string (quotes stripped) or a bare token (number / identifier).
func readArg(s string, i *int) (string, error) {
	for *i < len(s) && (s[*i] == ' ' || s[*i] == '\t') {
		*i++
	}
	if *i >= len(s) {
		return "", fmt.Errorf("unterminated argument")
	}
	var arg string
	if q := s[*i]; q == '\'' || q == '"' {
		*i++
		start := *i
		for *i < len(s) && s[*i] != q {
			*i++
		}
		if *i >= len(s) {
			return "", fmt.Errorf("unterminated string argument")
		}
		arg = s[start:*i]
		*i++ // closing quote
	} else {
		start := *i
		for *i < len(s) && s[*i] != ')' {
			*i++
		}
		arg = strings.TrimSpace(s[start:*i])
	}
	for *i < len(s) && (s[*i] == ' ' || s[*i] == '\t') {
		*i++
	}
	if *i >= len(s) || s[*i] != ')' {
		return "", fmt.Errorf("expected ')' after argument")
	}
	*i++ // consume ')'
	return arg, nil
}

// evalWorkflowExpr resolves an expression body against the variable store.
// Returns (value, found). found == false renders as "" downstream.
func evalWorkflowExpr(body string, vars map[string]json.RawMessage) (any, bool) {
	e, err := parseWorkflowExpr(body)
	if err != nil {
		return nil, false
	}
	raw, ok := vars[e.base]
	var cur any
	found := ok && len(raw) > 0
	if found {
		if json.Unmarshal(raw, &cur) != nil {
			cur = string(raw) // stored value isn't JSON → treat as a raw string
		}
	}
	for _, a := range e.accessors {
		if !found {
			break
		}
		cur, found = navStep(cur, a)
	}
	for _, p := range e.pipes {
		cur, found = applyPipe(p, cur, found)
	}
	return cur, found
}

// navStep descends one accessor. A string that is itself valid JSON is parsed
// transparently first, so a value captured as JSON text (e.g. exec's stdout) can
// be navigated without an explicit parse step.
func navStep(cur any, a exprAccessor) (any, bool) {
	if s, ok := cur.(string); ok {
		var parsed any
		if json.Unmarshal([]byte(s), &parsed) == nil {
			cur = parsed
		}
	}
	if a.isIndex {
		arr, ok := cur.([]any)
		if !ok || a.index < 0 || a.index >= len(arr) {
			return nil, false
		}
		return arr[a.index], true
	}
	m, ok := cur.(map[string]any)
	if !ok {
		return nil, false
	}
	v, ok := m[a.field]
	return v, ok
}

func applyPipe(p exprPipe, cur any, found bool) (any, bool) {
	switch p.name {
	case "default":
		if !found || cur == nil || cur == "" {
			return p.arg, true
		}
		return cur, true
	case "json":
		b, err := json.Marshal(cur)
		if err != nil {
			return "", false
		}
		return string(b), found
	case "len":
		switch t := cur.(type) {
		case []any:
			return len(t), found
		case map[string]any:
			return len(t), found
		case string:
			return utf8.RuneCountInString(t), found
		default:
			return 0, found
		}
	case "upper":
		return strings.ToUpper(stringifyAny(cur)), found
	case "lower":
		return strings.ToLower(stringifyAny(cur)), found
	case "trim":
		return strings.TrimSpace(stringifyAny(cur)), found
	case "sh":
		return shellQuote(stringifyAny(cur)), found
	default:
		return cur, found
	}
}

// exprToString renders an expression for embedding in text (missing → "").
func exprToString(body string, vars map[string]json.RawMessage) string {
	v, found := evalWorkflowExpr(body, vars)
	if !found {
		return ""
	}
	return stringifyAny(v)
}

// exprToRaw renders an expression as a raw JSON value, type-preserving, for a
// whole-value placeholder in an auto tool input (missing → `""`).
func exprToRaw(body string, vars map[string]json.RawMessage) json.RawMessage {
	v, found := evalWorkflowExpr(body, vars)
	if !found {
		return json.RawMessage(`""`)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`""`)
	}
	return json.RawMessage(b)
}

// shellQuote renders a value as ONE POSIX shell word, wrapping it in single
// quotes and closing/reopening them around any embedded quote ('\” ).
//
// Single quotes rather than double: inside double quotes a shell still expands
// $ and executes backticks, and the test-task template alone carries both
// (`npm ci && npm test`, $AGENT_ID) — double-quoting it runs npm. Single
// quoting has no escapes at all except the quote itself, so this is lossless
// for ANY value, which is exactly the property an interpolation into a command
// line needs.
//
// The quotes are part of the output: write `--desc ${{ x | sh }}`, never
// `--desc "${{ x | sh }}"` — the latter wraps twice.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
