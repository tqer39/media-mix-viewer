package library

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/tqer39/media-mix-viewer/server/internal/testcbz"
)

func TestZipDirectoryLimit(t *testing.T) {
	t.Parallel()
	makeArchive := func(n int) []byte {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for range n {
			entry, err := w.CreateHeader(&zip.FileHeader{Name: "a.png", Method: zip.Store})
			if err != nil {
				t.Fatal(err)
			}
			if n == 1 {
				if _, err = entry.Write(testcbz.Image(t, "a.png", 10, 20)); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	check := func(data []byte, want bool) {
		t.Helper()
		if directoryAllowed(bytes.NewReader(data), int64(len(data))) != want {
			t.Fatalf("size %d, want %t", len(data), want)
		}
	}
	check(makeArchive(2000), true)
	many := makeArchive(2001)
	check(many, false)
	le := binary.LittleEndian
	end := many[len(many)-22:]
	le.PutUint16(end[8:], 1)
	le.PutUint16(end[10:], 1)
	check(many, false)
	simple := makeArchive(1)
	check(simple, true)
	check(simple[:20], false)
	pos := len(simple) - 22
	end = bytes.Clone(simple[pos:])
	var extra [76]byte
	le.PutUint32(extra[:], 0x06064b50)
	le.PutUint64(extra[4:], 44)
	le.PutUint64(extra[24:], 1)
	le.PutUint64(extra[32:], 1)
	le.PutUint64(extra[40:], uint64(le.Uint32(end[12:])))
	le.PutUint64(extra[48:], uint64(le.Uint32(end[16:])))
	le.PutUint32(extra[56:], 0x07064b50)
	le.PutUint64(extra[64:], uint64(pos))
	le.PutUint32(extra[72:], 1)
	normal := append(append(simple[:pos:pos], extra[:]...), end...)
	reader, err := zip.NewReader(bytes.NewReader(normal), int64(len(normal)))
	if err != nil {
		t.Fatal(err)
	}
	if page, err := validatePage(reader.File[0]); err != nil || page.width != 10 || page.height != 20 {
		t.Fatal("invalid PNG in ZIP64", err)
	}
	check(normal, true)
	for _, at := range []int{8, 10, 12, 16} {
		bad := bytes.Clone(normal)
		bad[pos+76+at]++
		check(bad, false)
	}
	for i := 8; i < 20; i++ {
		end[i] = 0xff
	}
	data := append(append(simple[:pos:pos], extra[:]...), end...)
	check(data, true)
	if _, err := zip.NewReader(bytes.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	le.PutUint64(data[pos+32:], 2001)
	check(data, false)
	le.PutUint64(data[pos+32:], 1)
	le.PutUint64(data[pos+40:], ^uint64(0))
	check(data, false)
}
