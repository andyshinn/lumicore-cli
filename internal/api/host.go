package api

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// ParseHost checks the address of a device and returns it as "host" or "host:port". It accepts what
// people copy: also with http:// and a slash at the end.
func ParseHost(text string) (string, error) {
	rest := strings.TrimSpace(text)
	if scheme, after, found := strings.Cut(rest, "://"); found {
		if !strings.EqualFold(scheme, "http") {
			return "", errors.New("a device is reached with http:// only")
		}
		rest = after
	}
	rest = strings.TrimSuffix(rest, "/")
	if rest == "" {
		return "", errors.New("the host is empty")
	}
	if ip, err := netip.ParseAddr(rest); err == nil && ip.Is6() {
		return "[" + rest + "]", nil // without brackets, as other tools print it
	}

	name, port := rest, ""
	if strings.HasPrefix(rest, "[") || strings.Contains(rest, ":") {
		if strings.HasSuffix(rest, "]") {
			name = rest[1 : len(rest)-1]
		} else {
			var err error
			if name, port, err = net.SplitHostPort(rest); err != nil {
				return "", errors.New("the host is not a name or an address, with a port if needed")
			}
			if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
				return "", errors.New("the port must be from 1 to 65535")
			}
		}
	}
	if strings.HasPrefix(rest, "[") {
		if ip, err := netip.ParseAddr(name); err != nil || !ip.Is6() {
			return "", errors.New("only an IPv6 address can be in brackets")
		}
		name = "[" + name + "]"
	} else if !validName(name) {
		return "", errors.New("the host is not a name or an address, with a port if needed")
	}
	if port != "" && port != "80" {
		return name + ":" + port, nil
	}
	return name, nil
}

func validName(name string) bool {
	if name == "" || len(name) > 253 {
		return false
	}
	for _, c := range name {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '-', c == '_':
		default:
			return false
		}
	}
	return name[0] != '-'
}

// Path joins the parts of a path after /api/v1 and encodes each, so that a name can contain a slash.
func Path(parts ...string) string {
	var path strings.Builder
	for _, part := range parts {
		path.WriteString("/" + url.PathEscape(part))
	}
	return path.String()
}
