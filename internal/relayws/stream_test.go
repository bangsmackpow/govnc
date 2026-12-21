package relayws

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestStreamChunksWritesAndConcatenatesReads(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer ticket-1" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		messages := 0
		for {
			typ, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if typ != websocket.BinaryMessage {
				continue
			}
			messages++
			// Echo each incoming chunk as two smaller frames to exercise reassembly.
			half := len(data) / 2
			if half > 0 {
				_ = conn.WriteMessage(websocket.BinaryMessage, data[:half])
				_ = conn.WriteMessage(websocket.BinaryMessage, data[half:])
			} else {
				_ = conn.WriteMessage(websocket.BinaryMessage, data)
			}
		}
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/relay#ticket=ticket-1"
	stream, err := Dial(wsURL, "", 5*time.Second)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	defer stream.Close()

	payload := bytes.Repeat([]byte{0x5a}, maxWriteChunk*2+123)
	n, err := stream.Write(payload)
	if err != nil {
		t.Fatalf("Write: %v", err)
	}
	if n != len(payload) {
		t.Fatalf("Write returned %d, want %d", n, len(payload))
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(stream, got); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("echoed relay bytes differed from written bytes")
	}
}

func TestDialRejectsMissingTicketAsNonTransient(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/relay"
	_, err := Dial(wsURL, "bad-ticket", 2*time.Second)
	var connErr *ConnectionError
	if !errors.As(err, &connErr) {
		t.Fatalf("expected ConnectionError, got %v", err)
	}
	if connErr.Transient {
		t.Fatalf("401/403 should not be transient: %+v", connErr)
	}
	if !strings.Contains(strings.ToLower(connErr.Message), "ticket") {
		t.Fatalf("unexpected error message: %q", connErr.Message)
	}
}

func TestFragmentHelpers(t *testing.T) {
	raw := "wss://relay.example/ws?x=1#ticket=t%2B1&fingerprint=AB:CD"
	if StripFragment(raw) != "wss://relay.example/ws?x=1" {
		t.Fatal("unexpected stripped URL")
	}
	if FragmentParam(raw, "ticket") != "t+1" {
		t.Fatalf("ticket = %q", FragmentParam(raw, "ticket"))
	}
	if NormalizeFingerprint("AB:CD") != "abcd" {
		t.Fatal("unexpected normalized fingerprint")
	}
}
