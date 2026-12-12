package streaming

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// DefaultMaxLineBytes is the safety ceiling for a single streamed line. It
// replaces bufio.Scanner's 1 MiB cap, which real payloads exceed: a Responses
// API response.completed / output_item.done event, or an Ollama tool call with
// a large argument, legitimately runs past it, and the whole turn then failed
// with bufio.ErrTooLong. The ceiling is still a ceiling — an unterminated line
// is a broken stream, not a payload.
const DefaultMaxLineBytes = 32 * 1024 * 1024

// Event is one parsed SSE event. Data joins multiple `data:` lines (per the
// SSE spec, consecutive data: lines within one event are newline-joined).
type Event struct {
	ID    string
	Event string
	Data  string
}

// LineReader reads newline-delimited lines from r without bufio.Scanner's
// per-line buffer limit. A line may reach DefaultMaxLineBytes; beyond that
// the read fails rather than growing without bound.
//
// Both wire formats marshal consumes use it: SSE (the Decoder below) and
// Ollama's NDJSON stream.
type LineReader struct {
	reader *bufio.Reader
	line   string
	max    int
	err    error
}

func NewLineReader(r io.Reader) *LineReader {
	return &LineReader{reader: bufio.NewReaderSize(r, 64*1024), max: DefaultMaxLineBytes}
}

// Next advances to the next line. Returns false at EOF or on a read error;
// Err distinguishes the two.
func (l *LineReader) Next() bool {
	if l.err != nil {
		return false
	}
	line, err := l.readLine()
	if err != nil {
		if !errors.Is(err, io.EOF) {
			l.err = err
		}
		return false
	}
	l.line = line
	return true
}

// Line returns the current line with its terminator removed.
func (l *LineReader) Line() string { return l.line }

// Err reports the first non-EOF read error.
func (l *LineReader) Err() error { return l.err }

func (l *LineReader) readLine() (string, error) {
	var acc []byte
	for {
		chunk, err := l.reader.ReadSlice('\n')
		if len(acc)+len(chunk) > l.max {
			return "", fmt.Errorf("streaming: line exceeds %d bytes", l.max)
		}
		acc = append(acc, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			// The line is longer than the read buffer: keep accumulating
			// instead of failing the way bufio.Scanner would.
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		if len(acc) == 0 {
			return "", io.EOF
		}
		if n := len(acc); acc[n-1] == '\n' {
			acc = acc[:n-1]
			if n := len(acc); n > 0 && acc[n-1] == '\r' {
				acc = acc[:n-1]
			}
		}
		return string(acc), nil
	}
}

// Decoder reads Server-Sent Events from r. It knows nothing about the
// payload format inside Data — callers decide how to interpret it.
type Decoder struct {
	lines *LineReader
	event Event
	err   error
}

func NewDecoder(r io.Reader) *Decoder {
	return &Decoder{lines: NewLineReader(r)}
}

// Next advances to the next event. Returns false at EOF or on read error;
// check Err() to distinguish the two.
func (d *Decoder) Next() bool {
	d.event = Event{}
	var dataLines []string
	sawAny := false

	for d.lines.Next() {
		line := d.lines.Line()
		if line == "" {
			if sawAny {
				d.event.Data = strings.Join(dataLines, "\n")
				return true
			}
			continue
		}
		sawAny = true
		switch {
		case strings.HasPrefix(line, "data:"):
			dataLines = append(dataLines, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		case strings.HasPrefix(line, "event:"):
			d.event.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "id:"):
			d.event.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, ":"):
			// comment/heartbeat line — ignore
		}
	}

	if err := d.lines.Err(); err != nil {
		d.err = err
		return false
	}
	if sawAny {
		d.event.Data = strings.Join(dataLines, "\n")
		return true
	}
	return false
}

func (d *Decoder) Event() Event { return d.event }
func (d *Decoder) Err() error   { return d.err }
