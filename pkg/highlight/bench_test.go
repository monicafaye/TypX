package highlight

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

type benchLineStates struct {
	lines  [][]byte
	states []State
}

func (b *benchLineStates) LineBytes(n int) []byte       { return b.lines[n] }
func (b *benchLineStates) LinesNum() int                { return len(b.lines) }
func (b *benchLineStates) State(lineN int) State        { return b.states[lineN] }
func (b *benchLineStates) SetState(lineN int, s State)  { b.states[lineN] = s }
func (b *benchLineStates) SetMatch(lineN int, m LineMatch) {}
func (b *benchLineStates) Lock()                        {}
func (b *benchLineStates) Unlock()                      {}

func loadTypstHighlighter(b *testing.B) *Highlighter {
	b.Helper()
	raw, err := os.ReadFile("../../runtime/syntax/typst.yaml")
	if err != nil {
		b.Fatalf("read typst.yaml: %v", err)
	}
	f, err := ParseFile(raw)
	if err != nil {
		b.Fatalf("ParseFile: %v", err)
	}
	def, err := ParseDef(f, nil)
	if err != nil {
		b.Fatalf("ParseDef: %v", err)
	}
	return NewHighlighter(def)
}

func makeTypstLines(n int) *benchLineStates {
	lines := make([][]byte, n)
	for i := 0; i < n; i++ {
		switch i % 6 {
		case 0:
			lines[i] = []byte(fmt.Sprintf("= Heading %d <sec-%d>", i, i))
		case 1:
			lines[i] = []byte("Consider $alpha + beta -> gamma_i^2 <= infinity$ in text.")
		case 2:
			lines[i] = []byte("#let x = (1 + 2) * 3 // comment with text")
		case 3:
			lines[i] = []byte("Normal paragraph prose with *bold*, _italic_, and @citation.")
		case 4:
			lines[i] = []byte("`inline raw $not math$` and https://typst.app/docs here.")
		case 5:
			lines[i] = []byte("The equation $sum_(i=0)^n x_i = bb(R)$ holds everywhere.")
		}
	}
	return &benchLineStates{
		lines:  lines,
		states: make([]State, n),
	}
}

func BenchmarkHighlightTypst5kLinesStatesAndMatches(b *testing.B) {
	hl := loadTypstHighlighter(b)
	ls := makeTypstLines(5000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hl.HighlightStates(ls)
		hl.HighlightMatches(ls, 0, ls.LinesNum()-1)
	}
}

func BenchmarkHighlightTypstSingleLineRehighlight(b *testing.B) {
	hl := loadTypstHighlighter(b)
	ls := makeTypstLines(1000)
	hl.HighlightStates(ls)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hl.ReHighlightStates(ls, 500)
		hl.HighlightMatches(ls, 500, 500)
	}
}

func BenchmarkHighlightStringLongLine(b *testing.B) {
	hl := loadTypstHighlighter(b)
	line := strings.Repeat("Consider $alpha + beta$ and #let x = 42 in *bold* text. ", 20)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = hl.HighlightString(line)
	}
}
