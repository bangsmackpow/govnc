package browserwire

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

func testKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatalf("rand: %v", err)
	}
	return key
}

func TestConnRoundTripBothDirections(t *testing.T) {
	key := testKey(t)
	clientEnc, err := NewEncoder(key, SenderClient)
	if err != nil {
		t.Fatalf("NewEncoder: %v", err)
	}
	serverEnc, err := NewEncoder(key, SenderServer)
	if err != nil {
		t.Fatalf("NewEncoder: %v", err)
	}
	clientDec, err := NewDecoder(key, SenderServer)
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}
	serverDec, err := NewDecoder(key, SenderClient)
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}

	clientToServer := bytes.NewBuffer(nil)
	for _, message := range [][]byte{[]byte("hello"), []byte{0x22, 0, 0, 0, 0x61, 1}, bytes.Repeat([]byte{7}, 4096)} {
		frame, encodeErr := clientEnc.Encode(message)
		if encodeErr != nil {
			t.Fatalf("Encode: %v", encodeErr)
		}
		clientToServer.Write(frame)
	}
	for i := 0; i < 3; i++ {
		got, decodeErr := serverDec.DecodeFrame(clientToServer)
		if decodeErr != nil {
			t.Fatalf("DecodeFrame(client %d): %v", i, decodeErr)
		}
		want := [][]byte{[]byte("hello"), {0x22, 0, 0, 0, 0x61, 1}, bytes.Repeat([]byte{7}, 4096)}[i]
		if !bytes.Equal(got, want) {
			t.Fatalf("client frame %d mismatch", i)
		}
	}

	serverToClient := bytes.NewBuffer(nil)
	for _, message := range [][]byte{[]byte("frame-1"), []byte("frame-2")} {
		frame, encodeErr := serverEnc.Encode(message)
		if encodeErr != nil {
			t.Fatalf("Encode: %v", encodeErr)
		}
		serverToClient.Write(frame)
	}
	for i := 0; i < 2; i++ {
		got, decodeErr := clientDec.DecodeFrame(serverToClient)
		if decodeErr != nil {
			t.Fatalf("DecodeFrame(server %d): %v", i, decodeErr)
		}
		if string(got) != []string{"frame-1", "frame-2"}[i] {
			t.Fatalf("server frame %d = %q", i, got)
		}
	}

	// Two frames from the same encoder must use different nonces.
	first, _ := NewEncoder(key, SenderServer)
	a, _ := first.Encode([]byte("same"))
	b, _ := first.Encode([]byte("same"))
	if bytes.Equal(a[4:16], b[4:16]) {
		t.Fatal("encoder reused a nonce")
	}
	if bytes.Equal(a[16:], b[16:]) {
		t.Fatal("identical plaintext produced identical ciphertext")
	}
}

func TestDecoderRejectsTamperingWrongKeyAndReplay(t *testing.T) {
	key := testKey(t)
	encoder, _ := NewEncoder(key, SenderClient)
	decoder, _ := NewDecoder(key, SenderClient)
	frame, _ := encoder.Encode([]byte("payload"))

	tampered := append([]byte(nil), frame...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := decoder.DecodeFrame(bytes.NewReader(tampered)); err == nil {
		t.Fatal("tampered frame was accepted")
	}

	// A fresh decoder must still accept the untampered first frame.
	if got, err := decoder.DecodeFrame(bytes.NewReader(frame)); err != nil || string(got) != "payload" {
		t.Fatalf("valid frame rejected: %q %v", got, err)
	}
	// Replaying the same counter now fails.
	if _, err := decoder.DecodeFrame(bytes.NewReader(frame)); err == nil {
		t.Fatal("replayed frame was accepted")
	}

	wrongKey, _ := NewDecoder(testKey(t), SenderClient)
	if _, err := wrongKey.DecodeFrame(bytes.NewReader(frame)); err == nil {
		t.Fatal("frame decrypted with wrong key")
	}

	serverEncoder, _ := NewEncoder(key, SenderServer)
	serverFrame, _ := serverEncoder.Encode([]byte("server"))
	if _, err := decoder.DecodeFrame(bytes.NewReader(serverFrame)); err == nil {
		t.Fatal("frame from the wrong direction was accepted")
	}

	var oversized [4]byte
	binary.BigEndian.PutUint32(oversized[:], MaxFrameBytes+TagSize+1)
	if _, err := decoder.DecodeFrame(bytes.NewReader(append(oversized[:], make([]byte, 32)...))); err == nil {
		t.Fatal("oversized frame length was accepted")
	}
	if _, err := NewDecoder(make([]byte, 16), SenderClient); err == nil {
		t.Fatal("short key accepted")
	}
}

func TestConnUsesProvidedStreams(t *testing.T) {
	key := testKey(t)
	clientSide, serverSide := net.Pipe()
	defer clientSide.Close()
	defer serverSide.Close()

	serverConn, err := NewConn(key, SenderServer, serverSide, serverSide)
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}
	clientConn, err := NewConn(key, SenderClient, clientSide, clientSide)
	if err != nil {
		t.Fatalf("NewConn: %v", err)
	}
	go func() {
		_ = serverConn.WriteMessage([]byte{MsgServerHello, 1, 2, 3})
	}()
	_ = clientSide.SetReadDeadline(time.Now().Add(2 * time.Second))
	got, err := clientConn.ReadMessage()
	if err != nil {
		t.Fatalf("ReadMessage: %v", err)
	}
	if !bytes.Equal(got, []byte{MsgServerHello, 1, 2, 3}) {
		t.Fatalf("message = %v", got)
	}
}

func TestPumpDetectsFirstByteAfterDelayAndPreservesData(t *testing.T) {
	local, remote := net.Pipe()
	defer local.Close()
	defer remote.Close()
	pump := NewPump(local)
	defer pump.Close()

	start := time.Now()
	if _, ok := pump.PeekFirst(30 * time.Millisecond); ok {
		t.Fatal("PeekFirst reported data before anything was written")
	}
	if time.Since(start) < 20*time.Millisecond {
		t.Fatal("PeekFirst returned before timeout")
	}

	go func() {
		time.Sleep(20 * time.Millisecond)
		_, _ = remote.Write([]byte("GOVNC-BROWSER 1\nrest"))
	}()
	first, ok := pump.PeekFirst(time.Second)
	if !ok || first != 'G' {
		t.Fatalf("PeekFirst = %q, %v; want G, true", first, ok)
	}
	data, err := io.ReadAll(io.LimitReader(pump, int64(len(Preamble)+4)))
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	if string(data) != "GOVNC-BROWSER 1\nrest" {
		t.Fatalf("pumped data = %q", data)
	}
	_ = remote.Close()
	// Drain to EOF.
	if _, err := pump.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected EOF after peer close")
	} else if errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("unexpected closed pipe error: %v", err)
	}
}
