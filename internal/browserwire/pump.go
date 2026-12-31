package browserwire

import (
	"io"
	"sync"
	"time"
)

// Pump decouples reading from a byte stream with a dedicated goroutine so a
// caller can wait a bounded time for the first byte (to tell a browser viewer
// from a native RFB client) without corrupting the underlying stream or
// leaking concurrent readers. Reads after the probe consume buffered chunks
// in order.
type Pump struct {
	src      io.ReadWriteCloser
	chunks   chan []byte
	leftover []byte
	errMu    sync.Mutex
	readErr  error
}

// NewPump starts pumping bytes from src into an internal channel.
func NewPump(src io.ReadWriteCloser) *Pump {
	p := &Pump{src: src, chunks: make(chan []byte, 8)}
	go p.loop()
	return p
}

func (p *Pump) loop() {
	buf := make([]byte, 32*1024)
	for {
		n, err := p.src.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			p.chunks <- chunk
		}
		if err != nil {
			p.errMu.Lock()
			p.readErr = err
			p.errMu.Unlock()
			close(p.chunks)
			return
		}
	}
}

// PeekFirst returns the first unread byte, waiting up to timeout. When the
// timeout elapses first is false and no bytes are consumed; later reads still
// receive anything that arrives.
func (p *Pump) PeekFirst(timeout time.Duration) (byte, bool) {
	if len(p.leftover) > 0 {
		return p.leftover[0], true
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case chunk, ok := <-p.chunks:
		if !ok || len(chunk) == 0 {
			return 0, false
		}
		p.leftover = chunk
		return chunk[0], true
	case <-timer.C:
		return 0, false
	}
}

// Read returns pumped bytes in order.
func (p *Pump) Read(b []byte) (int, error) {
	for len(p.leftover) == 0 {
		chunk, ok := <-p.chunks
		if !ok {
			p.errMu.Lock()
			err := p.readErr
			p.errMu.Unlock()
			if err == nil {
				err = io.EOF
			}
			return 0, err
		}
		p.leftover = chunk
	}
	n := copy(b, p.leftover)
	p.leftover = p.leftover[n:]
	return n, nil
}

// Write writes directly to the underlying stream.
func (p *Pump) Write(b []byte) (int, error) {
	return p.src.Write(b)
}

// Close closes the underlying stream.
func (p *Pump) Close() error {
	return p.src.Close()
}
