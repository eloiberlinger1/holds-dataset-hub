package publish

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

// set returns the JSON object with a new value for one key, which is added when it is missing.
// Everything else stays byte for byte the same. Decoding into a map and encoding it again would
// change the order of the keys and the format.
func set(object []byte, key string, value any) ([]byte, error) {
	var encoded bytes.Buffer
	enc := json.NewEncoder(&encoded)
	enc.SetEscapeHTML(false) // & stays &
	if err := enc.Encode(value); err != nil {
		return nil, err
	}
	text := bytes.TrimSpace(encoded.Bytes())

	if !json.Valid(object) {
		return nil, errors.New("invalid JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(object))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	end := int(dec.InputOffset())
	oldStart, oldEnd := 0, 0
	isEmpty := !dec.More()
	for dec.More() {
		name, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var old json.RawMessage
		if err := dec.Decode(&old); err != nil {
			return nil, err
		}
		end = int(dec.InputOffset())
		if name == key { // not the end: when a key is there twice, the last one counts
			oldStart, oldEnd = end-len(old), end
		}
	}
	if oldEnd > 0 {
		return slices.Concat(object[:oldStart], text, object[oldEnd:]), nil
	}
	added := slices.Concat([]byte(`"`+key+`":`), text)
	if !isEmpty {
		added = slices.Concat([]byte(","), added)
	}
	return slices.Concat(object[:end], added, object[end:]), nil
}
