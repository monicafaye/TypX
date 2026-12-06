package preview

import (
	"image"
	"math"
	"runtime"
	"strconv"
	"sync"
)

// Palette layout (248 colors):
//   0..215: 6x6x6 RGB color cube
//   216..247: 32-step neutral grayscale ramp for crisp anti-aliased text & math.
const (
	paletteSize = 248
	grayBase    = 216
	graySteps   = 32
)

var (
	paletteRGB  [paletteSize][3]uint8
	paletteSpec [paletteSize][]byte

	grayQuantLUT [256]uint8
	cubeRLUT     [256]uint8
	cubeGLUT     [256]uint8
	cubeBLUT     [256]uint8

	invertLUTR [256]uint8
	invertLUTG [256]uint8
	invertLUTB [256]uint8

	scaleTmpPool sync.Pool
)

func init() {
	idx := 0
	for r := 0; r < 6; r++ {
		for g := 0; g < 6; g++ {
			for b := 0; b < 6; b++ {
				paletteRGB[idx] = [3]uint8{
					uint8((r * 255) / 5),
					uint8((g * 255) / 5),
					uint8((b * 255) / 5),
				}
				idx++
			}
		}
	}
	for i := 0; i < graySteps; i++ {
		v := uint8((i * 255) / (graySteps - 1))
		paletteRGB[grayBase+i] = [3]uint8{v, v, v}
	}
	for i := 0; i < paletteSize; i++ {
		rgb := paletteRGB[i]
		b := make([]byte, 0, 20)
		b = append(b, '#')
		b = strconv.AppendInt(b, int64(i), 10)
		b = append(b, ";2;"...)
		b = strconv.AppendInt(b, int64((int(rgb[0])*100+127)/255), 10)
		b = append(b, ';')
		b = strconv.AppendInt(b, int64((int(rgb[1])*100+127)/255), 10)
		b = append(b, ';')
		b = strconv.AppendInt(b, int64((int(rgb[2])*100+127)/255), 10)
		paletteSpec[i] = b
	}
	for v := 0; v < 256; v++ {
		grayQuantLUT[v] = uint8(grayBase + (v*(graySteps-1)+127)/255)
		bi := uint8((v*5 + 127) / 255)
		cubeBLUT[v] = bi
		cubeGLUT[v] = bi * 6
		cubeRLUT[v] = bi * 36
		// Soft dark-theme paper inversion: white -> #1b1e28, black -> #e6edf3
		invertLUTR[v] = uint8(27 + ((255-v)*203)/255)
		invertLUTG[v] = uint8(30 + ((255-v)*207)/255)
		invertLUTB[v] = uint8(40 + ((255-v)*203)/255)
	}
}

func quantizePixel(r, g, b uint8) uint8 {
	minC, maxC := r, r
	if g < minC {
		minC = g
	}
	if b < minC {
		minC = b
	}
	if g > maxC {
		maxC = g
	}
	if b > maxC {
		maxC = b
	}
	if maxC-minC <= 14 {
		luma := (77*int(r) + 150*int(g) + 29*int(b)) >> 8
		return grayQuantLUT[luma]
	}
	return cubeRLUT[r] + cubeGLUT[g] + cubeBLUT[b]
}

// EncodeSixel encodes an RGBA image into a compact, RLE-compressed Sixel DCS sequence.
func EncodeSixel(img *image.RGBA) []byte {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}

	indices := make([]uint8, w*h)
	var used [paletteSize]bool

	pix := img.Pix
	stride := img.Stride
	baseOff := img.PixOffset(b.Min.X, b.Min.Y)
	workers := runtime.GOMAXPROCS(0)
	if w*h < 32768 || workers < 1 {
		workers = 1
	}

	if workers == 1 || h < 24 {
		for y := 0; y < h; y++ {
			rowOff := baseOff + y*stride
			dstRow := indices[y*w : (y+1)*w]
			for x := 0; x < w; x++ {
				off := rowOff + x*4
				idx := quantizePixel(pix[off], pix[off+1], pix[off+2])
				dstRow[x] = idx
				used[idx] = true
			}
		}
	} else {
		nW := workers
		if nW > h/6 {
			nW = h / 6
		}
		if nW < 1 {
			nW = 1
		}
		localUsed := make([][paletteSize]bool, nW)
		var wg sync.WaitGroup
		chunk := (h + nW - 1) / nW
		for wi := 0; wi < nW; wi++ {
			lo := wi * chunk
			if lo >= h {
				break
			}
			hi := lo + chunk
			if hi > h {
				hi = h
			}
			wg.Add(1)
			go func(wi, lo, hi int) {
				defer wg.Done()
				lu := &localUsed[wi]
				for y := lo; y < hi; y++ {
					rowOff := baseOff + y*stride
					dstRow := indices[y*w : (y+1)*w]
					for x := 0; x < w; x++ {
						off := rowOff + x*4
						idx := quantizePixel(pix[off], pix[off+1], pix[off+2])
						dstRow[x] = idx
						lu[idx] = true
					}
				}
			}(wi, lo, hi)
		}
		wg.Wait()
		for wi := range localUsed {
			for c := 0; c < paletteSize; c++ {
				if localUsed[wi][c] {
					used[c] = true
				}
			}
		}
	}

	encodeBandRange := func(out []byte, bandStart, bandEnd int) []byte {
		bandMasks := make([]byte, paletteSize*w)
		var bandMaxX [paletteSize]int
		var inBand [paletteSize]bool
		bandColors := make([]uint8, 0, 64)

		for bi := bandStart; bi < bandEnd; bi++ {
			y := bi * 6
			bandH := 6
			if y+bandH > h {
				bandH = h - y
			}

			bandColors = bandColors[:0]
			for dy := 0; dy < bandH; dy++ {
				bit := byte(1 << uint(dy))
				row := indices[(y+dy)*w : (y+dy+1)*w]
				for x := 0; x < w; x++ {
					c := row[x]
					if !inBand[c] {
						inBand[c] = true
						bandColors = append(bandColors, c)
						bandMaxX[c] = x
					} else if x > bandMaxX[c] {
						bandMaxX[c] = x
					}
					bandMasks[int(c)*w+x] |= bit
				}
			}

			for ci, c := range bandColors {
				if ci > 0 {
					out = append(out, '$')
				}
				out = append(out, '#')
				out = strconv.AppendInt(out, int64(c), 10)

				lastNonZero := bandMaxX[c]
				base := int(c) * w
				rowBits := bandMasks[base : base+lastNonZero+1]

				for x := 0; x <= lastNonZero; {
					m := rowBits[x]
					run := 1
					for x+run <= lastNonZero && rowBits[x+run] == m {
						run++
					}
					ch := byte(63 + m)
					if run >= 4 {
						out = append(out, '!')
						out = strconv.AppendInt(out, int64(run), 10)
						out = append(out, ch)
					} else {
						for k := 0; k < run; k++ {
							out = append(out, ch)
						}
					}
					x += run
				}
				clear(rowBits)
				inBand[c] = false
			}

			if y+6 < h {
				out = append(out, '-')
			}
		}
		return out
	}

	numBands := (h + 5) / 6
	if workers == 1 || numBands < 16 {
		out := make([]byte, 0, w*h/2+4096)
		out = append(out, "\x1bP0;1;0q\"1;1;"...)
		out = strconv.AppendInt(out, int64(w), 10)
		out = append(out, ';')
		out = strconv.AppendInt(out, int64(h), 10)
		for i := 0; i < paletteSize; i++ {
			if used[i] {
				out = append(out, paletteSpec[i]...)
			}
		}
		out = encodeBandRange(out, 0, numBands)
		out = append(out, "\x1b\\"...)
		return out
	}

	nW := workers
	if nW > numBands/4 {
		nW = numBands / 4
	}
	if nW < 1 {
		nW = 1
	}
	strips := make([][]byte, nW)
	var wg sync.WaitGroup
	chunk := (numBands + nW - 1) / nW
	for wi := 0; wi < nW; wi++ {
		lo := wi * chunk
		if lo >= numBands {
			break
		}
		hi := lo + chunk
		if hi > numBands {
			hi = numBands
		}
		wg.Add(1)
		go func(wi, lo, hi int) {
			defer wg.Done()
			est := (hi - lo) * w * 2
			if est < 1024 {
				est = 1024
			}
			strips[wi] = encodeBandRange(make([]byte, 0, est), lo, hi)
		}(wi, lo, hi)
	}
	wg.Wait()

	totalLen := 64 + paletteSize*20 + 4
	for _, s := range strips {
		totalLen += len(s)
	}
	out := make([]byte, 0, totalLen)
	out = append(out, "\x1bP0;1;0q\"1;1;"...)
	out = strconv.AppendInt(out, int64(w), 10)
	out = append(out, ';')
	out = strconv.AppendInt(out, int64(h), 10)
	for i := 0; i < paletteSize; i++ {
		if used[i] {
			out = append(out, paletteSpec[i]...)
		}
	}
	for _, s := range strips {
		out = append(out, s...)
	}
	out = append(out, "\x1b\\"...)
	return out
}

// cropWhitespace trims near-white outer margins around a rendered page, keeping pad pixels.
func cropWhitespace(src *image.RGBA, pad int) *image.RGBA {
	out, _, _ := cropWhitespaceWithBounds(src, pad)
	return out
}

// cropWhitespaceWithBounds trims near-white outer margins around src and returns
// the cropped image along with its top pixel offset and height in src coordinates.
func cropWhitespaceWithBounds(src *image.RGBA, pad int) (*image.RGBA, int, int) {
	if src == nil {
		return nil, 0, 0
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return src, 0, h
	}
	pix := src.Pix
	stride := src.Stride
	baseOff := src.PixOffset(b.Min.X, b.Min.Y)

	minY := -1
	minX := w
	maxX := -1
	// 1. Scan top-down for first non-white row.
	for y := 0; y < h; y++ {
		rowOff := baseOff + y*stride
		for x := 0; x < w; x++ {
			off := rowOff + x*4
			if pix[off] < 248 || pix[off+1] < 248 || pix[off+2] < 248 {
				minY = y
				minX = x
				// Find rightmost non-white on this row too.
				for rx := w - 1; rx >= x; rx-- {
					roff := rowOff + rx*4
					if pix[roff] < 248 || pix[roff+1] < 248 || pix[roff+2] < 248 {
						maxX = rx
						break
					}
				}
				break
			}
		}
		if minY >= 0 {
			break
		}
	}
	if minY < 0 {
		return src, 0, h
	}

	// 2. Scan bottom-up for last non-white row.
	maxY := minY
	for y := h - 1; y > minY; y-- {
		rowOff := baseOff + y*stride
		found := false
		for x := 0; x < w; x++ {
			off := rowOff + x*4
			if pix[off] < 248 || pix[off+1] < 248 || pix[off+2] < 248 {
				maxY = y
				if x < minX {
					minX = x
				}
				for rx := w - 1; rx >= x; rx-- {
					roff := rowOff + rx*4
					if pix[roff] < 248 || pix[roff+1] < 248 || pix[roff+2] < 248 {
						if rx > maxX {
							maxX = rx
						}
						break
					}
				}
				found = true
				break
			}
		}
		if found {
			break
		}
	}

	// 3. Scan only outside [minX, maxX] for intermediate rows.
	for y := minY + 1; y < maxY && (minX > 0 || maxX < w-1); y++ {
		rowOff := baseOff + y*stride
		for x := 0; x < minX; x++ {
			off := rowOff + x*4
			if pix[off] < 248 || pix[off+1] < 248 || pix[off+2] < 248 {
				minX = x
				break
			}
		}
		for x := w - 1; x > maxX; x-- {
			off := rowOff + x*4
			if pix[off] < 248 || pix[off+1] < 248 || pix[off+2] < 248 {
				maxX = x
				break
			}
		}
	}

	minX -= pad
	minY -= pad
	maxX += pad
	maxY += pad
	if minX < 0 {
		minX = 0
	}
	if minY < 0 {
		minY = 0
	}
	if maxX >= w {
		maxX = w - 1
	}
	if maxY >= h {
		maxY = h - 1
	}
	cropW := maxX - minX + 1
	cropH := maxY - minY + 1
	out := image.NewRGBA(image.Rect(0, 0, cropW, cropH))
	rowBytes := cropW * 4
	for dy := 0; dy < cropH; dy++ {
		srcOff := baseOff + (minY+dy)*stride + minX*4
		dstOff := dy * out.Stride
		copy(out.Pix[dstOff:dstOff+rowBytes], pix[srcOff:srcOff+rowBytes])
	}
	return out, minY, cropH
}

const catmullShift = 14
const catmullOne = 1 << catmullShift
const catmullHalf = catmullOne >> 1

type catmullTap struct {
	start int
	count int
	off   int
}

type catmullPlan struct {
	taps    []catmullTap
	weights []int32
}

func catmullRomKernel(t float64) float64 {
	if t < 0 {
		t = -t
	}
	if t < 1 {
		return (1.5*t-2.5)*t*t + 1.0
	}
	if t < 2 {
		return ((-0.5*t+2.5)*t-4.0)*t + 2.0
	}
	return 0
}

func buildCatmullPlan(srcLen, dstLen int) catmullPlan {
	scale := float64(srcLen) / float64(dstLen)
	kernelScale := 1.0
	if scale > 1.0 {
		kernelScale = scale
	}
	radius := 2.0 * kernelScale
	maxTapsPerDst := int(math.Ceil(2*radius)) + 2

	taps := make([]catmullTap, dstLen)
	weights := make([]int32, 0, dstLen*maxTapsPerDst)
	fbuf := make([]float64, 0, maxTapsPerDst)

	for i := 0; i < dstLen; i++ {
		center := (float64(i)+0.5)*scale - 0.5
		left := int(math.Ceil(center - radius))
		right := int(math.Floor(center + radius))
		if left < 0 {
			left = 0
		}
		if right >= srcLen {
			right = srcLen - 1
		}
		if right < left {
			left = int(math.Round(center))
			if left < 0 {
				left = 0
			}
			if left >= srcLen {
				left = srcLen - 1
			}
			right = left
		}

		fbuf = fbuf[:0]
		sum := 0.0
		for j := left; j <= right; j++ {
			w := catmullRomKernel((float64(j) - center) / kernelScale)
			fbuf = append(fbuf, w)
			sum += w
		}

		off := len(weights)
		if sum == 0 {
			weights = append(weights, catmullOne)
			taps[i] = catmullTap{start: left, count: 1, off: off}
			continue
		}

		invSum := float64(catmullOne) / sum
		intSum := int32(0)
		bestIdx := 0
		bestAbs := -1.0
		for k, w := range fbuf {
			iw := int32(math.Round(w * invSum))
			weights = append(weights, iw)
			intSum += iw
			if aw := math.Abs(w); aw > bestAbs {
				bestAbs = aw
				bestIdx = k
			}
		}
		// Ensure exact unit sum so constant colors never drift.
		weights[off+bestIdx] += catmullOne - intSum
		taps[i] = catmullTap{start: left, count: len(fbuf), off: off}
	}

	return catmullPlan{taps: taps, weights: weights}
}

func clampU8(v int32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v)
}

// scaleArea performs parallel fixed-point Catmull-Rom resampling (crisp for both
// downscaled text/math and upscaled thumbnails) with optional fused dark-theme
// tone inversion.
func scaleArea(src *image.RGBA, dstW int, invert bool) *image.RGBA {
	if src == nil {
		return nil
	}
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	if dstW <= 0 {
		dstW = sw
	}
	dstH := (sh * dstW) / sw
	if dstH < 1 {
		dstH = 1
	}

	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	srcPix := src.Pix
	srcStride := src.Stride
	srcBase := src.PixOffset(sb.Min.X, sb.Min.Y)
	dstPix := dst.Pix
	dstStride := dst.Stride

	// 1:1 fast path: no resampling required.
	if dstW == sw && dstH == sh {
		if !invert {
			for dy := 0; dy < dstH; dy++ {
				sOff := srcBase + dy*srcStride
				dOff := dy * dstStride
				for dx := 0; dx < dstW; dx++ {
					so := sOff + dx*4
					do := dOff + dx*4
					dstPix[do] = srcPix[so]
					dstPix[do+1] = srcPix[so+1]
					dstPix[do+2] = srcPix[so+2]
					dstPix[do+3] = 255
				}
			}
		} else {
			for dy := 0; dy < dstH; dy++ {
				sOff := srcBase + dy*srcStride
				dOff := dy * dstStride
				for dx := 0; dx < dstW; dx++ {
					so := sOff + dx*4
					do := dOff + dx*4
					dstPix[do] = invertLUTR[srcPix[so]]
					dstPix[do+1] = invertLUTG[srcPix[so+1]]
					dstPix[do+2] = invertLUTB[srcPix[so+2]]
					dstPix[do+3] = 255
				}
			}
		}
		return dst
	}

	xPlan := buildCatmullPlan(sw, dstW)
	yPlan := buildCatmullPlan(sh, dstH)

	// Intermediate RGB buffer after horizontal pass: sh rows x dstW*3 bytes.
	tmpStride := dstW * 3
	tmpLen := sh * tmpStride
	var tmp []uint8
	if v := scaleTmpPool.Get(); v != nil {
		tmp = *v.(*[]uint8)
	}
	if cap(tmp) < tmpLen {
		tmp = make([]uint8, tmpLen)
	} else {
		tmp = tmp[:tmpLen]
	}
	defer func() {
		// Cap pooled buffer size to avoid retaining huge zoomed allocations indefinitely.
		if cap(tmp) <= 16*1024*1024 {
			scaleTmpPool.Put(&tmp)
		}
	}()

	workers := runtime.GOMAXPROCS(0)
	if dstW*dstH < 16384 || workers < 1 {
		workers = 1
	}

	// Pass 1: Horizontal Catmull-Rom resample (src RGBA -> tmp RGB).
	runPass1 := func(y0, y1 int) {
		taps := xPlan.taps
		weights := xPlan.weights
		for sy := y0; sy < y1; sy++ {
			sRow := srcPix[srcBase+sy*srcStride:]
			tRow := tmp[sy*tmpStride:]
			for dx := 0; dx < dstW; dx++ {
				t := taps[dx]
				var rAcc, gAcc, bAcc int32
				ws := weights[t.off : t.off+t.count]
				sOff := t.start * 4
				for k := 0; k < len(ws); k++ {
					w := ws[k]
					rAcc += int32(sRow[sOff]) * w
					gAcc += int32(sRow[sOff+1]) * w
					bAcc += int32(sRow[sOff+2]) * w
					sOff += 4
				}
				dOff := dx * 3
				tRow[dOff] = clampU8((rAcc + catmullHalf) >> catmullShift)
				tRow[dOff+1] = clampU8((gAcc + catmullHalf) >> catmullShift)
				tRow[dOff+2] = clampU8((bAcc + catmullHalf) >> catmullShift)
			}
		}
	}

	if workers == 1 || sh < 16 {
		runPass1(0, sh)
	} else {
		nW := workers
		if nW > sh/4 {
			nW = sh / 4
		}
		if nW < 1 {
			nW = 1
		}
		var wg sync.WaitGroup
		chunk := (sh + nW - 1) / nW
		for wi := 0; wi < nW; wi++ {
			lo := wi * chunk
			if lo >= sh {
				break
			}
			hi := lo + chunk
			if hi > sh {
				hi = sh
			}
			wg.Add(1)
			go func(lo, hi int) {
				defer wg.Done()
				runPass1(lo, hi)
			}(lo, hi)
		}
		wg.Wait()
	}

	// Pass 2: Vertical Catmull-Rom resample (tmp RGB -> dst RGBA) with fused
	// dark-theme inversion LUT and opaque alpha.
	runPass2 := func(y0, y1 int) {
		taps := yPlan.taps
		weights := yPlan.weights
		acc := make([]int32, tmpStride)
		for dy := y0; dy < y1; dy++ {
			clear(acc)
			t := taps[dy]
			ws := weights[t.off : t.off+t.count]
			for k := 0; k < len(ws); k++ {
				w := ws[k]
				if w == 0 {
					continue
				}
				tRow := tmp[(t.start+k)*tmpStride : (t.start+k+1)*tmpStride]
				for j := 0; j < tmpStride; j++ {
					acc[j] += int32(tRow[j]) * w
				}
			}
			dRow := dstPix[dy*dstStride : dy*dstStride+dstW*4]
			if !invert {
				for dx := 0; dx < dstW; dx++ {
					aj := dx * 3
					do := dx * 4
					dRow[do] = clampU8((acc[aj] + catmullHalf) >> catmullShift)
					dRow[do+1] = clampU8((acc[aj+1] + catmullHalf) >> catmullShift)
					dRow[do+2] = clampU8((acc[aj+2] + catmullHalf) >> catmullShift)
					dRow[do+3] = 255
				}
			} else {
				for dx := 0; dx < dstW; dx++ {
					aj := dx * 3
					do := dx * 4
					dRow[do] = invertLUTR[clampU8((acc[aj]+catmullHalf)>>catmullShift)]
					dRow[do+1] = invertLUTG[clampU8((acc[aj+1]+catmullHalf)>>catmullShift)]
					dRow[do+2] = invertLUTB[clampU8((acc[aj+2]+catmullHalf)>>catmullShift)]
					dRow[do+3] = 255
				}
			}
		}
	}

	if workers == 1 || dstH < 16 {
		runPass2(0, dstH)
	} else {
		nW := workers
		if nW > dstH/4 {
			nW = dstH / 4
		}
		if nW < 1 {
			nW = 1
		}
		var wg sync.WaitGroup
		chunk := (dstH + nW - 1) / nW
		for wi := 0; wi < nW; wi++ {
			lo := wi * chunk
			if lo >= dstH {
				break
			}
			hi := lo + chunk
			if hi > dstH {
				hi = dstH
			}
			wg.Add(1)
			go func(lo, hi int) {
				defer wg.Done()
				runPass2(lo, hi)
			}(lo, hi)
		}
		wg.Wait()
	}

	return dst
}
