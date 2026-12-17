package persist

import (
	"bytes"
	"encoding/gob"
	"encoding/json"
)

// Codec encodes and decodes one log record. Marshal is given a journal.Change and Unmarshal a
// pointer to one. It has the same shape as encoding/json, so most encoding libraries fit directly.
type Codec interface {
	Marshal(v any) ([]byte, error)
	Unmarshal(data []byte, v any) error
}

// JSON encodes records with encoding/json. It is the default, and it produces readable logs.
var JSON Codec = jsonCodec{}

// Gob encodes records with encoding/gob. Each record is encoded on its own, so it carries its own
// type information. It can encode values that JSON cannot, such as maps with non-string keys.
var Gob Codec = gobCodec{}

type jsonCodec struct{}

func (jsonCodec) Marshal(v any) ([]byte, error)      { return json.Marshal(v) }
func (jsonCodec) Unmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }

type gobCodec struct{}

func (gobCodec) Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := gob.NewEncoder(&buf).Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (gobCodec) Unmarshal(data []byte, v any) error {
	return gob.NewDecoder(bytes.NewReader(data)).Decode(v)
}
