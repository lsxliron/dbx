package backend

import (
	"errors"
	"strconv"
	"strings"
)

// ParseHostPort accepts "host", "host:port", "[ipv6]" and "[ipv6]:port". A
// bare IPv6 address (more than one ':') is taken as a host with no port.
// A missing port gives Port == 0.
func ParseHostPort(s string) (HostPort, error) {
	var host, port string
	switch {
	case strings.HasPrefix(s, "["):
		end := strings.Index(s, "]")
		if end < 0 {
			return HostPort{}, errors.New("missing ']' after an IPv6 address")
		}
		host, port = s[1:end], ""
		rest := s[end+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return HostPort{}, errors.New("expected ':port' after ']'")
			}
			port = rest[1:]
			if port == "" {
				return HostPort{}, errors.New("empty port after ':'")
			}
		}
	case strings.Count(s, ":") == 1:
		i := strings.Index(s, ":")
		host, port = s[:i], s[i+1:]
		if port == "" {
			return HostPort{}, errors.New("empty port after ':'")
		}
	default:
		host = s
	}
	if host == "" {
		return HostPort{}, errors.New("empty host")
	}
	if strings.ContainsAny(host, ", \t\r\n'\"\\") {
		return HostPort{}, errors.New("host may not contain commas, whitespace, quotes or backslashes")
	}
	hp := HostPort{Host: host}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return HostPort{}, errors.New("port must be a number from 1 to 65535")
		}
		hp.Port = n
	}
	return hp, nil
}

// String gives "host" or "host:port", with IPv6 addresses in brackets.
func (h HostPort) String() string {
	host := h.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if h.Port == 0 {
		return host
	}
	return host + ":" + strconv.Itoa(h.Port)
}
