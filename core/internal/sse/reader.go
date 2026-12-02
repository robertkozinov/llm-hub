// Package sse reads and writes Server-Sent Events streams
// (https://html.spec.whatwg.org/multipage/server-sent-events.html).
package sse

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"io"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
)

var ErrEventTooLarge = errors.New("sse: event is too large")

type Event struct {
	Event string
	Data  []byte // "data:" lines joined with "\n"
}

type Reader struct {
	br       *bufio.Reader
	maxEvent int
}

// NewReader limits one event to maxEvent bytes, so that a provider that never ends
// a line or an event cannot exhaust gateway memory. Zero means defaults.MaxEventBytes.
func NewReader(r io.Reader, maxEvent int) *Reader {
	return &Reader{br: bufio.NewReader(r), maxEvent: cmp.Or(maxEvent, defaults.MaxEventBytes)}
}

// Next returns the next event.
//
// It returns io.EOF if the stream ended exactly at an event boundary and
// io.ErrUnexpectedEOF if it ended in the middle of an event.
// Events without "data:" lines are skipped.
func (r *Reader) Next() (Event, error) {
	var (
		ev      Event
		data    []byte
		hasData bool // an empty "data:" line still counts as data
		started bool // at least one field seen: EOF now means truncation
	)

	for {
		line, err := r.readLine(r.maxEvent - len(data))
		if err != nil {
			if err == io.EOF {
				if len(line) == 0 && !started {
					return Event{}, io.EOF
				}
				return Event{}, io.ErrUnexpectedEOF
			}
			return Event{}, err
		}

		line = bytes.TrimSuffix(line, []byte("\n"))
		line = bytes.TrimSuffix(line, []byte("\r"))

		if len(line) == 0 {
			if hasData {
				ev.Data = data
				return ev, nil
			}
			ev, started = Event{}, false
			continue
		}

		if line[0] == ':' {
			continue
		}

		started = true
		field, value, _ := bytes.Cut(line, []byte(":"))
		// The spec strips exactly one leading space.
		value = bytes.TrimPrefix(value, []byte(" "))

		switch string(field) {
		case "data":
			if hasData {
				data = append(data, '\n')
			}
			data = append(data, value...)
			hasData = true
		case "event":
			ev.Event = string(value)
		}
	}
}

// readLine is ReadBytes('\n') that gives up after limit bytes.
// Not bufio.Scanner: its 64 KB line limit is too small for base64 or tool call arguments.
func (r *Reader) readLine(limit int) ([]byte, error) {
	var line []byte
	for {
		part, err := r.br.ReadSlice('\n')
		if len(line)+len(part) > limit {
			return nil, ErrEventTooLarge
		}
		line = append(line, part...)
		if err != bufio.ErrBufferFull {
			return line, err
		}
	}
}
