package llm

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"sync"
)

// decodeWithExtra unmarshals data into v (a pointer to a "shadow" struct without
// JSON methods) and stores the top-level keys that match none of v's fields in *extra.
func decodeWithExtra(data []byte, v any, extra *map[string]json.RawMessage) error {
	if err := json.Unmarshal(data, v); err != nil {
		return err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(data, &all); err != nil {
		return err
	}
	known := knownKeys(reflect.TypeOf(v).Elem())
	var unknown map[string]json.RawMessage
	for k, raw := range all {
		// encoding/json matches field names case-insensitively, so must we.
		if _, ok := known[strings.ToLower(k)]; ok {
			continue
		}
		if unknown == nil {
			unknown = make(map[string]json.RawMessage)
		}
		unknown[k] = raw
	}
	*extra = unknown
	return nil
}

// encodeWithExtra marshals v and appends the keys from extra.
// Keys that match v's fields are skipped: known fields win.
// Extra keys are sorted so the output is deterministic.
func encodeWithExtra(v any, extra map[string]json.RawMessage) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil || len(extra) == 0 {
		return b, err
	}

	known := knownKeys(reflect.TypeOf(v))
	keys := make([]string, 0, len(extra))
	for k := range extra {
		if _, ok := known[strings.ToLower(k)]; !ok {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return b, nil
	}
	slices.Sort(keys)

	var buf bytes.Buffer
	buf.Write(b[:len(b)-1]) // drop the closing "}"
	needComma := len(b) > 2 // b is not "{}"
	for _, k := range keys {
		if needComma {
			buf.WriteByte(',')
		}
		needComma = true
		name, _ := json.Marshal(k)
		buf.Write(name)
		buf.WriteByte(':')
		buf.Write(extra[k])
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

var knownKeysCache sync.Map // reflect.Type -> map[string]struct{}

// knownKeys returns the lowercased JSON names of t's fields.
func knownKeys(t reflect.Type) map[string]struct{} {
	if cached, ok := knownKeysCache.Load(t); ok {
		return cached.(map[string]struct{})
	}
	keys := make(map[string]struct{}, t.NumField())
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch name {
		case "-":
			continue
		case "":
			name = f.Name
		}
		keys[strings.ToLower(name)] = struct{}{}
	}
	knownKeysCache.Store(t, keys)
	return keys
}
