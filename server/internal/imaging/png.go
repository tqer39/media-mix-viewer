package imaging

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"io"
)

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

// Decode decodes a page image.
//
// Go's PNG decoder rejects files whose chunk checksums (CRC) do not match, while
// most viewers ignore them, and such files do turn up in real libraries. When a PNG
// fails to decode, it is retried once with every chunk checksum recomputed.
func Decode(raw []byte) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err == nil {
		return img, nil
	}
	if fixed, ok := fixPNGChecksums(raw); ok {
		if img, err2 := png.Decode(bytes.NewReader(fixed)); err2 == nil {
			return img, nil
		}
	}
	return nil, err
}

// fixPNGChecksums returns a copy of raw with each chunk CRC recomputed. ok is false
// when raw is not a PNG. A truncated trailing chunk is copied as is.
func fixPNGChecksums(raw []byte) ([]byte, bool) {
	if !bytes.HasPrefix(raw, pngSignature) {
		return nil, false
	}
	out := bytes.Clone(raw)
	pos := len(pngSignature)
	for pos+8 <= len(out) {
		n := int(binary.BigEndian.Uint32(out[pos:]))
		end := pos + 8 + n
		if n < 0 || end+4 > len(out) {
			break
		}
		sum := crc32.ChecksumIEEE(out[pos+4 : end])
		binary.BigEndian.PutUint32(out[end:], sum)
		pos = end + 4
	}
	return out, true
}

// Size returns the pixel dimensions of an encoded image, reading only its header.
// For PNG the size is read straight from the IHDR chunk, so a bad checksum does not
// hide it.
func Size(r io.Reader) (int, int, error) {
	br := bufio.NewReader(r)
	if head, err := br.Peek(24); err == nil && bytes.HasPrefix(head, pngSignature) && string(head[12:16]) == "IHDR" {
		w := int(binary.BigEndian.Uint32(head[16:20]))
		h := int(binary.BigEndian.Uint32(head[20:24]))
		if w > 0 && h > 0 {
			return w, h, nil
		}
	}
	cfg, _, err := image.DecodeConfig(br)
	if err != nil {
		return 0, 0, err
	}
	return cfg.Width, cfg.Height, nil
}
