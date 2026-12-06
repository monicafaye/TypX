package highlight

import (
	"bytes"
	"regexp"
	"runtime"
	"strings"
	"sync"
)

func sliceStartFast(slc []byte, index int, isASCII bool) []byte {
	if isASCII {
		if index >= len(slc) {
			return slc[len(slc):]
		}
		return slc[index:]
	}
	return sliceStart(slc, index)
}

func sliceEndFast(slc []byte, index int, isASCII bool) []byte {
	if isASCII {
		if index >= len(slc) {
			return slc
		}
		return slc[:index]
	}
	return sliceEnd(slc, index)
}

func sliceStart(slc []byte, index int) []byte {
	len := len(slc)
	i := 0
	totalSize := 0
	for totalSize < len {
		if i >= index {
			return slc[totalSize:]
		}

		_, _, size := DecodeCharacter(slc[totalSize:])
		totalSize += size
		i++
	}

	return slc[totalSize:]
}

func sliceEnd(slc []byte, index int) []byte {
	len := len(slc)
	i := 0
	totalSize := 0
	for totalSize < len {
		if i >= index {
			return slc[:totalSize]
		}

		_, _, size := DecodeCharacter(slc[totalSize:])
		totalSize += size
		i++
	}

	return slc[:totalSize]
}

// RunePos returns the rune index of a given byte index
// This could cause problems if the byte index is between code points
func runePos(p int, str []byte) int {
	if p < 0 {
		return 0
	}
	if p >= len(str) {
		return CharacterCount(str)
	}
	return CharacterCount(str[:p])
}

// A State represents the region at the end of a line
type State *region

// LineStates is an interface for a buffer-like object which can also store the states and matches for every line
type LineStates interface {
	LineBytes(n int) []byte
	LinesNum() int
	State(lineN int) State
	SetState(lineN int, s State)
	SetMatch(lineN int, m LineMatch)
	Lock()
	Unlock()
}

// A Highlighter contains the information needed to highlight a string
type Highlighter struct {
	mu             sync.Mutex
	lastRegion     *region
	Def            *Def
	fullHighlights []Group
}

func (h *Highlighter) scratchGroups(n int) []Group {
	if cap(h.fullHighlights) < n {
		h.fullHighlights = make([]Group, n)
	}
	buf := h.fullHighlights[:n]
	return buf
}

// NewHighlighter returns a new highlighter from the given syntax definition
func NewHighlighter(def *Def) *Highlighter {
	h := new(Highlighter)
	h.Def = def
	return h
}

// LineMatch represents the syntax highlighting matches for one line. Each index where the coloring is changed is marked with that
// color's group (represented as one byte)
type LineMatch map[int]Group

func findIndexFast(regex *regexp.Regexp, filter *regexFilter, skip *regexp.Regexp, skipFilter *regexFilter, str []byte, lm lineMask, lineLen int) (int, int, bool) {
	if filter.exactEOL && skip == nil {
		return lineLen, lineLen, true
	}

	skipActive := skip != nil && skipFilter.mayMatch(str, lm)
	if !skipActive {
		if !filter.mayMatch(str, lm) {
			return 0, 0, false
		}
		if len(filter.exactLit) > 0 {
			var idx int
			if len(filter.exactLit) == 1 {
				idx = bytes.IndexByte(str, filter.exactLit[0])
			} else {
				idx = bytes.Index(str, filter.exactLit)
			}
			if idx < 0 {
				return 0, 0, false
			}
			end := idx + len(filter.exactLit)
			if lm.isASCII {
				return idx, end, true
			}
			return runePos(idx, str), runePos(end, str), true
		}
		if filter.exactEOL {
			return lineLen, lineLen, true
		}
		match := regex.FindIndex(str)
		if match == nil {
			return 0, 0, false
		}
		if lm.isASCII {
			return match[0], match[1], true
		}
		return runePos(match[0], str), runePos(match[1], str), true
	}

	strbytes := skip.ReplaceAllFunc(str, func(match []byte) []byte {
		return make([]byte, CharacterCount(match))
	})
	match := regex.FindIndex(strbytes)
	if match == nil {
		return 0, 0, false
	}
	if lm.isASCII {
		return match[0], match[1], true
	}
	return runePos(match[0], str), runePos(match[1], str), true
}

func findAllIndexFast(regex *regexp.Regexp, filter *regexFilter, str []byte, lm lineMask) [][]int {
	if !filter.mayMatch(str, lm) {
		return nil
	}
	matches := regex.FindAllIndex(str, -1)
	if len(matches) == 0 || lm.isASCII {
		return matches
	}
	// Convert byte offsets to character indices in a single monotonic pass O(L).
	prevByte := 0
	prevChar := 0
	for i, m := range matches {
		b0, b1 := m[0], m[1]
		if b0 > prevByte {
			prevChar += CharacterCount(str[prevByte:b0])
			prevByte = b0
		}
		c0 := prevChar
		if b1 > prevByte {
			prevChar += CharacterCount(str[prevByte:b1])
			prevByte = b1
		}
		matches[i][0] = c0
		matches[i][1] = prevChar
	}
	return matches
}

func (h *Highlighter) highlightRegion(highlights LineMatch, start int, canMatchEnd bool, lineNum int, line []byte, curRegion *region, statesOnly bool, lm lineMask) LineMatch {
	var lineLen int
	if lm.isASCII {
		lineLen = len(line)
	} else {
		lineLen = CharacterCount(line)
	}
	if start == 0 {
		if !statesOnly {
			if _, ok := highlights[0]; !ok {
				highlights[0] = curRegion.group
			}
		}
	}

	var firstRegion *region
	firstStart, firstEnd := lineLen, 0
	searchNesting := true
	endStart, endEnd, hasEnd := findIndexFast(curRegion.end, &curRegion.endFilter, curRegion.skip, &curRegion.skipFilter, line, lm, lineLen)
	if hasEnd {
		if start == endStart {
			searchNesting = false
		} else {
			firstStart, firstEnd = endStart, endEnd
		}
	}
	if searchNesting {
		for _, r := range curRegion.rules.regions {
			ls, le, ok := findIndexFast(r.start, &r.startFilter, r.skip, &r.skipFilter, line, lm, lineLen)
			if ok && ls < firstStart {
				firstStart, firstEnd = ls, le
				firstRegion = r
			}
		}
	}
	if firstRegion != nil && firstStart != lineLen {
		if !statesOnly {
			highlights[start+firstStart] = firstRegion.limitGroup
		}
		rest := sliceStartFast(line, firstEnd, lm.isASCII)
		restMask := computeLineMask(rest)
		h.highlightEmptyRegion(highlights, start+firstEnd, canMatchEnd, lineNum, rest, statesOnly, restMask)
		h.highlightRegion(highlights, start+firstEnd, canMatchEnd, lineNum, rest, firstRegion, statesOnly, restMask)
		return highlights
	}

	if !statesOnly {
		fillLen := lineLen
		patLine := line
		patMask := lm
		if hasEnd {
			fillLen = endStart
			if fillLen > lineLen {
				fillLen = lineLen
			}
			patLine = sliceEndFast(line, endEnd, lm.isASCII)
			patMask = computeLineMask(patLine)
		}
		fullHighlights := h.scratchGroups(fillLen)
		for i := 0; i < fillLen; i++ {
			fullHighlights[i] = curRegion.group
		}

		if searchNesting && fillLen > 0 {
			for _, p := range curRegion.rules.patterns {
				if curRegion.group == curRegion.limitGroup || p.group == curRegion.limitGroup {
					searchLine, searchMask := patLine, patMask
					if hasEnd && p.filter.hasEndAnchor {
						searchLine, searchMask = line, lm
					}
					matches := findAllIndexFast(p.regex, &p.filter, searchLine, searchMask)
					for _, m := range matches {
						if !hasEnd || m[0] < endStart {
							hi := m[1]
							if hi > fillLen {
								hi = fillLen
							}
							for i := m[0]; i < hi; i++ {
								fullHighlights[i] = p.group
							}
						}
					}
				}
			}
		}
		for i, g := range fullHighlights {
			if i == 0 || g != fullHighlights[i-1] {
				highlights[start+i] = g
			}
		}
	}

	if hasEnd {
		if !statesOnly {
			highlights[start+endStart] = curRegion.limitGroup
		}
		rest := sliceStartFast(line, endEnd, lm.isASCII)
		restMask := computeLineMask(rest)
		if curRegion.parent == nil {
			if !statesOnly {
				highlights[start+endEnd] = 0
			}
			h.highlightEmptyRegion(highlights, start+endEnd, canMatchEnd, lineNum, rest, statesOnly, restMask)
			return highlights
		}
		if !statesOnly {
			highlights[start+endEnd] = curRegion.parent.group
		}
		h.highlightRegion(highlights, start+endEnd, canMatchEnd, lineNum, rest, curRegion.parent, statesOnly, restMask)
		return highlights
	}

	if canMatchEnd {
		h.lastRegion = curRegion
	}

	return highlights
}

func (h *Highlighter) highlightEmptyRegion(highlights LineMatch, start int, canMatchEnd bool, lineNum int, line []byte, statesOnly bool, lm lineMask) LineMatch {
	var lineLen int
	if lm.isASCII {
		lineLen = len(line)
	} else {
		lineLen = CharacterCount(line)
	}
	if lineLen == 0 {
		if canMatchEnd {
			h.lastRegion = nil
		}
		return highlights
	}

	var firstRegion *region
	firstStart, firstEnd := lineLen, 0
	for _, r := range h.Def.rules.regions {
		ls, le, ok := findIndexFast(r.start, &r.startFilter, r.skip, &r.skipFilter, line, lm, lineLen)
		if ok && ls < firstStart {
			firstStart, firstEnd = ls, le
			firstRegion = r
		}
	}
	if firstRegion != nil && firstStart != lineLen {
		if !statesOnly {
			highlights[start+firstStart] = firstRegion.limitGroup
		}
		prefix := sliceEndFast(line, firstStart, lm.isASCII)
		rest := sliceStartFast(line, firstEnd, lm.isASCII)
		h.highlightEmptyRegion(highlights, start, false, lineNum, prefix, statesOnly, computeLineMask(prefix))
		h.highlightRegion(highlights, start+firstEnd, canMatchEnd, lineNum, rest, firstRegion, statesOnly, computeLineMask(rest))
		return highlights
	}

	if statesOnly {
		if canMatchEnd {
			h.lastRegion = nil
		}

		return highlights
	}

	fullHighlights := h.scratchGroups(lineLen)
	clear(fullHighlights)
	for _, p := range h.Def.rules.patterns {
		matches := findAllIndexFast(p.regex, &p.filter, line, lm)
		for _, m := range matches {
			for i := m[0]; i < m[1]; i++ {
				fullHighlights[i] = p.group
			}
		}
	}
	for i, g := range fullHighlights {
		if i == 0 || g != fullHighlights[i-1] {
			highlights[start+i] = g
		}
	}

	if canMatchEnd {
		h.lastRegion = nil
	}

	return highlights
}

// HighlightString syntax highlights a string
// Use this function for simple syntax highlighting and use the other functions for
// more advanced syntax highlighting. They are optimized for quick rehighlighting of the same
// text with minor changes made
func (h *Highlighter) HighlightString(input string) []LineMatch {
	lines := strings.Split(input, "\n")
	lineMatches := make([]LineMatch, 0, len(lines))

	for i := 0; i < len(lines); i++ {
		line := []byte(lines[i])
		lm := computeLineMask(line)
		highlights := make(LineMatch)

		if i == 0 || h.lastRegion == nil {
			lineMatches = append(lineMatches, h.highlightEmptyRegion(highlights, 0, true, i, line, false, lm))
		} else {
			lineMatches = append(lineMatches, h.highlightRegion(highlights, 0, true, i, line, h.lastRegion, false, lm))
		}
	}

	return lineMatches
}

// HighlightStates correctly sets all states for the buffer
func (h *Highlighter) HighlightStates(input LineStates) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for i := 0; ; i++ {
		input.Lock()
		if i >= input.LinesNum() {
			input.Unlock()
			break
		}

		line := input.LineBytes(i)
		lm := computeLineMask(line)

		if i == 0 || h.lastRegion == nil {
			h.highlightEmptyRegion(nil, 0, true, i, line, true, lm)
		} else {
			h.highlightRegion(nil, 0, true, i, line, h.lastRegion, true, lm)
		}

		curState := h.lastRegion

		input.SetState(i, curState)
		input.Unlock()
	}
}

// HighlightMatches sets the matches for each line from startline to endline
// It sets all other matches in the buffer to nil to conserve memory
// This assumes that all the states are set correctly
func (h *Highlighter) HighlightMatches(input LineStates, startline, endline int) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if endline < startline {
		return
	}
	count := endline - startline + 1
	workers := runtime.GOMAXPROCS(0)
	if count < 128 || workers <= 1 {
		for i := startline; i <= endline; i++ {
			input.Lock()
			if i >= input.LinesNum() {
				input.Unlock()
				break
			}

			line := input.LineBytes(i)
			lm := computeLineMask(line)
			highlights := make(LineMatch)

			var match LineMatch
			if i == 0 || input.State(i-1) == nil {
				match = h.highlightEmptyRegion(highlights, 0, true, i, line, false, lm)
			} else {
				match = h.highlightRegion(highlights, 0, true, i, line, input.State(i-1), false, lm)
			}

			input.SetMatch(i, match)
			input.Unlock()
		}
		return
	}

	// Parallel batched highlighting for large ranges (e.g. initial file load).
	// Snapshot line bytes and entering states under lock so workers never race
	// with concurrent buffer edits on the main goroutine.
	const batchSize = 512
	type lineJob struct {
		lineNum   int
		prevState State
		startOff  int
		endOff    int
	}
	jobs := make([]lineJob, 0, batchSize)
	matches := make([]LineMatch, 0, batchSize)
	var arena []byte

	for batchStart := startline; batchStart <= endline; batchStart += batchSize {
		batchEnd := batchStart + batchSize - 1
		if batchEnd > endline {
			batchEnd = endline
		}
		jobs = jobs[:0]
		arena = arena[:0]

		input.Lock()
		nLines := input.LinesNum()
		if batchEnd >= nLines {
			batchEnd = nLines - 1
		}
		for i := batchStart; i <= batchEnd; i++ {
			lb := input.LineBytes(i)
			sOff := len(arena)
			arena = append(arena, lb...)
			var prev State
			if i > 0 {
				prev = input.State(i - 1)
			}
			jobs = append(jobs, lineJob{
				lineNum:   i,
				prevState: prev,
				startOff:  sOff,
				endOff:    len(arena),
			})
		}
		input.Unlock()

		nJobs := len(jobs)
		if nJobs == 0 {
			break
		}
		if cap(matches) < nJobs {
			matches = make([]LineMatch, nJobs)
		} else {
			matches = matches[:nJobs]
		}

		nWorkers := workers
		if nWorkers > nJobs/32 {
			nWorkers = nJobs / 32
		}
		if nWorkers < 1 {
			nWorkers = 1
		}

		var wg sync.WaitGroup
		chunk := (nJobs + nWorkers - 1) / nWorkers
		for w := 0; w < nWorkers; w++ {
			lo := w * chunk
			if lo >= nJobs {
				break
			}
			hi := lo + chunk
			if hi > nJobs {
				hi = nJobs
			}
			wg.Add(1)
			go func(lo, hi int) {
				defer wg.Done()
				wh := Highlighter{Def: h.Def}
				for idx := lo; idx < hi; idx++ {
					j := jobs[idx]
					line := arena[j.startOff:j.endOff]
					lm := computeLineMask(line)
					hl := make(LineMatch)
					if j.lineNum == 0 || j.prevState == nil {
						matches[idx] = wh.highlightEmptyRegion(hl, 0, true, j.lineNum, line, false, lm)
					} else {
						matches[idx] = wh.highlightRegion(hl, 0, true, j.lineNum, line, j.prevState, false, lm)
					}
				}
			}(lo, hi)
		}
		wg.Wait()

		input.Lock()
		nLines = input.LinesNum()
		for idx, j := range jobs {
			if j.lineNum < nLines {
				input.SetMatch(j.lineNum, matches[idx])
			}
		}
		input.Unlock()

		if batchEnd >= nLines-1 {
			break
		}
	}
}

// ReHighlightStates will scan down from `startline` and set the appropriate end of line state
// for each line until it comes across a line whose state does not change
// returns the number of the final line
func (h *Highlighter) ReHighlightStates(input LineStates, startline int) int {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.lastRegion = nil
	if startline > 0 {
		input.Lock()
		if startline-1 < input.LinesNum() {
			h.lastRegion = input.State(startline - 1)
		}
		input.Unlock()
	}
	for i := startline; ; i++ {
		input.Lock()
		if i >= input.LinesNum() {
			input.Unlock()
			break
		}

		line := input.LineBytes(i)
		lm := computeLineMask(line)

		if i == 0 || h.lastRegion == nil {
			h.highlightEmptyRegion(nil, 0, true, i, line, true, lm)
		} else {
			h.highlightRegion(nil, 0, true, i, line, h.lastRegion, true, lm)
		}
		curState := h.lastRegion
		lastState := input.State(i)

		input.SetState(i, curState)
		input.Unlock()

		if curState == lastState {
			return i
		}
	}

	input.Lock()
	last := input.LinesNum() - 1
	input.Unlock()
	return last
}

// ReHighlightLine will rehighlight the state and match for a single line
func (h *Highlighter) ReHighlightLine(input LineStates, lineN int) {
	h.mu.Lock()
	defer h.mu.Unlock()

	input.Lock()
	defer input.Unlock()

	line := input.LineBytes(lineN)
	lm := computeLineMask(line)
	highlights := make(LineMatch)

	h.lastRegion = nil
	if lineN > 0 {
		h.lastRegion = input.State(lineN - 1)
	}

	var match LineMatch
	if lineN == 0 || h.lastRegion == nil {
		match = h.highlightEmptyRegion(highlights, 0, true, lineN, line, false, lm)
	} else {
		match = h.highlightRegion(highlights, 0, true, lineN, line, h.lastRegion, false, lm)
	}
	curState := h.lastRegion

	input.SetMatch(lineN, match)
	input.SetState(lineN, curState)
}
