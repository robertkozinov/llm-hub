package sse

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func readAll(t *testing.T, input string) ([]Event, error) {
	t.Helper()
	r := NewReader(strings.NewReader(input))
	var events []Event
	for {
		ev, err := r.Next()
		if err != nil {
			return events, err
		}
		events = append(events, ev)
	}
}

func TestReader(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []Event
	}{
		{"single event", "data: {\"a\":1}\n\n", []Event{{Data: []byte(`{"a":1}`)}}},
		{"multiple events", "data: one\n\ndata: two\n\n", []Event{{Data: []byte("one")}, {Data: []byte("two")}}},
		{"multi-line data", "data: a\ndata: b\n\n", []Event{{Data: []byte("a\nb")}}},
		{"CRLF", "data: x\r\n\r\n", []Event{{Data: []byte("x")}}},
		{"comments ignored", ": ping\n\ndata: x\n\n", []Event{{Data: []byte("x")}}},
		{"event field", "event: error\ndata: x\n\n", []Event{{Event: "error", Data: []byte("x")}}},
		{"no space after colon", "data:x\n\n", []Event{{Data: []byte("x")}}},
		{"only one space removed", "data:  x\n\n", []Event{{Data: []byte(" x")}}},
		{"empty data line", "data:\n\n", []Event{{Data: []byte("")}}},
		// The reader passes [DONE] through as data; its meaning is up to the adapter.
		{"done marker", "data: [DONE]\n\n", []Event{{Data: []byte("[DONE]")}}},
		{"events without data skipped", "\n\nevent: ping\n\ndata: x\n\n", []Event{{Data: []byte("x")}}},
		{"empty stream", "", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readAll(t, tt.input)
			if err != io.EOF {
				t.Fatalf("want io.EOF at end of stream, got %v", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("got %d events %q, want %d %q", len(got), got, len(tt.want), tt.want)
			}
			for i := range tt.want {
				if got[i].Event != tt.want[i].Event || string(got[i].Data) != string(tt.want[i].Data) {
					t.Errorf("event %d = {%q %q}, want {%q %q}",
						i, got[i].Event, got[i].Data, tt.want[i].Event, tt.want[i].Data)
				}
			}
		})
	}
}

func TestReader_LongLine(t *testing.T) {
	big := strings.Repeat("x", 1<<20) // 1 MB, well above bufio.Scanner's 64 KB limit
	got, err := readAll(t, "data: "+big+"\n\n")
	if err != io.EOF {
		t.Fatalf("want io.EOF, got %v", err)
	}
	if len(got) != 1 || string(got[0].Data) != big {
		t.Errorf("long line not read whole: %d events", len(got))
	}
}

func TestReader_TruncatedEvent(t *testing.T) {
	for _, input := range []string{"data: x", "data: x\n", "event: e\n"} {
		events, err := readAll(t, input)
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Errorf("%q: want io.ErrUnexpectedEOF, got %v", input, err)
		}
		if len(events) != 0 {
			t.Errorf("%q: incomplete event must not be returned, got %q", input, events)
		}
	}
}

// endless never ends a line, like a broken provider.
type endless struct{}

func (endless) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'a'
	}
	return len(p), nil
}

func TestReader_EventSizeLimit(t *testing.T) {
	old := maxEventBytes
	maxEventBytes = 1 << 10
	t.Cleanup(func() { maxEventBytes = old })

	line := "data: " + strings.Repeat("x", 300) + "\n"
	tests := []struct {
		name    string
		input   io.Reader
		wantErr error
	}{
		{"line without newline", io.MultiReader(strings.NewReader("data: "), endless{}), ErrEventTooLarge},
		{"many lines in one event", strings.NewReader(strings.Repeat(line, 5) + "\n"), ErrEventTooLarge},
		{"several events under the limit each", strings.NewReader(strings.Repeat(line+"\n", 5)), io.EOF},
		{"comments do not add up", strings.NewReader(strings.Repeat(": "+strings.Repeat("c", 300)+"\n", 10) + line + "\n"), io.EOF},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewReader(tt.input)
			var err error
			for range 100 {
				if _, err = r.Next(); err != nil {
					break
				}
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}
