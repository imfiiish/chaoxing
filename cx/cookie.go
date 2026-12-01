package cx

// Cookie login: instead of a phone number and password the user can paste the
// Cookie request header exported from a browser session. Chaoxing sets most of
// its auth cookies for `.chaoxing.com`, so a single header is enough for
// passport2/sso/mooc1/stat2/mobilelearn, but browser exports lose the domain
// and the HttpOnly flag. A cookieStore therefore overlays the pasted values on
// the real session jar instead of writing them into the jar:
//
//   - pasted cookies are sent to every *.chaoxing.com host,
//   - a cookie set by the server always wins over a pasted value with the same
//     name, so a refreshed session is never shadowed by a stale paste.

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

type cookieStore struct {
	jar  http.CookieJar
	boot []*http.Cookie
}

func newCookieStore(bootstrap []*http.Cookie) *cookieStore {
	jar, _ := cookiejar.New(nil)
	return &cookieStore{jar: jar, boot: bootstrap}
}

func (s *cookieStore) SetCookies(u *url.URL, cookies []*http.Cookie) {
	s.jar.SetCookies(u, cookies)
}

func (s *cookieStore) Cookies(u *url.URL) []*http.Cookie {
	out := s.jar.Cookies(u)
	if len(s.boot) == 0 || !isChaoxingHost(u.Hostname()) {
		return out
	}
	seen := make(map[string]bool, len(out))
	for _, c := range out {
		seen[c.Name] = true
	}
	for _, c := range s.boot {
		if seen[c.Name] {
			continue // the server refreshed this cookie: keep its value
		}
		out = append(out, c)
		seen[c.Name] = true
	}
	return out
}

func isChaoxingHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "chaoxing.com" || strings.HasSuffix(host, ".chaoxing.com")
}

// cookieAttributes are Set-Cookie attributes that show up when someone pastes a
// whole "Set-Cookie" line instead of the request header.
var cookieAttributes = map[string]bool{
	"path": true, "domain": true, "expires": true, "max-age": true,
	"secure": true, "httponly": true, "samesite": true, "priority": true,
	"partitioned": true, "version": true, "comment": true,
}

// parseCookieHeader accepts the value of a browser Cookie request header
// ("a=1; b=2"), optionally prefixed with "Cookie: ". Entries without "=" and
// Set-Cookie attributes are skipped; duplicate names keep the last value.
func parseCookieHeader(raw string) ([]*http.Cookie, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("Cookie 为空")
	}
	if len(raw) >= 7 && strings.EqualFold(raw[:7], "cookie:") {
		raw = strings.TrimSpace(raw[7:])
	}
	raw = strings.NewReplacer("\r", "", "\n", ";").Replace(raw)

	var (
		out   []*http.Cookie
		index = map[string]int{}
	)
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if name == "" || cookieAttributes[strings.ToLower(name)] || !validCookieName(name) {
			continue
		}
		if len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' {
			value = strings.ReplaceAll(value[1:len(value)-1], `\"`, `"`)
		}
		if i, dup := index[name]; dup {
			out[i].Value = value
			continue
		}
		index[name] = len(out)
		out = append(out, &http.Cookie{Name: name, Value: value, Path: "/"})
	}
	if len(out) == 0 {
		return nil, errors.New("没有解析到有效 Cookie（格式：name=value; name2=value2）")
	}
	return out, nil
}

func validCookieName(name string) bool {
	for _, r := range name {
		if r <= 0x20 || r >= 0x7f || strings.ContainsRune("()<>@,;:\\\"/[]?={}", r) {
			return false
		}
	}
	return true
}

func cookieHeaderOf(cookies []*http.Cookie) string {
	parts := make([]string, 0, len(cookies))
	for _, c := range cookies {
		parts = append(parts, c.Name+"="+c.Value)
	}
	return strings.Join(parts, "; ")
}

// bootstrapCookies returns a copy of the pasted cookies for a new session jar.
func (c *Client) bootstrapCookies() []*http.Cookie {
	c.cookiesMu.Lock()
	defer c.cookiesMu.Unlock()
	if len(c.cookies) == 0 {
		return nil
	}
	out := make([]*http.Cookie, len(c.cookies))
	for i, ck := range c.cookies {
		cp := *ck
		out[i] = &cp
	}
	return out
}

// SetCookieHeader installs a Cookie header exported from a browser and clears
// the phone/password credentials: the account switches to cookie auth. It does
// not validate the cookies (see LoginWithCookies).
func (c *Client) SetCookieHeader(raw string) error {
	cookies, err := parseCookieHeader(raw)
	if err != nil {
		return err
	}
	header := cookieHeaderOf(cookies)

	c.mu.Lock()
	c.Phone = ""
	c.Password = ""
	c.logout = false
	c.me = nil
	c.loggedAt = time.Time{}
	c.mu.Unlock()

	c.cookiesMu.Lock()
	c.cookies = cookies
	c.cookieHeader = header
	c.cookiesMu.Unlock()

	c.resetSession()
	return nil
}

// LoginWithCookies switches the session to the pasted cookies and validates
// them with sso userLogin4Uname.do.
func (c *Client) LoginWithCookies(raw string) (*Me, error) {
	if err := c.SetCookieHeader(raw); err != nil {
		return nil, err
	}
	return c.Login(true)
}

// AdoptSession marks an already validated session as current. Callers that
// validate cookies with a throwaway client can adopt the result without a
// second userLogin4Uname request.
func (c *Client) AdoptSession(me *Me) {
	if me == nil {
		return
	}
	c.mu.Lock()
	c.me = me
	c.loggedAt = time.Now()
	c.logout = false
	c.mu.Unlock()
}

// AdoptCookies installs cookies together with an already validated session.
func (c *Client) AdoptCookies(raw string, me *Me) error {
	if err := c.SetCookieHeader(raw); err != nil {
		return err
	}
	c.AdoptSession(me)
	return nil
}

// sessionCookieURLs are queried when exporting a server-created session. Most
// auth cookies are set for .chaoxing.com, but each service may add its own
// (route/JSESSIONID), so collect from every host the dashboard talks to.
var sessionCookieURLs = []string{
	passport,
	"https://passport2-api.chaoxing.com/",
	"https://sso.chaoxing.com/",
	moocAPI,
	mooc1,
	mooc2ans,
	stat,
	"https://i.chaoxing.com/",
	"https://www.chaoxing.com/",
	"https://mobilelearn.chaoxing.com/",
}

// ExportCookieHeader serializes the cookies the server set during the current
// session, so a one-time login (phone + SMS code) can be persisted as cookie
// auth. Pasted bootstrap cookies are included through the cookie store.
func (c *Client) ExportCookieHeader() (string, error) {
	jar := c.httpClient().Jar
	if jar == nil {
		return "", errors.New("当前会话没有 Cookie jar")
	}
	seen := make(map[string]bool)
	var out []*http.Cookie
	for _, raw := range sessionCookieURLs {
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" {
			continue
		}
		for _, ck := range jar.Cookies(u) {
			if ck.Name == "" || strings.TrimSpace(ck.Value) == "" || seen[ck.Name] {
				continue
			}
			seen[ck.Name] = true
			out = append(out, &http.Cookie{Name: ck.Name, Value: ck.Value})
		}
	}
	if len(out) == 0 {
		return "", errors.New("当前会话没有可保存的 Cookie")
	}
	return cookieHeaderOf(out), nil
}

// CookieHeader returns the normalized pasted Cookie header (for persistence).
// It never contains cookies set by the server during the session.
func (c *Client) CookieHeader() string {
	c.cookiesMu.Lock()
	defer c.cookiesMu.Unlock()
	return c.cookieHeader
}

// HasCookies reports whether a cookie session is installed.
func (c *Client) HasCookies() bool {
	c.cookiesMu.Lock()
	defer c.cookiesMu.Unlock()
	return len(c.cookies) > 0
}

// cookieSessionError wraps the validation failure of a cookie login.
func cookieSessionError(err error) error {
	return fmt.Errorf("Cookie 登录失败（%v）。Cookie 可能已过期，请从浏览器重新复制", err)
}
