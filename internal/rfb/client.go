package rfb

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"image"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bangsmackpow/govnc/internal/relayuri"
	"github.com/bangsmackpow/govnc/internal/relayws"
	"github.com/bangsmackpow/govnc/internal/zrle"
)

// Options configures an RFB client connection.
type Options struct {
	Host string
	Port int

	RelayURL string
	Ticket   string

	TrustedFingerprint string
	Username           string
	Password           string
	HasUsername        bool
	HasPassword        bool
	Shared             bool
	DisableVeNCrypt    bool

	ConnectTimeout   time.Duration
	HandshakeTimeout time.Duration

	PasswordPrompt    func() (string, error)
	CredentialsPrompt func() (username, password string, err error)
	CertificatePrompt CertificatePrompt
}

// CursorImage is a remote cursor decoded from the Cursor pseudo-encoding.
type CursorImage struct {
	HotspotX int
	HotspotY int
	Width    int
	Height   int
	Image    *image.RGBA
}

// ServerMessage is one event read from the RFB server.
type ServerMessage struct {
	Type         string // update, cursor, clipboard, bell
	Updated      bool
	Resized      bool
	LastEncoding string
	Cursor       *CursorImage
	Clipboard    string
}

// Stats is a snapshot of client-side traffic and framebuffer counters.
type Stats struct {
	BytesIn  int64
	BytesOut int64
	Frames   uint64
	Width    int
	Height   int
	Desktop  string
}

// ProtocolError is a malformed or unsupported RFB server message.
type ProtocolError struct{ Message string }

func (e *ProtocolError) Error() string { return e.Message }

// AuthError reports failed VNC/Plain authentication.
type AuthError struct {
	Message string
	Method  string
}

func (e *AuthError) Error() string { return e.Message }

// ConnectError wraps transport/setup failures with retry classification.
type ConnectError struct {
	Message   string
	Transient bool
	Err       error
}

func (e *ConnectError) Error() string {
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}

func (e *ConnectError) Unwrap() error { return e.Err }

type veNCryptUnavailableError struct {
	message           string
	fallbackAvailable bool
}

func (e *veNCryptUnavailableError) Error() string { return e.message }

type deadlineStream interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}

// Client is an RFB client and framebuffer connection.
type Client struct {
	opts Options

	stream         io.ReadWriteCloser
	reader         *wireReader
	writeMu        sync.Mutex
	fbMu           sync.RWMutex
	fb             *image.RGBA
	width          int
	height         int
	desktopName    string
	securityDesc   string
	tlsFingerprint string
	protocolMinor  int
	connected      bool
	closed         bool

	zlibDecoder            *zrle.ZlibStreamDecoder
	utf8ClipboardSupported bool
	lastEncoding           string
	bytesWritten           atomic.Int64
	frames                 atomic.Uint64
}

// Dial connects via TCP or the OpenRMM WebSocket relay and completes the RFB
// handshake, pixel-format/encoding negotiation, and initial update request.
func Dial(ctx context.Context, opts Options) (*Client, error) {
	if opts.ConnectTimeout <= 0 {
		opts.ConnectTimeout = 10 * time.Second
	}
	if opts.HandshakeTimeout <= 0 {
		opts.HandshakeTimeout = 10 * time.Second
	}
	if opts.Port == 0 {
		opts.Port = 5900
	}
	client, err := connectOnce(ctx, opts)
	if err == nil {
		return client, nil
	}
	var unavailable *veNCryptUnavailableError
	if errors.As(err, &unavailable) && unavailable.fallbackAvailable && !opts.DisableVeNCrypt && opts.TrustedFingerprint == "" {
		fallback := opts
		fallback.DisableVeNCrypt = true
		return connectOnce(ctx, fallback)
	}
	return nil, err
}

func connectOnce(ctx context.Context, opts Options) (*Client, error) {
	var transport deadlineStream
	if strings.TrimSpace(opts.RelayURL) != "" {
		target, err := relayuri.ParseRelayTarget(opts.RelayURL, opts.Ticket)
		if err != nil {
			return nil, &ConnectError{Message: err.Error(), Transient: false, Err: err}
		}
		if opts.TrustedFingerprint == "" && target.Fingerprint != "" {
			opts.TrustedFingerprint = target.Fingerprint
		}
		stream, err := relayws.Dial(opts.RelayURL, opts.Ticket, opts.ConnectTimeout)
		if err != nil {
			var relayErr *relayws.ConnectionError
			if errors.As(err, &relayErr) {
				return nil, &ConnectError{Message: relayErr.Message, Transient: relayErr.Transient, Err: relayErr.Err}
			}
			return nil, &ConnectError{Message: "could not connect to the OpenRMM remote relay", Transient: true, Err: err}
		}
		transport = stream
	} else {
		if strings.TrimSpace(opts.Host) == "" {
			return nil, &ConnectError{Message: "host is required", Transient: false}
		}
		address := net.JoinHostPort(opts.Host, strconv.Itoa(opts.Port))
		dialer := net.Dialer{Timeout: opts.ConnectTimeout}
		conn, err := dialer.DialContext(ctx, "tcp", address)
		if err != nil {
			return nil, &ConnectError{Message: "connect to " + address, Transient: true, Err: err}
		}
		transport = conn
	}
	deadline := time.Now().Add(opts.HandshakeTimeout)
	_ = transport.SetDeadline(deadline)
	c := &Client{opts: opts, stream: transport, reader: newWireReader(transport)}
	if err := c.completeConnect(ctx, transport); err != nil {
		_ = c.stream.Close()
		return nil, err
	}
	if stream, ok := c.stream.(deadlineStream); ok {
		_ = stream.SetDeadline(time.Time{})
	}
	return c, nil
}

func (c *Client) completeConnect(ctx context.Context, raw deadlineStream) error {
	if err := c.doHandshake(ctx, raw); err != nil {
		return err
	}
	shared := byte(0)
	if c.opts.Shared {
		shared = 1
	}
	if err := c.write([]byte{shared}); err != nil {
		return err
	}
	width, err := c.reader.readU16()
	if err != nil {
		return err
	}
	height, err := c.reader.readU16()
	if err != nil {
		return err
	}
	if err := validateDimensions(width, height); err != nil {
		return err
	}
	if err := c.reader.skip(16); err != nil {
		return err
	}
	nameLength, err := c.reader.readU32()
	if err != nil {
		return err
	}
	if nameLength > 1024*1024 {
		return &ProtocolError{"server sent an oversized desktop name"}
	}
	nameBytes, err := c.reader.readBytes(int(nameLength))
	if err != nil {
		return err
	}
	c.desktopName = decodeLatin1(nameBytes)
	c.width, c.height = width, height
	c.fb = image.NewRGBA(image.Rect(0, 0, width, height))
	c.connected = true
	if err := c.sendSetPixelFormat(); err != nil {
		return err
	}
	if err := c.sendSetEncodings(); err != nil {
		return err
	}
	return c.RequestUpdate(false, 0, 0, width, height)
}

func (c *Client) doHandshake(ctx context.Context, raw deadlineStream) error {
	greeting, err := c.reader.readBytes(12)
	if err != nil {
		return err
	}
	version := string(greeting)
	if len(version) != 12 || !strings.HasPrefix(version, "RFB ") || version[7] != '.' || version[11] != '\n' {
		return &ProtocolError{"the server did not send a valid RFB greeting"}
	}
	major, err1 := strconv.Atoi(version[4:7])
	minor, err2 := strconv.Atoi(version[8:11])
	if err1 != nil || err2 != nil || major != 3 {
		return &ProtocolError{"unsupported RFB protocol version: " + strings.TrimSpace(version)}
	}
	switch minor {
	case 8:
		c.protocolMinor = 8
	case 7:
		c.protocolMinor = 7
	default:
		c.protocolMinor = 3
	}
	if err := c.write([]byte(fmt.Sprintf("RFB 003.00%d\n", c.protocolMinor))); err != nil {
		return err
	}
	if c.protocolMinor == 3 {
		return c.doSecurity33(ctx, raw)
	}
	return c.doSecurity37Or38(ctx, raw)
}

func (c *Client) doSecurity33(ctx context.Context, raw deadlineStream) error {
	securityType, err := c.reader.readU32()
	if err != nil {
		return err
	}
	switch securityType {
	case 0:
		reason, _ := c.readReasonString()
		return &ConnectError{Message: "server refused connection: " + reason}
	case securityNone:
		c.securityDesc = "None"
		return nil
	case securityVNCAuth:
		c.securityDesc = "VNC authentication"
		if err := c.doVNCAuthentication(); err != nil {
			return err
		}
		return c.readSecurityResult(false, "vnc-password")
	case securityVeNCrypt:
		return c.doVeNCrypt(ctx, raw, false)
	default:
		return &ConnectError{Message: fmt.Sprintf("server requires unsupported security type %d", securityType)}
	}
}

func (c *Client) doSecurity37Or38(ctx context.Context, raw deadlineStream) error {
	count, err := c.reader.readU8()
	if err != nil {
		return err
	}
	if count == 0 {
		reason, _ := c.readReasonString()
		return &ConnectError{Message: "server refused connection: " + reason}
	}
	types, err := c.reader.readBytes(int(count))
	if err != nil {
		return err
	}
	hasNone := false
	hasVncAuth := false
	hasVeNCrypt := false
	names := make([]string, 0, len(types))
	for _, securityType := range types {
		switch securityType {
		case securityNone:
			hasNone = true
		case securityVNCAuth:
			hasVncAuth = true
		case securityVeNCrypt:
			hasVeNCrypt = true
		}
		names = append(names, strconv.Itoa(int(securityType)))
	}
	classicAvailable := hasNone || hasVncAuth
	if hasVeNCrypt && !c.opts.DisableVeNCrypt {
		if err := c.write([]byte{securityVeNCrypt}); err != nil {
			return err
		}
		return c.doVeNCrypt(ctx, raw, classicAvailable)
	}
	chosen := byte(0)
	switch {
	case c.opts.HasPassword && hasVncAuth:
		chosen = securityVNCAuth
	case hasNone:
		chosen = securityNone
	case hasVncAuth:
		chosen = securityVNCAuth
	default:
		return &ConnectError{Message: "server offered only unsupported security types (" + strings.Join(names, ", ") + ")"}
	}
	if err := c.write([]byte{chosen}); err != nil {
		return err
	}
	if chosen == securityNone {
		c.securityDesc = "None"
		if c.protocolMinor == 8 {
			return c.readSecurityResult(true, "none")
		}
		return nil
	}
	c.securityDesc = "VNC authentication"
	if err := c.doVNCAuthentication(); err != nil {
		return err
	}
	return c.readSecurityResult(c.protocolMinor == 8, "vnc-password")
}

func (c *Client) doVeNCrypt(ctx context.Context, raw deadlineStream, fallbackAvailable bool) error {
	major, err := c.reader.readU8()
	if err != nil {
		return err
	}
	minor, err := c.reader.readU8()
	if err != nil {
		return err
	}
	if major != 0 || minor < 2 {
		_ = c.write([]byte{0, 0})
		return &veNCryptUnavailableError{
			message:           fmt.Sprintf("server offered unsupported VeNCrypt version %d.%d", major, minor),
			fallbackAvailable: fallbackAvailable,
		}
	}
	if err := c.write([]byte{0, 2}); err != nil {
		return err
	}
	versionAck, err := c.reader.readU8()
	if err != nil {
		return err
	}
	if versionAck != 0 {
		return &veNCryptUnavailableError{message: "server rejected VeNCrypt 0.2 version negotiation", fallbackAvailable: fallbackAvailable}
	}
	subtypeCount, err := c.reader.readU8()
	if err != nil {
		return err
	}
	if subtypeCount == 0 {
		return &veNCryptUnavailableError{message: "server offered no VeNCrypt sub-types", fallbackAvailable: fallbackAvailable}
	}
	offered := make([]uint32, subtypeCount)
	for i := range offered {
		value, err := c.reader.readU32()
		if err != nil {
			return err
		}
		offered[i] = value
	}
	preference := []uint32{veNCryptX509Vnc, veNCryptX509Plain, veNCryptX509None}
	if c.opts.HasUsername {
		preference = []uint32{veNCryptX509Plain, veNCryptX509Vnc, veNCryptX509None}
	}
	chosen := uint32(0)
	for _, preferred := range preference {
		for _, candidate := range offered {
			if candidate == preferred {
				chosen = preferred
				break
			}
		}
		if chosen != 0 {
			break
		}
	}
	if chosen == 0 {
		list := make([]string, len(offered))
		for i, value := range offered {
			list[i] = strconv.FormatUint(uint64(value), 10)
		}
		return &veNCryptUnavailableError{
			message:           "server offered only unsupported VeNCrypt sub-types (" + strings.Join(list, ", ") + ")",
			fallbackAvailable: fallbackAvailable,
		}
	}
	var choice [4]byte
	putU32(choice[:], chosen)
	if err := c.write(choice[:]); err != nil {
		return err
	}
	tlsAck, err := c.reader.readU8()
	if err != nil {
		return err
	}
	if tlsAck != 1 {
		return &ConnectError{Message: fmt.Sprintf("server could not initialize TLS (VeNCrypt acknowledgement %d)", tlsAck)}
	}
	if err := c.upgradeToTLS(ctx, raw); err != nil {
		return err
	}
	switch chosen {
	case veNCryptX509None:
		c.securityDesc = "VeNCrypt X509None (TLS)"
		return c.readSecurityResult(c.protocolMinor == 8, "none")
	case veNCryptX509Vnc:
		c.securityDesc = "VeNCrypt X509Vnc (TLS)"
		if err := c.doVNCAuthentication(); err != nil {
			return err
		}
		return c.readSecurityResult(c.protocolMinor == 8, "vnc-password")
	case veNCryptX509Plain:
		c.securityDesc = "VeNCrypt X509Plain (TLS)"
		if err := c.doPlainAuthentication(); err != nil {
			return err
		}
		return c.readSecurityResult(c.protocolMinor == 8, "plain")
	default:
		return &ProtocolError{fmt.Sprintf("unsupported VeNCrypt subtype %d", chosen)}
	}
}

func (c *Client) upgradeToTLS(ctx context.Context, raw deadlineStream) error {
	host := c.opts.Host
	if host == "" {
		if target, err := relayuri.ParseRelayTarget(c.opts.RelayURL, c.opts.Ticket); err == nil {
			if parsed, err := parseHost(target.URL); err == nil {
				host = parsed
			}
		}
	}
	config, err := clientTLSConfig(host, c.opts.TrustedFingerprint, c.opts.CertificatePrompt)
	if err != nil {
		return err
	}
	tlsConn := tls.Client(&streamNetConn{stream: raw}, config)
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		return &ConnectError{Message: "TLS handshake failed", Transient: true, Err: err}
	}
	state := tlsConn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return &ConnectError{Message: "the server did not present a TLS certificate"}
	}
	// Capture the fingerprint after successful trust/pin validation.
	info, err := CertificateInfoFor(state.PeerCertificates, host)
	if err != nil {
		return err
	}
	c.tlsFingerprint = info.FingerprintSHA256
	c.stream = tlsConn
	c.reader = newWireReader(tlsConn)
	return nil
}

// streamNetConn adapts a plain stream (for example the relay WebSocket stream)
// to the net.Conn shape required by crypto/tls.
type streamNetConn struct {
	stream io.ReadWriteCloser
}

func (c *streamNetConn) Read(p []byte) (int, error)  { return c.stream.Read(p) }
func (c *streamNetConn) Write(p []byte) (int, error) { return c.stream.Write(p) }
func (c *streamNetConn) Close() error                { return c.stream.Close() }
func (c *streamNetConn) LocalAddr() net.Addr         { return streamAddr("local") }
func (c *streamNetConn) RemoteAddr() net.Addr        { return streamAddr("remote") }
func (c *streamNetConn) SetDeadline(t time.Time) error {
	if setter, ok := c.stream.(interface{ SetDeadline(time.Time) error }); ok {
		return setter.SetDeadline(t)
	}
	return nil
}
func (c *streamNetConn) SetReadDeadline(t time.Time) error {
	if setter, ok := c.stream.(interface{ SetReadDeadline(time.Time) error }); ok {
		return setter.SetReadDeadline(t)
	}
	return c.SetDeadline(t)
}
func (c *streamNetConn) SetWriteDeadline(t time.Time) error {
	if setter, ok := c.stream.(interface{ SetWriteDeadline(time.Time) error }); ok {
		return setter.SetWriteDeadline(t)
	}
	return c.SetDeadline(t)
}

type streamAddr string

func (a streamAddr) Network() string { return "stream" }
func (a streamAddr) String() string  { return string(a) }

func parseHost(rawURL string) (string, error) {
	stripped := relayuri.StripFragment(rawURL)
	// Avoid importing net/url twice in call sites; net/http parsing is enough.
	hostPort := stripped
	if idx := strings.Index(hostPort, "://"); idx >= 0 {
		hostPort = hostPort[idx+3:]
	}
	if slash := strings.IndexByte(hostPort, '/'); slash >= 0 {
		hostPort = hostPort[:slash]
	}
	if host, _, err := net.SplitHostPort(hostPort); err == nil {
		return host, nil
	}
	return hostPort, nil
}

func (c *Client) doVNCAuthentication() error {
	password := c.opts.Password
	if !c.opts.HasPassword {
		if c.opts.PasswordPrompt == nil {
			return &ConnectError{Message: "this server requires a VNC password, but none was supplied"}
		}
		prompted, err := c.opts.PasswordPrompt()
		if err != nil {
			return err
		}
		password = prompted
		c.opts.Password = password
		c.opts.HasPassword = true
	}
	challenge, err := c.reader.readBytes(16)
	if err != nil {
		return err
	}
	response, err := VNCAuthResponse(password, challenge)
	if err != nil {
		return err
	}
	return c.write(response)
}

func (c *Client) doPlainAuthentication() error {
	username, password := c.opts.Username, c.opts.Password
	if !c.opts.HasUsername || !c.opts.HasPassword {
		if c.opts.CredentialsPrompt == nil {
			return &ConnectError{Message: "this server requires a username and password (VeNCrypt TLS Plain), but none were supplied"}
		}
		var err error
		username, password, err = c.opts.CredentialsPrompt()
		if err != nil {
			return err
		}
		c.opts.Username, c.opts.Password = username, password
		c.opts.HasUsername, c.opts.HasPassword = true, true
	}
	usernameBytes := []byte(username)
	passwordBytes := []byte(password)
	if len(usernameBytes) > 4096 || len(passwordBytes) > 4096 {
		return &ConnectError{Message: "the username or password is too long for VeNCrypt Plain authentication"}
	}
	message := make([]byte, 8+len(usernameBytes)+len(passwordBytes))
	putU32(message[0:4], uint32(len(usernameBytes)))
	putU32(message[4:8], uint32(len(passwordBytes)))
	copy(message[8:], usernameBytes)
	copy(message[8+len(usernameBytes):], passwordBytes)
	return c.write(message)
}

func (c *Client) readSecurityResult(readReason bool, method string) error {
	result, err := c.reader.readU32()
	if err != nil {
		return err
	}
	if result == 0 {
		return nil
	}
	reason := ""
	if readReason {
		reason, _ = c.readReasonString()
	}
	message := "Authentication failed:"
	switch method {
	case "plain":
		message += " incorrect username or password."
	case "none":
		message += " the server rejected the connection."
	default:
		message += " incorrect VNC password."
	}
	if reason != "" {
		message = "Authentication failed: " + reason
	}
	return &AuthError{Message: message, Method: method}
}

func (c *Client) readReasonString() (string, error) {
	length, err := c.reader.readU32()
	if err != nil {
		return "", err
	}
	if length > maxReasonBytes {
		return "", &ProtocolError{"server sent an oversized failure reason"}
	}
	data, err := c.reader.readBytes(int(length))
	if err != nil {
		return "", err
	}
	return decodeLatin1(data), nil
}

func (c *Client) write(p []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.stream == nil {
		return errors.New("RFB connection is closed")
	}
	if err := writeAll(c.stream, p); err != nil {
		return err
	}
	c.bytesWritten.Add(int64(len(p)))
	return nil
}

func (c *Client) sendSetPixelFormat() error {
	var message [20]byte
	message[0] = 0
	message[4] = 32
	message[5] = 24
	message[6] = 0
	message[7] = 1
	putU16(message[8:10], 255)
	putU16(message[10:12], 255)
	putU16(message[12:14], 255)
	message[14] = 16
	message[15] = 8
	message[16] = 0
	return c.write(message[:])
}

func (c *Client) sendSetEncodings() error {
	encodings := []int32{
		EncodingZRLE, EncodingHextile, EncodingCopyRect, EncodingRRE, EncodingRaw,
		EncodingDesktopSize, EncodingCursor, EncodingClipboardUtf8,
	}
	message := make([]byte, 4+len(encodings)*4)
	message[0] = 2
	putU16(message[2:4], len(encodings))
	for i, encoding := range encodings {
		putU32(message[4+i*4:], uint32(encoding))
	}
	return c.write(message)
}

// RequestUpdate sends FramebufferUpdateRequest.
func (c *Client) RequestUpdate(incremental bool, x, y, width, height int) error {
	var message [10]byte
	message[0] = 3
	if incremental {
		message[1] = 1
	}
	putU16(message[2:4], x)
	putU16(message[4:6], y)
	putU16(message[6:8], width)
	putU16(message[8:10], height)
	return c.write(message[:])
}

// ReadServerMessage processes one server message and returns its event.
func (c *Client) ReadServerMessage() (ServerMessage, error) {
	messageType, err := c.reader.readU8()
	if err != nil {
		return ServerMessage{}, err
	}
	switch messageType {
	case 0:
		return c.handleFramebufferUpdate()
	case 1:
		if err := c.reader.skip(1); err != nil {
			return ServerMessage{}, err
		}
		if _, err := c.reader.readU16(); err != nil {
			return ServerMessage{}, err
		}
		count, err := c.reader.readU16()
		if err != nil {
			return ServerMessage{}, err
		}
		if err := c.reader.skip(count * 6); err != nil {
			return ServerMessage{}, err
		}
		return c.ReadServerMessage()
	case 2:
		return ServerMessage{Type: "bell"}, nil
	case 3:
		if err := c.reader.skip(3); err != nil {
			return ServerMessage{}, err
		}
		length, err := c.reader.readU32()
		if err != nil {
			return ServerMessage{}, err
		}
		if length > 16*1024*1024 {
			return ServerMessage{}, &ProtocolError{"server sent an oversized clipboard text"}
		}
		data, err := c.reader.readBytes(int(length))
		if err != nil {
			return ServerMessage{}, err
		}
		text := decodeLatin1(data)
		if c.utf8ClipboardSupported {
			text = string(data)
		}
		return ServerMessage{Type: "clipboard", Clipboard: text}, nil
	default:
		return ServerMessage{}, &ProtocolError{fmt.Sprintf("unexpected server message type %d", messageType)}
	}
}

func (c *Client) handleFramebufferUpdate() (ServerMessage, error) {
	if err := c.reader.skip(1); err != nil {
		return ServerMessage{}, err
	}
	rectangleCount, err := c.reader.readU16()
	if err != nil {
		return ServerMessage{}, err
	}
	resized := false
	pixelsChanged := false
	var cursor *CursorImage
	for i := 0; i < rectangleCount; i++ {
		x, err := c.reader.readU16()
		if err != nil {
			return ServerMessage{}, err
		}
		y, err := c.reader.readU16()
		if err != nil {
			return ServerMessage{}, err
		}
		w, err := c.reader.readU16()
		if err != nil {
			return ServerMessage{}, err
		}
		h, err := c.reader.readU16()
		if err != nil {
			return ServerMessage{}, err
		}
		encoding, err := c.reader.readS32()
		if err != nil {
			return ServerMessage{}, err
		}
		switch int(encoding) {
		case EncodingRaw:
			if err := c.handleRaw(x, y, w, h); err != nil {
				return ServerMessage{}, err
			}
			pixelsChanged = true
			c.lastEncoding = "Raw"
		case EncodingCopyRect:
			if err := c.handleCopyRect(x, y, w, h); err != nil {
				return ServerMessage{}, err
			}
			pixelsChanged = true
			c.lastEncoding = "CopyRect"
		case EncodingRRE:
			if err := c.handleRRE(x, y, w, h); err != nil {
				return ServerMessage{}, err
			}
			pixelsChanged = true
			c.lastEncoding = "RRE"
		case EncodingHextile:
			if err := c.handleHextile(x, y, w, h); err != nil {
				return ServerMessage{}, err
			}
			pixelsChanged = true
			c.lastEncoding = "Hextile"
		case EncodingZRLE:
			if err := c.handleZRLE(x, y, w, h); err != nil {
				return ServerMessage{}, err
			}
			pixelsChanged = true
			c.lastEncoding = "ZRLE"
		case EncodingDesktopSize:
			if err := validateDimensions(w, h); err != nil {
				return ServerMessage{}, err
			}
			c.fbMu.Lock()
			c.resizeFramebufferLocked(w, h)
			c.fbMu.Unlock()
			resized = true
			pixelsChanged = true
		case EncodingCursor:
			cursor, err = c.readCursor(x, y, w, h)
			if err != nil {
				return ServerMessage{}, err
			}
		case EncodingClipboardUtf8:
			c.utf8ClipboardSupported = true
		case EncodingLastRect:
			i = rectangleCount
		default:
			return ServerMessage{}, &ProtocolError{fmt.Sprintf("server sent unsupported framebuffer encoding %d", encoding)}
		}
	}
	if pixelsChanged {
		c.frames.Add(1)
	}
	c.fbMu.RLock()
	width, height := c.width, c.height
	c.fbMu.RUnlock()
	if resized {
		if err := c.RequestUpdate(false, 0, 0, width, height); err != nil {
			return ServerMessage{}, err
		}
	} else {
		if err := c.RequestUpdate(true, 0, 0, width, height); err != nil {
			return ServerMessage{}, err
		}
	}
	if cursor != nil {
		return ServerMessage{Type: "cursor", Updated: pixelsChanged, Resized: resized, LastEncoding: c.lastEncoding, Cursor: cursor}, nil
	}
	return ServerMessage{Type: "update", Updated: pixelsChanged, Resized: resized, LastEncoding: c.lastEncoding}, nil
}

func validateDimensions(width, height int) error {
	if width < 1 || height < 1 || width > rfbMaxDimension || height > rfbMaxDimension || width*height > rfbMaxPixels {
		return &ProtocolError{fmt.Sprintf("unsupported framebuffer size (%d x %d)", width, height)}
	}
	return nil
}

func (c *Client) validateRect(x, y, w, h int) error {
	c.fbMu.RLock()
	width, height := c.width, c.height
	c.fbMu.RUnlock()
	if x < 0 || y < 0 || w < 0 || h < 0 || x+w > width || y+h > height {
		return &ProtocolError{"server sent a rectangle outside the framebuffer"}
	}
	return nil
}

func (c *Client) resizeFramebufferLocked(width, height int) {
	next := image.NewRGBA(image.Rect(0, 0, width, height))
	copyWidth := min(c.width, width)
	copyHeight := min(c.height, height)
	if c.fb != nil && copyWidth > 0 && copyHeight > 0 {
		for row := 0; row < copyHeight; row++ {
			srcStart := c.fb.PixOffset(0, row)
			dstStart := next.PixOffset(0, row)
			copy(next.Pix[dstStart:dstStart+copyWidth*4], c.fb.Pix[srcStart:srcStart+copyWidth*4])
		}
	}
	c.fb = next
	c.width, c.height = width, height
}

func (c *Client) handleRaw(x, y, w, h int) error {
	if err := c.validateRect(x, y, w, h); err != nil {
		return err
	}
	byteCount := w * h * 4
	if byteCount == 0 {
		return nil
	}
	data, err := c.reader.readBytes(byteCount)
	if err != nil {
		return err
	}
	c.fbMu.Lock()
	defer c.fbMu.Unlock()
	for row := 0; row < h; row++ {
		for col := 0; col < w; col++ {
			src := (row*w + col) * 4
			offset := c.fb.PixOffset(x+col, y+row)
			c.fb.Pix[offset] = data[src+2]
			c.fb.Pix[offset+1] = data[src+1]
			c.fb.Pix[offset+2] = data[src]
			c.fb.Pix[offset+3] = 255
		}
	}
	return nil
}

func (c *Client) handleCopyRect(x, y, w, h int) error {
	sourceX, err := c.reader.readU16()
	if err != nil {
		return err
	}
	sourceY, err := c.reader.readU16()
	if err != nil {
		return err
	}
	if w == 0 || h == 0 {
		return nil
	}
	if err := c.validateRect(x, y, w, h); err != nil {
		return err
	}
	if err := c.validateRect(sourceX, sourceY, w, h); err != nil {
		return err
	}
	c.fbMu.Lock()
	defer c.fbMu.Unlock()
	rowBytes := w * 4
	scratch := make([]byte, rowBytes*h)
	for row := 0; row < h; row++ {
		srcStart := c.fb.PixOffset(sourceX, sourceY+row)
		copy(scratch[row*rowBytes:(row+1)*rowBytes], c.fb.Pix[srcStart:srcStart+rowBytes])
	}
	for row := 0; row < h; row++ {
		dstStart := c.fb.PixOffset(x, y+row)
		copy(c.fb.Pix[dstStart:dstStart+rowBytes], scratch[row*rowBytes:(row+1)*rowBytes])
	}
	return nil
}

func (c *Client) handleRRE(x, y, w, h int) error {
	count, err := c.reader.readU32()
	if err != nil {
		return err
	}
	background, err := c.reader.readBytes(4)
	if err != nil {
		return err
	}
	if count > 10_000_000 {
		return &ProtocolError{"server sent an unreasonable RRE subrectangle count"}
	}
	if err := c.validateRect(x, y, w, h); err != nil {
		return err
	}
	c.fbMu.Lock()
	defer c.fbMu.Unlock()
	fillRectLocked(c.fb, x, y, w, h, background[0], background[1], background[2])
	for i := uint32(0); i < count; i++ {
		pixel, err := c.reader.readBytes(4)
		if err != nil {
			return err
		}
		sx, err := c.reader.readU16()
		if err != nil {
			return err
		}
		sy, err := c.reader.readU16()
		if err != nil {
			return err
		}
		sw, err := c.reader.readU16()
		if err != nil {
			return err
		}
		sh, err := c.reader.readU16()
		if err != nil {
			return err
		}
		fillSubRectLocked(c.fb, x, y, w, h, x+sx, y+sy, sw, sh, pixel[0], pixel[1], pixel[2])
	}
	return nil
}

func (c *Client) handleZRLE(x, y, w, h int) error {
	compressedLength, err := c.reader.readU32()
	if err != nil {
		return err
	}
	if compressedLength > 64*1024*1024 {
		return &ProtocolError{fmt.Sprintf("invalid ZRLE compressed rectangle length (%d)", compressedLength)}
	}
	if w == 0 || h == 0 {
		return c.reader.skip(int(compressedLength))
	}
	if compressedLength == 0 {
		return &ProtocolError{"invalid ZRLE compressed rectangle length (0)"}
	}
	compressed, err := c.reader.readBytes(int(compressedLength))
	if err != nil {
		return err
	}
	if c.zlibDecoder == nil {
		c.zlibDecoder = zrle.NewZlibStreamDecoder()
	}
	if err := c.zlibDecoder.Feed(compressed); err != nil {
		return &ProtocolError{err.Error()}
	}
	if err := c.validateRect(x, y, w, h); err != nil {
		return err
	}
	c.fbMu.Lock()
	defer c.fbMu.Unlock()
	if err := zrle.DecodeRectangle(c.fb, x, y, w, h, c.zlibDecoder); err != nil {
		return &ProtocolError{err.Error()}
	}
	return nil
}

func (c *Client) handleHextile(x, y, w, h int) error {
	if w == 0 || h == 0 {
		return nil
	}
	if err := c.validateRect(x, y, w, h); err != nil {
		return err
	}
	c.fbMu.Lock()
	defer c.fbMu.Unlock()
	var bgB, bgG, bgR, fgB, fgG, fgR byte
	bgValid, fgValid := false, false
	for tileY := y; tileY < y+h; tileY += 16 {
		tileH := min(16, y+h-tileY)
		for tileX := x; tileX < x+w; tileX += 16 {
			tileW := min(16, x+w-tileX)
			mask, err := c.reader.readU8()
			if err != nil {
				return err
			}
			if mask&1 != 0 {
				for row := 0; row < tileH; row++ {
					for col := 0; col < tileW; col++ {
						px, err := c.reader.readBytes(4)
						if err != nil {
							return err
						}
						setRGBALocked(c.fb, tileX+col, tileY+row, px[0], px[1], px[2])
					}
				}
				bgValid, fgValid = false, false
				continue
			}
			if mask&2 != 0 {
				px, err := c.reader.readBytes(4)
				if err != nil {
					return err
				}
				bgB, bgG, bgR = px[0], px[1], px[2]
				bgValid = true
			} else if !bgValid {
				return &ProtocolError{"invalid Hextile tile: no background colour specified"}
			}
			if mask&4 != 0 {
				px, err := c.reader.readBytes(4)
				if err != nil {
					return err
				}
				fgB, fgG, fgR = px[0], px[1], px[2]
				fgValid = true
			}
			fillRectLocked(c.fb, tileX, tileY, tileW, tileH, bgB, bgG, bgR)
			if mask&8 != 0 {
				count, err := c.reader.readU8()
				if err != nil {
					return err
				}
				colored := mask&16 != 0
				for s := 0; s < int(count); s++ {
					sb, sg, sr := fgB, fgG, fgR
					if colored {
						px, err := c.reader.readBytes(4)
						if err != nil {
							return err
						}
						sb, sg, sr = px[0], px[1], px[2]
					} else if !fgValid {
						return &ProtocolError{"invalid Hextile tile: no foreground colour specified"}
					}
					xy, err := c.reader.readU8()
					if err != nil {
						return err
					}
					wh, err := c.reader.readU8()
					if err != nil {
						return err
					}
					sx, sy := int(xy>>4), int(xy&15)
					sw, sh := int(wh>>4)+1, int(wh&15)+1
					if sx < tileW && sy < tileH {
						fillSubRectLocked(c.fb, tileX, tileY, tileW, tileH, tileX+sx, tileY+sy,
							min(sw, tileW-sx), min(sh, tileH-sy), sb, sg, sr)
					}
				}
				if colored {
					fgValid = false
				}
			}
		}
	}
	return nil
}

func (c *Client) readCursor(hotspotX, hotspotY, width, height int) (*CursorImage, error) {
	pixelBytes := width * height * 4
	maskBytes := ((width + 7) / 8) * height
	if pixelBytes+maskBytes > 4*1024*1024 {
		return nil, &ProtocolError{"server sent an oversized cursor image"}
	}
	pixels, err := c.reader.readBytes(pixelBytes)
	if err != nil {
		return nil, err
	}
	mask, err := c.reader.readBytes(maskBytes)
	if err != nil {
		return nil, err
	}
	if width > 256 || height > 256 {
		return nil, nil
	}
	cursor := &CursorImage{HotspotX: hotspotX, HotspotY: hotspotY, Width: width, Height: height}
	if width == 0 || height == 0 {
		return cursor, nil
	}
	cursor.Image = image.NewRGBA(image.Rect(0, 0, width, height))
	maskRowBytes := (width + 7) / 8
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			src := (y*width + x) * 4
			opaque := mask[y*maskRowBytes+(x>>3)]&(0x80>>(uint(x)&7)) != 0
			alpha := byte(0)
			if opaque {
				alpha = 255
			}
			offset := cursor.Image.PixOffset(x, y)
			cursor.Image.Pix[offset] = pixels[src+2]
			cursor.Image.Pix[offset+1] = pixels[src+1]
			cursor.Image.Pix[offset+2] = pixels[src]
			cursor.Image.Pix[offset+3] = alpha
		}
	}
	return cursor, nil
}

func fillRectLocked(img *image.RGBA, x, y, w, h int, b, g, r byte) {
	if w <= 0 || h <= 0 {
		return
	}
	bounds := img.Bounds()
	x0 := max(bounds.Min.X, x)
	y0 := max(bounds.Min.Y, y)
	x1 := min(bounds.Max.X, x+w)
	y1 := min(bounds.Max.Y, y+h)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			setRGBALocked(img, px, py, b, g, r)
		}
	}
}

func fillSubRectLocked(img *image.RGBA, clipX, clipY, clipW, clipH, x, y, w, h int, b, g, r byte) {
	x0 := max(clipX, x)
	y0 := max(clipY, y)
	x1 := min(clipX+clipW, x+w)
	y1 := min(clipY+clipH, y+h)
	if x1 <= x0 || y1 <= y0 {
		return
	}
	fillRectLocked(img, x0, y0, x1-x0, y1-y0, b, g, r)
}

func setRGBALocked(img *image.RGBA, x, y int, b, g, r byte) {
	offset := img.PixOffset(x, y)
	img.Pix[offset] = r
	img.Pix[offset+1] = g
	img.Pix[offset+2] = b
	img.Pix[offset+3] = 255
}

// SendKeyEvent sends a key press/release with an X11 keysym.
func (c *Client) SendKeyEvent(keysym uint32, down bool) error {
	var message [8]byte
	message[0] = 4
	if down {
		message[1] = 1
	}
	putU32(message[4:8], keysym)
	return c.write(message[:])
}

// SendPointerEvent sends pointer position and button mask.
func (c *Client) SendPointerEvent(mask byte, x, y int) error {
	c.fbMu.RLock()
	width, height := c.width, c.height
	c.fbMu.RUnlock()
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if width > 0 && x >= width {
		x = width - 1
	}
	if height > 0 && y >= height {
		y = height - 1
	}
	var message [6]byte
	message[0] = 5
	message[1] = mask
	putU16(message[2:4], x)
	putU16(message[4:6], y)
	return c.write(message[:])
}

// SendClientCutText sends clipboard text using UTF-8 when negotiated or
// ISO-8859-1 otherwise.
func (c *Client) SendClientCutText(text string) error {
	var data []byte
	if c.utf8ClipboardSupported {
		data = []byte(text)
	} else {
		data = latin1Bytes(text)
	}
	if len(data) > maxClipboardBytes {
		return errors.New("clipboard text is too large")
	}
	message := make([]byte, 8+len(data))
	message[0] = 6
	putU32(message[4:8], uint32(len(data)))
	copy(message[8:], data)
	return c.write(message)
}

// Framebuffer returns a copy of the current RGBA framebuffer.
func (c *Client) Framebuffer() *image.RGBA {
	c.fbMu.RLock()
	defer c.fbMu.RUnlock()
	if c.fb == nil {
		return nil
	}
	out := image.NewRGBA(image.Rect(0, 0, c.width, c.height))
	copy(out.Pix, c.fb.Pix)
	return out
}

// CopyFramebuffer copies the current framebuffer into dst if dimensions match.
func (c *Client) CopyFramebuffer(dst *image.RGBA) bool {
	c.fbMu.RLock()
	defer c.fbMu.RUnlock()
	if c.fb == nil || dst == nil || dst.Bounds().Dx() != c.width || dst.Bounds().Dy() != c.height {
		return false
	}
	copy(dst.Pix, c.fb.Pix)
	return true
}

func (c *Client) Width() int {
	c.fbMu.RLock()
	defer c.fbMu.RUnlock()
	return c.width
}

func (c *Client) Height() int {
	c.fbMu.RLock()
	defer c.fbMu.RUnlock()
	return c.height
}

func (c *Client) DesktopName() string {
	c.fbMu.RLock()
	defer c.fbMu.RUnlock()
	return c.desktopName
}

func (c *Client) SecurityDescription() string { return c.securityDesc }
func (c *Client) TLSFingerprint() string      { return c.tlsFingerprint }
func (c *Client) LastEncoding() string        { return c.lastEncoding }
func (c *Client) Stats() Stats {
	c.fbMu.RLock()
	width, height, desktop := c.width, c.height, c.desktopName
	c.fbMu.RUnlock()
	return Stats{
		BytesIn:  c.reader.bytesRead.Load(),
		BytesOut: c.bytesWritten.Load(),
		Frames:   c.frames.Load(),
		Width:    width,
		Height:   height,
		Desktop:  desktop,
	}
}
func (c *Client) IsConnected() bool { return c.connected }

// Close closes the connection.
func (c *Client) Close() error {
	c.connected = false
	if c.stream != nil {
		return c.stream.Close()
	}
	return nil
}
