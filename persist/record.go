package persist

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
)

// Each record is a header followed by the payload produced by the Codec. The header holds the
// payload's length, the payload's CRC-32C, and the CRC-32C of those first 8 bytes, all big-endian
// uint32.
const headerSize = 12

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// ErrCorrupt is returned when a damaged record is followed by valid ones. Damage with no valid record
// after it is treated as an interrupted write and removed instead.
var ErrCorrupt = errors.New("persist: corrupt log")

// errTorn means the log ends in damage that no valid record follows
var errTorn = errors.New("persist: torn record")

func appendRecord(buf, payload []byte) []byte {
	var h [headerSize]byte
	binary.BigEndian.PutUint32(h[0:4], uint32(len(payload)))
	binary.BigEndian.PutUint32(h[4:8], crc32.Checksum(payload, castagnoli))
	binary.BigEndian.PutUint32(h[8:12], crc32.Checksum(h[:8], castagnoli))
	buf = append(buf, h[:]...)
	return append(buf, payload...)
}

// parseHeader returns the payload's length and checksum, or false if the header is damaged
func parseHeader(h []byte) (int64, uint32, bool) {
	if crc32.Checksum(h[:8], castagnoli) != binary.BigEndian.Uint32(h[8:12]) {
		return 0, 0, false
	}
	return int64(binary.BigEndian.Uint32(h[0:4])), binary.BigEndian.Uint32(h[4:8]), true
}

// scanRecords calls fn with the payload of each record in the first size bytes of r.
// It returns the offset just past the last valid record. If damage follows that offset, it also
// returns errTorn, or ErrCorrupt if a valid record comes after the damage.
func scanRecords(r io.ReaderAt, size int64, fn func(payload []byte) error) (int64, error) {
	br := bufio.NewReaderSize(io.NewSectionReader(r, 0, size), 64<<10)
	header := make([]byte, headerSize)

	var off int64
	for off < size {
		if size-off < headerSize {
			return off, damaged(r, off, size)
		}
		if _, err := io.ReadFull(br, header); err != nil {
			return off, err
		}

		n, sum, ok := parseHeader(header)
		end := off + headerSize + n
		if !ok || end > size {
			return off, damaged(r, off, size)
		}

		payload := make([]byte, n)
		if _, err := io.ReadFull(br, payload); err != nil {
			return off, err
		}
		if crc32.Checksum(payload, castagnoli) != sum {
			return off, damaged(r, off, size)
		}

		if err := fn(payload); err != nil {
			return off, err
		}
		off = end
	}

	return off, nil
}

// damaged returns the error for damage at off: errTorn, or ErrCorrupt if a valid record follows it
func damaged(r io.ReaderAt, off, size int64) error {
	found, err := validRecordAfter(r, off, size)
	switch {
	case err != nil:
		return err
	case found:
		return fmt.Errorf("%w: damaged record at offset %d", ErrCorrupt, off)
	}
	return errTorn
}

// validRecordAfter reports whether a valid record starts anywhere after off
func validRecordAfter(r io.ReaderAt, off, size int64) (bool, error) {
	const chunk = 1 << 20
	buf := make([]byte, chunk+headerSize-1)

	for start := off + 1; size-start >= headerSize; start += chunk {
		n, err := r.ReadAt(buf[:min(int64(len(buf)), size-start)], start)
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}

		for i := 0; i < chunk && i+headerSize <= n; i++ {
			length, sum, ok := parseHeader(buf[i : i+headerSize])
			payloadAt := start + int64(i) + headerSize
			if !ok || payloadAt+length > size {
				continue
			}

			h := crc32.New(castagnoli)
			if _, err := io.Copy(h, io.NewSectionReader(r, payloadAt, length)); err != nil {
				return false, err
			}
			if h.Sum32() == sum {
				return true, nil
			}
		}
	}

	return false, nil
}
