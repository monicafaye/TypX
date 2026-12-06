package outline

import (
	"fmt"
	"testing"

	"github.com/monicafaye/TypX/internal/typst"
)

func makeOutlineBenchDoc(n int) typst.SliceSource {
	lines := make([][]byte, n)
	for i := 0; i < n; i++ {
		switch i % 20 {
		case 0:
			lines[i] = []byte(fmt.Sprintf("= Section %d <sec-%d>", i/20, i/20))
		case 5:
			lines[i] = []byte(fmt.Sprintf("== Subsection %d.%d", i/20, i%20))
		case 10:
			lines[i] = []byte(`#figure(image("fig.png"), caption: [Sample caption]) <fig-1>`)
		default:
			lines[i] = []byte("Normal paragraph prose with $alpha + beta$ and #emph[emphasis] text.")
		}
	}
	return typst.SliceSource(lines)
}

func BenchmarkOutlineParse20kLines(b *testing.B) {
	src := makeOutlineBenchDoc(20000)
	opts := ParseOptions{IncludeLabels: true}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		items := Parse(src, opts)
		if len(items) == 0 {
			b.Fatal("expected items")
		}
	}
}

func BenchmarkOutlineIncrementalUpdate20kLines(b *testing.B) {
	src := makeOutlineBenchDoc(20000)
	opts := ParseOptions{IncludeLabels: true}
	p := NewIncrementalParser()
	_ = p.Update(src, 0, opts)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = p.Update(src, 19995, opts)
	}
}
