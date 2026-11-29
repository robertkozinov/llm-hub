// Package sse reads and writes Server-Sent Events streams
// (https://html.spec.whatwg.org/multipage/server-sent-events.html).
package sse

import (
	"bufio"
	"bytes"
	"io"
)

type Event struct {
	Event string
	Data  []byte // "data:" lines joined with "\n"
}

type Reader struct {
	br *bufio.Reader
}

func NewReader(r io.Reader) *Reader {
	return &Reader{br: bufio.NewReader(r)}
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
		// Not bufio.Scanner: its 64 KB line limit is too small for base64 or tool call arguments.
		line, err := r.br.ReadBytes('\n')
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
