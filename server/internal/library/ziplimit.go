package library

import (
	"encoding/binary"
	"io"
)

const maxEntries = 2000

// directoryAllowed checks the actual central headers before archive/zip allocates
// a File per entry. Only contiguous single-disk directories are accepted.
func directoryAllowed(r io.ReaderAt, size int64) bool {
	const endLen = 22
	if size < endLen {
		return false
	}
	tail := make([]byte, min(size, endLen+65535))
	if _, err := r.ReadAt(tail, size-int64(len(tail))); err != nil {
		return false
	}
	le := binary.LittleEndian
	i := len(tail) - endLen
	for i >= 0 && le.Uint32(tail[i:]) != 0x06054b50 {
		i--
	}
	if i < 0 {
		return false
	}
	end := tail[i:]
	if int(le.Uint16(end[20:])) != len(end)-endLen || le.Uint32(end[4:]) != 0 {
		return false
	}
	limit := size - int64(len(end))
	count := uint64(le.Uint16(end[10:]))
	length := uint64(le.Uint32(end[12:]))
	offset := uint64(le.Uint32(end[16:]))
	diskCount := uint64(le.Uint16(end[8:]))
	// Some writers emit fixed ZIP64 records even when all actual values
	// fit in the legacy end record. A real directory then ends 76 bytes earlier.
	if diskCount == 0xffff || count == 0xffff || length == 0xffffffff || offset == 0xffffffff || offset+length != uint64(limit) {
		// The ZIP64 locator follows a fixed-size ZIP64 end record. Reject
		// split archives and extensible records instead of guessing offsets.
		var record [76]byte
		limit -= int64(len(record))
		if limit < 0 {
			return false
		}
		if _, err := r.ReadAt(record[:], limit); err != nil {
			return false
		}
		locator := record[56:]
		if le.Uint32(locator) != 0x07064b50 || le.Uint32(locator[4:]) != 0 || le.Uint64(locator[8:]) != uint64(limit) || le.Uint32(locator[16:]) != 1 {
			return false
		}
		if le.Uint32(record[:]) != 0x06064b50 || le.Uint64(record[4:]) != 44 || le.Uint64(record[16:]) != 0 {
			return false
		}
		n := le.Uint64(record[32:])
		directorySize := le.Uint64(record[40:])
		start := le.Uint64(record[48:])
		if n != le.Uint64(record[24:]) ||
			(diskCount != 0xffff && diskCount != n) || (count != 0xffff && count != n) ||
			(length != 0xffffffff && length != directorySize) || (offset != 0xffffffff && offset != start) {
			return false
		}
		count, length, offset = n, directorySize, start
	} else if uint64(le.Uint16(end[8:])) != count {
		return false
	}
	if count == 0 || count > maxEntries || length > 8<<20 || length > uint64(limit) || offset != uint64(limit)-length {
		return false
	}
	var header [46]byte
	pos := int64(offset)
	for range count {
		if limit-pos < int64(len(header)) {
			return false
		}
		if _, err := r.ReadAt(header[:], pos); err != nil || le.Uint32(header[:]) != 0x02014b50 {
			return false
		}
		pos += int64(len(header)) + int64(le.Uint16(header[28:])) + int64(le.Uint16(header[30:])) + int64(le.Uint16(header[32:]))
	}
	return pos == limit
}
