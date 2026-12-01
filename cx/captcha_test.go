package cx

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// challengePage mirrors the real antispiderShowVerify.ac body (HTTP 202,
// title 提示页面, form posting ucode to /html/processVerify.ac).
const challengePage = `<!doctype html>
<html><head><title>提示页面</title></head>
<body>
<form action="/html/processVerify.ac">
  <div class="yzmTips">
    <p>【9010】操作异常，请输入图片中的验证码</p>
    <p><input type="hidden" name="app" value="0"/>
    <input type="text" id="ucode" name="ucode" maxlength="4">
    <img id="ccc" src="/processVerifyPng.ac?t=1"></p>
  </div>
</form>
</body></html>`

var testPNG = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13}

func TestCaptchaHostGuard(t *testing.T) {
	allowed := []string{
		"https://mooc1.chaoxing.com/mooc-ans/knowledge/cards?x=1",
		"https://stat2-ans.chaoxing.com/stat2/task/s/progress/detail",
		"http://chaoxing.com/x",
	}
	for _, u := range allowed {
		if originOf(u) == "" {
			t.Fatalf("%s should be allowed", u)
		}
	}
	rejected := []string{
		"http://127.0.0.1:8090/",
		"http://evil.chaoxing.com.evil.test/",
		"https://chaoxing.com@evil.test/",
		"https://evil.test/?chaoxing.com",
		"",
	}
	for _, u := range rejected {
		if got := originOf(u); got != "" {
			t.Fatalf("%s should be rejected, got %q", u, got)
		}
	}
	if _, err := normalizeHost("169.254.169.254"); err == nil {
		t.Fatal("metadata IP must be rejected")
	}
}

func TestChallengeMessage(t *testing.T) {
	msg := challengeMessage([]byte(challengePage))
	if !strings.Contains(msg, "【9010】操作异常，请输入图片中的验证码") {
		t.Fatalf("message = %q", msg)
	}
}

func TestCaptchaImageAndSolve(t *testing.T) {
	var gotucode string
	var posts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case captchaImagePath:
			if r.Method != http.MethodGet {
				t.Errorf("image method = %s", r.Method)
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(testPNG)
		case captchaVerifyPath:
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}
			posts++
			gotucode = r.PostForm.Get("ucode")
			if gotucode == "aB12" {
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, `<html><body>验证成功</body></html>`)
				return
			}
			w.Header().Set("Content-Type", "text/html;charset=utf-8")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, challengePage)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	old := captchaHostAllowed
	captchaHostAllowed = func(string) bool { return true }
	t.Cleanup(func() { captchaHostAllowed = old })

	c := New("", "")
	host := srv.URL
	if !c.HasCaptcha(host) {
		// no challenge yet
		if _, _, err := c.CaptchaImage(host); err == nil {
			t.Fatal("image without challenge should fail")
		}
	}

	c.noteAntiBot(host+"/mooc-ans/knowledge/cards", []byte(challengePage))
	caps := c.Captchas()
	if len(caps) != 1 || caps[0].Host != host {
		t.Fatalf("captchas = %#v", caps)
	}
	if !strings.Contains(caps[0].Message, "【9010】") {
		t.Fatalf("message = %q", caps[0].Message)
	}

	png, ct, err := c.CaptchaImage(host)
	if err != nil {
		t.Fatalf("CaptchaImage: %v", err)
	}
	if ct != "image/png" || len(png) != len(testPNG) {
		t.Fatalf("image = %q %d bytes", ct, len(png))
	}

	// Wrong length is rejected locally.
	if err := c.SolveCaptcha(host, "ab"); !errors.Is(err, ErrCaptchaWrong) {
		t.Fatalf("short code err = %v", err)
	}
	if posts != 0 {
		t.Fatalf("short code must not reach the server, posts = %d", posts)
	}

	// Wrong answer keeps the challenge and increments attempts.
	err = c.SolveCaptcha(host, "zzzz")
	if !errors.Is(err, ErrCaptchaWrong) {
		t.Fatalf("wrong code err = %v", err)
	}
	caps = c.Captchas()
	if len(caps) != 1 || caps[0].Attempts != 1 || caps[0].LastErr == "" {
		t.Fatalf("after wrong answer: %#v", caps)
	}

	// Right answer clears it.
	if err := c.SolveCaptcha(host, "aB12"); err != nil {
		t.Fatalf("solve: %v", err)
	}
	if gotucode != "aB12" {
		t.Fatalf("server saw ucode %q", gotucode)
	}
	if len(c.Captchas()) != 0 {
		t.Fatal("challenge should be cleared after a correct answer")
	}
}

func TestCaptchaImageRejectsNonImage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>nope</html>")
	}))
	defer srv.Close()
	old := captchaHostAllowed
	captchaHostAllowed = func(string) bool { return true }
	t.Cleanup(func() { captchaHostAllowed = old })

	c := New("", "")
	c.noteAntiBot(srv.URL+"/x", []byte(challengePage))
	if _, _, err := c.CaptchaImage(srv.URL); err == nil {
		t.Fatal("non-image response must fail")
	}
}

func TestCaptchaClearedOnRelogin(t *testing.T) {
	raw, err := os.ReadFile("../accounts.json")
	if err != nil {
		t.Skip("no accounts.json")
	}
	_ = raw
	c := New("", "")
	c.noteAntiBot("https://mooc1.chaoxing.com/x", []byte(challengePage))
	if len(c.Captchas()) != 1 {
		t.Fatal("setup")
	}
	c.resetSession()
	if len(c.Captchas()) != 0 {
		t.Fatal("resetSession should drop pending challenges")
	}
}

// A challenge must disappear as soon as the host serves real data again, and
// must survive the captcha-related requests themselves (image/verify POST).
func TestCaptchaAutoClearsOnRecovery(t *testing.T) {
	old := captchaHostAllowed
	captchaHostAllowed = func(string) bool { return true }
	t.Cleanup(func() { captchaHostAllowed = old })

	c := New("", "")
	host := "https://mooc1.chaoxing.com"
	c.noteAntiBot(host+"/mooc-ans/knowledge/cards", []byte(challengePage))
	if !c.HasCaptcha(host) {
		t.Fatal("challenge should be recorded")
	}

	// The captcha image itself must not clear it.
	c.noteUpstreamOK(host+captchaImagePath+"?t=1", 200, testPNG)
	if !c.HasCaptcha(host) {
		t.Fatal("image request must not clear the challenge")
	}
	// Nor may another challenge page.
	c.noteUpstreamOK(host+"/mooc-ans/knowledge/cards", 202, []byte(challengePage))
	if !c.HasCaptcha(host) {
		t.Fatal("challenge page must not clear the challenge")
	}
	// Real data does.
	c.noteUpstreamOK(host+"/mooc-ans/knowledge/cards", 200, []byte(`<html>mArg = {"attachments":[]}</html>`))
	if c.HasCaptcha(host) {
		t.Fatal("recovered host should clear the challenge")
	}
}

func TestVisibleTextCountsRunes(t *testing.T) {
	// 80 Chinese runes are 240 bytes: the old byte-length check then sliced
	// the rune slice at 120 and panicked on every short Chinese challenge page.
	short := []byte("<p>" + strings.Repeat("超", 80) + "</p>")
	if got := visibleText(short); got != strings.Repeat("超", 80) {
		t.Fatalf("short text = %q", got)
	}
	long := []byte("<p>" + strings.Repeat("星", 130) + "</p>")
	got := visibleText(long)
	if !strings.HasSuffix(got, "…") || len([]rune(got)) != 121 {
		t.Fatalf("long text length = %d", len([]rune(got)))
	}
}
