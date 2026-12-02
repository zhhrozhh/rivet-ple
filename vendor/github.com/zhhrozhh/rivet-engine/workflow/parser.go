package workflow

import (
	"regexp"
	"strings"
)

// ParsedWorkflow holds the structured sections extracted from a workflow .md
// body. Mirrors Meridian's ParsedWorkflow (minus composition: v1 does not
// implement `extends:` inheritance, so OverrideBlocks are absent and
// rootSteps is just "steps"). Section names match Meridian: description,
// procedure, appendix, rule, qna — case-insensitive on the ## header.
type ParsedWorkflow struct {
	Description string
	Steps       []ParsedStep
	Rules       []ParsedRule
	Appendix    string
	QnA         []ParsedQnA
	Tags        []string
}

// ParsedStep is one numbered step in the Procedure section.
type ParsedStep struct {
	ID    string // multi-level id like "0", "1.0", "1.1.2"
	Text  string // body text with markers stripped
	Final bool   // `[final]` marker present
	// Auto is non-nil when the step carries an `[auto]` marker: the host runs
	// it (tool call + branch) instead of the model. Auto.ParseError is set if
	// the auto body failed to parse.
	Auto *AutoSpec
	// Abstract intentionally omitted in v1 — composition deferred.
}

// ParsedRule is one `from -> to` transition extracted from the Rule section.
// Multiple transitions on a single line are split into separate rules.
type ParsedRule struct {
	From string
	To   string
}

// ParsedQnA is one row of the QnA table.
type ParsedQnA struct {
	Question string
	Answer   string
}

// stepIDPattern matches multi-level step ids like "0", "1.0", "1.1.2".
var (
	sectionHeaderRE = regexp.MustCompile(`(?m)^##\s+(.+)$`)
	stepIDRE        = `\d+(?:\.\d+)*`
	stepLineRE      = regexp.MustCompile(`^(` + stepIDRE + `)\.?\s*(.*)$`)
	leadingListRE   = regexp.MustCompile(`^\s*[-*]\s+`)
	markerRE        = regexp.MustCompile(`^\[(abstract|final|override|auto)\](.*)$`)
	ruleEdgeRE      = regexp.MustCompile(`(` + stepIDRE + `)\s*->\s*(` + stepIDRE + `)`)
)

// ParseSections walks the workflow body (post-frontmatter) and returns a
// ParsedWorkflow. Sections it doesn't recognize are ignored. Body without
// any `## Section` headers yields all-empty sections.
//
// `tags` is taken from the frontmatter (the caller already parsed it via
// applyFrontmatter in workflow.go). We pass it through so the ParsedWorkflow
// carries everything the tool layer needs in one place.
func ParseSections(body string, tags []string) *ParsedWorkflow {
	pw := &ParsedWorkflow{Tags: append([]string(nil), tags...)}

	sections := splitSections(body)
	pw.Description = strings.TrimSpace(strings.Join(sections["description"], "\n"))
	pw.Appendix = strings.TrimSpace(strings.Join(sections["appendix"], "\n"))
	pw.Steps = parseProcedureLines(sections["procedure"])
	pw.Rules = parseRuleLines(sections["rule"])
	pw.QnA = parseQnALines(sections["qna"])
	return pw
}

func splitSections(body string) map[string][]string {
	out := map[string][]string{}
	var cur string
	lines := strings.Split(body, "\n")
	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		m := sectionHeaderRE.FindStringSubmatch(line)
		if m != nil {
			cur = strings.ToLower(strings.TrimSpace(m[1]))
			if _, exists := out[cur]; !exists {
				out[cur] = nil
			}
			continue
		}
		if cur != "" {
			out[cur] = append(out[cur], line)
		}
	}
	return out
}

func parseProcedureLines(lines []string) []ParsedStep {
	var steps []ParsedStep
	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		s := parseStepLine(line)
		if s != nil {
			steps = append(steps, *s)
		} else if len(steps) > 0 && len(strings.TrimLeft(line, " \t")) < len(line) {
			steps[len(steps)-1].Text += "\n" + line
		}
	}
	return steps
}

// parseStepLine accepts shapes like:
//
//	`0. text`
//	`1.0 text`
//	`[final] 5. text`
//	`1.2 [final] xxx`
//	`- 3. text`     (markdown list bullet stripped)
//
// Returns nil for non-step lines (free prose, override markers, etc).
func parseStepLine(line string) *ParsedStep {
	work := leadingListRE.ReplaceAllString(line, "")
	work = strings.TrimSpace(work)
	if work == "" {
		return nil
	}
	final := false
	auto := false
	// Strip leading markers
	for {
		m := markerRE.FindStringSubmatch(work)
		if m == nil {
			break
		}
		tag := strings.ToLower(m[1])
		if tag == "override" {
			// Override markers are composition-time tokens; not steps.
			return nil
		}
		if tag == "final" {
			final = true
		}
		if tag == "auto" {
			auto = true
		}
		// "abstract" is parsed but ignored in v1 (composition deferred).
		work = strings.TrimSpace(m[2])
	}
	// Match leading id
	idm := stepLineRE.FindStringSubmatch(work)
	if idm == nil {
		return nil
	}
	id := idm[1]
	rest := strings.TrimSpace(idm[2])
	// Markers may also appear after the id
	for {
		m := markerRE.FindStringSubmatch(rest)
		if m == nil {
			break
		}
		tag := strings.ToLower(m[1])
		if tag == "override" {
			return nil
		}
		if tag == "final" {
			final = true
		}
		if tag == "auto" {
			auto = true
		}
		rest = strings.TrimSpace(m[2])
	}
	step := &ParsedStep{ID: id, Text: rest, Final: final}
	if auto {
		step.Auto = parseAutoSpec(rest)
	}
	return step
}

func parseRuleLines(lines []string) []ParsedRule {
	var rules []ParsedRule
	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		// Strip `#` comments
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		for _, m := range ruleEdgeRE.FindAllStringSubmatch(line, -1) {
			rules = append(rules, ParsedRule{From: m[1], To: m[2]})
		}
	}
	return rules
}

func parseQnALines(lines []string) []ParsedQnA {
	var entries []ParsedQnA
	headerSkipped := 0
	for _, raw := range lines {
		line := strings.TrimRight(raw, "\r")
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") {
			continue
		}
		if headerSkipped < 2 {
			// First two `|...|` lines are the table header + separator.
			headerSkipped++
			continue
		}
		// Split on `|`, trim, drop empties (leading/trailing | yields empty fields)
		raw := strings.Split(trimmed, "|")
		cells := make([]string, 0, len(raw))
		for _, c := range raw {
			c = strings.TrimSpace(c)
			if c != "" {
				cells = append(cells, c)
			}
		}
		if len(cells) >= 2 {
			entries = append(entries, ParsedQnA{Question: cells[0], Answer: cells[1]})
		}
	}
	return entries
}

// OutgoingFrom returns the set of step ids reachable from a given step
// per the Rules table. Order preserved (first-encountered first); duplicates
// removed.
func OutgoingFrom(rules []ParsedRule, from string) []string {
	seen := map[string]bool{}
	var out []string
	for _, r := range rules {
		if r.From != from {
			continue
		}
		if seen[r.To] {
			continue
		}
		seen[r.To] = true
		out = append(out, r.To)
	}
	return out
}

// StepByID returns the step with the matching id, or nil.
func StepByID(steps []ParsedStep, id string) *ParsedStep {
	for i := range steps {
		if steps[i].ID == id {
			return &steps[i]
		}
	}
	return nil
}
