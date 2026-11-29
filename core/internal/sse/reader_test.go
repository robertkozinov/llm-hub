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
