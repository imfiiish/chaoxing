package cx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func useTestEndpoints(t *testing.T, page, login, user string) {
	t.Helper()
	oldPage, oldLogin, oldUser := smsLoginPage, smsLoginURL, userLoginURL
	smsLoginPage, smsLoginURL, userLoginURL = page, login, user
	t.Cleanup(func() {
		smsLoginPage, smsLoginURL, userLoginURL = oldPage, oldLogin, oldUser
	})
}

func TestLoginWithSMSCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			if got := r.URL.Query().Get("loginType"); got != "2" {
				t.Errorf("loginType = %q", got)
			}
			http.SetCookie(w, &http.Cookie{Name: "route", Value: "abc", Path: "/"})
			_, _ = w.Write([]byte("login page"))
		case "/fanyaloginbycode":
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
				http.Error(w, "bad form", http.StatusBadRequest)
				return
			}
			if got := r.PostForm.Get("uname"); got != "13800000000" {
				t.Errorf("uname = %q", got)
			}
			if got := r.PostForm.Get("countrycode"); got != "86" {
				t.Errorf("countrycode = %q", got)
			}
			if got := r.PostForm.Get("fid"); got != "-1" {
				t.Errorf("fid = %q", got)
			}
			// The code must be AES-encrypted, not sent as plain text.
			if got := r.PostForm.Get("verCode"); got == "" || got == "123456" {
				t.Errorf("verCode = %q", got)
			}
			http.SetCookie(w, &http.Cookie{Name: "_uid", Value: "42", Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "_d", Value: "token", Path: "/"})
			_, _ = w.Write([]byte(`{"status":true,"url":"https%3A%2F%2Fi.chaoxing.com"}`))
		case "/userLogin4Uname.do":
			if _, err := r.Cookie("_uid"); err != nil {
				t.Errorf("user info request has no session cookie: %v", err)
			}
			_, _ = w.Write([]byte(`{"msg":{"puid":"42","name":"谢承晔","uname":"42","phone":"13800000000","schoolname":"测试大学","fid":"1"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	useTestEndpoints(t, srv.URL+"/login?loginType=2", srv.URL+"/fanyaloginbycode", srv.URL+"/userLogin4Uname.do")
	oldURLs := sessionCookieURLs
	sessionCookieURLs = []string{srv.URL + "/"}
	t.Cleanup(func() { sessionCookieURLs = oldURLs })

	c := New("", "")
	me, err := c.LoginWithSMSCode("13800000000", "123456", "")
	if err != nil {
		t.Fatal(err)
	}
	if me.Name != "谢承晔" || me.Phone != "13800000000" {
		t.Fatalf("me = %+v", me)
	}
	if cached, ok := c.CachedMe(); !ok || cached.UID != "42" {
		t.Fatalf("cached me = %+v, %v", cached, ok)
	}
	if !c.HasCookies() {
		t.Fatal("SMS session should be available as cookie auth")
	}

	header, err := c.ExportCookieHeader()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"route=abc", "_uid=42", "_d=token"} {
		if !strings.Contains(header, want) {
			t.Fatalf("exported header %q missing %q", header, want)
		}
	}
}

func TestLoginWithSMSCodeRejectsWrongCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			_, _ = w.Write([]byte("login page"))
			return
		}
		_, _ = w.Write([]byte(`{"status":false,"msg2":"验证码错误"}`))
	}))
	defer srv.Close()

	useTestEndpoints(t, srv.URL+"/login", srv.URL+"/fanyaloginbycode", srv.URL+"/userLogin4Uname.do")
	c := New("", "")
	_, err := c.LoginWithSMSCode("13800000000", "000000", "86")
	if err == nil || !strings.Contains(err.Error(), "验证码错误") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoginWithSMSCodeRejectsTwoFactor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			_, _ = w.Write([]byte("login page"))
			return
		}
		_, _ = w.Write([]byte(`{"status":true,"containTwoFactorLogin":true}`))
	}))
	defer srv.Close()

	useTestEndpoints(t, srv.URL+"/login", srv.URL+"/fanyaloginbycode", srv.URL+"/userLogin4Uname.do")
	c := New("", "")
	_, err := c.LoginWithSMSCode("13800000000", "123456", "86")
	if err == nil || !strings.Contains(err.Error(), "二次验证") {
		t.Fatalf("err = %v", err)
	}
}
