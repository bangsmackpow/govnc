// Package relayws presents the OpenRMM RemoteSession WebSocket relay as an
// io.ReadWriteCloser byte stream for RFB. Bytes are chunked into bounded binary
// WebSocket messages; incoming messages are concatenated into a byte stream.
package relayws

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/bangsmackpow/govnc/internal/relayuri"
)

const (
	maxWriteChunk = 64 * 1024
	readLimit     = 4 * 1024 * 1024
)

// ConnectionError describes a relay connection failure and whether retrying is
// reasonable (network/timeout/429/5xx) or not (rejected ticket/ended session).
type ConnectionError struct {
	Message   string
	Transient bool
	Err       error
}

func (e *ConnectionError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Message, e.Err)
	}
	return e.Message
}

func (e *ConnectionError) Unwrap() error { return e.Err }

// Stream is a WebSocket-backed io.ReadWriteCloser.
type Stream struct {
	socket      *websocket.Conn
	readMu      sync.Mutex
	writeMu     sync.Mutex
	current     []byte
	closed      bool
	closeReason string
}

// Dial connects to a ws:// or wss:// relay. The bearer token is sent as an
// Authorization header and is never placed in the HTTP request line.
func Dial(rawURL, bearerToken string, timeout time.Duration) (*Stream, error) {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	target, err := relayuri.ParseRelayTarget(rawURL, bearerToken)
	if err != nil {
		return nil, &ConnectionError{Message: err.Error(), Transient: false, Err: err}
	}
	header := http.Header{}
	header.Set("User-Agent", "GoVNC/2.0")
	if target.Ticket != "" {
		header.Set("Authorization", "Bearer "+target.Ticket)
	}
	dialer := *websocket.DefaultDialer
	dialer.HandshakeTimeout = timeout
	socket, response, err := dialer.Dial(target.URL, header)
	if err != nil {
		status := 0
		if response != nil {
			status = response.StatusCode
		}
		return nil, classifyDialError(status, err)
	}
	socket.SetReadLimit(readLimit)
	return &Stream{socket: socket}, nil
}

func classifyDialError(status int, err error) error {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &ConnectionError{
			Message:   "the remote session ticket was rejected or has expired; start remote access again from the OpenRMM console",
			Transient: false,
			Err:       err,
		}
	case status == http.StatusNotFound || status == http.StatusGone:
		return &ConnectionError{
			Message:   "the remote session is no longer available; it may have been ended, expired, or failed to start on the endpoint",
			Transient: false,
			Err:       err,
		}
	case status == 0 || status == http.StatusTooManyRequests || status >= 500:
		return &ConnectionError{
			Message:   "could not connect to the OpenRMM remote relay",
			Transient: true,
			Err:       err,
		}
	default:
		return &ConnectionError{
			Message:   fmt.Sprintf("could not connect to the OpenRMM remote relay (HTTP %d)", status),
			Transient: false,
			Err:       err,
		}
	}
}

func (s *Stream) CloseReason() string {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	return s.closeReason
}

// Read returns bytes from the next binary WebSocket message(s).
func (s *Stream) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s.readMu.Lock()
	defer s.readMu.Unlock()
	for len(s.current) == 0 {
		if s.closed {
			return 0, io.EOF
		}
		messageType, data, err := s.socket.ReadMessage()
		if err != nil {
			s.closed = true
			if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				s.closeReason = "session closed"
				return 0, io.EOF
			}
			var closeErr *websocket.CloseError
			if errors.As(err, &closeErr) {
				s.closeReason = closeErr.Text
				if s.closeReason == "" {
					s.closeReason = "session closed"
				}
				return 0, io.EOF
			}
			s.closeReason = err.Error()
			return 0, err
		}
		if messageType == websocket.CloseMessage {
			s.closed = true
			s.closeReason = "session closed"
			return 0, io.EOF
		}
		if messageType == websocket.BinaryMessage || messageType == websocket.TextMessage {
			s.current = data
		}
	}
	n := copy(p, s.current)
	s.current = s.current[n:]
	return n, nil
}

// Write chunks p into bounded binary WebSocket messages.
func (s *Stream) Write(p []byte) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	written := 0
	for len(p) > 0 {
		chunk := p
		if len(chunk) > maxWriteChunk {
			chunk = chunk[:maxWriteChunk]
		}
		if err := s.socket.WriteMessage(websocket.BinaryMessage, chunk); err != nil {
			return written, fmt.Errorf("remote relay write failed: %w", err)
		}
		written += len(chunk)
		p = p[len(chunk):]
	}
	return written, nil
}

// SetDeadline sets both read and write deadlines on the WebSocket.
func (s *Stream) SetDeadline(deadline time.Time) error {
	if err := s.socket.SetReadDeadline(deadline); err != nil {
		return err
	}
	return s.socket.SetWriteDeadline(deadline)
}

func (s *Stream) SetReadDeadline(deadline time.Time) error {
	return s.socket.SetReadDeadline(deadline)
}

func (s *Stream) SetWriteDeadline(deadline time.Time) error {
	return s.socket.SetWriteDeadline(deadline)
}

// Close closes the WebSocket connection.
func (s *Stream) Close() error {
	s.readMu.Lock()
	s.closed = true
	s.readMu.Unlock()
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.socket.Close()
}

// StripFragment and FragmentParam are re-exported for callers that only have
// the relay stream URL as a string.
func StripFragment(raw string) string       { return relayuri.StripFragment(raw) }
func FragmentParam(raw, name string) string { return relayuri.FragmentParam(raw, name) }
func NormalizeFingerprint(value string) string {
	return relayuri.NormalizeFingerprint(strings.TrimSpace(value))
}
