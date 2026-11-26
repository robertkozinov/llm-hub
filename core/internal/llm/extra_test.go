package llm

import (
	"encoding/json"
	"testing"
)

type sample struct {
	Name    string `json:"name,omitempty"`
	Hidden  string `json:"-"`
	NoTag   string
	Counter int `json:"counter,omitempty"`
}

type allOmit struct {
	A string `json:"a,omitempty"`
}

func TestDecodeWithExtra(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		want      sample
		wantExtra map[string]string // nil means extra must be nil
	}{
		{
			name:      "only unknown keys go to extra",
			in:        `{"name":"a","NoTag":"b","x":1,"y":{"z":[1,2]}}`,
			want:      sample{Name: "a", NoTag: "b"},
			wantExtra: map[string]string{"x": `1`, "y": `{"z":[1,2]}`},
		},
		{
			name: "nil when nothing unknown",
			in:   `{"name":"a"}`,
			want: sample{Name: "a"},
		},
		{
			// encoding/json fills Name from "NAME", so "NAME" is not unknown.
			name: "keys match case-insensitively",
			in:   `{"NAME":"a","notag":"b"}`,
			want: sample{Name: "a", NoTag: "b"},
		},
		{
			name:      `json:"-" field is not known`,
			in:        `{"Hidden":"h"}`,
			want:      sample{},
			wantExtra: map[string]string{"Hidden": `"h"`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got sample
			var extra map[string]json.RawMessage
			err := decodeWithExtra([]byte(tt.in), &got, &extra)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("decoded %+v, want %+v", got, tt.want)
			}
			if tt.wantExtra == nil {
				if extra != nil {
					t.Errorf("extra = %s, want nil", extra)
				}
				return
			}
			if len(extra) != len(tt.wantExtra) {
				t.Fatalf("extra = %s, want %v", extra, tt.wantExtra)
			}
			for k, v := range tt.wantExtra {
				if string(extra[k]) != v {
					t.Errorf("extra[%q] = %s, want %s", k, extra[k], v)
				}
			}
		})
	}
}

func TestDecodeWithExtra_InvalidJSON(t *testing.T) {
	for _, in := range []string{`{`, `[1]`, `"str"`} {
		var s sample
		var extra map[string]json.RawMessage
		if err := decodeWithExtra([]byte(in), &s, &extra); err == nil {
			t.Errorf("%s: want error", in)
		}
	}
}

func TestDecodeWithExtra_ReplacesOldExtra(t *testing.T) {
	var s sample
	extra := map[string]json.RawMessage{"stale": json.RawMessage(`1`)}
	if err := decodeWithExtra([]byte(`{"name":"a"}`), &s, &extra); err != nil {
		t.Fatal(err)
	}
	if extra != nil {
		t.Errorf("old extra must be replaced, got %s", extra)
	}
}

func TestEncodeWithExtra(t *testing.T) {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	tests := []struct {
		name  string
		v     any
		extra map[string]json.RawMessage
		want  string
	}{
		{
			name:  "extra keys appended in sorted order",
			v:     sample{Name: "n", NoTag: "t"},
			extra: map[string]json.RawMessage{"b": raw(`2`), "a": raw(`1`), "c": raw(`"x"`)},
			want:  `{"name":"n","NoTag":"t","a":1,"b":2,"c":"x"}`,
		},
		{
			name:  "empty object gets no stray comma",
			v:     allOmit{},
			extra: map[string]json.RawMessage{"x": raw(`1`)},
			want:  `{"x":1}`,
		},
		{
			name:  "known keys skipped in any case",
			v:     sample{Name: "real"},
			extra: map[string]json.RawMessage{"name": raw(`"fake"`), "NAME": raw(`"fake"`), "x": raw(`1`)},
			want:  `{"name":"real","NoTag":"","x":1}`,
		},
		{
			name:  "known key wins even when omitted",
			v:     sample{},
			extra: map[string]json.RawMessage{"name": raw(`"fake"`)},
			want:  `{"NoTag":""}`,
		},
		{
			name:  "odd key names are escaped",
			v:     sample{Name: "n"},
			extra: map[string]json.RawMessage{`we"ird`: raw(`[1,{"a":null}]`)},
			want:  `{"name":"n","NoTag":"","we\"ird":[1,{"a":null}]}`,
		},
		{
			name: "no extra",
			v:    sample{Name: "n"},
			want: `{"name":"n","NoTag":""}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range 20 { // map order is random; the output must not be
				out, err := encodeWithExtra(tt.v, tt.extra)
				if err != nil {
					t.Fatal(err)
				}
				if string(out) != tt.want {
					t.Fatalf("got  %s\nwant %s", out, tt.want)
				}
			}
		})
	}
}
