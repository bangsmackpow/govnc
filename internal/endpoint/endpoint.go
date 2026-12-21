// Package endpoint parses GoVNC host/port/display targets.
package endpoint

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const DefaultPort = 5900

// Parse parses "host", "host:port", "host:display" (0-99), "host::port",
// "[IPv6]" and "[IPv6]:port". If no port is embedded, fallbackPort is used.
func Parse(target string, fallbackPort int) (host string, port int, err error) {
	if fallbackPort < 1 || fallbackPort > 65535 {
		return "", 0, errors.New("port must be a number between 1 and 65535")
	}
	text := strings.TrimSpace(target)
	text = strings.TrimPrefix(text, "vnc://")
	text = strings.TrimSuffix(text, "/")
	if text == "" {
		return "", 0, errors.New("enter a host name or IP address")
	}
	if strings.ContainsAny(text, "/?#") {
		return "", 0, errors.New("enter only a host name or IP address, for example 192.168.1.20:5900")
	}
	portText := ""
	explicitPort := false
	if strings.HasPrefix(text, "[") {
		closeIdx := strings.IndexByte(text, ']')
		if closeIdx <= 1 {
			return "", 0, errors.New("invalid IPv6 address: missing closing ']'")
		}
		host = strings.TrimSpace(text[1:closeIdx])
		rest := strings.TrimSpace(text[closeIdx+1:])
		if rest != "" {
			if strings.HasPrefix(rest, "::") {
				portText = strings.TrimSpace(rest[2:])
				explicitPort = true
			} else if strings.HasPrefix(rest, ":") {
				portText = strings.TrimSpace(rest[1:])
				explicitPort = true
			} else {
				return "", 0, errors.New("invalid address; use [IPv6]:port, for example [fe80::1]:5900")
			}
		}
	} else {
		firstColon := strings.IndexByte(text, ':')
		if firstColon < 0 {
			host = text
		} else {
			lastColon := strings.LastIndexByte(text, ':')
			if firstColon == lastColon {
				host = strings.TrimSpace(text[:firstColon])
				portText = strings.TrimSpace(text[lastColon+1:])
			} else if lastColon == firstColon+1 {
				host = strings.TrimSpace(text[:firstColon])
				portText = strings.TrimSpace(text[lastColon+1:])
				explicitPort = true
			} else {
				return "", 0, errors.New("invalid address; for IPv6 wrap the address in brackets, for example [fe80::1]:5900")
			}
		}
	}
	if host == "" {
		return "", 0, errors.New("enter a host name or IP address")
	}
	if strings.ContainsAny(host, " \t\r\n") {
		return "", 0, errors.New("host names cannot contain spaces")
	}
	port = fallbackPort
	if portText != "" {
		number, convErr := strconv.Atoi(portText)
		if convErr != nil {
			return "", 0, fmt.Errorf("invalid port or display number %q", portText)
		}
		if !explicitPort && number >= 0 && number <= 99 {
			port = 5900 + number
		} else if number >= 1 && number <= 65535 {
			port = number
		} else {
			return "", 0, errors.New("port must be a number between 1 and 65535")
		}
	}
	return host, port, nil
}
