package persist

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
)

// Each record is a header of the payload's length and CRC-32, both big-endian uint32, followed by
// the payload produced by the Codec.
const headerSize = 8

// ErrCorrupt is returned by Open when a record before the end of the log fails its checksum.
// A damaged record at the very end is treated as an interrupted write and removed instead.
var ErrCorrupt = errors.New("persist: corrupt log")

// errTorn means the log ends partway through a record
var errTorn = errors.New("persist: torn record")

func encodeRecord(payload []byte) []byte {
	buf := make([]byte, headerSize+len(payload))
	binary.BigEndian.PutUint32(buf[0:4], uint32(len(payload)))
	binary.BigEndian.PutUint32(buf[4:8], crc32.ChecksumIEEE(payload))
	copy(buf[headerSize:], payload)
	return buf
}

// scanRecords calls fn with the payload of each record in r, which holds size bytes.
// It returns the offset just past the last whole, valid record, and errTorn if anything after that
// offset looks like an interrupted write.
func scanRecords(r io.Reader, size int64, fn func(payload []byte) error) (int64, error) {
	var off int64
	header := make([]byte, headerSize)

	for off < size {
		if size-off < headerSize {
			return off, errTorn
		}
		if _, err := io.ReadFull(r, header); err != nil {
			return off, err
		}

		n := int64(binary.BigEndian.Uint32(header[0:4]))
		sum := binary.BigEndian.Uint32(header[4:8])
		end := off + headerSize + n
		if end > size {
			return off, errTorn
		}

		payload := make([]byte, n)
		if _, err := io.ReadFull(r, payload); err != nil {
			return off, err
		}
		if crc32.ChecksumIEEE(payload) != sum {
			if end == size {
				return off, errTorn
			}
			return off, fmt.Errorf("%w: bad checksum in record at offset %d", ErrCorrupt, off)
		}

		if err := fn(payload); err != nil {
			return off, err
		}
		off = end
	}

	return off, nil
}
