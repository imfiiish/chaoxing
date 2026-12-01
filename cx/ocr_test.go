package cx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeOCRScript stands in for the python helper: it ignores stdin/args and
// prints whatever the test put in stdout.
func fakeOCRScript(t *testing.T, stdout string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake_ocr.sh")
	body := "#!/bin/sh\ncat >/dev/null 2>&1\nprintf '%s'\n"
	if err := os.WriteFile(path, []byte(strings.Replace(body, "%s", stdout, 1)), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCaptchaOCRRecognize(t *testing.T) {
	script := fakeOCRScript(t, `{"code":"aB12"}`)
	ocr := &CaptchaOCR{Python: script, Script: "ignored", Timeout: 5 * time.Second}
	code, err := ocr.Recognize(context.Background(), []byte("png"))
	if err != nil || code != "aB12" {
		t.Fatalf("Recognize = %q, %v", code, err)
	}

	script = fakeOCRScript(t, `{"code":"too-long"}`)
	ocr = &CaptchaOCR{Python: script, Script: "ignored", Timeout: 5 * time.Second}
	if _, err := ocr.Recognize(context.Background(), []byte("png")); err == nil {
		t.Fatal("non 4 character result must be rejected")
	}

	script = fakeOCRScript(t, `{"error":"未安装 ddddocr"}`)
	ocr = &CaptchaOCR{Python: script, Script: "ignored", Timeout: 5 * time.Second}
	if _, err := ocr.Recognize(context.Background(), []byte("png")); err == nil ||
		!strings.Contains(err.Error(), "ddddocr") {
		t.Fatalf("helper error = %v", err)
	}
}

type fakeRecognizer struct {
	codes []string
	seen  int
}

func (f *fakeRecognizer) Recognize(context.Context, []byte) (string, error) {
	if f.seen >= len(f.codes) {
		return "", errors.New("没更多答案了")
	}
	code := f.codes[f.seen]
	f.seen++
	return code, nil
}

func TestSolveCaptchaAutoRetriesWrongAnswer(t *testing.T) {
	var posts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case captchaImagePath:
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(testPNG)
		case captchaVerifyPath:
			if err := r.ParseForm(); err != nil {
				t.Errorf("parse form: %v", err)
			}
			posts++
			if r.PostForm.Get("ucode") == "aB12" {
				_, _ = io.WriteString(w, `<html><body>验证成功</body></html>`)
				return
			}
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
	c.noteAntiBot(srv.URL+"/mooc-ans/knowledge/cards", []byte(challengePage))

	rec := &fakeRecognizer{codes: []string{"zzzz", "aB12"}}
	code, err := c.SolveCaptchaAuto(context.Background(), srv.URL, 3, rec)
	if err != nil || code != "aB12" {
		t.Fatalf("SolveCaptchaAuto = %q, %v", code, err)
	}
	if posts != 2 || rec.seen != 2 {
		t.Fatalf("posts = %d, recognitions = %d", posts, rec.seen)
	}
	if c.HasCaptcha(srv.URL) {
		t.Fatal("challenge should be cleared after a correct answer")
	}
}
