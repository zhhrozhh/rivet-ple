package workflow

// autospec.go — parsing for `[auto]` step bodies. An auto step is run by the
// host (as the agent) with no model turn: it calls a tool, branches on the
// result, optionally writes result fields into the variable store, and proceeds.
//
// Grammar (backtick-quoted parts inside an outer [ ]):
//
//	[auto] [ `<tool>` `<input-json>` `<result-map>` `<writeback-map>`? ]
//
// - <tool>        tool id (provider-prefix resolved at execution)
// - <input-json>  lenient JSON, string values may contain ${{ key }}; stored
//                 raw and resolved+parsed at execution time
// - <result-map>  { 'result.<path>': { case: target, ... }, ..., default: t, err: t }
//                 case = 'literal' | r'regex'; target = step id | -1 exc | -2 finish | -3 abort
// - <writeback>   { 'var': 'result.<path>', ... }  (optional)

import (
	"fmt"
	"regexp"
	"strings"
)

// AutoSpec is the parsed form of an [auto] step body.
type AutoSpec struct {
	Tool          string           // tool id to call
	InputTemplate string           // raw input JSON (with ${{ }}), resolved at exec
	Paths         []AutoResultPath // ordered result.<path> → cases
	Default       string           // target when no path matched ("" → "-1")
	Err           string           // target on tool error ("" → "-1")
	Writeback     []AutoWriteback  // ordered var ← result.<path>
	ParseError    string           // non-empty if the spec failed to parse
}

// AutoResultPath is one result.<path> sub-map of ordered cases.
type AutoResultPath struct {
	Path  string
	Cases []AutoCase
}

// AutoCase is one case → target within a sub-map. Exactly one of Literal/Regex.
type AutoCase struct {
	Literal string         // literal match (Regex nil)
	Regex   *regexp.Regexp // regex match (from r'...')
	Raw     string         // original token, for journaling
	Target  string         // step id or sentinel -1/-2/-3
}

// AutoWriteback is one variable-key ← result.<path> entry.
type AutoWriteback struct {
	Key  string
	Path string
}

// parseAutoSpec parses the text following the [auto] marker on a step line.
// Never returns nil — on failure it returns a spec with ParseError set so the
// executor can raise workflow_exception with a clear message.
func parseAutoSpec(rest string) *AutoSpec {
	parts := splitBackticks(rest)
	if len(parts) < 3 {
		return &AutoSpec{ParseError: fmt.Sprintf("auto step needs at least 3 backtick-quoted parts (tool, input, result-map); got %d in %q", len(parts), rest)}
	}
	spec := &AutoSpec{
		Tool:          strings.TrimSpace(parts[0]),
		InputTemplate: strings.TrimSpace(parts[1]),
	}
	if spec.Tool == "" {
		return &AutoSpec{ParseError: "auto step: empty tool name"}
	}
	if err := parseResultMap(strings.TrimSpace(parts[2]), spec); err != nil {
		return &AutoSpec{ParseError: "auto step result-map: " + err.Error()}
	}
	if len(parts) >= 4 && strings.TrimSpace(parts[3]) != "" {
		if err := parseWriteback(strings.TrimSpace(parts[3]), spec); err != nil {
			return &AutoSpec{ParseError: "auto step writeback: " + err.Error()}
		}
	}
	return spec
}

// splitBackticks returns the substrings between single backticks (the quoted
// parts). `a` `b` `c` → [a, b, c]. Assumes the JSON parts contain no backticks.
func splitBackticks(s string) []string {
	segs := strings.Split(s, "`")
	var out []string
	for i := 1; i < len(segs); i += 2 { // odd indices are inside backticks
		out = append(out, segs[i])
	}
	return out
}

// parseResultMap fills spec.Paths / Default / Err from a result-map object.
func parseResultMap(s string, spec *AutoSpec) error {
	body, err := stripBraces(s)
	if err != nil {
		return err
	}
	for _, entry := range splitTopLevel(body, ',') {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		k, v, ok := splitKV(entry)
		if !ok {
			return fmt.Errorf("entry %q missing ':'", entry)
		}
		key := unquoteKey(k)
		switch key {
		case "default":
			spec.Default = strings.TrimSpace(v)
		case "err":
			spec.Err = strings.TrimSpace(v)
		default:
			// key is a result.<path>; value is a { case: target } sub-map.
			cases, err := parseCases(strings.TrimSpace(v))
			if err != nil {
				return fmt.Errorf("path %q: %w", key, err)
			}
			spec.Paths = append(spec.Paths, AutoResultPath{Path: key, Cases: cases})
		}
	}
	return nil
}

// parseCases parses a { 'lit': 1, r'regex': 2 } sub-map into ordered cases.
func parseCases(s string) ([]AutoCase, error) {
	body, err := stripBraces(s)
	if err != nil {
		return nil, err
	}
	var cases []AutoCase
	for _, entry := range splitTopLevel(body, ',') {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		k, v, ok := splitKV(entry)
		if !ok {
			return nil, fmt.Errorf("case %q missing ':'", entry)
		}
		k = strings.TrimSpace(k)
		c := AutoCase{Raw: k, Target: strings.TrimSpace(v)}
		if strings.HasPrefix(k, "r'") && strings.HasSuffix(k, "'") {
			pat := k[2 : len(k)-1]
			re, err := regexp.Compile(pat)
			if err != nil {
				return nil, fmt.Errorf("bad regex %q: %w", pat, err)
			}
			c.Regex = re
		} else {
			c.Literal = unquoteKey(k)
		}
		cases = append(cases, c)
	}
	return cases, nil
}

// parseWriteback parses a { 'var': 'result.path', ... } object.
func parseWriteback(s string, spec *AutoSpec) error {
	body, err := stripBraces(s)
	if err != nil {
		return err
	}
	for _, entry := range splitTopLevel(body, ',') {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		k, v, ok := splitKV(entry)
		if !ok {
			return fmt.Errorf("entry %q missing ':'", entry)
		}
		spec.Writeback = append(spec.Writeback, AutoWriteback{
			Key:  unquoteKey(strings.TrimSpace(k)),
			Path: unquoteKey(strings.TrimSpace(v)),
		})
	}
	return nil
}

// stripBraces trims surrounding { } (with optional whitespace).
func stripBraces(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}") {
		return "", fmt.Errorf("expected { }, got %q", s)
	}
	return s[1 : len(s)-1], nil
}

// splitKV splits an entry on its first top-level ':'.
func splitKV(entry string) (key, val string, ok bool) {
	depthBrace, depthBrack := 0, 0
	inS, inD := false, false
	for i, r := range entry {
		switch {
		case inS:
			if r == '\'' {
				inS = false
			}
		case inD:
			if r == '"' {
				inD = false
			}
		case r == '\'':
			inS = true
		case r == '"':
			inD = true
		case r == '{':
			depthBrace++
		case r == '}':
			depthBrace--
		case r == '[':
			depthBrack++
		case r == ']':
			depthBrack--
		case r == ':' && depthBrace == 0 && depthBrack == 0:
			return entry[:i], entry[i+1:], true
		}
	}
	return "", "", false
}

// splitTopLevel splits s on sep at brace/bracket-depth 0, ignoring separators
// inside single or double quotes.
func splitTopLevel(s string, sep rune) []string {
	var out []string
	depthBrace, depthBrack := 0, 0
	inS, inD := false, false
	start := 0
	for i, r := range s {
		switch {
		case inS:
			if r == '\'' {
				inS = false
			}
		case inD:
			if r == '"' {
				inD = false
			}
		case r == '\'':
			inS = true
		case r == '"':
			inD = true
		case r == '{':
			depthBrace++
		case r == '}':
			depthBrace--
		case r == '[':
			depthBrack++
		case r == ']':
			depthBrack--
		case r == sep && depthBrace == 0 && depthBrack == 0:
			out = append(out, s[start:i])
			start = i + len(string(sep))
		}
	}
	out = append(out, s[start:])
	return out
}

// unquoteKey strips surrounding single or double quotes; leaves barewords as-is.
func unquoteKey(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"') {
			return s[1 : len(s)-1]
		}
	}
	return s
}
