// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// whatURL is a URL, parsed as browsers do (the URL Standard of the WHATWG),
// which net/url does not: it does not normalize URLs, and it has an error
// for many that browsers accept, and none for many that they do not.
type whatURL struct {
	scheme, user, pass string

	// host is the serialized host, if hasHost.
	host    string
	hasHost bool

	// port is the port, or "" for the default one of the scheme.
	port string

	// path has the segments of the path, or only the path itself, if opaque
	// (as of mailto:).
	path   []string
	opaque bool

	// query and fragment are nil if there is none.
	query, fragment *string
}

// errURL is the error of a URL that is not valid.
var errURL = errors.New("invalid URL")

// specialPorts has the special schemes, and their default ports.
var specialPorts = map[string]string{"http": "80", "https": "443", "ws": "80", "wss": "443", "ftp": "21", "file": ""}

func isSpecial(scheme string) bool {
	_, ok := specialPorts[scheme]
	return ok
}

// The sets of the characters that are percent encoded in the parts of URLs,
// in addition to the controls and those that are not ASCII.
const (
	encodeFragment     = " \"<>`"
	encodeQuery        = " \"#<>"
	encodeSpecialQuery = encodeQuery + "'"
	encodePath         = encodeQuery + "?^`{}"
	encodeUser         = encodePath + "/:;=@[\\]|"
)

// percentEncode returns the string with the characters of the set encoded.
func percentEncode(s, set string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x1F || c >= 0x7F || strings.IndexByte(set, c) >= 0 {
			const hex = "0123456789ABCDEF"
			sb.WriteByte('%')
			sb.WriteByte(hex[c>>4])
			sb.WriteByte(hex[c&15])
		} else {
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

func percentDecode(s string) string {
	if strings.IndexByte(s, '%') < 0 {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) && unhex(s[i+1]) >= 0 && unhex(s[i+2]) >= 0 {
			b = append(b, byte(unhex(s[i+1])<<4|unhex(s[i+2])))
			i += 2
		} else {
			b = append(b, s[i])
		}
	}
	return string(b)
}

func isAlpha(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// urlScheme returns the scheme that the string starts with, in lowercase,
// and what is after its colon.
func urlScheme(s string) (scheme, rest string, ok bool) {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case isAlpha(c):
		case i > 0 && (isDigit(c) || c == '+' || c == '-' || c == '.'):
		case i > 0 && c == ':':
			return strings.ToLower(s[:i]), s[i+1:], true
		default:
			return "", s, false
		}
	}
	return "", s, false
}

// cleanURL removes the tabs and newlines of a URL.
func cleanURL(s string) string {
	if strings.ContainsAny(s, "\t\n\r") {
		s = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(s)
	}
	return strings.ToValidUTF8(s, "\uFFFD")
}

// parseWhatURL parses the given URL, relative to the given base if not nil.
func parseWhatURL(s string, base *whatURL) (*whatURL, error) {
	s = cleanURL(strings.TrimFunc(s, func(r rune) bool { return r <= ' ' }))
	u := &whatURL{}
	if i := strings.IndexByte(s, '#'); i >= 0 {
		f := percentEncode(s[i+1:], encodeFragment)
		u.fragment = &f
		s = s[:i]
	}
	scheme, rest, ok := urlScheme(s)
	switch {
	case ok:
		u.scheme = scheme
	case base == nil || base.opaque && (s != "" || u.fragment == nil):
		return nil, errURL
	case base.opaque:
		b := *base
		b.fragment = u.fragment
		return &b, nil
	default:
		u.scheme = base.scheme
		return u, u.parseRelative(rest, base)
	}
	special := isSpecial(scheme)
	switch {
	case scheme == "file":
		if base != nil && base.scheme != "file" {
			base = nil
		}
		return u, u.parseFile(rest, base)
	case special && base != nil && base.scheme == scheme && !startsSlashes(rest, 2, false):
		return u, u.parseRelative(rest, base)
	case special:
		return u, u.parseAuthority(strings.TrimLeft(rest, `/\`))
	case strings.HasPrefix(rest, "//"):
		return u, u.parseAuthority(rest[2:])
	case strings.HasPrefix(rest, "/"):
		u.parsePath(rest)
		return u, nil
	}
	u.opaque = true
	p := u.cutQuery(rest)
	if (u.query != nil || u.fragment != nil) && strings.HasSuffix(p, " ") {
		p = p[:len(p)-1] + "%20"
	}
	u.path = []string{percentEncode(p, "")}
	return u, nil
}

// startsSlashes returns whether the string starts with n slashes, or
// also backslashes if back.
func startsSlashes(s string, n int, back bool) bool {
	if len(s) < n {
		return false
	}
	for i := range n {
		if s[i] != '/' && !(back && s[i] == '\\') {
			return false
		}
	}
	return true
}

// cutQuery sets the query from that of the rest of a URL, and returns what
// is before it.
func (u *whatURL) cutQuery(s string) string {
	p, q, ok := strings.Cut(s, "?")
	if ok {
		u.setQuery(q)
	}
	return p
}

func (u *whatURL) setQuery(q string) {
	set := encodeQuery
	if isSpecial(u.scheme) {
		set = encodeSpecialQuery
	}
	q = percentEncode(q, set)
	u.query = &q
}

func (u *whatURL) copyHost(base *whatURL) {
	u.user, u.pass, u.host, u.hasHost, u.port = base.user, base.pass, base.host, base.hasHost, base.port
}

// parseRelative parses a URL without a scheme, or with that of the base.
func (u *whatURL) parseRelative(s string, base *whatURL) error {
	if u.scheme == "file" {
		return u.parseFile(s, base)
	}
	special := isSpecial(u.scheme)
	if startsSlashes(s, 2, special) {
		if special {
			return u.parseAuthority(strings.TrimLeft(s, `/\`))
		}
		return u.parseAuthority(s[2:])
	}
	u.copyHost(base)
	u.relativePath(s, base)
	return nil
}

func (u *whatURL) relativePath(s string, base *whatURL) {
	switch {
	case startsSlashes(s, 1, isSpecial(u.scheme)):
		u.parsePath(s)
	case s == "":
		u.path, u.query = base.path, base.query
	case s[0] == '?':
		u.path = base.path
		u.cutQuery(s)
	default:
		if n := len(base.path); n > 0 {
			u.path = append([]string{}, base.path[:n-1]...)
			if n == 1 && u.scheme == "file" && isDrive(base.path[0]) {
				u.path = append(u.path, base.path[0])
			}
		}
		u.addPath(u.cutQuery(s))
	}
}

func isDrive(s string) bool {
	return len(s) == 2 && isAlpha(s[0]) && (s[1] == ':' || s[1] == '|')
}

// startsDrive returns whether the path starts with a Windows drive letter.
func startsDrive(s string) bool {
	return len(s) >= 2 && isDrive(s[:2]) && (len(s) == 2 || strings.IndexByte(`/\?`, s[2]) >= 0)
}

func (u *whatURL) parseFile(s string, base *whatURL) error {
	u.hasHost = true
	switch {
	case startsSlashes(s, 2, true):
		s = s[2:]
		end := strings.IndexAny(s, `/\?`)
		if end < 0 {
			end = len(s)
		}
		if isDrive(s[:end]) {
			u.parsePath("/" + s)
			return nil
		}
		if end > 0 {
			host, err := parseHost(s[:end], true)
			if err != nil {
				return err
			}
			if host != "localhost" {
				u.host = host
			}
		}
		u.parsePath(s[end:])
	case startsSlashes(s, 1, true):
		if base != nil {
			u.host = base.host
			if !startsDrive(s[1:]) && len(base.path) > 0 && isDrive(base.path[0]) && base.path[0][1] == ':' {
				u.path = []string{base.path[0]}
			}
		}
		u.addPath(u.cutQuery(s[1:]))
	case base != nil && !startsDrive(s):
		u.host = base.host
		u.relativePath(s, base)
	case base != nil:
		u.addPath(u.cutQuery(s)) // (with no host)
	default:
		u.addPath(u.cutQuery(s))
	}
	return nil
}

// parseAuthority parses what is after the slashes of a URL.
func (u *whatURL) parseAuthority(s string) error {
	special := isSpecial(u.scheme)
	ends := "/?"
	if special {
		ends = `/\?`
	}
	end := strings.IndexAny(s, ends)
	if end < 0 {
		end = len(s)
	}
	auth, rest := s[:end], s[end:]
	at := strings.LastIndexByte(auth, '@')
	if at >= 0 {
		user, pass, _ := strings.Cut(auth[:at], ":")
		u.user, u.pass = percentEncode(user, encodeUser), percentEncode(pass, encodeUser)
		auth = auth[at+1:]
		if auth == "" {
			return errURL
		}
	}
	host, port := splitPort(auth)
	if host == "" && (special || port != "" || len(auth) > 0) {
		return errURL
	}
	var err error
	u.hasHost = true
	if u.host, err = parseHost(host, special); err != nil {
		return err
	}
	if port != "" {
		if u.port, err = u.parsePort(port); err != nil {
			return err
		}
	}
	u.parsePath(rest)
	return nil
}

// splitPort returns the host and port of an authority.
func splitPort(s string) (host, port string) {
	in := false
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '[':
			in = true
		case ']':
			in = false
		case ':':
			if !in {
				return s[:i], s[i+1:]
			}
		}
	}
	return s, ""
}

func (u *whatURL) parsePort(s string) (string, error) {
	n := 0
	for i := 0; i < len(s); i++ {
		if !isDigit(s[i]) {
			return "", errURL
		}
		if n = n*10 + int(s[i]-'0'); n > 65535 {
			return "", errURL
		}
	}
	p := strconv.Itoa(n)
	if specialPorts[u.scheme] == p {
		p = ""
	}
	return p, nil
}

// parsePath parses the path after the host, which starts with a slash, and
// the query after it.
func (u *whatURL) parsePath(s string) {
	p := u.cutQuery(s)
	special := isSpecial(u.scheme)
	if p == "" && !special {
		return
	}
	if startsSlashes(p, 1, special) {
		p = p[1:]
	}
	u.addPath(p)
}

// addPath adds the segments of the given path, without its first slash.
func (u *whatURL) addPath(p string) {
	special := isSpecial(u.scheme)
	for {
		i := strings.IndexByte(p, '/')
		if special {
			i = strings.IndexAny(p, `/\`)
		}
		seg, last := p, i < 0
		if !last {
			seg, p = p[:i], p[i+1:]
		}
		switch strings.ReplaceAll(strings.ToLower(seg), "%2e", ".") {
		case "..":
			if n := len(u.path); n > 0 && !(u.scheme == "file" && n == 1 && isDrive(u.path[0]) && u.path[0][1] == ':') {
				u.path = u.path[: n-1 : n-1]
			}
			if last {
				u.path = append(u.path, "")
			}
		case ".":
			if last {
				u.path = append(u.path, "")
			}
		default:
			if u.scheme == "file" && len(u.path) == 0 && isDrive(seg) {
				seg = seg[:1] + ":"
			}
			u.path = append(u.path, percentEncode(seg, encodePath))
		}
		if last {
			return
		}
	}
}

// hostProfile is the processing of the names of hosts of browsers.
var hostProfile = idna.New(idna.MapForLookup(), idna.Transitional(false), idna.StrictDomainName(false),
	idna.CheckHyphens(false), idna.VerifyDNSLength(false), idna.BidiRule(), idna.CheckJoiners(true))

// parseHost returns the serialization of the given host.
func parseHost(s string, special bool) (string, error) {
	if strings.HasPrefix(s, "[") {
		if !strings.HasSuffix(s, "]") {
			return "", errURL
		}
		ip, ok := parseIPv6(s[1 : len(s)-1])
		if !ok {
			return "", errURL
		}
		return "[" + ip + "]", nil
	}
	const forbidden = "\x00\t\n\r #/:<>?@[\\]^|"
	if !special {
		if strings.ContainsAny(s, forbidden) {
			return "", errURL
		}
		return percentEncode(s, ""), nil
	}
	s = percentDecode(s)
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	ascii := true
	for i := 0; i < len(s) && ascii; i++ {
		ascii = s[i] < 0x80
	}
	s2 := strings.ToLower(s)
	if !ascii { // (ASCII names are not checked, even those that are encoded)
		var err error
		s2, err = hostProfile.ToASCII(s)
		if err != nil {
			return "", errURL
		}
	}
	if s2 == "" {
		return "", errURL
	}
	for i := 0; i < len(s2); i++ {
		if c := s2[i]; c <= 0x1F || c >= 0x7F || c == '%' || strings.IndexByte(forbidden, c) >= 0 {
			return "", errURL
		}
	}
	if endsInNumber(s2) {
		return parseIPv4(s2)
	}
	return s2, nil
}

func endsInNumber(s string) bool {
	s = strings.TrimSuffix(s, ".")
	s = s[strings.LastIndexByte(s, '.')+1:]
	if s == "" {
		return false
	}
	digits := true
	for i := 0; i < len(s); i++ {
		digits = digits && isDigit(s[i])
	}
	if digits {
		return true
	}
	_, ok := parseIPv4Number(s)
	return ok
}

func parseIPv4Number(s string) (float64, bool) {
	base := 10
	if len(s) >= 2 && s[0] == '0' && s[1]|0x20 == 'x' {
		s, base = s[2:], 16
	} else if len(s) >= 2 && s[0] == '0' {
		s, base = s[1:], 8
	} else if s == "" {
		return 0, false
	}
	n := 0.0
	for i := 0; i < len(s); i++ {
		d := unhex(s[i])
		if d < 0 || d >= base {
			return 0, false
		}
		n = n*float64(base) + float64(d)
	}
	return n, true
}

func parseIPv4(s string) (string, error) {
	parts := strings.Split(strings.TrimSuffix(s, "."), ".")
	if len(parts) > 4 {
		return "", errURL
	}
	var ip float64
	for i, p := range parts {
		n, ok := parseIPv4Number(p)
		last := i == len(parts)-1
		if !ok || !last && n > 255 || last && n >= math.Pow(256, float64(5-len(parts))) {
			return "", errURL
		}
		if last {
			ip += n
		} else {
			ip += n * math.Pow(256, float64(3-i))
		}
	}
	v := uint32(ip)
	return strconv.Itoa(int(v>>24)) + "." + strconv.Itoa(int(v>>16&255)) + "." + strconv.Itoa(int(v>>8&255)) + "." + strconv.Itoa(int(v&255)), nil
}

func parseIPv6(s string) (string, bool) {
	var a [8]uint16
	n, compress, i := 0, -1, 0
	at := func(i int) byte {
		if i < len(s) {
			return s[i]
		}
		return 0
	}
	if at(0) == ':' {
		if at(1) != ':' {
			return "", false
		}
		i = 2
		compress = 0
	}
	for i < len(s) {
		if n == 8 {
			return "", false
		}
		if s[i] == ':' {
			if compress >= 0 {
				return "", false
			}
			i++
			compress = n
			continue
		}
		v, l := 0, 0
		for l < 4 && i < len(s) && unhex(s[i]) >= 0 {
			v = v*16 + unhex(s[i])
			i++
			l++
		}
		if at(i) == '.' {
			if l == 0 || n > 6 {
				return "", false
			}
			i -= l
			parts := strings.Split(s[i:], ".")
			if len(parts) != 4 {
				return "", false
			}
			var b [4]uint16
			for k, p := range parts {
				if p == "" || len(p) > 3 || len(p) > 1 && p[0] == '0' {
					return "", false
				}
				for j := 0; j < len(p); j++ {
					if !isDigit(p[j]) {
						return "", false
					}
					b[k] = b[k]*10 + uint16(p[j]-'0')
				}
				if b[k] > 255 {
					return "", false
				}
			}
			a[n], a[n+1] = b[0]<<8|b[1], b[2]<<8|b[3]
			n += 2
			break
		}
		if at(i) == ':' {
			i++
			if i == len(s) {
				return "", false
			}
		} else if i < len(s) {
			return "", false
		}
		a[n] = uint16(v)
		n++
	}
	if compress >= 0 {
		if n == 8 {
			return "", false
		}
		k := n - compress
		var b [8]uint16
		copy(b[:compress], a[:compress])
		copy(b[8-k:], a[compress:n])
		a = b
	} else if n != 8 {
		return "", false
	}
	start, size := -1, 1 // the first longest run of zeros
	for i := 0; i < 8; i++ {
		j := i
		for j < 8 && a[j] == 0 {
			j++
		}
		if j-i > size {
			start, size = i, j-i
		}
		i = max(i, j-1)
	}
	var sb strings.Builder
	for i := 0; i < 8; i++ {
		if i == start {
			sb.WriteString("::")
			i += size - 1
			continue
		}
		if i > 0 && i != start+size || i > 0 && start < 0 {
			sb.WriteByte(':')
		}
		sb.WriteString(strconv.FormatUint(uint64(a[i]), 16))
	}
	return sb.String(), true
}

func (u *whatURL) pathname() string {
	if u.opaque {
		return u.path[0]
	}
	if len(u.path) == 0 {
		return ""
	}
	return "/" + strings.Join(u.path, "/")
}

// hostPort returns the host with its port.
func (u *whatURL) hostPort() string {
	if u.port != "" {
		return u.host + ":" + u.port
	}
	return u.host
}

func (u *whatURL) String() string {
	var sb strings.Builder
	sb.WriteString(u.scheme + ":")
	if u.hasHost {
		sb.WriteString("//")
		if u.user != "" || u.pass != "" {
			sb.WriteString(u.user)
			if u.pass != "" {
				sb.WriteString(":" + u.pass)
			}
			sb.WriteByte('@')
		}
		sb.WriteString(u.hostPort())
	} else if !u.opaque && len(u.path) > 1 && u.path[0] == "" {
		sb.WriteString("/.")
	}
	sb.WriteString(u.pathname())
	if u.query != nil {
		sb.WriteString("?" + *u.query)
	}
	if u.fragment != nil {
		sb.WriteString("#" + *u.fragment)
	}
	return sb.String()
}

func (u *whatURL) origin() string {
	switch u.scheme {
	case "blob":
		if p, err := parseWhatURL(u.pathname(), nil); err == nil && (p.scheme == "http" || p.scheme == "https") {
			return p.origin()
		}
	case "http", "https", "ws", "wss", "ftp":
		return u.scheme + "://" + u.hostPort()
	}
	return "null"
}

// parts returns the parts of the URL, in the order of those of the URL
// class of the prelude (urlFields).
func (u *whatURL) parts() []any {
	search, hash := "", ""
	if u.query != nil && *u.query != "" {
		search = "?" + *u.query
	}
	if u.fragment != nil && *u.fragment != "" {
		hash = "#" + *u.fragment
	}
	return []any{u.String(), u.scheme + ":", u.user, u.pass, u.hostPort(), u.host, u.port, u.pathname(), search, hash, u.origin()}
}

// set sets the given part of the URL, as its property in scripts, which
// does nothing if the value is not valid.
func (u *whatURL) set(field, v string) {
	clean := cleanURL(v)
	noPort := !u.hasHost || u.host == "" || u.scheme == "file"
	special := isSpecial(u.scheme)
	switch field {
	case "protocol":
		scheme, _, ok := urlScheme(clean + ":")
		if !ok || isSpecial(scheme) != special || scheme == "file" && (u.user != "" || u.pass != "" || u.port != "") || u.scheme == "file" && u.host == "" {
			return
		}
		u.scheme = scheme
		if u.port != "" && specialPorts[scheme] == u.port {
			u.port = ""
		}
	case "username":
		if !noPort {
			u.user = percentEncode(strings.ToValidUTF8(v, "\uFFFD"), encodeUser)
		}
	case "password":
		if !noPort {
			u.pass = percentEncode(strings.ToValidUTF8(v, "\uFFFD"), encodeUser)
		}
	case "host", "hostname":
		if u.opaque {
			return
		}
		ends := "/?#"
		if special {
			ends = `/\?#`
		}
		if i := strings.IndexAny(clean, ends); i >= 0 {
			clean = clean[:i]
		}
		host, port := splitPort(clean)
		if field == "hostname" && len(host) < len(clean) || u.scheme == "file" && len(host) < len(clean) {
			return
		}
		if host == "" && (special && u.scheme != "file" || len(clean) > 0 || u.user != "" || u.pass != "" || u.port != "") {
			return
		}
		h := ""
		if host != "" {
			var err error
			if h, err = parseHost(host, special); err != nil {
				return
			}
			if u.scheme == "file" && h == "localhost" {
				h = ""
			}
		}
		u.host, u.hasHost = h, true
		if port != "" {
			u.setPort(port)
		}
	case "port":
		if noPort {
			return
		}
		if clean == "" && v == "" {
			u.port = ""
		} else {
			u.setPort(clean)
		}
	case "pathname":
		if u.opaque {
			return
		}
		u.path = nil
		clean = strings.NewReplacer("?", "%3F", "#", "%23").Replace(clean)
		if startsSlashes(clean, 1, special) {
			u.addPath(clean[1:])
		} else if clean != "" || special {
			u.addPath(clean)
		}
	case "search":
		u.query = nil
		if v != "" {
			u.setQuery(strings.TrimPrefix(clean, "?"))
		}
	case "hash":
		u.fragment = nil
		if v != "" {
			f := percentEncode(strings.TrimPrefix(clean, "#"), encodeFragment)
			u.fragment = &f
		}
	}
}

// setPort sets the port to the digits that the string starts with, if any.
func (u *whatURL) setPort(s string) {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	if i == 0 {
		return
	}
	if p, err := u.parsePort(s[:i]); err == nil {
		u.port = p
	}
}
