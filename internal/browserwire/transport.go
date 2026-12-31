// Package browserwire implements the encrypted application-layer transport
// used by GoVNC's browser viewer mode. The GoVNC server and the browser viewer
// share a 32-byte session key that is never sent to the relay; every frame is
// encrypted with AES-256-GCM using a lane-prefixed counter nonce.
package browserwire

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
)

const (
	// Preamble is the plaintext client greeting that selects browser mode.
	Preamble = "GOVNC-BROWSER 1\n"
	// ProtocolVersion is the browser transport protocol version.
	ProtocolVersion = 1
	// KeySize is the required session key length in bytes.
	KeySize = 32
	// MaxFrameBytes limits a single decrypted message.
	MaxFrameBytes = 64 * 1024 * 1024
	// TagSize is the AES-GCM authentication tag length.
	TagSize   = 16
	nonceSize = 12
)

// Message type bytes carried as the first byte of each decrypted frame.
const (
	MsgServerHello     byte = 0x01
	MsgClientHello     byte = 0x02
	MsgFrameUpdate     byte = 0x10
	MsgCursorUpdate    byte = 0x11
	MsgClipboard       byte = 0x12
	MsgEnd             byte = 0x13
	MsgPong            byte = 0x15
	MsgPointer         byte = 0x21
	MsgKey             byte = 0x22
	MsgClientClipboard byte = 0x23
	MsgRequestFull     byte = 0x24
	MsgPing            byte = 0x25
)

// Sender identifies which side produces a frame, separating nonce lanes so the
// server and browser counters never collide under the same session key.
type Sender uint8

const (
	SenderClient Sender = iota + 1
	SenderServer
)

func (s Sender) lane() [4]byte {
	if s == SenderServer {
		return [4]byte{'S', 'E', 'R', 'V'}
	}
	return [4]byte{'C', 'L', 'N', 'T'}
}

// Encoder seals plaintext messages into length-prefixed encrypted frames.
type Encoder struct {
	aead    cipher.AEAD
	lane    [4]byte
	counter uint64
}

// NewEncoder creates an encoder for frames sent by sender.
func NewEncoder(key []byte, sender Sender) (*Encoder, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	return &Encoder{aead: aead, lane: sender.lane()}, nil
}

// Encode encrypts plaintext and returns one framed message:
// [4-byte big-endian sealed length][12-byte nonce][sealed ciphertext+tag].
func (e *Encoder) Encode(plaintext []byte) ([]byte, error) {
	if len(plaintext) > MaxFrameBytes {
		return nil, fmt.Errorf("browser frame exceeds %d bytes", MaxFrameBytes)
	}
	if e.counter == ^uint64(0) {
		return nil, errors.New("browser frame counter exhausted")
	}
	var nonce [nonceSize]byte
	copy(nonce[:4], e.lane[:])
	binary.BigEndian.PutUint64(nonce[4:], e.counter)
	sealed := e.aead.Seal(nil, nonce[:], plaintext, nil)
	e.counter++
	out := make([]byte, 4+nonceSize+len(sealed))
	binary.BigEndian.PutUint32(out[:4], uint32(len(sealed)))
	copy(out[4:4+nonceSize], nonce[:])
	copy(out[4+nonceSize:], sealed)
	return out, nil
}

// Decoder verifies and opens frames sent by the peer.
type Decoder struct {
	aead    cipher.AEAD
	lane    [4]byte
	counter uint64
}

// NewDecoder creates a decoder for frames sent by sender.
func NewDecoder(key []byte, sender Sender) (*Decoder, error) {
	aead, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	return &Decoder{aead: aead, lane: sender.lane()}, nil
}

// DecodeFrame reads and authenticates one frame from r.
func (d *Decoder) DecodeFrame(r io.Reader) ([]byte, error) {
	var length [4]byte
	if _, err := io.ReadFull(r, length[:]); err != nil {
		return nil, err
	}
	sealedLen := int(binary.BigEndian.Uint32(length[:]))
	if sealedLen < TagSize || sealedLen > MaxFrameBytes+TagSize {
		return nil, fmt.Errorf("invalid browser frame length %d", sealedLen)
	}
	var nonce [nonceSize]byte
	if _, err := io.ReadFull(r, nonce[:]); err != nil {
		return nil, err
	}
	if nonce[0] != d.lane[0] || nonce[1] != d.lane[1] || nonce[2] != d.lane[2] || nonce[3] != d.lane[3] {
		return nil, errors.New("browser frame direction mismatch")
	}
	expected := d.counter
	if binary.BigEndian.Uint64(nonce[4:]) != expected {
		return nil, errors.New("browser frame counter mismatch")
	}
	buf := make([]byte, sealedLen)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	plaintext, err := d.aead.Open(nil, nonce[:], buf, nil)
	if err != nil {
		return nil, errors.New("browser frame authentication failed")
	}
	d.counter++
	return plaintext, nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("browser key must be %d bytes", KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Conn is a framed, encrypted message stream over an underlying byte stream.
type Conn struct {
	enc     *Encoder
	dec     *Decoder
	r       io.Reader
	w       io.Writer
	writeMu sync.Mutex
}

// NewConn builds a bidirectional encrypted connection. sender is the side
// producing outgoing frames on this connection.
func NewConn(key []byte, sender Sender, r io.Reader, w io.Writer) (*Conn, error) {
	enc, err := NewEncoder(key, sender)
	if err != nil {
		return nil, err
	}
	peer := SenderServer
	if sender == SenderServer {
		peer = SenderClient
	}
	dec, err := NewDecoder(key, peer)
	if err != nil {
		return nil, err
	}
	return &Conn{enc: enc, dec: dec, r: r, w: w}, nil
}

// WriteMessage encrypts one plaintext message and writes the framed bytes.
func (c *Conn) WriteMessage(plaintext []byte) error {
	frame, err := c.enc.Encode(plaintext)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = c.w.Write(frame)
	return err
}

// ReadMessage reads and decrypts the next plaintext message.
func (c *Conn) ReadMessage() ([]byte, error) {
	return c.dec.DecodeFrame(c.r)
}
