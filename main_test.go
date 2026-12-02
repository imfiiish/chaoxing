package main

import (
	"os"
	"strings"
	"testing"
	"time"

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
	a := newAccount("13800000000", "secret", "", "password")
	if got := a.authKind(); got != "password" {
		t.Fatalf("auth = %q", got)
	}
	a.applyAuth("", "", "_uid=1; _d=2")
	if got := a.authKind(); got != "cookie" {
		t.Fatalf("auth = %q", got)
	}
	if _, password, cookies := a.authState(); password != "secret" || cookies == "" {
		t.Fatalf("switching to cookie erased the password: password=%q cookies=%q", password, cookies)
	}
	me := &cx.Me{Name: "谢承晔", Phone: "13800000000"}
	if err := a.useCookies(a.Cookies, me); err != nil {
		t.Fatal(err)
	}
	v := a.view()
	if v.Auth != "cookie" || !v.LoggedIn || v.Name != me.Name {
		t.Fatalf("view = %+v", v)
	}
	// Switching back to a password keeps the cookie as a fallback credential.
	a.applyAuth("password", "new-secret", "")
	if got := a.authKind(); got != "password" {
		t.Fatalf("auth = %q", got)
	}
	if _, password, cookies := a.authState(); password != "new-secret" || cookies == "" {
		t.Fatalf("switching to password erased the cookie: password=%q cookies=%q", password, cookies)
	}
}

func TestHubPersistsBothCredentials(t *testing.T) {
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
	h.Add("13800000000", "secret")
	a := h.AddCookies("13800000000", "_uid=1; _d=2")
	if _, password, cookies := a.authState(); password != "secret" || cookies == "" {
		t.Fatalf("password=%q cookies=%q", password, cookies)
	}
	if got := a.authKind(); got != "cookie" {
		t.Fatalf("auth = %q", got)
	}
	if err := h.save(); err != nil {
		t.Fatal(err)
	}

	checkFile := func(wantAuth, wantPassword string) {
		t.Helper()
		data, err := os.ReadFile(accountsFile)
		if err != nil {
			t.Fatal(err)
		}
		s := string(data)
		for _, want := range []string{`"cookies"`, `"password": "` + wantPassword + `"`, `"auth": "` + wantAuth + `"`} {
			if !strings.Contains(s, want) {
				t.Fatalf("accounts.json missing %s:\n%s", want, s)
			}
		}
	}
	checkFile("cookie", "secret")

	// Reload and switch back to password: both credentials stay in the file.
	h2 := NewHub()
	a2 := h2.Add("13800000000", "new-secret")
	if _, password, cookies := a2.authState(); password != "new-secret" || cookies == "" {
		t.Fatalf("password=%q cookies=%q", password, cookies)
	}
	if got := a2.authKind(); got != "password" {
		t.Fatalf("auth = %q", got)
	}
	if err := h2.save(); err != nil {
		t.Fatal(err)
	}
	checkFile("password", "new-secret")
}

func TestJobsPersistAndRestore(t *testing.T) {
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
	a := h.Add("13800000000", "secret")
	snaps := []cx.JobSnapshot{{
		ID: "job-1", AccountID: "13800000000", Title: "课程", Created: time.Now(),
		CourseID: 1, ClazzID: 2, Cpi: 3, IntervalSeconds: 60,
		Videos: []cx.VideoJob{{JobID: "v1", Type: "视频", Duration: 600, Status: "running"}},
	}}
	if n := a.manager.Restore(a.client, snaps); n != 1 {
		t.Fatalf("Restore returned %d, want 1", n)
	}
	jobsLastJSON = nil
	h.SaveJobs()
	if _, err := os.Stat(jobsFile); err != nil {
		t.Fatalf("jobs.json not written: %v", err)
	}

	// A fresh hub loads the account and continues the unfinished job.
	h2 := NewHub()
	h2.RestoreJobs()
	snap, ok := h2.GetJob("job-1")
	if !ok {
		t.Fatal("restored job missing after reload")
	}
	if !snap.Queued || snap.Running {
		t.Fatalf("restored job = running:%v queued:%v", snap.Running, snap.Queued)
	}
	if len(snap.Videos) != 1 || snap.Videos[0].Status != "pending" {
		t.Fatalf("restored videos = %+v", snap.Videos)
	}
	if snap.Remaining <= 0 {
		t.Fatalf("restored job has no remaining work: %d", snap.Remaining)
	}
}
