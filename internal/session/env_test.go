package session

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func envMap(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestConfigFromEnvParsesAgentContract(t *testing.T) {
	fingerprint := strings.Repeat("ab", 32)
	cfg, err := ConfigFromEnv(envMap(map[string]string{
		EnvRelayURL:        "wss://relay.example/ws#ticket=embedded&fingerprint=" + fingerprint,
		EnvRelayAuth:       "ticket/123",
		EnvSessionID:       "rem_123",
		EnvMaxSeconds:      "1842",
		EnvLog:             "/tmp/session.log",
		EnvFingerprintFile: "/tmp/session.log.fingerprint",
		EnvSASEvent:        `Global\OpenRMM-GoVNC-SAS`,
	}))
	if err != nil {
		t.Fatalf("ConfigFromEnv: %v", err)
	}
	if cfg.Relay.URL != "wss://relay.example/ws" || cfg.Relay.Ticket != "ticket/123" {
		t.Fatalf("unexpected relay config: %+v", cfg.Relay)
	}
	if cfg.Relay.Fingerprint != fingerprint {
		t.Fatalf("fingerprint = %q", cfg.Relay.Fingerprint)
	}
	if cfg.SessionID != "rem_123" || cfg.MaxSeconds != 1842 {
		t.Fatalf("unexpected session config: %+v", cfg)
	}
	if cfg.LogPath != "/tmp/session.log" || cfg.FingerprintFile != "/tmp/session.log.fingerprint" {
		t.Fatalf("unexpected log config: %+v", cfg)
	}
}

func TestConfigFromEnvDefaultsInvalidMaxSeconds(t *testing.T) {
	for _, raw := range []string{"", "0", "-5", "nope", "3601"} {
		cfg, err := ConfigFromEnv(envMap(map[string]string{
			EnvRelayURL:   "wss://relay.example/ws",
			EnvRelayAuth:  "token",
			EnvSessionID:  "rem_1",
			EnvMaxSeconds: raw,
		}))
		if err != nil {
			t.Fatalf("ConfigFromEnv(%q): %v", raw, err)
		}
		if cfg.MaxSeconds != DefaultMaxSeconds {
			t.Fatalf("MaxSeconds(%q) = %d, want %d", raw, cfg.MaxSeconds, DefaultMaxSeconds)
		}
	}
}

func TestConfigFromEnvRequiresAgentFields(t *testing.T) {
	base := map[string]string{
		EnvRelayURL:  "wss://relay.example/ws",
		EnvRelayAuth: "token",
		EnvSessionID: "rem_1",
	}
	for _, key := range []string{EnvRelayURL, EnvRelayAuth, EnvSessionID} {
		values := make(map[string]string, len(base))
		for k, v := range base {
			values[k] = v
		}
		delete(values, key)
		if _, err := ConfigFromEnv(envMap(values)); err == nil {
			t.Fatalf("expected missing %s to fail", key)
		}
	}
}

func TestConfigFromEnvRejectsBadRelayAndFingerprint(t *testing.T) {
	if _, err := ConfigFromEnv(envMap(map[string]string{
		EnvRelayURL:  "https://relay.example/ws",
		EnvRelayAuth: "token",
		EnvSessionID: "rem_1",
	})); err == nil {
		t.Fatal("expected https relay URL to fail")
	}
	if _, err := ConfigFromEnv(envMap(map[string]string{
		EnvRelayURL:  "wss://relay.example/ws#fingerprint=not-a-hash",
		EnvRelayAuth: "token",
		EnvSessionID: "rem_1",
	})); err == nil {
		t.Fatal("expected invalid fingerprint to fail")
	}
}

func TestConfigFromEnvBrowserKeyAndCapabilities(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	encoded := base64.RawURLEncoding.EncodeToString(key)
	cfg, err := ConfigFromEnv(envMap(map[string]string{
		EnvRelayURL:         "wss://relay.example/ws",
		EnvRelayAuth:        "token",
		EnvSessionID:        "rem_1",
		EnvBrowserKey:       encoded,
		EnvCapabilitiesFile: "/tmp/session.caps",
	}))
	if err != nil {
		t.Fatalf("ConfigFromEnv: %v", err)
	}
	if !bytes.Equal(cfg.BrowserKey, key) {
		t.Fatalf("BrowserKey = %x, want %x", cfg.BrowserKey, key)
	}
	if cfg.CapabilitiesFile != "/tmp/session.caps" {
		t.Fatalf("CapabilitiesFile = %q", cfg.CapabilitiesFile)
	}
	if strings.Contains(cfg.String(), encoded) {
		t.Fatal("ServerConfig.String must not expose the browser key")
	}

	// Padded base64url is accepted too; a missing key leaves browser mode off.
	padded, err := ConfigFromEnv(envMap(map[string]string{
		EnvRelayURL:   "wss://relay.example/ws",
		EnvRelayAuth:  "token",
		EnvSessionID:  "rem_1",
		EnvBrowserKey: base64.URLEncoding.EncodeToString(key),
	}))
	if err != nil || !bytes.Equal(padded.BrowserKey, key) {
		t.Fatalf("padded key rejected: %v", err)
	}
	absent, err := ConfigFromEnv(envMap(map[string]string{
		EnvRelayURL:  "wss://relay.example/ws",
		EnvRelayAuth: "token",
		EnvSessionID: "rem_1",
	}))
	if err != nil || absent.BrowserKey != nil {
		t.Fatalf("absent browser key: %v %v", absent.BrowserKey, err)
	}

	for _, bad := range []string{"not-base64!!", base64.RawURLEncoding.EncodeToString(make([]byte, 16))} {
		if _, err := ConfigFromEnv(envMap(map[string]string{
			EnvRelayURL:   "wss://relay.example/ws",
			EnvRelayAuth:  "token",
			EnvSessionID:  "rem_1",
			EnvBrowserKey: bad,
		})); err == nil {
			t.Fatalf("expected invalid browser key %q to fail", bad)
		}
	}
}
