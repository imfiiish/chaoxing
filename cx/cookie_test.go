package cx

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestParseCookieHeader(t *testing.T) {
	cookies, err := parseCookieHeader("Cookie: _uid=416032688; _d=abc; UID=367593332")
	if err != nil {
		t.Fatal(err)
	}
	if len(cookies) != 3 {
		t.Fatalf("cookies = %v", cookies)
	}
	if cookies[0].Name != "_uid" || cookies[0].Value != "416032688" {
		t.Fatalf("first cookie = %+v", cookies[0])
	}
	if got := cookieHeaderOf(cookies); got != "_uid=416032688; _d=abc; UID=367593332" {
		t.Fatalf("normalized = %q", got)
	}
}

func TestParseCookieHeaderAttributes(t *testing.T) {
	// Someone pasted a Set-Cookie line and/or a duplicate name.
	raw := `JSESSIONID="abc"; Path=/; Domain=.chaoxing.com; HttpOnly; Secure; _uid=1; _uid=2`
	cookies, err := parseCookieHeader(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(cookies) != 2 {
		t.Fatalf("cookies = %v", cookies)
	}
	if cookies[0].Name != "JSESSIONID" || cookies[0].Value != "abc" {
		t.Fatalf("quoted value not unquoted: %+v", cookies[0])
	}
	if cookies[1].Name != "_uid" || cookies[1].Value != "2" {
		t.Fatalf("duplicate should keep the last value: %+v", cookies[1])
	}
	for _, c := range cookies {
		if cookieAttributes[strings.ToLower(c.Name)] {
			t.Fatalf("attribute leaked into cookies: %+v", c)
		}
	}
}

func TestParseCookieHeaderEmpty(t *testing.T) {
	for _, raw := range []string{"", "   ", "Cookie:", "; ; "} {
		if _, err := parseCookieHeader(raw); err == nil {
			t.Fatalf("%q should be rejected", raw)
		}
	}
}

func TestCookieStoreOverlay(t *testing.T) {
	store := newCookieStore([]*http.Cookie{{Name: "_uid", Value: "pasted", Path: "/"}})
	u, _ := url.Parse("https://mooc1.chaoxing.com/mooc-ans/knowledge/cards")
	cookies := store.Cookies(u)
	if len(cookies) != 1 || cookies[0].Value != "pasted" {
		t.Fatalf("bootstrap cookie missing: %v", cookies)
	}
	// The pasted header must reach every chaoxing subdomain.
	for _, host := range []string{
		"https://passport2.chaoxing.com/x",
		"https://sso.chaoxing.com/x",
		"https://stat2-ans.chaoxing.com/x",
		"https://mobilelearn.chaoxing.com/x",
		"https://chaoxing.com/x",
	} {
		uu, _ := url.Parse(host)
		if got := store.Cookies(uu); len(got) != 1 || got[0].Value != "pasted" {
			t.Fatalf("%s = %v", host, got)
		}
	}
	// ...but not to unrelated hosts.
	other, _ := url.Parse("https://example.com/")
	if got := store.Cookies(other); len(got) != 0 {
		t.Fatalf("cookie leaked to another host: %v", got)
	}

	// A cookie refreshed by the server must replace the pasted value, and it
	// must not be sent twice.
	store.SetCookies(u, []*http.Cookie{{Name: "_uid", Value: "fresh", Path: "/"}})
	cookies = store.Cookies(u)
	if len(cookies) != 1 || cookies[0].Value != "fresh" {
		t.Fatalf("server cookie should win: %v", cookies)
	}
}

func TestSetCookieHeaderClearsCredentials(t *testing.T) {
	c := New("13800000000", "secret")
	if !c.HasCredentials() {
		t.Fatal("fixture should start with credentials")
	}
	if err := c.SetCookieHeader("_uid=1; _d=2"); err != nil {
		t.Fatal(err)
	}
	if c.HasCredentials() {
		t.Fatal("cookie auth must clear the password")
	}
	if !c.HasCookies() {
		t.Fatal("cookies not installed")
	}
	if got := c.CookieHeader(); got != "_uid=1; _d=2" {
		t.Fatalf("header = %q", got)
	}
	// The next session jar must keep the pasted cookies.
	c.resetSession()
	if !c.HasCookies() {
		t.Fatal("resetSession dropped the cookie header")
	}
}

func TestSetCredentialsClearsCookies(t *testing.T) {
	c := New("", "")
	if err := c.SetCookieHeader("_uid=1"); err != nil {
		t.Fatal(err)
	}
	c.SetCredentials("13800000000", "secret")
	if c.HasCookies() {
		t.Fatal("password auth must clear pasted cookies")
	}
	if !c.HasCredentials() {
		t.Fatal("credentials not stored")
	}
}

func TestAdoptCookiesSession(t *testing.T) {
	c := New("", "")
	me := &Me{Name: "谢承晔", Phone: "13800000000"}
	if err := c.AdoptCookies("_uid=1; _d=2", me); err != nil {
		t.Fatal(err)
	}
	got, ok := c.CachedMe()
	if !ok || got.Name != me.Name || got.Phone != me.Phone {
		t.Fatalf("adopted session = %+v ok=%v", got, ok)
	}
	if c.HasCredentials() {
		t.Fatal("adopted cookie session must not carry credentials")
	}
}

func TestLoginRequiresPasswordOrCookies(t *testing.T) {
	c := New("", "")
	if _, err := c.Login(true); err == nil || !strings.Contains(err.Error(), "Cookie") {
		t.Fatalf("err = %v", err)
	}
}
