package corgi

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// EventStream reads native task events or independent A2A events.
type EventStream struct {
	release func()
	native  func([]byte) (*Task, error)
	body    io.ReadCloser
	scanner *bufio.Scanner
	current StreamEvent
	err     error
	closed  bool
}

func newEventStream(body io.ReadCloser) *EventStream {
	scanner := bufio.NewScanner(body)
	// Allow large artifact payloads in SSE events (up to 16 MiB per line).
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	return &EventStream{
		body:    body,
		scanner: scanner,
	}
}

// Next advances to the next SSE event. It returns false when the stream ends or an error occurs.
// Call Err() after Next() returns false to distinguish normal EOF from an error.
func (s *EventStream) Next() bool {
	if s.closed || s.err != nil {
		return false
	}

	var dataLines []string
	for s.scanner.Scan() {
		line := strings.TrimSuffix(s.scanner.Text(), "\r")
		if line == "" {
			if len(dataLines) == 0 {
				continue
			}
			if s.decodeEvent(strings.Join(dataLines, "\n")) {
				return true
			}
			return false
		}
		// Comments start with ':'
		if strings.HasPrefix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "data:") {
			val := strings.TrimPrefix(line, "data:")
			val = strings.TrimPrefix(val, " ")
			dataLines = append(dataLines, val)
		}
	}

	if err := s.scanner.Err(); err != nil {
		s.err = fmt.Errorf("corgi: read SSE stream: %w", err)
		return false
	}

	// Flush trailing event if the stream ended without a final blank line.
	if len(dataLines) > 0 {
		return s.decodeEvent(strings.Join(dataLines, "\n"))
	}
	return false
}

func (s *EventStream) decodeEvent(payload string) bool {
	if s.native != nil {
		task, err := s.native([]byte(payload))
		s.err = err
		s.current = StreamEvent{Task: task}
		return err == nil
	}
	trimmed := strings.TrimSpace(payload)
	if trimmed == "" || trimmed == "[DONE]" {
		return false
	}

	var ev StreamEvent
	if err := json.Unmarshal([]byte(trimmed), &ev); err != nil {
		s.err = fmt.Errorf("corgi: decode SSE event JSON: %w", err)
		return false
	}

	// Support wrapped StreamEvent ({"task":...}, {"statusUpdate":...}, {"artifactUpdate":...}, {"message":...}).
	if ev.Task != nil || ev.StatusUpdate != nil || ev.ArtifactUpdate != nil || ev.Message != nil {
		s.current = ev
		return true
	}

	// Check if server emitted an inline error envelope inside SSE data.
	var errProbe struct {
		Error *rawErrorObject `json:"error,omitempty"`
	}
	if err := json.Unmarshal([]byte(trimmed), &errProbe); err == nil && errProbe.Error != nil {
		apiErr := &APIError{RawBody: trimmed}
		parseErrorPayload([]byte(trimmed), apiErr)
		s.err = apiErr
		return false
	}

	// Fallback: unwrapped Task object with id + status.state.
	var rawTask Task
	if err := json.Unmarshal([]byte(trimmed), &rawTask); err == nil && rawTask.ID != "" && rawTask.Status.State != "" {
		s.current = StreamEvent{Task: &rawTask}
		return true
	}

	s.err = fmt.Errorf("corgi: unrecognized SSE event payload: %s", trimmed)
	return false
}

// Event returns the most recently decoded StreamEvent from Next().
func (s *EventStream) Event() StreamEvent {
	return s.current
}

// Err returns any error encountered while reading or decoding the stream.
func (s *EventStream) Err() error {
	return s.err
}

// Close closes the underlying HTTP response body.
func (s *EventStream) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	if s.release != nil {
		s.release()
	}
	if s.body != nil {
		return s.body.Close()
	}
	return nil
}
