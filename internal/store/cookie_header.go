package store

import (
	"net/url"
	"os"
	"strings"
	"time"
)

// CookieHeaderForURL reads a matched Netscape cookies.txt file and builds an HTTP Cookie header.
func (s *Store) CookieHeaderForURL(rawURL, explicit string) string {
	p, _ := s.ResolveCookiePath(rawURL, explicit)
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	u, err := url.Parse(rawURL)
	host := ""
	if err == nil {
		host = strings.ToLower(u.Hostname())
	}
	now := time.Now().Unix()
	var pairs []string
	seen := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#HttpOnly_") {
			line = strings.TrimPrefix(line, "#HttpOnly_")
		} else if strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, "\t")
		if len(fields) < 7 {
			continue
		}
		dom := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(fields[0]), "."))
		if host != "" && dom != "" && host != dom && !strings.HasSuffix(host, "."+dom) {
			continue
		}
		if exp, ok := parseInt64Simple(fields[4]); ok && exp > 0 && exp < now {
			continue
		}
		name := strings.TrimSpace(fields[5])
		val := strings.TrimSpace(fields[6])
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		pairs = append(pairs, name+"="+val)
	}
	return strings.Join(pairs, "; ")
}

func parseInt64Simple(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	var n int64
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	return n, true
}
