package highlight

import (
	"os"
	"reflect"
	"testing"
)

func clearFilters(ru *rules) {
	if ru == nil {
		return
	}
	for _, p := range ru.patterns {
		p.filter = regexFilter{}
	}
	for _, r := range ru.regions {
		r.startFilter = regexFilter{}
		r.endFilter = regexFilter{}
		r.skipFilter = regexFilter{}
		clearFilters(r.rules)
	}
}

func TestPrefilterMatchesUnfilteredTypstOutput(t *testing.T) {
	raw, err := os.ReadFile("../../runtime/syntax/typst.yaml")
	if err != nil {
		t.Fatalf("read typst.yaml: %v", err)
	}
	f, err := ParseFile(raw)
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	defFast, err := ParseDef(f, nil)
	if err != nil {
		t.Fatalf("ParseDef fast: %v", err)
	}
	defSlow, err := ParseDef(f, nil)
	if err != nil {
		t.Fatalf("ParseDef slow: %v", err)
	}
	clearFilters(defSlow.rules)

	corpus := `= Heading 1 <sec-intro>
== Subsection with *bold*, _italic_, and @ref2024
Consider $alpha + beta -> gamma_i^2 <= infinity$ and $frac(1, 2) + "str \"quote\""$.
#let x = 0xff + 12.5pt // TODO: check URL https://typst.app/docs
/* block comment
   TODO: multiline
*/
` + "```typst\n#let raw = $not_math$\n```" + `
- list item with escaped \$ and \* and <label-1>
Unicode cafe` + "\u0301" + ` and $x_1 + y_2$ plus [a] else [b]
`

	hlFast := NewHighlighter(defFast)
	hlSlow := NewHighlighter(defSlow)
	got := hlFast.HighlightString(corpus)
	want := hlSlow.HighlightString(corpus)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("prefiltered HighlightString mismatch:\ngot:  %#v\nwant: %#v", got, want)
	}

	// Verify parallel HighlightMatches produces identical output to sequential.
	lsFast := makeTypstLines(600)
	lsSlow := makeTypstLines(600)
	fastMatches := make([]LineMatch, 600)
	slowMatches := make([]LineMatch, 600)

	hlFast.HighlightStates(lsFast)
	hlSlow.HighlightStates(lsSlow)
	for i := 0; i < 600; i++ {
		if lsFast.states[i] != nil && lsSlow.states[i] == nil || lsFast.states[i] == nil && lsSlow.states[i] != nil {
			t.Fatalf("state mismatch at line %d", i)
		}
	}

	hlFast.HighlightMatches(&matchRecorder{benchLineStates: lsFast, matches: fastMatches}, 0, 599)
	for i := 0; i < 600; i++ {
		hlSlow.HighlightMatches(&matchRecorder{benchLineStates: lsSlow, matches: slowMatches}, i, i)
	}
	for i := 0; i < 600; i++ {
		if !reflect.DeepEqual(fastMatches[i], slowMatches[i]) {
			t.Fatalf("parallel match mismatch at line %d:\ngot:  %#v\nwant: %#v", i, fastMatches[i], slowMatches[i])
		}
	}
}

type matchRecorder struct {
	*benchLineStates
	matches []LineMatch
}

func (m *matchRecorder) SetMatch(lineN int, lm LineMatch) {
	m.matches[lineN] = lm
}
