package schema

import (
	"net/netip"
	"strconv"
	"strings"
)

// canParseURL is URL.canParse(input, base) of the WHATWG URL standard, as
// far as whether it parses: a scheme (or a base for a relative reference),
// and for a special scheme a valid host and port.
func canParseURL(input, base string) bool {
	s := strings.TrimFunc(input, func(r rune) bool { return r <= 0x20 })
	s = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(s)
	scheme, rest, ok := splitScheme(s)
	if !ok {
		if base == "" {
			return false
		}
		if strings.HasPrefix(s, "//") || strings.HasPrefix(s, `\\`) || strings.HasPrefix(s, `/\`) || strings.HasPrefix(s, `\/`) {
			return specialURL.valid(specialURL.authority(s[2:]))
		}
		return true
	}
	scheme = strings.ToLower(scheme)
	if scheme == "file" {
		return true
	}
	if special[scheme] {
		return specialURL.valid(specialURL.authority(strings.TrimLeft(rest, `/\`)))
	}
	if strings.HasPrefix(rest, "//") {
		return otherURL.valid(otherURL.authority(rest[2:]))
	}
	return true
}

// splitScheme splits a URL at the colon after its scheme.
func splitScheme(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case isASCIILetter(c):
		case i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
		case i > 0 && c == ':':
			return s[:i], s[i+1:], true
		default:
			return "", "", false
		}
	}
	return "", "", false
}

// urlKind is whether a URL's scheme is one of the standard's special ones.
type urlKind int

const (
	otherURL urlKind = iota
	specialURL
)

// authority is the authority at the start of s: up to a path, a query or a
// fragment.
func (k urlKind) authority(s string) string {
	end := "/?#"
	if k == specialURL {
		end += `\`
	}
	if i := strings.IndexAny(s, end); i >= 0 {
		return s[:i]
	}
	return s
}

// valid reports whether authority has a host and a port a URL may have.
func (k urlKind) valid(authority string) bool {
	if i := strings.LastIndexByte(authority, '@'); i >= 0 {
		authority = authority[i+1:]
	}
	host, port := authority, ""
	if strings.HasPrefix(host, "[") {
		end := strings.IndexByte(host, ']')
		if end < 0 {
			return false
		}
		host, port = authority[:end+1], authority[end+1:]
		if port != "" && port[0] != ':' {
			return false
		}
		port = strings.TrimPrefix(port, ":")
	} else if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host, port = authority[:i], authority[i+1:]
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 0 || n > 65535 || strings.TrimLeft(port, "0123456789") != "" {
			return false
		}
	}
	if strings.HasPrefix(host, "[") {
		addr, err := netip.ParseAddr(host[1 : len(host)-1])
		return err == nil && addr.Is6() && addr.Zone() == ""
	}
	if k == specialURL && host == "" {
		return false
	}
	forbidden := " #/:<>?@[\\]^|"
	if k == specialURL {
		forbidden += "%"
	}
	for _, r := range host {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(forbidden, r) {
			return false
		}
	}
	return true
}
