package highlight

import (
	"bytes"
	"math/bits"
	"regexp/syntax"
)

// regexFilter holds conservative static prefilter hints derived from a compiled
// Go regexp's syntax AST. Every check is sound: if mayMatch returns false, the
// underlying regexp is guaranteed not to match the input bytes.
type regexFilter struct {
	hasMask      bool
	mask0        uint64 // required ASCII bytes 0..63 (at least one must appear)
	mask1        uint64 // required ASCII bytes 64..127 (at least one must appear)
	reqLit       []byte // required literal substring (must appear if non-empty)
	exactLit     []byte // if non-empty, regexp matches exact literal bytes only
	exactEOL     bool   // if true, regexp is solely "$" (end of line/text)
	hasEndAnchor bool   // if true, regexp contains $ or \z end-of-line/text anchor
}

type lineMask struct {
	m0      uint64
	m1      uint64
	isASCII bool
}

func computeLineMask(b []byte) lineMask {
	var m0, m1 uint64
	isASCII := true
	for _, c := range b {
		if c < 64 {
			m0 |= 1 << c
		} else if c < 128 {
			m1 |= 1 << (c - 64)
		} else {
			isASCII = false
		}
	}
	return lineMask{m0: m0, m1: m1, isASCII: isASCII}
}

func (f *regexFilter) mayMatch(b []byte, lm lineMask) bool {
	if f.hasMask && (lm.m0&f.mask0) == 0 && (lm.m1&f.mask1) == 0 {
		return false
	}
	if len(f.reqLit) > 1 && bytes.Index(b, f.reqLit) < 0 {
		return false
	}
	return true
}

func buildRegexFilter(expr string) regexFilter {
	re, err := syntax.Parse(expr, syntax.Perl)
	if err != nil {
		return regexFilter{}
	}
	// Check exact literal or exact EOL before Simplify.
	if exact := extractExactLiteral(re); len(exact) > 0 {
		f := regexFilter{exactLit: exact}
		if len(exact) > 1 {
			f.reqLit = exact
		}
		if m0, m1, ok := literalByteMask(exact); ok {
			f.hasMask = true
			f.mask0 = m0
			f.mask1 = m1
		}
		return f
	}
	if isExactEOL(re) {
		return regexFilter{exactEOL: true}
	}

	sim := re.Simplify()
	m0, m1, hasMask, reqLit := analyzeSyntax(sim)
	// Avoid redundant reqLit check if it's 1 ASCII byte already checked by mask.
	if len(reqLit) == 1 && reqLit[0] < 128 && hasMask {
		reqLit = nil
	}
	return regexFilter{
		hasMask:      hasMask,
		mask0:        m0,
		mask1:        m1,
		reqLit:       reqLit,
		hasEndAnchor: containsEndAnchor(re),
	}
}

func containsEndAnchor(re *syntax.Regexp) bool {
	if re.Op == syntax.OpEndLine || re.Op == syntax.OpEndText {
		return true
	}
	for _, sub := range re.Sub {
		if containsEndAnchor(sub) {
			return true
		}
	}
	return false
}

func extractExactLiteral(re *syntax.Regexp) []byte {
	for re.Op == syntax.OpCapture && len(re.Sub) == 1 {
		re = re.Sub[0]
	}
	if re.Op == syntax.OpLiteral && (re.Flags&syntax.FoldCase) == 0 && len(re.Rune) > 0 {
		return []byte(string(re.Rune))
	}
	return nil
}

func isExactEOL(re *syntax.Regexp) bool {
	for re.Op == syntax.OpCapture && len(re.Sub) == 1 {
		re = re.Sub[0]
	}
	return re.Op == syntax.OpEndText || re.Op == syntax.OpEndLine
}

func literalByteMask(b []byte) (uint64, uint64, bool) {
	// Prefer a non-alphanumeric ASCII punctuation byte as the most selective bit.
	best := byte(0)
	hasBest := false
	for _, c := range b {
		if c >= 128 {
			continue
		}
		if !hasBest {
			best = c
			hasBest = true
		} else if !isASCIIAlnum(c) && isASCIIAlnum(best) {
			best = c
		}
	}
	if !hasBest {
		return 0, 0, false
	}
	if best < 64 {
		return 1 << best, 0, true
	}
	return 0, 1 << (best - 64), true
}

func isASCIIAlnum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func maskPopcount(m0, m1 uint64) int {
	return bits.OnesCount64(m0) + bits.OnesCount64(m1)
}

func maskRank(m0, m1 uint64) int {
	pc := maskPopcount(m0, m1)
	if pc == 1 {
		// Strongly prefer single punctuation bytes over single letters/digits.
		var c byte
		if m0 != 0 {
			c = byte(bits.TrailingZeros64(m0))
		} else {
			c = byte(64 + bits.TrailingZeros64(m1))
		}
		if !isASCIIAlnum(c) && c != ' ' {
			return 0
		}
		return 1
	}
	return pc + 1
}

func analyzeSyntax(re *syntax.Regexp) (m0, m1 uint64, hasMask bool, reqLit []byte) {
	switch re.Op {
	case syntax.OpCapture:
		if len(re.Sub) == 1 {
			return analyzeSyntax(re.Sub[0])
		}
	case syntax.OpPlus:
		if len(re.Sub) == 1 {
			return analyzeSyntax(re.Sub[0])
		}
	case syntax.OpRepeat:
		if re.Min >= 1 && len(re.Sub) == 1 {
			return analyzeSyntax(re.Sub[0])
		}
	case syntax.OpLiteral:
		if len(re.Rune) == 0 {
			return 0, 0, false, nil
		}
		if (re.Flags & syntax.FoldCase) == 0 {
			b := []byte(string(re.Rune))
			bm0, bm1, ok := literalByteMask(b)
			return bm0, bm1, ok, b
		}
		// FoldCase: only accept ASCII runes that don't fold to non-ASCII (skip 'k','K','s','S').
		for _, r := range re.Rune {
			if r >= 128 || r == 'k' || r == 'K' || r == 's' || r == 'S' {
				continue
			}
			var cm0, cm1 uint64
			addASCIIRune(&cm0, &cm1, r)
			if r >= 'a' && r <= 'z' {
				addASCIIRune(&cm0, &cm1, r-'a'+'A')
			} else if r >= 'A' && r <= 'Z' {
				addASCIIRune(&cm0, &cm1, r-'A'+'a')
			}
			return cm0, cm1, true, nil
		}
	case syntax.OpCharClass:
		if len(re.Rune) == 0 {
			return 0, 0, false, nil
		}
		var cm0, cm1 uint64
		for i := 0; i+1 < len(re.Rune); i += 2 {
			lo, hi := re.Rune[i], re.Rune[i+1]
			if lo < 0 || hi >= 128 {
				return 0, 0, false, nil
			}
			for r := lo; r <= hi; r++ {
				addASCIIRune(&cm0, &cm1, r)
			}
		}
		if cm0 != 0 || cm1 != 0 {
			return cm0, cm1, true, nil
		}
	case syntax.OpConcat:
		bestRank := int(^uint(0) >> 1)
		// Also merge adjacent case-sensitive OpLiteral runs (e.g. from Simplify expanding `{3,}` into ` `` `).
		var litRun []byte
		flushLit := func() {
			if len(litRun) > len(reqLit) {
				cp := make([]byte, len(litRun))
				copy(cp, litRun)
				reqLit = cp
			}
			litRun = litRun[:0]
		}
		for _, sub := range re.Sub {
			if sub.Op == syntax.OpLiteral && (sub.Flags&syntax.FoldCase) == 0 && len(sub.Rune) > 0 {
				litRun = append(litRun, string(sub.Rune)...)
			} else {
				flushLit()
			}
			sm0, sm1, sok, slit := analyzeSyntax(sub)
			if len(slit) > len(reqLit) {
				reqLit = slit
			}
			if sok {
				r := maskRank(sm0, sm1)
				if !hasMask || r < bestRank {
					m0, m1, hasMask = sm0, sm1, true
					bestRank = r
				}
			}
		}
		flushLit()
		if len(reqLit) > 0 {
			bm0, bm1, ok := literalByteMask(reqLit)
			if ok && (!hasMask || maskRank(bm0, bm1) < bestRank) {
				m0, m1, hasMask = bm0, bm1, true
			}
		}
		return m0, m1, hasMask, reqLit
	case syntax.OpAlternate:
		if len(re.Sub) == 0 {
			return 0, 0, false, nil
		}
		var um0, um1 uint64
		for _, sub := range re.Sub {
			sm0, sm1, sok, _ := analyzeSyntax(sub)
			if !sok {
				return 0, 0, false, nil
			}
			um0 |= sm0
			um1 |= sm1
		}
		return um0, um1, true, nil
	}
	return 0, 0, false, nil
}

func addASCIIRune(m0, m1 *uint64, r rune) {
	if r < 64 {
		*m0 |= 1 << uint(r)
	} else if r < 128 {
		*m1 |= 1 << uint(r-64)
	}
}
