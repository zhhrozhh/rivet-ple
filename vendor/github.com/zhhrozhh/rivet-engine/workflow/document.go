package workflow

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Workflow is one parsed workflow definition.
type Workflow struct {
	Name        string
	Description string          // optional, frontmatter-supplied; for body description use Parsed.Description
	Body        string          // the markdown body shown to the agent on workflow_start
	Tags        []string        // from frontmatter `tags: [a, b, c]`
	Parsed      *ParsedWorkflow // body sections (description / steps / rules / appendix / qna)
}

// Load reads a workflow .md file. Frontmatter is parsed with a tiny
// hand-rolled parser (only handles `key: value` lines — no nested yaml).
// If frontmatter is absent the entire file is treated as body and
// Name defaults to the filename (without .md).
func Load(path string) (*Workflow, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return Parse(filepath.Base(path), data)
}

// Parse the bytes for a workflow. `defaultName` is used when frontmatter
// has no `name:` key — typically the file name minus `.md`.
func Parse(defaultName string, data []byte) (*Workflow, error) {
	w := &Workflow{Name: stripMDExt(defaultName)}

	rest := data
	// Frontmatter starts with --- on first line.
	if bytes.HasPrefix(data, []byte("---\n")) || bytes.HasPrefix(data, []byte("---\r\n")) {
		// Find the closing --- on its own line.
		end := bytes.Index(data[4:], []byte("\n---"))
		if end < 0 {
			return nil, errors.New("workflow: frontmatter opened with --- but no closing ---")
		}
		fmEnd := 4 + end    // position of \n before the closing ---
		fm := data[4:fmEnd] // frontmatter content (no surrounding ---)
		// Skip past closing ---\n (or ---\r\n).
		afterClose := fmEnd + len("\n---")
		// Skip optional trailing \r\n / \n.
		for afterClose < len(data) && (data[afterClose] == '\r' || data[afterClose] == '\n') {
			afterClose++
		}
		rest = data[afterClose:]
		if err := applyFrontmatter(w, fm); err != nil {
			return nil, err
		}
	}

	w.Body = strings.TrimSpace(string(rest))

	if w.Name == "" {
		return nil, errors.New("workflow: name is required (set via frontmatter `name:` or filename)")
	}
	// Parse body sections (description / procedure / rule / appendix / qna).
	// Tags from frontmatter flow through ParsedWorkflow.Tags so the tool
	// layer has one place to look.
	w.Parsed = ParseSections(w.Body, w.Tags)
	return w, nil
}

func applyFrontmatter(w *Workflow, fm []byte) error {
	for _, line := range strings.Split(string(fm), "\n") {
		line = strings.TrimRight(line, "\r")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			return fmt.Errorf("workflow frontmatter: bad line %q", line)
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		// Strip optional surrounding quotes.
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		switch k {
		case "name":
			if v != "" {
				w.Name = v
			}
		case "description":
			w.Description = v
		case "tags":
			w.Tags = parseInlineArray(v)
		default:
			// Unknown keys ignored — forward-compat for fields not yet
			// supported (e.g. scope_sessions list parsing). Phase 7+
			// extensions land here.
		}
	}
	return nil
}

// parseInlineArray parses `[a, b, c]` or `[]`. Anything else returns nil.
// Mirrors Meridian's tiny single-line array parser.
func parseInlineArray(s string) []string {
	if !strings.HasPrefix(s, "[") || !strings.HasSuffix(s, "]") {
		return nil
	}
	inner := strings.TrimSpace(s[1 : len(s)-1])
	if inner == "" {
		return nil
	}
	parts := strings.Split(inner, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		// Strip optional surrounding quotes
		if len(p) >= 2 && (p[0] == '"' || p[0] == '\'') && p[len(p)-1] == p[0] {
			p = p[1 : len(p)-1]
		}
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func stripMDExt(name string) string {
	if strings.HasSuffix(name, ".md") {
		return name[:len(name)-3]
	}
	return name
}
