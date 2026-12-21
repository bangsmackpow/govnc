package rfb

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type legacyMockServer struct {
	cmd    *exec.Cmd
	port   int
	lines  chan string
	closed bool
}

func legacyMockPath() string {
	if configured := os.Getenv("GOVNC_LEGACY_MOCK_SERVER"); configured != "" {
		return configured
	}
	if runtime.GOOS != "windows" {
		return ""
	}
	path := filepath.Join("..", "..", "tests", "bin", "GoVncMockServer.exe")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	return ""
}

func startLegacyMock(t *testing.T, args ...string) *legacyMockServer {
	t.Helper()
	exe := legacyMockPath()
	if exe == "" {
		t.Skip("legacy C# GoVncMockServer.exe is not present; skipping legacy compatibility test")
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()

	cmdArgs := append([]string{"--port", fmt.Sprintf("%d", port), "--width", "320", "--height", "240"}, args...)
	cmd := exec.Command(exe, cmdArgs...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("mock stdout pipe: %v", err)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start legacy mock server: %v", err)
	}
	lines := make(chan string, 128)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
		close(lines)
	}()
	server := &legacyMockServer{cmd: cmd, port: port, lines: lines}
	t.Cleanup(server.stop)
	deadline := time.After(10 * time.Second)
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				server.stop()
				t.Fatalf("legacy mock server exited before listening")
			}
			if strings.HasPrefix(line, "LISTENING") {
				return server
			}
		case <-deadline:
			server.stop()
			t.Fatalf("legacy mock server did not start listening")
		}
	}
}

func (s *legacyMockServer) stop() {
	if s == nil || s.closed {
		return
	}
	s.closed = true
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	_ = s.cmd.Wait()
}

func (s *legacyMockServer) waitForLine(t *testing.T, prefix string) string {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case line, ok := <-s.lines:
			if !ok {
				t.Fatalf("legacy mock server output ended while waiting for %q", prefix)
			}
			if strings.HasPrefix(line, prefix) {
				return line
			}
		case <-deadline:
			t.Fatalf("timed out waiting for legacy mock server output %q", prefix)
		}
	}
}

func readFirstUpdate(t *testing.T, client *Client) *ServerMessage {
	t.Helper()
	result := make(chan struct {
		msg ServerMessage
		err error
	}, 1)
	go func() {
		for {
			msg, err := client.ReadServerMessage()
			if err != nil {
				result <- struct {
					msg ServerMessage
					err error
				}{err: err}
				return
			}
			if msg.Type == "update" && msg.Updated {
				result <- struct {
					msg ServerMessage
					err error
				}{msg: msg}
				return
			}
		}
	}()
	select {
	case got := <-result:
		if got.err != nil {
			t.Fatalf("ReadServerMessage: %v", got.err)
		}
		return &got.msg
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for framebuffer update from legacy mock server")
		return nil
	}
}

func TestLegacyViewerConnectsToGoServer(t *testing.T) {
	viewer := os.Getenv("GOVNC_LEGACY_VIEWER")
	if viewer == "" {
		t.Skip("set GOVNC_LEGACY_VIEWER to the legacy GoVNC.exe path to run the legacy viewer compatibility smoke test")
	}
	if _, err := os.Stat(viewer); err != nil {
		t.Skipf("legacy viewer not found at %s: %v", viewer, err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()
	cert, fingerprint, err := GenerateEphemeralCertificate()
	if err != nil {
		t.Fatalf("GenerateEphemeralCertificate: %v", err)
	}
	frame := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for i := 0; i < len(frame.Pix); i += 4 {
		frame.Pix[i] = 32
		frame.Pix[i+1] = 160
		frame.Pix[i+2] = 220
		frame.Pix[i+3] = 255
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	captured := make(chan struct{}, 1)
	serveErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serveErr <- err
			return
		}
		defer conn.Close()
		serveErr <- Serve(ctx, conn, ServerOptions{
			DesktopName:  "GoVNC legacy viewer compatibility",
			MaxSeconds:   30,
			Certificate:  cert,
			InitialFrame: frame,
			Capture: func() (*image.RGBA, error) {
				select {
				case captured <- struct{}{}:
				default:
				}
				return frame, nil
			},
			OnKey:        func(uint32, bool) {},
			OnPointer:    func(byte, int, int) {},
			PollInterval: 20 * time.Millisecond,
		})
	}()

	port := listener.Addr().(*net.TCPAddr).Port
	cmd := exec.Command(viewer, fmt.Sprintf("127.0.0.1:%d", port), "--tls-fingerprint", fingerprint, "--no-password-prompt", "--no-reconnect")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start legacy viewer: %v", err)
	}
	exitCh := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		close(exitCh)
	}()
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		select {
		case <-exitCh:
		case <-time.After(2 * time.Second):
		}
	})

	select {
	case <-captured:
	case err := <-serveErr:
		t.Fatalf("Go server ended before legacy viewer requested a frame: %v", err)
	case <-exitCh:
		t.Fatalf("legacy viewer exited before connecting: %v", exitErr)
	case <-time.After(20 * time.Second):
		t.Fatal("timed out waiting for legacy viewer to connect and request a frame")
	}
	select {
	case <-exitCh:
		t.Fatalf("legacy viewer exited after connecting: %v", exitErr)
	case <-time.After(500 * time.Millisecond):
	}
	cancel()
	_ = listener.Close()
}

func TestLegacyMockServerCompatibility(t *testing.T) {
	if legacyMockPath() == "" {
		t.Skip("legacy C# GoVncMockServer.exe is not present; skipping legacy compatibility test")
	}
	t.Run("none", func(t *testing.T) {
		server := startLegacyMock(t, "--security", "none")
		client, err := Dial(context.Background(), Options{
			Host: "127.0.0.1", Port: server.port, Shared: true,
			ConnectTimeout: 5 * time.Second, HandshakeTimeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("Dial legacy none server: %v", err)
		}
		defer client.Close()
		msg := readFirstUpdate(t, client)
		if msg.LastEncoding == "" {
			t.Fatal("expected an encoding from legacy server")
		}
		if client.Width() != 320 || client.Height() != 240 {
			t.Fatalf("unexpected framebuffer %dx%d", client.Width(), client.Height())
		}
		if err := client.SendKeyEvent('a', true); err != nil {
			t.Fatalf("SendKeyEvent: %v", err)
		}
		if err := client.SendKeyEvent('a', false); err != nil {
			t.Fatalf("SendKeyEvent release: %v", err)
		}
		if err := client.SendPointerEvent(0, 40, 50); err != nil {
			t.Fatalf("SendPointerEvent: %v", err)
		}
		if err := client.SendClientCutText("hello"); err != nil {
			t.Fatalf("SendClientCutText: %v", err)
		}
		server.waitForLine(t, "KEY down=1 keysym=0x00000061")
		server.waitForLine(t, "POINTER mask=0 x=40 y=50")
		server.waitForLine(t, "CLIENT CutText")
	})
	t.Run("vnc-auth", func(t *testing.T) {
		server := startLegacyMock(t, "--security", "vnc", "--password", "secret")
		client, err := Dial(context.Background(), Options{
			Host: "127.0.0.1", Port: server.port, Shared: true,
			Password: "secret", HasPassword: true,
			ConnectTimeout: 5 * time.Second, HandshakeTimeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("Dial legacy VNC auth server: %v", err)
		}
		defer client.Close()
		readFirstUpdate(t, client)
		if !strings.Contains(client.SecurityDescription(), "VNC") {
			t.Fatalf("unexpected security description %q", client.SecurityDescription())
		}
	})
	t.Run("vencrypt-x509vnc", func(t *testing.T) {
		server := startLegacyMock(t, "--security", "vencrypt", "--vencrypt-subtypes", "261", "--password", "secret")
		var certInfo CertificateInfo
		client, err := Dial(context.Background(), Options{
			Host: "127.0.0.1", Port: server.port, Shared: true,
			Password: "secret", HasPassword: true,
			CertificatePrompt: func(info CertificateInfo) bool {
				certInfo = info
				return true
			},
			ConnectTimeout: 5 * time.Second, HandshakeTimeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("Dial legacy VeNCrypt server: %v", err)
		}
		defer client.Close()
		readFirstUpdate(t, client)
		if len(certInfo.FingerprintSHA256) != 64 {
			t.Fatalf("expected 64-char certificate fingerprint, got %q", certInfo.FingerprintSHA256)
		}
		if client.TLSFingerprint() == "" {
			t.Fatal("client did not record the TLS fingerprint")
		}
		if !strings.Contains(client.SecurityDescription(), "VeNCrypt") {
			t.Fatalf("unexpected security description %q", client.SecurityDescription())
		}
	})
	t.Run("vencrypt-x509plain", func(t *testing.T) {
		server := startLegacyMock(t, "--security", "vencrypt-plain", "--vencrypt-subtypes", "262", "--username", "alice", "--password", "secret")
		client, err := Dial(context.Background(), Options{
			Host: "127.0.0.1", Port: server.port, Shared: true,
			Username: "alice", HasUsername: true,
			Password: "secret", HasPassword: true,
			CertificatePrompt: func(CertificateInfo) bool { return true },
			ConnectTimeout:    5 * time.Second, HandshakeTimeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("Dial legacy VeNCrypt Plain server: %v", err)
		}
		defer client.Close()
		readFirstUpdate(t, client)
		server.waitForLine(t, "PLAIN AUTH ok user=alice")
	})
	t.Run("vencrypt-x509none", func(t *testing.T) {
		server := startLegacyMock(t, "--security", "vencrypt", "--vencrypt-subtypes", "260")
		client, err := Dial(context.Background(), Options{
			Host: "127.0.0.1", Port: server.port, Shared: true,
			CertificatePrompt: func(CertificateInfo) bool { return true },
			ConnectTimeout:    5 * time.Second, HandshakeTimeout: 5 * time.Second,
		})
		if err != nil {
			t.Fatalf("Dial legacy VeNCrypt X509None server: %v", err)
		}
		defer client.Close()
		readFirstUpdate(t, client)
	})
	t.Run("certificate rejection", func(t *testing.T) {
		server := startLegacyMock(t, "--security", "vencrypt", "--vencrypt-subtypes", "260")
		_, err := Dial(context.Background(), Options{
			Host: "127.0.0.1", Port: server.port, Shared: true,
			CertificatePrompt: func(CertificateInfo) bool { return false },
			ConnectTimeout:    5 * time.Second, HandshakeTimeout: 5 * time.Second,
		})
		if err == nil {
			t.Fatal("expected untrusted certificate rejection")
		}
		if !strings.Contains(strings.ToLower(err.Error()), "certificate") {
			t.Fatalf("unexpected rejection error: %v", err)
		}
		if !errors.Is(err, context.Canceled) && !strings.Contains(err.Error(), "TLS") {
			t.Fatalf("unexpected rejection error type: %v", err)
		}
	})
}
