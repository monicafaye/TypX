package features

import (
	"fmt"
	"strings"
	"testing"

	"github.com/monicafaye/TypX/internal/action"
	"github.com/monicafaye/TypX/internal/buffer"
	"github.com/monicafaye/TypX/internal/config"
	ulua "github.com/monicafaye/TypX/internal/lua"
	"github.com/monicafaye/TypX/internal/screen"
	"github.com/monicafaye/TypX/internal/typst/conceal"
	"github.com/monicafaye/TypX/internal/typst/shortcuts"
	lua "github.com/yuin/gopher-lua"
)

func initBenchEnv(b *testing.B) {
	b.Helper()
	if ulua.L == nil {
		ulua.L = lua.NewState()
	}
	config.ConfigDir = b.TempDir()
	config.InitRuntimeFiles(false)
	_ = config.InitGlobalSettings()
	config.GlobalSettings["backup"] = false
	config.GlobalSettings["fastdirty"] = true
	if screen.Screen == nil {
		sim, err := screen.InitSimScreen()
		if err != nil {
			b.Fatal(err)
		}
		sim.SetSize(80, 24)
	}
	Init()
	action.InitBindings()
	action.InitCommands()
	action.InitGlobals()
	buffer.SetMessager(action.InfoBar)
}

func makeLargeTypstDoc(lines int) string {
	var sb strings.Builder
	sb.Grow(lines * 64)
	for i := 0; i < lines; i++ {
		switch i % 6 {
		case 0:
			fmt.Fprintf(&sb, "= Section %d <sec-%d>\n", i, i)
		case 1:
			sb.WriteString("Consider $alpha + beta -> gamma_i^2 <= infinity$ in text.\n")
		case 2:
			sb.WriteString("#let x = (1 + 2) * 3 // comment with text\n")
		case 3:
			sb.WriteString("Normal paragraph prose with words -- em-dash --- and ellipsis...\n")
		case 4:
			sb.WriteString("`inline raw $not math$` and regular text here.\n")
		case 5:
			sb.WriteString("The equation $sum_(i=0)^n x_i = bb(R)$ holds everywhere.\n")
		}
	}
	return sb.String()
}

func BenchmarkKeystroke20kLinesEditStatusConceal(b *testing.B) {
	initBenchEnv(b)
	doc := makeLargeTypstDoc(20000)
	buf := buffer.NewBufferFromString(doc, "large.typ", buffer.BTDefault)
	buf.Settings["filetype"] = "typst"
	buf.Settings["syntax"] = false
	defer buf.Close()

	targetLine := buf.LinesNum() - 2
	c := buf.GetActiveCursor()
	c.GotoLoc(buffer.Loc{X: 10, Y: targetLine})
	buffer.FlushObservers()

	cc := conceal.NewBufferCache()
	// Warm initial caches.
	_ = modeStatusInfo(buf)
	_ = wordCountStatusInfo(buf)
	for ln := targetLine - 20; ln <= targetLine; ln++ {
		_ = cc.LineView(buf.SharedBuffer, buf.Version(), buf, ln, nil)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		loc := buffer.Loc{X: 10, Y: targetLine}
		if i%2 == 0 {
			buf.Insert(loc, "a")
		} else {
			buf.Remove(loc, buffer.Loc{X: 11, Y: targetLine})
		}
		buffer.FlushObservers()
		_ = modeStatusInfo(buf)
		_ = wordCountStatusInfo(buf)
		for ln := targetLine - 20; ln <= targetLine; ln++ {
			_ = cc.LineView(buf.SharedBuffer, buf.Version(), buf, ln, nil)
		}
	}
}

func BenchmarkWordCountAfterSingleEdit20kLines(b *testing.B) {
	initBenchEnv(b)
	doc := makeLargeTypstDoc(20000)
	buf := buffer.NewBufferFromString(doc, "words.typ", buffer.BTDefault)
	buf.Settings["filetype"] = "typst"
	buf.Settings["syntax"] = false
	defer buf.Close()

	targetLine := buf.LinesNum() - 2
	buffer.FlushObservers()
	_ = wordCountStatusInfo(buf)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		loc := buffer.Loc{X: 10, Y: targetLine}
		if i%2 == 0 {
			buf.Insert(loc, "x")
		} else {
			buf.Remove(loc, buffer.Loc{X: 11, Y: targetLine})
		}
		buffer.FlushObservers()
		_ = wordCountStatusInfo(buf)
	}
}

func BenchmarkModeStatusAfterSingleEdit20kLines(b *testing.B) {
	initBenchEnv(b)
	doc := makeLargeTypstDoc(20000)
	buf := buffer.NewBufferFromString(doc, "mode.typ", buffer.BTDefault)
	buf.Settings["filetype"] = "typst"
	buf.Settings["syntax"] = false
	defer buf.Close()

	targetLine := buf.LinesNum() - 2
	buf.GetActiveCursor().GotoLoc(buffer.Loc{X: 15, Y: targetLine})
	buffer.FlushObservers()
	_ = modeStatusInfo(buf)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		loc := buffer.Loc{X: 10, Y: targetLine}
		if i%2 == 0 {
			buf.Insert(loc, "x")
		} else {
			buf.Remove(loc, buffer.Loc{X: 11, Y: targetLine})
		}
		buffer.FlushObservers()
		_ = modeStatusInfo(buf)
	}
}

func BenchmarkSmartPairRune20kLines(b *testing.B) {
	initBenchEnv(b)
	doc := makeLargeTypstDoc(20000)
	buf := buffer.NewBufferFromString(doc, "pairs.typ", buffer.BTDefault)
	buf.Settings["filetype"] = "typst"
	buf.Settings["syntax"] = false
	defer buf.Close()

	bp := &action.BufPane{Buf: buf, Cursor: buf.GetActiveCursor()}
	targetLine := buf.LinesNum() - 2
	bp.Cursor.GotoLoc(buffer.Loc{X: 10, Y: targetLine})
	buffer.FlushObservers()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bp.Cursor.GotoLoc(buffer.Loc{X: 10, Y: targetLine})
		_ = shortcuts.HandleTypstRune(bp, '(')
		// Clean up inserted "()"
		buf.Remove(buffer.Loc{X: 10, Y: targetLine}, buffer.Loc{X: 12, Y: targetLine})
		buffer.FlushObservers()
	}
}
