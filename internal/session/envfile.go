package session

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// allowedSessionEnvKeys are the environment variables the macOS LaunchServices
// app launch path is allowed to receive through --session-env. The file is
// created by the agent in a private runtime directory; restricting keys keeps
// it from injecting unrelated process environment.
var allowedSessionEnvKeys = map[string]bool{
	"HOME":                true,
	"USER":                true,
	"LOGNAME":             true,
	"PATH":                true,
	"TMPDIR":              true,
	"LANG":                true,
	"GOVNC_DARWIN_HELPER": true,
	EnvRelayURL:           true,
	EnvRelayAuth:          true,
	EnvSessionID:          true,
	EnvMaxSeconds:         true,
	EnvLog:                true,
	EnvFingerprintFile:    true,
	EnvSASEvent:           true,
	EnvPIDFile:            true,
}

// ParseEnvFile parses KEY=VALUE lines produced by the agent for the macOS
// LaunchServices launch path.
func ParseEnvFile(data []byte) (map[string]string, error) {
	values := make(map[string]string)
	normalized := strings.ReplaceAll(string(data), "\r\n", "\n")
	for index, raw := range strings.Split(normalized, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || key == "" || strings.ContainsAny(key, " \t") {
			return nil, fmt.Errorf("invalid session env line %d", index+1)
		}
		if !allowedSessionEnvKeys[key] {
			return nil, fmt.Errorf("unsupported session env key %q on line %d", key, index+1)
		}
		if strings.ContainsAny(value, "\r\n\x00") {
			return nil, fmt.Errorf("invalid session env value for %s", key)
		}
		values[key] = value
	}
	return values, nil
}

// LoadEnvFile parses path and applies the allowed variables to the process.
func LoadEnvFile(path string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("session env file path is empty")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	values, err := ParseEnvFile(data)
	if err != nil {
		return err
	}
	for key, value := range values {
		if err := os.Setenv(key, value); err != nil {
			return fmt.Errorf("set %s: %w", key, err)
		}
	}
	return nil
}
