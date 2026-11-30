package main

import (
	"os"
	"strings"
	"testing"

	"github.com/imfiiish/chaoxing/cx"
)

func TestIsWorkTask(t *testing.T) {
	cases := []struct {
		name string
		task cx.VideoTask
		want bool
	}{
		{"chapter quiz", cx.VideoTask{Type: "章节测验", JobID: "work-abc"}, true},
		{"assignment", cx.VideoTask{Type: "作业", JobID: "work-abc"}, true},
		{"work id fallback", cx.VideoTask{Type: "未知", JobID: "work-abc"}, true},
		{"work relation fallback", cx.VideoTask{Type: "未知", JobID: "123", WorkRelationID: 51935037}, true},
		{"video", cx.VideoTask{Type: "视频", JobID: "123"}, false},
		{"document", cx.VideoTask{Type: "文档", JobID: "123"}, false},
	}
	for _, tc := range cases {
		if got := isWorkTask(tc.task); got != tc.want {
			t.Errorf("%s: isWorkTask = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCookieAccountID(t *testing.T) {
	cases := map[string]string{
		"_uid=416032688; _d=x":    "cookie-416032688",
		"UID=367593332; uf=abc":   "cookie-367593332",
		"puid=42; JSESSIONID=abc": "cookie-42",
		"foo=bar":                 "",
	}
	for raw, want := range cases {
		got := cookieAccountID(raw)
		if want == "" {
			if !strings.HasPrefix(got, "cookie-") || len(got) != len("cookie-")+10 {
				t.Fatalf("cookieAccountID(%q) = %q, want a hash fallback", raw, got)
			}
			continue
		}
		if got != want {
			t.Fatalf("cookieAccountID(%q) = %q, want %q", raw, got, want)
		}
	}
	// The fallback must be stable across restarts.
	if cookieAccountID("foo=bar") != cookieAccountID("foo=bar") {
		t.Fatal("hash fallback is not stable")
	}
}

func TestAccountAuthSwitch(t *testing.T) {
	a := newAccount("13800000000", "secret", "")
	if got := a.authKind(); got != "password" {
		t.Fatalf("auth = %q", got)
	}
	a.applyAuth("", "_uid=1; _d=2")
	if got := a.authKind(); got != "cookie" {
		t.Fatalf("auth = %q", got)
	}
	if _, password, cookies := a.authState(); password != "" || cookies == "" {
		t.Fatalf("password=%q cookies=%q", password, cookies)
	}
	me := &cx.Me{Name: "谢承晔", Phone: "13800000000"}
	if err := a.useCookies(a.Cookies, me); err != nil {
		t.Fatal(err)
	}
	v := a.view()
	if v.Auth != "cookie" || !v.LoggedIn || v.Name != me.Name {
		t.Fatalf("view = %+v", v)
	}
	// Switching back to a password clears the cookie session.
	a.applyAuth("new-secret", "")
	if got := a.authKind(); got != "password" {
		t.Fatalf("auth = %q", got)
	}
	if _, _, cookies := a.authState(); cookies != "" {
		t.Fatalf("cookies = %q", cookies)
	}
}

func TestHubPersistsCookieAccounts(t *testing.T) {
	dir := t.TempDir()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)
	t.Setenv("CX_ACCOUNTS", "")
	t.Setenv("CX_PHONE", "")
	t.Setenv("CX_PASSWORD", "")

	h := NewHub()
	a := h.AddCookies("13800000000", "_uid=1; _d=2")
	if err := a.useCookies("_uid=1; _d=2", &cx.Me{Phone: "13800000000", Name: "n"}); err != nil {
		t.Fatal(err)
	}
	if err := h.save(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(accountsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"cookies"`) || strings.Contains(string(data), `"password": "secret"`) {
		t.Fatalf("unexpected accounts.json: %s", data)
	}

	// Reload: the cookie session must come back without a password.
	h2 := NewHub()
	list := h2.List()
	if len(list) != 1 {
		t.Fatalf("accounts = %d", len(list))
	}
	if got := list[0].authKind(); got != "cookie" {
		t.Fatalf("auth = %q", got)
	}
	if !list[0].client.HasCookies() {
		t.Fatal("cookies were not restored")
	}
}
