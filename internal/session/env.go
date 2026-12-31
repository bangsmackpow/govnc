// Package session defines the headless GoVNC server's session contract with
// the OpenRMM agent. Environment names and defaults match the legacy C# server.
package session

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/bangsmackpow/govnc/internal/relayuri"
)

const (
	EnvRelayURL         = "GOVNC_RELAY_URL"
	EnvRelayAuth        = "GOVNC_RELAY_AUTH"
	EnvSessionID        = "GOVNC_SESSION_ID"
	EnvMaxSeconds       = "GOVNC_MAX_SECONDS"
	EnvLog              = "GOVNC_LOG"
	EnvFingerprintFile  = "GOVNC_TLS_FINGERPRINT_FILE"
	EnvSASEvent         = "GOVNC_SAS_EVENT"
	EnvPIDFile          = "GOVNC_PID_FILE"
	EnvBrowserKey       = "GOVNC_BROWSER_KEY"
	EnvCapabilitiesFile = "GOVNC_CAPABILITIES_FILE"

	DefaultMaxSeconds = 1800
	MaxSessionSeconds = 3600
	browserKeyBytes   = 32
)

// ServerConfig is the server runtime configuration supplied by the agent.
type ServerConfig struct {
	Relay            relayuri.RelayTarget
	SessionID        string
	MaxSeconds       int
	LogPath          string
	FingerprintFile  string
	SASEvent         string
	PIDFile          string
	BrowserKey       []byte
	CapabilitiesFile string
}

// ConfigFromEnv parses and validates the agent-provided environment.
func ConfigFromEnv(getenv func(string) string) (ServerConfig, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	relayURL := strings.TrimSpace(getenv(EnvRelayURL))
	if relayURL == "" {
		return ServerConfig{}, errors.New(EnvRelayURL + " is required")
	}
	relayAuth := strings.TrimSpace(getenv(EnvRelayAuth))
	if relayAuth == "" {
		return ServerConfig{}, errors.New(EnvRelayAuth + " is required")
	}
	target, err := relayuri.ParseRelayTarget(relayURL, relayAuth)
	if err != nil {
		return ServerConfig{}, err
	}
	if target.Fingerprint != "" && !relayuri.IsFingerprint(target.Fingerprint) {
		return ServerConfig{}, errors.New("relay fingerprint must be a SHA-256 hex digest")
	}

	maxSeconds := DefaultMaxSeconds
	if raw := strings.TrimSpace(getenv(EnvMaxSeconds)); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed <= 0 || parsed > MaxSessionSeconds {
			parsed = DefaultMaxSeconds
		}
		maxSeconds = parsed
	}

	sessionID := strings.TrimSpace(getenv(EnvSessionID))
	if sessionID == "" {
		return ServerConfig{}, errors.New(EnvSessionID + " is required")
	}

	var browserKey []byte
	if rawKey := strings.TrimSpace(getenv(EnvBrowserKey)); rawKey != "" {
		decoded, decodeErr := base64.RawURLEncoding.DecodeString(strings.TrimRight(rawKey, "="))
		if decodeErr != nil || len(decoded) != browserKeyBytes {
			return ServerConfig{}, errors.New(EnvBrowserKey + " must be a base64url-encoded 32-byte key")
		}
		browserKey = decoded
	}

	return ServerConfig{
		Relay:            target,
		SessionID:        sessionID,
		MaxSeconds:       maxSeconds,
		LogPath:          strings.TrimSpace(getenv(EnvLog)),
		FingerprintFile:  strings.TrimSpace(getenv(EnvFingerprintFile)),
		SASEvent:         strings.TrimSpace(getenv(EnvSASEvent)),
		PIDFile:          strings.TrimSpace(getenv(EnvPIDFile)),
		BrowserKey:       browserKey,
		CapabilitiesFile: strings.TrimSpace(getenv(EnvCapabilitiesFile)),
	}, nil
}

func (c ServerConfig) String() string {
	return fmt.Sprintf("session=%s maxSeconds=%d relay=%s", c.SessionID, c.MaxSeconds, c.Relay.URL)
}
