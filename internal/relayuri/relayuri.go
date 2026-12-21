// Package relayuri parses GoVNC relay links and session URI arguments.
//
// The portal invokes GoVNC with:
//
//	govnc://connect#relay=<urlencoded ws/wss URL with #ticket=...&fingerprint=...>
//
// Relay and ticket material stays in the fragment so it is never sent in an
// HTTP request. Legacy query-form links are accepted for compatibility.
package relayuri

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

const URIArgumentsPrefix = "govnc://"

// RelayTarget is a validated outbound relay connection target.
type RelayTarget struct {
	// URL is the clean ws:// or wss:// endpoint with no fragment.
	URL string
	// Ticket is the short-lived bearer token sent in the Authorization header.
	Ticket string
	// Fingerprint is the normalized certificate SHA-256 pin, when supplied.
	Fingerprint string
}

// ExpandSessionURI converts a govnc:// URI in args[0] into viewer CLI flags.
// It mirrors Program.ExpandSessionUri in the legacy C# Windows viewer.
func ExpandSessionURI(args []string) []string {
	if len(args) == 0 {
		return args
	}
	if relay, ok := parseSessionURI(args[0]); ok {
		return []string{"--relay", relay, "--no-reconnect", "--name-from-relay"}
	}
	return args
}

func parseSessionURI(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) < len(URIArgumentsPrefix) ||
		!strings.EqualFold(trimmed[:len(URIArgumentsPrefix)], URIArgumentsPrefix) {
		return "", false
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	values := make(map[string]string)
	// Fragment is already percent-decoded by net/url; parse the escaped form so
	// nested percent-encoded relay URLs are only decoded once.
	for key, value := range parsePairs(parsed.EscapedFragment()) {
		values[key] = value
	}
	for key, value := range parsePairs(parsed.RawQuery) {
		values[key] = value
	}
	relay := strings.TrimSpace(values["relay"])
	if relay == "" {
		return "", false
	}
	return relay, true
}

func parsePairs(raw string) map[string]string {
	result := make(map[string]string)
	for _, pair := range strings.Split(raw, "&") {
		if pair == "" {
			continue
		}
		key := pair
		value := ""
		if index := strings.IndexByte(pair, '='); index >= 0 {
			key = pair[:index]
			value = pair[index+1:]
		}
		decodedKey, err := url.QueryUnescape(key)
		if err != nil {
			decodedKey = key
		}
		decodedValue, err := url.QueryUnescape(value)
		if err != nil {
			decodedValue = value
		}
		result[strings.ToLower(decodedKey)] = decodedValue
	}
	return result
}

// StripFragment returns raw without any URL fragment.
func StripFragment(raw string) string {
	if index := strings.IndexByte(raw, '#'); index >= 0 {
		return raw[:index]
	}
	return raw
}

// FragmentParam extracts a decoded key from the URL fragment.
func FragmentParam(raw, name string) string {
	index := strings.IndexByte(raw, '#')
	if index < 0 || index == len(raw)-1 {
		return ""
	}
	values := parsePairs(raw[index+1:])
	return values[strings.ToLower(name)]
}

// ParseRelayTarget validates a relay URL and extracts its ticket and pin.
// An explicit bearer token wins over a ticket embedded in the URL fragment.
func ParseRelayTarget(raw, explicitTicket string) (RelayTarget, error) {
	clean := StripFragment(strings.TrimSpace(raw))
	parsed, err := url.Parse(clean)
	if err != nil {
		return RelayTarget{}, fmt.Errorf("parse relay URL: %w", err)
	}
	if parsed.Scheme != "ws" && parsed.Scheme != "wss" {
		return RelayTarget{}, errors.New("relay URL must start with ws:// or wss://")
	}
	if parsed.Host == "" {
		return RelayTarget{}, errors.New("relay URL is missing a host")
	}
	ticket := strings.TrimSpace(explicitTicket)
	if ticket == "" {
		ticket = strings.TrimSpace(FragmentParam(raw, "ticket"))
	}
	fingerprint := NormalizeFingerprint(FragmentParam(raw, "fingerprint"))
	return RelayTarget{
		URL:         clean,
		Ticket:      ticket,
		Fingerprint: fingerprint,
	}, nil
}

// NormalizeFingerprint removes common separators and lowercases hex digits.
// It does not validate the length; use IsFingerprint for that.
func NormalizeFingerprint(value string) string {
	var builder strings.Builder
	builder.Grow(len(value))
	for _, char := range value {
		if char == ':' || char == '-' || char == ' ' || char == '\t' || char == '\r' || char == '\n' {
			continue
		}
		builder.WriteRune(char)
	}
	return strings.ToLower(builder.String())
}

// IsFingerprint reports whether value is a normalized 64-character SHA-256 hex pin.
func IsFingerprint(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}
