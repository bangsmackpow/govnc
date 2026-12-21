package relayuri

import (
	"net/url"
	"strings"
	"testing"
)

func TestExpandSessionURIFromFragment(t *testing.T) {
	fingerprint := strings.Repeat("aB", 32)
	relay := "wss://relay.example/ws?session=rem_1#ticket=short-lived%2Btoken&fingerprint=" + fingerprint
	uri := "govnc://connect#relay=" + url.QueryEscape(relay)

	args := ExpandSessionURI([]string{uri})
	if len(args) != 4 {
		t.Fatalf("got %d args, want 4: %#v", len(args), args)
	}
	if args[0] != "--relay" || args[1] != relay || args[2] != "--no-reconnect" || args[3] != "--name-from-relay" {
		t.Fatalf("unexpected expanded args: %#v", args)
	}
}

func TestExpandSessionURIFromLegacyQuery(t *testing.T) {
	relay := "wss://relay.example/ws#ticket=legacy"
	uri := "govnc://connect?relay=" + url.QueryEscape(relay)
	args := ExpandSessionURI([]string{uri})
	if len(args) == 0 || args[1] != relay {
		t.Fatalf("legacy query URI did not expand: %#v", args)
	}
}

func TestExpandSessionURILeavesOrdinaryArguments(t *testing.T) {
	input := []string{"--version"}
	got := ExpandSessionURI(input)
	if len(got) != 1 || got[0] != "--version" {
		t.Fatalf("unexpected args: %#v", got)
	}
	if got := ExpandSessionURI([]string{"govnc://connect"}); len(got) != 1 {
		t.Fatalf("URI without relay should not expand: %#v", got)
	}
}

func TestParseRelayTargetExtractsTicketAndPin(t *testing.T) {
	fingerprint := strings.Repeat("AB", 32)
	raw := "wss://relay.example/ws/session#ticket=tok%2F123&fingerprint=" + fingerprint
	target, err := ParseRelayTarget(raw, "")
	if err != nil {
		t.Fatalf("ParseRelayTarget: %v", err)
	}
	if target.URL != "wss://relay.example/ws/session" {
		t.Fatalf("URL = %q", target.URL)
	}
	if target.Ticket != "tok/123" {
		t.Fatalf("Ticket = %q", target.Ticket)
	}
	if target.Fingerprint != strings.ToLower(fingerprint) || !IsFingerprint(target.Fingerprint) {
		t.Fatalf("Fingerprint = %q", target.Fingerprint)
	}
}

func TestParseRelayTargetExplicitTicketWins(t *testing.T) {
	target, err := ParseRelayTarget("wss://relay.example/ws#ticket=embedded", "explicit")
	if err != nil {
		t.Fatalf("ParseRelayTarget: %v", err)
	}
	if target.Ticket != "explicit" {
		t.Fatalf("Ticket = %q, want explicit", target.Ticket)
	}
}

func TestParseRelayTargetRejectsInvalidURL(t *testing.T) {
	for _, raw := range []string{"", "https://relay.example/ws", "wss://", "ws:///path"} {
		if _, err := ParseRelayTarget(raw, "token"); err == nil {
			t.Fatalf("expected error for %q", raw)
		}
	}
}

func TestNormalizeAndValidateFingerprint(t *testing.T) {
	clean := strings.Repeat("0f", 32)
	if got := NormalizeFingerprint(strings.ToUpper(clean[:32] + ":" + clean[32:])); got != clean {
		t.Fatalf("NormalizeFingerprint = %q, want %q", got, clean)
	}
	if IsFingerprint(clean[:63]) || IsFingerprint(strings.Repeat("zz", 32)) || !IsFingerprint(clean) {
		t.Fatal("IsFingerprint validation failed")
	}
}
