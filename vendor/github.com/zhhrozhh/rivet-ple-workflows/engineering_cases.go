package pleworkflows

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"

	engine "github.com/zhhrozhh/rivet-engine"
)

//go:embed engineering_cases.json
var engineeringCases []byte

var caseTool = engine.Tool{Name: "find_engineering_cases", Description: "Search small independently solved cases by engineering terms, e.g. beam reaction sign or spacing. Inspect assumptions, expected values and a discriminating mutation before adapting one to a checker.", Schema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"}},"required":["query"]}`)}

func findEngineeringCases(args json.RawMessage) (json.RawMessage, error) {
	var q struct{ Query string }
	if json.Unmarshal(args, &q) != nil || strings.TrimSpace(q.Query) == "" {
		return nil, fmt.Errorf("provide engineering search terms")
	}
	var catalog []json.RawMessage
	if err := json.Unmarshal(engineeringCases, &catalog); err != nil {
		return nil, err
	}
	type hit struct {
		score int
		data  json.RawMessage
	}
	var hits []hit
	terms := strings.FieldsFunc(strings.ToLower(q.Query), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, entry := range catalog {
		var c struct {
			ID   string
			Tags []string
		}
		if err := json.Unmarshal(entry, &c); err != nil {
			return nil, err
		}
		tokens := map[string]bool{}
		for _, s := range append(c.Tags, c.ID) {
			for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
				tokens[w] = true
			}
		}
		score := 0
		for _, term := range terms {
			if tokens[term] {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, hit{score, entry})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	result := []json.RawMessage{}
	for i, h := range hits {
		if i == 3 {
			break
		}
		result = append(result, h.data)
	}
	return json.Marshal(result)
}
