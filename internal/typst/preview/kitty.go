package preview

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"sync"
)

const (
	// Single fixed image and placement ID for TypX's active preview frame.
	// Deleting with d=I frees terminal memory and prevents leaked GPU textures.
	kittyImageID     = 1
	kittyPlacementID = 1

	// Kitty graphics protocol requires base64 chunk sizes to be <= 4096 bytes
	// and a multiple of 4 for all non-final chunks.
	kittyChunkSize = 4096

	// kittyDeleteSeq deletes the active preview placement and frees its stored
	// image data while suppressing all terminal responses (q=2).
	kittyDeleteSeq = "\x1b_Ga=d,d=I,i=1,q=2\x1b\\"
)

var (
	pngSigBytes  = []byte{137, 80, 78, 71, 13, 10, 26, 10}
	pngIENDChunk = []byte{0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}

	kittyZlibPool = sync.Pool{
		New: func() any {
			zw, _ := zlib.NewWriterLevel(nil, zlib.BestSpeed)
			return zw
		},
	}
	kittyRowPool = sync.Pool{}
)

// encodeFastRGBPNG writes an RFC 2083 compliant 24-bit RGB PNG (color type 2,
// filter type 0 None, zlib BestSpeed) without running the 5-filter heuristic
// search or opaque alpha scan in stdlib image/png.
func encodeFastRGBPNG(img *image.RGBA) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}

	var idatBuf bytes.Buffer
	idatBuf.Grow(w*h/4 + 64)

	zw := kittyZlibPool.Get().(*zlib.Writer)
	zw.Reset(&idatBuf)

	rowLen := 1 + w*3
	var rowBuf []byte
	if v := kittyRowPool.Get(); v != nil {
		rowBuf = *v.(*[]byte)
	}
	if cap(rowBuf) < rowLen {
		rowBuf = make([]byte, rowLen)
	} else {
		rowBuf = rowBuf[:rowLen]
	}
	rowBuf[0] = 0 // Filter type 0 (None)

	pix := img.Pix
	stride := img.Stride
	baseOff := img.PixOffset(b.Min.X, b.Min.Y)
	for y := 0; y < h; y++ {
		sOff := baseOff + y*stride
		dOff := 1
		for x := 0; x < w; x++ {
			so := sOff + x*4
			rowBuf[dOff] = pix[so]
			rowBuf[dOff+1] = pix[so+1]
			rowBuf[dOff+2] = pix[so+2]
			dOff += 3
		}
		if _, err := zw.Write(rowBuf); err != nil {
			kittyRowPool.Put(&rowBuf)
			kittyZlibPool.Put(zw)
			return nil
		}
	}
	err := zw.Close()
	kittyRowPool.Put(&rowBuf)
	kittyZlibPool.Put(zw)
	if err != nil {
		return nil
	}

	idatData := idatBuf.Bytes()
	// Total size: sig(8) + IHDR(25) + IDAT(12+len) + IEND(12)
	out := make([]byte, 0, 8+25+12+len(idatData)+12)
	out = append(out, pngSigBytes...)

	// IHDR chunk
	var ihdr [25]byte
	binary.BigEndian.PutUint32(ihdr[0:4], 13)
	copy(ihdr[4:8], "IHDR")
	binary.BigEndian.PutUint32(ihdr[8:12], uint32(w))
	binary.BigEndian.PutUint32(ihdr[12:16], uint32(h))
	ihdr[16] = 8 // bit depth
	ihdr[17] = 2 // color type: Truecolor RGB
	ihdr[18] = 0 // compression method
	ihdr[19] = 0 // filter method
	ihdr[20] = 0 // interlace method
	binary.BigEndian.PutUint32(ihdr[21:25], crc32.ChecksumIEEE(ihdr[4:21]))
	out = append(out, ihdr[:]...)

	// IDAT chunk
	var idatHdr [8]byte
	binary.BigEndian.PutUint32(idatHdr[0:4], uint32(len(idatData)))
	copy(idatHdr[4:8], "IDAT")
	crc := crc32.Update(0, crc32.IEEETable, idatHdr[4:8])
	crc = crc32.Update(crc, crc32.IEEETable, idatData)
	out = append(out, idatHdr[:]...)
	out = append(out, idatData...)
	var crcBuf [4]byte
	binary.BigEndian.PutUint32(crcBuf[:], crc)
	out = append(out, crcBuf[:]...)

	// IEND chunk
	out = append(out, pngIENDChunk...)
	return out
}

// WrapTmuxPassthrough wraps a terminal escape sequence in a tmux DCS
// passthrough envelope (\x1bPtmux;...\x1b\\), doubling every ESC (\x1b) inside
// seq as required by tmux (allow-passthrough on).
func WrapTmuxPassthrough(seq []byte) []byte {
	if len(seq) == 0 {
		return nil
	}
	escCount := bytes.Count(seq, []byte{0x1b})
	out := make([]byte, 0, len(seq)+escCount+9)
	out = append(out, "\x1bPtmux;"...)
	for _, b := range seq {
		if b == 0x1b {
			out = append(out, 0x1b, 0x1b)
		} else {
			out = append(out, b)
		}
	}
	out = append(out, "\x1b\\"...)
	return out
}

func kittyDeleteSequence(tmuxPassthrough bool) string {
	if tmuxPassthrough {
		return string(WrapTmuxPassthrough([]byte(kittyDeleteSeq)))
	}
	return kittyDeleteSeq
}

// EncodeKitty encodes img into a chunked Kitty Graphics Protocol PNG sequence
// using direct placement (a=T, f=100), fixed ID (i=1, p=1), suppressed replies
// (q=2), and no cursor advance (C=1). Returns nil for nil or empty images.
func EncodeKitty(img *image.RGBA) []byte {
	return EncodeKittyWithPassthrough(img, false)
}

// EncodeKittyWithPassthrough encodes img as a chunked Kitty Graphics Protocol
// PNG sequence, optionally wrapping each APC chunk in a tmux DCS passthrough
// envelope so multi-chunk frames stay well below tmux's per-DCS buffer limit.
func EncodeKittyWithPassthrough(img *image.RGBA, tmuxPassthrough bool) []byte {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil
	}

	raw := encodeFastRGBPNG(img)
	if len(raw) == 0 {
		return nil
	}

	b64Len := base64.StdEncoding.EncodedLen(len(raw))
	b64 := make([]byte, b64Len)
	base64.StdEncoding.Encode(b64, raw)

	numChunks := (b64Len + kittyChunkSize - 1) / kittyChunkSize
	if numChunks < 1 {
		numChunks = 1
	}

	extraPerChunk := 48
	if tmuxPassthrough {
		extraPerChunk = 64
	}
	out := make([]byte, 0, b64Len+numChunks*extraPerChunk)

	for off := 0; off < b64Len; off += kittyChunkSize {
		end := off + kittyChunkSize
		more := 1
		if end >= b64Len {
			end = b64Len
			more = 0
		}

		var hdr string
		if off == 0 {
			if more == 1 {
				hdr = "\x1b_Ga=T,f=100,i=1,p=1,q=2,C=1,m=1;"
			} else {
				hdr = "\x1b_Ga=T,f=100,i=1,p=1,q=2,C=1,m=0;"
			}
		} else {
			if more == 1 {
				hdr = "\x1b_Gm=1;"
			} else {
				hdr = "\x1b_Gm=0;"
			}
		}

		if tmuxPassthrough {
			// Escape sequence bytes are only at start (\x1b) and end (\x1b\\);
			// base64 payload never contains ESC.
			out = append(out, "\x1bPtmux;\x1b"...)
			out = append(out, hdr...)
			out = append(out, b64[off:end]...)
			out = append(out, "\x1b\x1b\\\x1b\\"...)
		} else {
			out = append(out, hdr...)
			out = append(out, b64[off:end]...)
			out = append(out, "\x1b\\"...)
		}
	}

	return out
}
