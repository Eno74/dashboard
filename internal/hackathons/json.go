package hackathons

import (
	"bytes"
	"encoding/json"
)

// nullableJSON decodes a field that must be present but may be null. present is false when the
// field was left out; a value of the wrong shape is an error.
func nullableJSON(raw json.RawMessage, v any) (present, null bool, err error) {
	if len(raw) == 0 {
		return false, false, nil
	}
	if bytes.Equal(raw, []byte("null")) {
		return true, true, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return true, false, dec.Decode(v)
}
