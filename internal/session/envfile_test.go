package session

import (
	"strings"
	"testing"
)

func TestParseEnvFileAcceptsAgentSessionContract(t *testing.T) {
	values, err := ParseEnvFile([]byte(strings.Join([]string{
		"HOME=/Users/curtis",
		"GOVNC_RELAY_URL=wss://relay.example/ws",
		"GOVNC_RELAY_AUTH=ticket=embedded",
		"GOVNC_SESSION_ID=rem_1",
		"GOVNC_PID_FILE=/tmp/openrmm-remote/session.pid",
		"",
	}, "\r\n")))
	if err != nil {
		t.Fatalf("ParseEnvFile: %v", err)
	}
	if values["GOVNC_RELAY_URL"] != "wss://relay.example/ws" || values["GOVNC_RELAY_AUTH"] != "ticket=embedded" {
		t.Fatalf("unexpected values: %#v", values)
	}
	if values["GOVNC_PID_FILE"] != "/tmp/openrmm-remote/session.pid" {
		t.Fatalf("PID file = %q", values["GOVNC_PID_FILE"])
	}
}

func TestParseEnvFileRejectsUnknownKeyAndBadLines(t *testing.T) {
	for _, input := range []string{
		"NOT_ALLOWED=value\n",
		"MISSING_EQUALS\n",
		"=value\n",
		"GOVNC_LOG=/tmp/a\000b\n",
	} {
		if _, err := ParseEnvFile([]byte(input)); err == nil {
			t.Fatalf("expected ParseEnvFile(%q) to fail", input)
		}
	}
}
