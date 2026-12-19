// Package cx is a small client for the Chaoxing / Xuexitong web APIs.
//
// It implements the read endpoints used by the dashboard and the video
// heartbeat endpoint used by the automatic "watch video" jobs.
package cx

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	stdhtml "html"
)

const (
	passport  = "https://passport2.chaoxing.com"
	loginPage = passport + "/login?fid=&newversion=true&refer=https%3A%2F%2Fwww.chaoxing.com%2F"

	moocAPI      = "https://mooc1-api.chaoxing.com"
	mooc1        = "https://mooc1.chaoxing.com"
	mooc2ans     = "https://mooc2-ans.chaoxing.com"
	stat         = "https://stat2-ans.chaoxing.com"
	statAPI      = stat + "/stat2"
	videoRef     = mooc1 + "/ananas/modules/video/index.html?v=2026-1113-2201"
	audioRef     = mooc1 + "/ananas/modules/audio/index.html"
	pdfRef       = mooc1 + "/ananas/modules/pdf/index.html"
	hyperlinkRef = mooc1 + "/ananas/modules/zt/hyperlink/index-pc.html?v=2026-1125-2028"
	readRef      = mooc1 + "/ananas/modules/read/indexV2.html?v=2026-0227-1121"
	zhibo        = "https://zhibo.chaoxing.com"

	userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

var aesKey = []byte("u2oh6Vu^HWe4_AES")

// Endpoints of the phone/SMS-code login. They are variables so tests can point
// them at an httptest server; production always talks to passport2/sso.
var (
	smsLoginPage = passport + "/login?loginType=2&newversion=true&fid=-1&refer=https%3A%2F%2Fwww.chaoxing.com%2F"
	smsLoginURL  = passport + "/fanyaloginbycode"
	userLoginURL = "https://sso.chaoxing.com/apis/login/userLogin4Uname.do"
)

// ErrAuth means the user has to log in again.
var ErrAuth = errors.New("需要重新登录")

// ErrChapterLocked means the chapter is gated behind a previous task/quiz.
var ErrChapterLocked = errors.New("章节未开放")

// ErrAntiBot means Chaoxing answered a JSON API with an HTML challenge page
// instead of data, i.e. the session/IP got rate limited ("提示页面").
var ErrAntiBot = errors.New("超星暂时限制了这个接口（风控验证）")

// HTTPError is returned for non-2xx responses.
type HTTPError struct {
	Code int
	URL  string
	// Reason is the explanation Chaoxing itself sent (anti-spider JSON or the
	// antispiderShowMsg redirect). It is empty when the response had none.
	Reason string
}

func (e *HTTPError) Error() string {
	if e.Reason != "" {
		if e.Code == http.StatusForbidden {
			return fmt.Sprintf("超星返回 403：%s", e.Reason)
		}
		return fmt.Sprintf("超星返回 HTTP %d: %s（%s）", e.Code, e.URL, e.Reason)
	}
	if e.Code == http.StatusForbidden {
		return "超星返回 403：课程可能已结束、章节未开放、无权限或会话异常"
	}
	return fmt.Sprintf("超星返回 HTTP %d: %s", e.Code, e.URL)
}

// newHTTPError adds the upstream explanation when the failed response has
// one. A 403 from Chaoxing is usually anti-spider, not "course ended", and the
// reason should say so (e.g. 9020 访问异常 / antispiderShowMsg).
func newHTTPError(resp *http.Response, u string, body []byte) *HTTPError {
	return &HTTPError{Code: resp.StatusCode, URL: u, Reason: upstreamReason(resp, body)}
}

func upstreamReason(resp *http.Response, body []byte) string {
	var payload struct {
		ErrorDescription string `json:"error_description"`
		Msg              string `json:"msg"`
		Error            string `json:"error"`
	}
	if len(body) > 0 && body[0] == '{' && json.Unmarshal(body, &payload) == nil {
		for _, s := range []string{payload.ErrorDescription, payload.Msg} {
			if s = strings.TrimSpace(s); s != "" {
				return clipReason(s)
			}
		}
	}
	if resp != nil && resp.Request != nil && resp.Request.URL != nil {
		q := resp.Request.URL.Query()
		if raw := q.Get("msg"); raw != "" {
			// antispiderShowMsg uses Z as an URL-escape marker: ZE6Z88... is
			// %E6%88... and decodes to the Chinese explanation.
			decoded := strings.ReplaceAll(raw, "Z", "%")
			if s, err := url.QueryUnescape(decoded); err == nil && s != "" {
				return clipReason(s)
			}
		}
	}
	if len(body) > 0 {
		if title := htmlTitleRe.FindSubmatch(body); len(title) > 1 {
			s := strings.Join(strings.Fields(stdhtml.UnescapeString(string(title[1]))), " ")
			if s != "" && s != "提示页面" {
				return clipReason(s)
			}
		}
	}
	return ""
}

func clipReason(s string) string {
	if runes := []rune(strings.TrimSpace(s)); len(runes) > 160 {
		return string(runes[:160]) + "…"
	}
	return strings.TrimSpace(s)
}

type Client struct {
	Phone    string
	Password string

	http *http.Client

	mu        sync.Mutex
	sessionMu sync.RWMutex
	me        *Me
	loggedAt  time.Time
	logout    bool

	tasksMu    sync.Mutex
	tasksCache map[string]taskCacheEntry

	examMu            sync.Mutex
	examSessions      map[string]*ExamSession
	identityMu        sync.Mutex
	examIdentityCache *examIdentityCacheEntry

	// Cookie login (see cookie.go). cookies is the pasted header, kept in a
	// separate lock because resetSession can be called while mu is held.
	cookiesMu    sync.Mutex
	cookies      []*http.Cookie
	cookieHeader string

	// Pending anti-bot challenges, keyed by the host that issued them. They
	// carry the captcha image the user has to solve before the session works
	// again (see captcha.go).
	captchaMu sync.Mutex
	captcha   map[string]*CaptchaChallenge

	cache *ttlCache

	warmMu   sync.Mutex
	lastWarm time.Time
	requests atomic.Int64
}

// taskCacheEntry keeps the last chapter/task list of one course so the UI
// survives Chaoxing's rate limiting and repeated course opens.
type taskCacheEntry struct {
	at       time.Time
	chapters []ChapterTasks
	page     *TaskPointPage
}

const (
	taskCacheTTL   = 20 * time.Second
	taskCacheStale = 15 * time.Minute
)

type examIdentityCacheEntry struct {
	cid string
	sc  string
	at  time.Time
}

type Me struct {
	UID       string `json:"uid"`
	Name      string `json:"name"`
	StudentNo string `json:"studentNo"`
	Phone     string `json:"phone"`
	School    string `json:"school"`
	FID       string `json:"fid"`
	Avatar    string `json:"avatar"`
}

type Course struct {
	Name         string `json:"name"`
	CourseName   string `json:"courseName"`
	CourseID     int64  `json:"courseId"`
	ClazzID      int64  `json:"clazzId"`
	Cpi          int64  `json:"cpi"`
	Teacher      string `json:"teacher"`
	StudentCount any    `json:"studentCount"`
	Image        string `json:"image"`
	BeginDate    any    `json:"beginDate"`
	EndDate      any    `json:"endDate"`
	State        int    `json:"state"`
	RoleType     any    `json:"roleType"`
	BelongSchool any    `json:"belongSchool"`

	// Filled by StuJobInfo for in-progress courses.
	JobCount       int     `json:"jobCount"`
	JobFinishCount int     `json:"jobFinishCount"`
	JobRate        float64 `json:"jobRate"`
}

// sharedTransport is reused by every account. Chaoxing serves plain HTTP/1.1,
// so the default pool limit (2 idle connections per host) would force a fresh
// TCP+TLS handshake for most of the 3-8 concurrent requests a watch job makes.
var sharedTransport = &http.Transport{
	Proxy: http.ProxyFromEnvironment,
	DialContext: (&net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          256,
	MaxIdleConnsPerHost:   32,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
}

func newHTTPClient(bootstrap []*http.Cookie) *http.Client {
	return &http.Client{Jar: newCookieStore(bootstrap), Transport: sharedTransport, Timeout: 40 * time.Second}
}

func New(phone, password string) *Client {
	return &Client{
		Phone:    phone,
		Password: password,
		http:     newHTTPClient(nil),
		cache:    newTTLCache(),
	}
}

func (c *Client) httpClient() *http.Client {
	c.sessionMu.RLock()
	defer c.sessionMu.RUnlock()
	return c.http
}

func (c *Client) resetSession() {
	c.sessionMu.Lock()
	c.http = newHTTPClient(c.bootstrapCookies())
	c.sessionMu.Unlock()
	// A fresh cookie jar means a fresh anti-bot state: old challenges cannot
	// be answered any more.
	c.ClearCaptchas()
	c.examMu.Lock()
	c.examSessions = nil
	c.examMu.Unlock()
	c.identityMu.Lock()
	c.examIdentityCache = nil
	c.identityMu.Unlock()
	if c.cache != nil {
		c.cache.invalidate("")
	}
}

func (c *Client) HasCredentials() bool { return c.Phone != "" && c.Password != "" }

func (c *Client) HTTP() *http.Client { return c.httpClient() }

// Requests returns how many upstream HTTP requests this account has made.
// It is shown in the dashboard summary so the drawer's request cost can be
// compared live against other implementations.
func (c *Client) Requests() int64 { return c.requests.Load() }

// ---------------------------------------------------------------- encryption

func aesEncrypt(msg string) (string, error) {
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return "", err
	}
	padLen := aes.BlockSize - len(msg)%aes.BlockSize
	data := make([]byte, len(msg)+padLen)
	copy(data, msg)
	for i := len(msg); i < len(data); i++ {
		data[i] = byte(padLen)
	}
	out := make([]byte, len(data))
	cipher.NewCBCEncrypter(block, aesKey).CryptBlocks(out, data)
	return base64.StdEncoding.EncodeToString(out), nil
}

// ---------------------------------------------------------------------- login

func (c *Client) Login(force bool) (*Me, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.logout && !force {
		return nil, ErrAuth
	}
	if c.me != nil && time.Since(c.loggedAt) < 10*time.Minute {
		return c.me, nil
	}
	if !c.HasCredentials() {
		if !c.HasCookies() {
			return nil, errors.New("请输入账号和密码，或粘贴浏览器 Cookie")
		}
		// Cookie session: the jar already carries the pasted header. Do not
		// reset it here, so cookies refreshed by the server survive the retry.
		me, err := c.loadMe()
		if err != nil {
			return nil, cookieSessionError(err)
		}
		c.me = me
		c.loggedAt = time.Now()
		return me, nil
	}
	c.resetSession()

	if _, _, err := c.raw(http.MethodGet, loginPage, nil, nil, ""); err != nil {
		return nil, err
	}
	uname, err := aesEncrypt(c.Phone)
	if err != nil {
		return nil, err
	}
	passwd, err := aesEncrypt(c.Password)
	if err != nil {
		return nil, err
	}
	form := url.Values{
		"fid":               {"-1"},
		"uname":             {uname},
		"password":          {passwd},
		"refer":             {"https%3A%2F%2Fwww.chaoxing.com%2F"},
		"t":                 {"true"},
		"forbidotherlogin":  {"0"},
		"validate":          {""},
		"doubleFactorLogin": {"0"},
		"independentId":     {"0"},
		"independentNameId": {"0"},
	}
	resp, body, err := c.raw(http.MethodPost, passport+"/fanyalogin", nil, form, loginPage)
	if err != nil {
		return nil, err
	}
	_ = resp
	var payload struct {
		Status any    `json:"status"`
		Msg    string `json:"msg"`
		Msg2   string `json:"msg2"`
	}
	if err := DecodeJSON(body, &payload); err != nil {
		return nil, fmt.Errorf("登录接口返回异常: %.200s", string(body))
	}
	if !boolOf(payload.Status) {
		msg := payload.Msg2
		if msg == "" {
			msg = payload.Msg
		}
		if msg == "" {
			msg = "登录失败，请检查账号密码"
		}
		return nil, errors.New(msg)
	}
	me, err := c.loadMe()
	if err != nil {
		return nil, err
	}
	c.me = me
	c.loggedAt = time.Now()
	return me, nil
}

// LoginWithSMSCode logs in with a phone number and the SMS code Chaoxing sent
// after the user passed its captcha on the official login page. The code is
// one-time: callers that need a durable session should persist
// ExportCookieHeader and use it as cookie auth.
func (c *Client) LoginWithSMSCode(phone, code, countryCode string) (*Me, error) {
	phone = strings.TrimSpace(phone)
	code = strings.TrimSpace(code)
	countryCode = strings.TrimSpace(countryCode)
	if phone == "" {
		return nil, errors.New("请输入手机号")
	}
	if code == "" {
		return nil, errors.New("请输入短信验证码")
	}
	if countryCode == "" {
		countryCode = "86"
	}
	encoded, err := aesEncrypt(code)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.logout = false
	c.me = nil
	c.loggedAt = time.Time{}
	c.resetSession()

	// The SMS page installs the passport session cookies the code POST needs.
	if _, _, err := c.raw(http.MethodGet, smsLoginPage, nil, nil, ""); err != nil {
		return nil, err
	}
	form := url.Values{
		"fid":               {"-1"},
		"uname":             {phone},
		"verCode":           {encoded},
		"refer":             {"https%3A%2F%2Fwww.chaoxing.com%2F"},
		"doubleFactorLogin": {"0"},
		"independentNameId": {"0"},
		"countrycode":       {countryCode},
	}
	resp, body, err := c.raw(http.MethodPost, smsLoginURL, nil, form, smsLoginPage)
	if err != nil {
		return nil, err
	}
	if resp != nil && (resp.StatusCode < 200 || resp.StatusCode >= 300) {
		return nil, newHTTPError(resp, smsLoginURL, body)
	}
	var payload struct {
		Status                any    `json:"status"`
		Msg                   string `json:"msg"`
		Msg2                  string `json:"msg2"`
		ContainTwoFactorLogin any    `json:"containTwoFactorLogin"`
	}
	if err := DecodeJSON(body, &payload); err != nil {
		return nil, fmt.Errorf("验证码登录接口返回异常: %.200s", string(body))
	}
	if boolOf(payload.ContainTwoFactorLogin) {
		return nil, errors.New("该账号启用了二次验证，请改用浏览器 Cookie 登录")
	}
	if !boolOf(payload.Status) {
		msg := payload.Msg2
		if msg == "" {
			msg = payload.Msg
		}
		if msg == "" {
			msg = "验证码登录失败，请检查手机号和验证码"
		}
		return nil, errors.New(msg)
	}
	me, err := c.loadMe()
	if err != nil {
		return nil, err
	}
	c.Phone = phone
	c.Password = ""
	c.me = me
	c.loggedAt = time.Now()
	// The code cannot be reused, so make the resulting session available as
	// cookie auth too. Callers that persist it can use ExportCookieHeader.
	if header, herr := c.ExportCookieHeader(); herr == nil {
		if cookies, perr := parseCookieHeader(header); perr == nil {
			c.cookiesMu.Lock()
			c.cookies = cookies
			c.cookieHeader = cookieHeaderOf(cookies)
			c.cookiesMu.Unlock()
		}
	}
	return me, nil
}

func (c *Client) loadMe() (*Me, error) {
	_, body, err := c.rawWith(http.MethodGet, userLoginURL, nil, nil, "", true)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Msg map[string]any `json:"msg"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Msg == nil {
		return nil, errors.New("无法获取用户信息，登录可能已失效")
	}
	m := payload.Msg
	return &Me{
		UID:       firstStr(m, "puid", "uid"),
		Name:      firstStr(m, "name", "nick", "uname"),
		StudentNo: firstStr(m, "uname"),
		Phone:     firstStr(m, "phone"),
		School:    firstStr(m, "schoolname"),
		FID:       firstStr(m, "fid"),
		Avatar:    firstStr(m, "pic"),
	}, nil
}

func (c *Client) Me() (*Me, error) {
	if err := c.ensureLogin(); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.me, nil
}

// CachedMe returns the last known user without touching the network. It is
// used by the admin dashboard to show login state without re-authenticating
// every account on every poll.
func (c *Client) CachedMe() (*Me, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.logout || c.me == nil {
		return nil, false
	}
	return c.me, true
}

func (c *Client) Logout() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.logout = true
	c.resetSession()
	c.me = nil
	c.loggedAt = time.Time{}
}

func (c *Client) ensureLogin() error {
	c.mu.Lock()
	ok := c.me != nil && time.Since(c.loggedAt) < 10*time.Minute
	loggedOut := c.logout
	c.mu.Unlock()
	if loggedOut {
		return ErrAuth
	}
	if ok {
		return nil
	}
	_, err := c.Login(false)
	return err
}

// Relogin forces a fresh login (also clears a previous logout).
func (c *Client) Relogin() (*Me, error) {
	c.mu.Lock()
	c.logout = false
	c.me = nil
	c.loggedAt = time.Time{}
	c.mu.Unlock()
	return c.Login(true)
}

// ------------------------------------------------------------------ requests

func (c *Client) raw(method, u string, params, form url.Values, referer string) (*http.Response, []byte, error) {
	return c.rawWith(method, u, params, form, referer, form != nil)
}

// rawWith lets callers mark a GET as an AJAX request. Chaoxing's pages use
// jQuery, which sends X-Requested-With and a JSON Accept on every $.ajax call
// (including GETs). Page navigations such as study-data/index do not.
func (c *Client) rawWith(method, u string, params, form url.Values, referer string, ajax bool) (*http.Response, []byte, error) {
	if params != nil {
		u += "?" + params.Encode()
	}
	var bodyReader io.Reader
	if form != nil {
		bodyReader = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, u, bodyReader)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	if ajax {
		req.Header.Set("Accept", "application/json, text/javascript, */*; q=0.01")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		if parsed, perr := url.Parse(u); perr == nil && parsed.Host != "" {
			req.Header.Set("Origin", parsed.Scheme+"://"+parsed.Host)
		}
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	c.requests.Add(1)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp, nil, err
	}
	c.noteUpstreamOK(u, resp.StatusCode, data)
	return resp, data, nil
}

var timeoutHints = []string{
	"无权限的操作", "请重新登录", "长时间没有操作", "请先登录", "not login", "未登录",
}

// get performs a request after making sure we are logged in and retries once
// when the session has expired.
func (c *Client) get(u string, params url.Values, referer string) (*http.Response, []byte, error) {
	return c.requestWith(http.MethodGet, u, params, nil, referer, true, false)
}

// getAJAX is get with the headers a jQuery $.ajax GET would send.
func (c *Client) getAJAX(u string, params url.Values, referer string) (*http.Response, []byte, error) {
	return c.requestWith(http.MethodGet, u, params, nil, referer, true, true)
}

func (c *Client) post(u string, params, form url.Values, referer string) (*http.Response, []byte, error) {
	return c.requestWith(http.MethodPost, u, params, form, referer, true, true)
}

func (c *Client) requestWith(method, u string, params, form url.Values, referer string, retry, ajax bool) (*http.Response, []byte, error) {
	if err := c.ensureLogin(); err != nil {
		return nil, nil, err
	}
	resp, body, err := c.rawWith(method, u, params, form, referer, ajax)
	if err != nil {
		return nil, nil, err
	}
	if retry {
		s := string(body)
		for _, h := range timeoutHints {
			if strings.Contains(s, h) {
				c.mu.Lock()
				c.me = nil
				c.mu.Unlock()
				if _, lerr := c.Login(false); lerr != nil {
					return nil, nil, lerr
				}
				return c.requestWith(method, u, params, form, referer, false, ajax)
			}
		}
	}
	return resp, body, nil
}

func (c *Client) getJSON(u string, params url.Values, referer string, out any) error {
	backoff := [...]time.Duration{0, 2 * time.Second, 6 * time.Second}
	var lastErr error
	for attempt := 0; attempt < len(backoff); attempt++ {
		if backoff[attempt] > 0 {
			time.Sleep(backoff[attempt])
		}
		resp, body, err := c.getAJAX(u, params, referer)
		if err != nil {
			return err
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return newHTTPError(resp, u, body)
		}
		if looksLikeHTML(body) {
			lastErr = c.antiBotError(u, body)
			continue
		}
		zeroValue(out)
		if err := DecodeJSON(body, out); err != nil {
			return fmt.Errorf("%s 返回非 JSON: %v; %.200s", u, err, string(body))
		}
		return nil
	}
	return lastErr
}

// getJSONOnce performs a single JSON request without the HTML-challenge retry
// loop. Dashboard tabs fetch many endpoints in parallel; retrying every one of
// them would multiply the request burst that caused the challenge in the first
// place. Errors are surfaced to the caller (the UI shows them inline).
func (c *Client) getJSONOnce(u string, params url.Values, referer string, out any) error {
	resp, body, err := c.getAJAX(u, params, referer)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return newHTTPError(resp, u, body)
	}
	if looksLikeHTML(body) {
		return c.antiBotError(u, body)
	}
	zeroValue(out)
	if err := DecodeJSON(body, out); err != nil {
		return fmt.Errorf("%s 返回非 JSON: %v; %.200s", u, err, string(body))
	}
	return nil
}

func looksLikeHTML(data []byte) bool {
	s := strings.TrimPrefix(strings.TrimSpace(string(data)), "\ufeff")
	if s == "" {
		return false
	}
	if s[0] == '<' {
		return true
	}
	lower := strings.ToLower(s[:min(len(s), 32)])
	return strings.HasPrefix(lower, "<!doctype") || strings.HasPrefix(lower, "<html")
}

var htmlTitleRe = regexp.MustCompile(`(?is)<title>(.*?)</title>`)

// antiBotMarkers are the strings Chaoxing's interstitial challenge page
// (antispiderShowVerify.ac, <title>提示页面</title>) contains. The page is
// HTTP 202 HTML, so any parser that expects JSON or an `mArg = {...}` block
// silently sees "nothing" unless it is checked for explicitly.
var antiBotMarkers = []string{
	"antispider",
	"提示页面",
	"请输入图片中的验证码",
	"【9010】",
	"【9011】",
}

// isAntiBotPage reports whether body is the anti-bot challenge page instead of
// real data. Plain HTML study pages must not match, so the markers stay
// specific.
func isAntiBotPage(body []byte) bool {
	s := string(body)
	for _, m := range antiBotMarkers {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

func htmlResponseError(u string, body []byte) error {
	hint := ""
	if m := htmlTitleRe.FindSubmatch(body); len(m) > 1 {
		hint = strings.Join(strings.Fields(stdhtml.UnescapeString(string(m[1]))), " ")
	}
	if hint == "" {
		hint = "HTML 页面"
	}
	if extra := strings.TrimSpace(visibleText(body)); extra != "" {
		if strings.Contains(extra, hint) {
			hint = extra
		} else {
			hint += "（" + extra + "）"
		}
	}
	return fmt.Errorf("%w: %s 返回 HTML 页面（可能触发风控或需要验证）: %s；等 1-2 分钟再试通常就恢复了", ErrAntiBot, u, hint)
}

var (
	stripBlocksRe = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	stripTagsRe   = regexp.MustCompile(`<[^>]+>`)
)

// visibleText keeps the human readable part of a challenge page so the error
// message can quote what Chaoxing actually said (e.g. 【9010】操作异常，请输入图片中的验证码).
func visibleText(body []byte) string {
	s := stripBlocksRe.ReplaceAllString(string(body), " ")
	s = stripTagsRe.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(stdhtml.UnescapeString(s)), " ")
	// Count runes, not bytes: a short Chinese sentence can exceed 120 bytes
	// but have far fewer than 120 runes, and slicing it would panic.
	if runes := []rune(s); len(runes) > 120 {
		s = string(runes[:120]) + "…"
	}
	return s
}

func zeroValue(out any) {
	if out == nil {
		return
	}
	v := reflect.ValueOf(out)
	if v.Kind() == reflect.Ptr && !v.IsNil() {
		v.Elem().Set(reflect.Zero(v.Elem().Type()))
	}
}

func (c *Client) postJSON(u string, params, form url.Values, referer string, out any) error {
	resp, body, err := c.post(u, params, form, referer)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return newHTTPError(resp, u, body)
	}
	if err := DecodeJSON(body, out); err != nil {
		return fmt.Errorf("%s 返回非 JSON: %v; %.200s", u, err, string(body))
	}
	return nil
}

// ---------------------------------------------------------------- data: list

// CourseJobInfo is the task-point completion summary returned by
// mooc2-ans/mycourse/stu-job-info.
type CourseJobInfo struct {
	ClazzID        int64   `json:"clazzId"`
	JobCount       int     `json:"jobCount"`
	JobFinishCount int     `json:"jobFinishCount"`
	JobRate        float64 `json:"jobRate"`
}

// StuJobInfo fetches task-point completion for many courses in one request.
// The endpoint only covers in-progress courses; ended courses are omitted.
func (c *Client) StuJobInfo(courses []Course) (map[int64]CourseJobInfo, error) {
	seen := map[int64]bool{}
	parts := make([]string, 0, len(courses))
	for _, course := range courses {
		if course.ClazzID == 0 || course.Cpi == 0 || seen[course.ClazzID] {
			continue
		}
		seen[course.ClazzID] = true
		parts = append(parts, fmt.Sprintf("%d_%d", course.ClazzID, course.Cpi))
	}
	out := map[int64]CourseJobInfo{}
	if len(parts) == 0 {
		return out, nil
	}
	key := "jobinfo:" + strings.Join(parts, ",")
	return cacheDo(c.cache, key, 2*time.Minute, func() (map[int64]CourseJobInfo, error) {
		return c.fetchStuJobInfo(parts)
	})
}

func (c *Client) fetchStuJobInfo(parts []string) (map[int64]CourseJobInfo, error) {
	var payload struct {
		JobArray []struct {
			ClazzID        int64   `json:"clazzId"`
			JobCount       int     `json:"jobCount"`
			JobFinishCount int     `json:"jobFinishCount"`
			JobRate        float64 `json:"jobRate"`
		} `json:"jobArray"`
	}
	params := url.Values{"clazzPersonStr": {strings.Join(parts, ",")}}
	if err := c.getJSON(mooc2ans+"/mooc2-ans/mycourse/stu-job-info", params,
		"https://mooc2-ans.chaoxing.com/mooc2-ans/visit/interaction", &payload); err != nil {
		return nil, err
	}
	out := make(map[int64]CourseJobInfo, len(payload.JobArray))
	for _, j := range payload.JobArray {
		out[j.ClazzID] = CourseJobInfo{
			ClazzID:        j.ClazzID,
			JobCount:       j.JobCount,
			JobFinishCount: j.JobFinishCount,
			JobRate:        j.JobRate,
		}
	}
	return out, nil
}

func (c *Client) Courses() ([]Course, error) {
	return cacheDo(c.cache, "courses", 2*time.Minute, c.fetchCourses)
}

func (c *Client) fetchCourses() ([]Course, error) {
	var payload struct {
		ChannelList []struct {
			Content struct {
				ID           int64  `json:"id"`
				Cpi          int64  `json:"cpi"`
				Name         string `json:"name"`
				State        int    `json:"state"`
				StudentCount any    `json:"studentcount"`
				Begin        any    `json:"beginDate"`
				End          any    `json:"endDate"`
				Role         any    `json:"roletype"`
				Course       struct {
					Data []map[string]any `json:"data"`
				} `json:"course"`
			} `json:"content"`
		} `json:"channelList"`
	}
	if err := c.getJSON(moocAPI+"/mycourse/backclazzdata", nil, "https://i.chaoxing.com/base", &payload); err != nil {
		// Anti-spider sometimes locks this old JSON endpoint for one account
		// (HTTP 403 + antispiderShowMsg.ac, 9020) while the mooc2 course page
		// still works. Its HTML course list has the same ids.
		var he *HTTPError
		if errors.As(err, &he) && he.Code == http.StatusForbidden {
			if courses, ferr := c.fetchCoursesFromWeb(); ferr == nil && len(courses) > 0 {
				return courses, nil
			}
		}
		return nil, err
	}
	out := make([]Course, 0, len(payload.ChannelList))
	for _, ch := range payload.ChannelList {
		ct := ch.Content
		if ct.ID == 0 || len(ct.Course.Data) == 0 {
			continue
		}
		info := ct.Course.Data[0]
		courseID := int64Of(info["id"])
		if courseID == 0 {
			continue
		}
		out = append(out, Course{
			Name:         ct.Name,
			CourseName:   strOf(info["name"]),
			CourseID:     courseID,
			ClazzID:      ct.ID,
			Cpi:          ct.Cpi,
			Teacher:      strings.TrimSpace(strOf(info["teacherfactor"])),
			StudentCount: ct.StudentCount,
			Image:        strOf(info["imageurl"]),
			BeginDate:    ct.Begin,
			EndDate:      ct.End,
			State:        ct.State,
			RoleType:     ct.Role,
			BelongSchool: info["belongSchoolId"],
		})
	}
	return out, nil
}

// ------------------------------------------------------------- data: points

type StatContext struct {
	PEnc    string
	JobEnc  string
	OpenC   string
	Page    string
	Context string

	// Flags offered by the study-data page. The overview calls different
	// modules depending on them (see studyData.js init()).
	ShowScore            bool
	ShowSelfExam         bool
	ShowCxClass          bool
	HaveLivePlaybackTime bool
	IsDigitalTextbook    bool
	V                    int
	MixtureType          string
	ExamFinishNum        int
	ExamPublishNum       int
}

// CourseSummary is the task/resource overview shown on the course detail page.
type CourseSummary struct {
	TotalResources int    `json:"totalResources"`
	TotalTasks     int    `json:"totalTasks"`
	CompletedTasks int    `json:"completedTasks"`
	Enc            string `json:"-"`

	// "在线学习预览" on task/s/index: both are minutes, not scores.
	VideoWatchedMinutes float64 `json:"videoWatchedMinutes"` // 累计观看
	VideoTotalMinutes   float64 `json:"videoTotalMinutes"`   // 总时长（视频+音频）
	VideoOverPercent    float64 `json:"videoOverPercent"`    // 超过全班
	ReadWatchedMinutes  float64 `json:"readWatchedMinutes"`  // 累计阅读
	ReadRequiredMinutes float64 `json:"readRequiredMinutes"` // 要求时长
	ReadOverPercent     float64 `json:"readOverPercent"`     // 超过全班
}

func (c *Client) StatContext(courseID, clazzID, cpi int64) (*StatContext, error) {
	params := url.Values{
		"courseid": {i64(courseID)},
		"clazzid":  {i64(clazzID)},
		"cpi":      {i64(cpi)},
	}
	resp, body, err := c.get(stat+"/study-data/index", params, "https://i.chaoxing.com/base")
	if err != nil {
		return nil, err
	}
	page := stat + "/study-data/index?courseid=" + i64(courseID) +
		"&clazzid=" + i64(clazzID) + "&cpi=" + i64(cpi)
	// Python uses the final URL after redirects as the Referer, which is what
	// the real page does. A constructed URL can differ after a redirect.
	if resp != nil && resp.Request != nil && resp.Request.URL != nil {
		page = resp.Request.URL.String()
	}
	html := string(body)
	// The study page normally answers 200 HTML. When stat2 rate limits the
	// client it serves 202 + antispiderShowVerify.ac (title “提示页面”) for
	// this URL too, not only for the JSON endpoints. Treat that as ErrAntiBot
	// so taskPoints refreshes the token and retries instead of using empty
	// pEnc/jobEnc and then failing on progress/detail.
	if strings.Contains(page, "antispider") || isAntiBotPage(body) {
		return nil, c.antiBotError(stat+"/study-data/index", body)
	}
	if resp != nil && resp.StatusCode != http.StatusOK {
		return nil, newHTTPError(resp, stat+"/study-data/index", body)
	}
	grab := func(re *regexp.Regexp) string {
		m := re.FindStringSubmatch(html)
		if len(m) > 1 {
			return m[1]
		}
		return ""
	}
	ctx := &StatContext{
		PEnc:              grab(statPEncRe),
		JobEnc:            grab(statJobEncRe),
		OpenC:             grab(statOpenCRe),
		Context:           "/stat2",
		Page:              page,
		MixtureType:       grab(statMixTypeRe),
		IsDigitalTextbook: grab(statDigitalRe) == "1",
	}
	for _, m := range statBoolRe.FindAllStringSubmatch(html, -1) {
		switch m[1] {
		case "showScore":
			ctx.ShowScore = m[2] == "true"
		case "showSelfExam":
			ctx.ShowSelfExam = m[2] == "true"
		case "showCxClass":
			ctx.ShowCxClass = m[2] == "true"
		case "haveLivePlaybackTime":
			ctx.HaveLivePlaybackTime = m[2] == "true"
		}
	}
	if v := grab(statVRe); v != "" {
		ctx.V, _ = strconv.Atoi(v)
	}
	for _, m := range statExamRe.FindAllStringSubmatch(html, -1) {
		n, _ := strconv.Atoi(m[2])
		if m[1] == "Finish" {
			ctx.ExamFinishNum = n
		} else {
			ctx.ExamPublishNum = n
		}
	}
	if ctx.MixtureType == "" {
		ctx.MixtureType = "0"
	}
	if ctx.PEnc == "" && ctx.JobEnc == "" {
		return nil, fmt.Errorf("%w: study-data/index 没有返回 pEnc/jobEnc", ErrAntiBot)
	}
	return ctx, nil
}

// taskBarWidthPx is the pixel width of the task-point progress bar on the
// Chaoxing "learning progress" page. The progress detail API returns each
// bar's width in pixels (capped at this value), not a percentage.
const taskBarWidthPx = 565.0

// WorkScore is the quiz/assignment score block returned for chapter quizzes.
// The project only displays it; it never submits work answers.
type WorkScore struct {
	Score      float64 `json:"score"`
	Status     int     `json:"status"`
	AllowScore int     `json:"allowScore"`
}

// UnmarshalJSON tolerates number-or-string values. Some courses return
// workScore.score as "4.0" while others return 4.0, and a plain float64 field
// would reject the whole progress-detail response.
func (w *WorkScore) UnmarshalJSON(data []byte) error {
	var raw struct {
		Score      any `json:"score"`
		Status     any `json:"status"`
		AllowScore any `json:"allowScore"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	w.Score = float64Of(raw.Score)
	w.Status = int(int64Of(raw.Status))
	w.AllowScore = int(int64Of(raw.AllowScore))
	return nil
}

type VideoTask struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Status   string `json:"status"`
	Status0  *int   `json:"status0"`
	Finished bool   `json:"finished"`
	Intro    string `json:"intro"`
	// DurationSeconds is the media duration parsed from Intro (e.g.
	// "13.4分钟" -> 804). It lets the UI and bulk jobs spot finished
	// videos whose watch time is still short. Zero means unknown.
	DurationSeconds int        `json:"durationSeconds,omitempty"`
	CompleteTime    string     `json:"completeTime"`
	WatchTime       int64      `json:"watchTime"`     // milliseconds
	WatchTimeText   string     `json:"watchTimeText"` // e.g. "1.0分钟"
	Progress        float64    `json:"progress"`      // covered percentage (0-100)
	ChapterID       int64      `json:"chapterId"`
	JobID           string     `json:"jobId"`
	WorkRelationID  int64      `json:"workRelationId,omitempty"`
	WorkLibraryID   string     `json:"workLibraryId,omitempty"`
	WorkScore       *WorkScore `json:"workScore,omitempty"`
}

type ChapterTasks struct {
	ID              int64       `json:"id"`
	Label           string      `json:"label"`
	Name            string      `json:"name"`
	CombineName     string      `json:"combineName"`
	CompletePercent float64     `json:"completePercent"`
	Tasks           []VideoTask `json:"tasks"`
}

var (
	taskSummaryRe      = regexp.MustCompile(`(?s)共\s*(\d+)\s*个学习资源.*?<span>\s*(\d+)\s*</span>\s*个任务点.*?<span>\s*(\d+)\s*</span>\s*个已完成`)
	taskEncRe          = regexp.MustCompile(`id="enc"[^>]*value="([^"]*)"`)
	taskVideoWatchedRe = regexp.MustCompile(`(?s)icon-video.*?累计观看.*?<span>\s*([0-9.]+)\s*</span>\s*分钟`)
	taskVideoTotalRe   = regexp.MustCompile(`总时长\s*([0-9.]+)\s*分钟`)
	taskVideoOverRe    = regexp.MustCompile(`累计观看视频[^<]*?超过全班\s*([0-9.]+)%`)
	taskReadWatchedRe  = regexp.MustCompile(`(?s)icon-read.*?累计阅读.*?<span>\s*([0-9.]+)\s*</span>\s*分钟`)
	taskReadRequiredRe = regexp.MustCompile(`要求时长\s*([0-9.]+)\s*分钟`)
	taskReadOverRe     = regexp.MustCompile(`累计阅读[^<]*?超过全班\s*([0-9.]+)%`)
	statPEncRe         = regexp.MustCompile(`id="pEnc"[^>]*value="([^"]*)"`)
	statJobEncRe       = regexp.MustCompile(`var jobEnc = '([^']*)'`)
	statOpenCRe        = regexp.MustCompile(`var openc = '([^']*)'`)
	statBoolRe         = regexp.MustCompile(`(?m)^\s*(?:var\s+)?(showScore|showSelfExam|showCxClass|haveLivePlaybackTime)\s*=\s*(true|false)`)
	statMixTypeRe      = regexp.MustCompile(`mixtureType\s*=\s*'([^']*)'`)
	statDigitalRe      = regexp.MustCompile(`isDigitalTextbook\s*=\s*'?([^'"\s;]+)`)
	statVRe            = regexp.MustCompile(`var v\s*=\s*(\d+)`)
	statExamRe         = regexp.MustCompile(`exam(Finish|Publish)Num\s*=\s*(\d+)`)
	cardCountRe        = regexp.MustCompile(`id="cardcount"[^>]*value="(\d+)"`)
	attRTRe            = regexp.MustCompile(`-rt_(\d+(?:\.\d+)?|d)`)
)

// CourseSummary reads the task/resource totals and the course `enc` from the
// stat2 task page. It is used by the course detail header.
func (c *Client) CourseSummary(courseID, clazzID, cpi int64) (*CourseSummary, error) {
	ctx, err := c.statContextCached(courseID, clazzID, cpi)
	if err != nil {
		return nil, err
	}
	return c.taskSummaryCached(courseID, clazzID, cpi, ctx)
}

func (c *Client) taskSummaryCached(courseID, clazzID, cpi int64, ctx *StatContext) (*CourseSummary, error) {
	key := fmt.Sprintf("task-summary:%d:%d", courseID, clazzID)
	return cacheDo(c.cache, key, 5*time.Minute, func() (*CourseSummary, error) {
		return c.taskSummary(courseID, clazzID, cpi, ctx)
	})
}

func (c *Client) taskSummary(courseID, clazzID, cpi int64, ctx *StatContext) (*CourseSummary, error) {
	penc := ctx.JobEnc
	if penc == "" {
		penc = ctx.PEnc
	}
	params := url.Values{
		"courseid": {i64(courseID)},
		"cpi":      {i64(cpi)},
		"clazzid":  {i64(clazzID)},
		"ut":       {"s"},
		"pEnc":     {penc},
	}
	_, body, err := c.get(statAPI+"/task/s/index", params, ctx.Page)
	if err != nil {
		return nil, err
	}
	html := string(body)
	out := &CourseSummary{}
	if m := taskEncRe.FindStringSubmatch(html); len(m) > 1 {
		out.Enc = m[1]
	}
	if m := taskSummaryRe.FindStringSubmatch(html); len(m) > 3 {
		out.TotalResources, _ = strconv.Atoi(m[1])
		out.TotalTasks, _ = strconv.Atoi(m[2])
		out.CompletedTasks, _ = strconv.Atoi(m[3])
	}
	setFloat := func(re *regexp.Regexp, dst *float64) {
		if m := re.FindStringSubmatch(html); len(m) > 1 {
			*dst, _ = strconv.ParseFloat(m[1], 64)
		}
	}
	setFloat(taskVideoWatchedRe, &out.VideoWatchedMinutes)
	setFloat(taskVideoTotalRe, &out.VideoTotalMinutes)
	setFloat(taskVideoOverRe, &out.VideoOverPercent)
	setFloat(taskReadWatchedRe, &out.ReadWatchedMinutes)
	setFloat(taskReadRequiredRe, &out.ReadRequiredMinutes)
	setFloat(taskReadOverRe, &out.ReadOverPercent)
	return out, nil
}

// progressTask mirrors one item in data.results[].list[] of the task progress
// detail API. Video/document and chapter-quiz ("work") fields share the struct.
type progressTask struct {
	Name           string     `json:"name"`
	Type           string     `json:"type"`
	Status         string     `json:"status"`
	Status0        *int       `json:"status0"`
	Intro          string     `json:"intro"`
	CompleteTime   string     `json:"completeTime"`
	ChapterID      int64      `json:"chapterId"`
	JobID          any        `json:"jobId"`
	WorkRelationID int64      `json:"workRelationId"`
	WorkLibraryID  string     `json:"workLibraryId"`
	WorkScore      *WorkScore `json:"workScore"`
	List           []struct {
		WatchTime    int64   `json:"watchTime"`
		WatchTimeStr string  `json:"watchTimeStr"`
		Width        float64 `json:"width"`
	} `json:"list"`
}

var (
	durationClockRe = regexp.MustCompile(`^\s*(?:(\d+):)?(\d{1,2}):(\d{2})\s*$`)
	durationUnitRe  = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*(小时|分钟|分|秒)`)
)

// parseDurationText turns the human-readable Intro field ("13.4分钟",
// "1小时2分钟", "45:00") into seconds. Unknown text yields 0.
func parseDurationText(s string) int {
	if m := durationClockRe.FindStringSubmatch(s); m != nil {
		h, _ := strconv.Atoi(m[1])
		min, _ := strconv.Atoi(m[2])
		sec, _ := strconv.Atoi(m[3])
		return h*3600 + min*60 + sec
	}
	total := 0
	for _, m := range durationUnitRe.FindAllStringSubmatch(s, -1) {
		f, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			continue
		}
		switch m[2] {
		case "小时":
			total += int(f*3600 + 0.5)
		case "分钟", "分":
			total += int(f*60 + 0.5)
		case "秒":
			total += int(f + 0.5)
		}
	}
	return total
}

func (t progressTask) videoTask(chapterID int64) VideoTask {
	item := VideoTask{
		Name:            t.Name,
		Type:            t.Type,
		Status:          t.Status,
		Status0:         t.Status0,
		Intro:           t.Intro,
		DurationSeconds: parseDurationText(t.Intro),
		CompleteTime:    t.CompleteTime,
		ChapterID:       t.ChapterID,
		JobID:           strOf(t.JobID),
		WorkRelationID:  t.WorkRelationID,
		WorkLibraryID:   t.WorkLibraryID,
		WorkScore:       t.WorkScore,
	}
	if item.ChapterID == 0 {
		item.ChapterID = chapterID
	}
	item.Finished = (t.Status0 != nil && *t.Status0 == 1) || t.Status == "已完成"
	if len(t.List) > 0 {
		item.WatchTime = t.List[0].WatchTime
		item.WatchTimeText = t.List[0].WatchTimeStr
		// The API's "width" is the pixel width of the progress bar
		// (capped at 565px), not a percentage. Convert it so callers
		// always see 0-100 instead of e.g. 440.9 (meaning 78%).
		item.Progress = t.List[0].Width / taskBarWidthPx * 100
		if item.Progress < 0 {
			item.Progress = 0
		} else if item.Progress > 100 {
			item.Progress = 100
		}
	}
	if item.Finished {
		item.Progress = 100
	} else if item.Progress >= 100 {
		// Never claim 100% coverage on an unfinished task point.
		// The server only flips status0 to 1 after it confirms the
		// real watch time, which can lag behind the bar.
		item.Progress = 99.9
	}
	return item
}

func (c *Client) TaskPoints(courseID, clazzID, cpi int64) ([]ChapterTasks, error) {
	chapters, _, err := c.TaskPointsCached(courseID, clazzID, cpi)
	return chapters, err
}

// TaskWatchTime re-reads the progress API (bypassing the cache) and returns one
// task point's latest watch time in milliseconds. Top-up runs use it to verify
// that the server actually credited the replayed time.
func (c *Client) TaskWatchTime(courseID, clazzID, cpi int64, jobID string) (watchTime int64, found bool, err error) {
	chapters, err := c.taskPoints(courseID, clazzID, cpi)
	if err != nil {
		return 0, false, err
	}
	for _, ch := range chapters {
		for _, t := range ch.Tasks {
			if t.JobID == jobID {
				return t.WatchTime, true, nil
			}
		}
	}
	return 0, false, nil
}

// TaskPointsCached is TaskPoints with a short-lived cache. Recent results are
// reused as-is; when the progress API gets rate limited, the last good result
// is served with stale=true instead of failing outright.
func (c *Client) TaskPointsCached(courseID, clazzID, cpi int64) (chapters []ChapterTasks, stale bool, err error) {
	key := fmt.Sprintf("%d/%d/%d", courseID, clazzID, cpi)
	if entry, ok := c.cachedTasks(key, taskCacheTTL); ok {
		return entry, false, nil
	}
	chapters, err = c.taskPoints(courseID, clazzID, cpi)
	if err == nil {
		c.storeTasks(key, chapters)
		return chapters, false, nil
	}
	if entry, ok := c.cachedTasks(key, taskCacheStale); ok {
		return entry, true, nil
	}
	return nil, false, err
}

func (c *Client) cachedTasks(key string, ttl time.Duration) ([]ChapterTasks, bool) {
	c.tasksMu.Lock()
	defer c.tasksMu.Unlock()
	entry, ok := c.tasksCache[key]
	if !ok || time.Since(entry.at) > ttl {
		return nil, false
	}
	return entry.chapters, true
}

func (c *Client) storeTasks(key string, chapters []ChapterTasks) {
	c.tasksMu.Lock()
	defer c.tasksMu.Unlock()
	if c.tasksCache == nil {
		c.tasksCache = map[string]taskCacheEntry{}
	}
	c.tasksCache[key] = taskCacheEntry{at: time.Now(), chapters: chapters}
}

func (c *Client) cachedTaskPage(key string, ttl time.Duration) (*TaskPointPage, bool) {
	c.tasksMu.Lock()
	defer c.tasksMu.Unlock()
	entry, ok := c.tasksCache[key]
	if !ok || entry.page == nil || time.Since(entry.at) > ttl {
		return nil, false
	}
	return entry.page, true
}

func (c *Client) storeTaskPage(key string, page *TaskPointPage) {
	c.tasksMu.Lock()
	defer c.tasksMu.Unlock()
	if c.tasksCache == nil {
		c.tasksCache = map[string]taskCacheEntry{}
	}
	c.tasksCache[key] = taskCacheEntry{at: time.Now(), page: page}
}

// InvalidateTasks drops the cached task list of one course so the next read
// hits the progress API again (used by the drawer's refresh button).
func (c *Client) InvalidateTasks(courseID, clazzID, cpi int64) {
	key := fmt.Sprintf("%d/%d/%d", courseID, clazzID, cpi)
	c.tasksMu.Lock()
	delete(c.tasksCache, key)
	delete(c.tasksCache, key+"|view")
	prefix := key + "|page:"
	for k := range c.tasksCache {
		if strings.HasPrefix(k, prefix) {
			delete(c.tasksCache, k)
		}
	}
	c.tasksMu.Unlock()
}

// taskViewCacheTTL is the read-only drawer cache. The watch job keeps the
// shorter 20s cache, but re-opening the tab should not re-scrape every page.
const taskViewCacheTTL = 4 * time.Minute

// TaskPointsCachedForView is the drawer read path. It reuses a longer cache
// than the watch path and falls back to the normal cache/network on a miss.
func (c *Client) TaskPointsCachedForView(courseID, clazzID, cpi int64) ([]ChapterTasks, bool, error) {
	key := fmt.Sprintf("%d/%d/%d|view", courseID, clazzID, cpi)
	if entry, ok := c.cachedTasks(key, taskViewCacheTTL); ok {
		return entry, false, nil
	}
	chapters, stale, err := c.TaskPointsCached(courseID, clazzID, cpi)
	if err == nil {
		c.storeTasks(key, chapters)
	}
	return chapters, stale, err
}

// taskPoints walks the complete paginated progress API. Watch jobs need every
// task point, so they still use this full read; the drawer uses
// TaskPointsPageCached instead.
func (c *Client) taskPoints(courseID, clazzID, cpi int64) ([]ChapterTasks, error) {
	chapters, _, err := c.taskPointPages(courseID, clazzID, cpi, 1, 0)
	return chapters, err
}

// TaskPointPage is one drawer page made of several upstream progress pages.
type TaskPointPage struct {
	Chapters           []ChapterTasks
	Page               int
	PerPage            int
	TotalPages         int
	TotalUpstreamPages int
	Stale              bool
}

// TaskPointsPageCached fetches a drawer page that covers upstreamPerPage
// progress/detail pages (4 by default). Results are cached briefly so paging
// back and forth does not re-scrape the same range.
func (c *Client) TaskPointsPageCached(courseID, clazzID, cpi int64, page, upstreamPerPage int) (*TaskPointPage, error) {
	if page < 1 {
		page = 1
	}
	if upstreamPerPage < 1 {
		upstreamPerPage = 4
	}
	key := fmt.Sprintf("%d/%d/%d|page:%d:%d", courseID, clazzID, cpi, page, upstreamPerPage)
	if entry, ok := c.cachedTaskPage(key, taskViewCacheTTL); ok {
		return entry, nil
	}
	first := (page-1)*upstreamPerPage + 1
	last := first + upstreamPerPage - 1
	chapters, totalUpstreamPages, err := c.taskPointPages(courseID, clazzID, cpi, first, last)
	if err != nil {
		if entry, ok := c.cachedTaskPage(key, taskCacheStale); ok {
			stale := *entry
			stale.Stale = true
			return &stale, nil
		}
		return nil, err
	}
	totalPages := (totalUpstreamPages + upstreamPerPage - 1) / upstreamPerPage
	if totalPages < 1 {
		totalPages = 1
	}
	out := &TaskPointPage{
		Chapters:           chapters,
		Page:               page,
		PerPage:            upstreamPerPage,
		TotalPages:         totalPages,
		TotalUpstreamPages: totalUpstreamPages,
	}
	c.storeTaskPage(key, out)
	return out, nil
}

// taskPointPages walks upstream progress/detail pages [first,last]. A last of
// 0 means "until pageInfo.totalPage". Chaoxing serves an HTML challenge page
// when it is hit too fast, so a failed page is retried with a fresh stat2 token
// instead of restarting the whole range.
func (c *Client) taskPointPages(courseID, clazzID, cpi int64, first, last int) ([]ChapterTasks, int, error) {
	if first < 1 {
		first = 1
	}
	var (
		penc      string
		referer   string
		retries   int
		lastErr   error
		totalPage int
	)
	const maxRetries = 3
	type progressChapter struct {
		ID              int64          `json:"id"`
		Label           string         `json:"label"`
		Name            string         `json:"name"`
		CombineName     string         `json:"combineName"`
		CompletePercent float64        `json:"completePercent"`
		List            []progressTask `json:"list"`
	}
	type page struct {
		Data struct {
			Results  []progressChapter `json:"results"`
			PageInfo struct {
				TotalPage int `json:"totalPage"`
			} `json:"pageInfo"`
		} `json:"data"`
	}
	var out []ChapterTasks
	for p := first; ; p++ {
		if p > maxProgressPages {
			break
		}
		if last > 0 && p > last {
			break
		}
		if totalPage > 0 && p > totalPage {
			break
		}
		if referer == "" {
			ctx, err := c.StatContext(courseID, clazzID, cpi)
			if err != nil {
				if !errors.Is(err, ErrAntiBot) || retries >= maxRetries {
					return nil, totalPage, err
				}
				retries++
				statRetryPause(retries)
				p--
				continue
			}
			penc = ctx.JobEnc
			if penc == "" {
				penc = ctx.PEnc
			}
			// task.js runs on task/s/index and that page is the AJAX Referer.
			referer = fmt.Sprintf("%s/task/s/index?courseid=%d&cpi=%d&clazzid=%d&ut=s&pEnc=%s",
				statAPI, courseID, cpi, clazzID, url.QueryEscape(penc))
		}
		// Space out requests: a tight burst is what triggers the challenge page.
		// Keep the 200-340ms jitter documented in README: a 591-task course is
		// 37 pages, and real courses can be much larger than the old 30-page cap.
		if p > first && retries == 0 {
			time.Sleep(200*time.Millisecond + time.Duration(p%3)*70*time.Millisecond)
		}
		var pg page
		params := url.Values{
			"clazzid":  {i64(clazzID)},
			"courseid": {i64(courseID)},
			"cpi":      {i64(cpi)},
			"ut":       {"s"},
			"pEnc":     {penc},
			"page":     {strconv.Itoa(p)},
			"pageSize": {"16"},
			"status":   {"0"},
		}
		resp, body, err := c.getAJAX(statAPI+"/task/s/progress/detail", params, referer)
		switch {
		case err != nil:
			return nil, totalPage, err
		case resp.StatusCode < 200 || resp.StatusCode >= 300:
			return nil, totalPage, newHTTPError(resp, statAPI+"/task/s/progress/detail", body)
		case looksLikeHTML(body):
			lastErr = c.antiBotError(statAPI+"/task/s/progress/detail", body)
			if retries >= maxRetries {
				return nil, totalPage, lastErr
			}
			retries++
			referer = "" // force a fresh StatContext token on the next attempt
			statRetryPause(retries)
			p-- // retry the same page
			continue
		}
		zeroValue(&pg)
		if err := DecodeJSON(body, &pg); err != nil {
			return nil, totalPage, fmt.Errorf("%s 返回非 JSON: %v; %.200s", statAPI+"/task/s/progress/detail", err, string(body))
		}
		retries = 0
		totalPage = pg.Data.PageInfo.TotalPage
		if totalPage < 1 {
			totalPage = 1
		}
		for _, ch := range pg.Data.Results {
			row := ChapterTasks{
				ID:              ch.ID,
				Label:           ch.Label,
				Name:            ch.Name,
				CombineName:     ch.CombineName,
				CompletePercent: ch.CompletePercent,
			}
			if row.CombineName == "" {
				row.CombineName = strings.TrimSpace(ch.Label + " " + ch.Name)
			}
			for _, t := range ch.List {
				row.Tasks = append(row.Tasks, t.videoTask(ch.ID))
			}
			out = append(out, row)
		}
		if p >= totalPage {
			break
		}
	}
	if totalPage < 1 {
		totalPage = 1
	}
	return out, totalPage, nil
}

// maxProgressPages bounds pagination of the progress API. It must stay well
// above real course sizes: a 591-task course already reports totalPage=37, and
// the previous 30-page cap silently dropped the last chapters (and therefore
// their video/document watch jobs).
const maxProgressPages = 200

// statRetryPause is the backoff between attempts of a rate limited progress
// request. Deliberately short: the caller has a cached task list to fall back
// on, and hammering the endpoint only extends the timeout.
func statRetryPause(attempt int) {
	delay := time.Duration(attempt) * 1500 * time.Millisecond
	if delay > 5*time.Second {
		delay = 5 * time.Second
	}
	time.Sleep(delay)
}

// --------------------------------------------------------- data: attachments

type Attachment struct {
	Type                string `json:"type"`
	Name                string `json:"name"`
	ObjectID            string `json:"objectId"`
	JobID               string `json:"jobId"`
	AttDuration         int    `json:"attDuration"`
	AttDurationEnc      string `json:"attDurationEnc"`
	OtherInfo           string `json:"otherInfo"`
	MicroTopicID        string `json:"microTopicId,omitempty"`
	VideoFaceCaptureEnc string `json:"videoFaceCaptureEnc"`
	PlayTime            int64  `json:"playTime"` // milliseconds
	IsPassed            *bool  `json:"isPassed"`
	Mid                 string `json:"mid"`
	RT                  string `json:"rt"`
	JToken              string `json:"jtoken"`
	Enc                 string `json:"enc"`
	PageNum             int    `json:"pageNum"`
	Card                int    `json:"card"`
	Module              string `json:"module"`
	// Live replay fields (insertlive module). LiveID is the numeric id used by
	// the zhibo playback page; StreamName/VDoid identify the recorded stream.
	LiveID      int64          `json:"liveId,omitempty"`
	StreamName  string         `json:"streamName,omitempty"`
	VDoid       string         `json:"vdoid,omitempty"`
	LiveSetEnc  string         `json:"liveSetEnc,omitempty"`
	LiveDragEnc string         `json:"liveDragEnc,omitempty"`
	LiveSwDsEnc string         `json:"liveSwDsEnc,omitempty"`
	AuthEnc     string         `json:"authEnc,omitempty"`
	AID         int64          `json:"aid,omitempty"`
	Property    map[string]any `json:"-"`
}

func (a Attachment) Passed() bool { return a.IsPassed != nil && *a.IsPassed }

// ChapterAttachments fetches every card in a chapter and returns the
// attachments found in mArg. Results are cached briefly per chapter: a watch
// job usually has several task points in the same chapter, and each fetch is
// 4-6 HTTP requests (stat context, task summary, studentstudyAjax, cards...).
func (c *Client) ChapterAttachments(courseID, clazzID, cpi, chapterID int64) ([]Attachment, error) {
	atts, _, err := c.chapterCardsCached(courseID, clazzID, cpi, chapterID)
	return atts, err
}

type chapterCardsBundle struct {
	atts     []Attachment
	defaults map[string]any
}

func (c *Client) chapterCardsCached(courseID, clazzID, cpi, chapterID int64) ([]Attachment, map[string]any, error) {
	key := fmt.Sprintf("cards:%d:%d:%d:%d", courseID, clazzID, cpi, chapterID)
	b, err := cacheDo(c.cache, key, 90*time.Second, func() (chapterCardsBundle, error) {
		atts, defaults, err := c.chapterCards(courseID, clazzID, cpi, chapterID)
		return chapterCardsBundle{atts: atts, defaults: defaults}, err
	})
	if err != nil {
		return nil, nil, err
	}
	if len(b.atts) == 0 {
		// An empty card list is never cached: a transient upstream problem (or
		// a chapter whose cards need a real page open) would otherwise poison
		// every retry for the next 90 seconds.
		c.cache.invalidate(key)
	}
	return b.atts, b.defaults, nil
}

// chapterCards returns the chapter's attachments together with the mArg
// `defaults` block (ktoken, clazzId, cpi, courseid, ...), which the work module
// needs to open a knowledge-point quiz.
func (c *Client) chapterCards(courseID, clazzID, cpi, chapterID int64) ([]Attachment, map[string]any, error) {
	studyURL := c.StudyPageURL(courseID, clazzID, cpi, chapterID)
	resp, body, err := c.getAJAX(
		mooc1+"/mooc-ans/mycourse/studentstudyAjax",
		url.Values{
			"courseId":  {i64(courseID)},
			"clazzid":   {i64(clazzID)},
			"chapterId": {i64(chapterID)},
			"cpi":       {i64(cpi)},
			// The study page sends these as well; without them some
			// templates return an empty card shell.
			"verificationcode": {""},
			"mooc2":            {"1"},
			"toComputer":       {"false"},
			"microTopicId":     {"0"},
			"editorPreview":    {"0"},
			"isPreviewVideo":   {"false"},
			"videoWidth":       {"0"},
			"videoHeight":      {"0"},
			"targetVideoJobId": {""},
			"cardIndex":        {"0"},
		},
		studyURL,
	)
	if err != nil {
		return nil, nil, err
	}
	_ = resp
	// The study page normally answers 200 HTML. When the account gets rate
	// limited it serves the antispider "提示页面" instead; that page has no
	// cardcount and no mArg block, so without this check every task point
	// would look like "视频资源不存在".
	if isAntiBotPage(body) {
		return nil, nil, c.antiBotError(mooc1+"/mooc-ans/mycourse/studentstudyAjax", body)
	}
	cardCount := 0
	if m := cardCountRe.FindSubmatch(body); len(m) > 1 {
		cardCount, _ = strconv.Atoi(string(m[1]))
	}
	if cardCount < 1 {
		// Some templates omit cardcount; probing a few cards is cheaper than
		// missing a video that lives in card 2/3.
		cardCount = 3
	}
	if cardCount > 16 {
		cardCount = 16
	}
	var out []Attachment
	var defaults map[string]any
	seen := map[string]bool{}
	for num := 0; num < cardCount; num++ {
		params := url.Values{
			"clazzid":       {i64(clazzID)},
			"courseid":      {i64(courseID)},
			"knowledgeid":   {i64(chapterID)},
			"num":           {strconv.Itoa(num)},
			"ut":            {"s"},
			"cpi":           {i64(cpi)},
			"v":             {"2025-0424-1038-4"},
			"mooc2":         {"1"},
			"isMicroCourse": {"false"},
			"editorPreview": {"0"},
			"crossId":       {"0"},
		}
		_, page, err := c.getAJAX(mooc1+"/mooc-ans/knowledge/cards", params, studyURL)
		if err != nil {
			return nil, nil, err
		}
		if strings.Contains(string(page), "章节未开放") {
			return nil, nil, ErrChapterLocked
		}
		if isAntiBotPage(page) {
			return nil, nil, c.antiBotError(mooc1+"/mooc-ans/knowledge/cards", page)
		}
		arg := extractJSONAfter(string(page), "mArg = {")
		if arg == nil {
			continue
		}
		if defaults == nil {
			if d, ok := arg["defaults"].(map[string]any); ok {
				defaults = d
			}
		}
		raw, _ := arg["attachments"].([]any)
		for _, item := range raw {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			a := normalizeAttachment(m, num)
			if a.ObjectID == "" && a.JobID == "" {
				continue
			}
			key := a.ObjectID + "|" + a.JobID
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, a)
		}
	}
	return out, defaults, nil
}

func normalizeAttachment(m map[string]any, card int) Attachment {
	prop, _ := m["property"].(map[string]any)
	a := Attachment{
		Type:                strOf(m["type"]),
		ObjectID:            firstStr(m, "objectId", "objectid"),
		JobID:               firstStr(m, "jobid", "jobId"),
		AttDuration:         int(int64Of(m["attDuration"])),
		AttDurationEnc:      strOf(m["attDurationEnc"]),
		OtherInfo:           stripCourseID(strOf(m["otherInfo"])),
		MicroTopicID:        strOf(m["microTopicId"]),
		VideoFaceCaptureEnc: strOf(m["videoFaceCaptureEnc"]),
		PlayTime:            int64Of(m["playTime"]),
		Mid:                 strOf(m["mid"]),
		JToken:              strOf(m["jtoken"]),
		Enc:                 strOf(m["enc"]),
		LiveSetEnc:          firstStr(m, "liveSetEnc"),
		LiveDragEnc:         firstStr(m, "liveDragEnc"),
		LiveSwDsEnc:         firstStr(m, "liveSwDsEnc"),
		AuthEnc:             firstStr(m, "authEnc"),
		AID:                 int64Of(m["aid"]),
		Card:                card,
		Property:            prop,
	}
	if v, ok := m["isPassed"]; ok {
		b := boolOf(v)
		a.IsPassed = &b
	}
	if a.PlayTime == 0 {
		a.PlayTime = int64Of(m["headOffset"])
	}
	if prop != nil {
		if a.Name == "" {
			a.Name = firstStr(prop, "name", "title", "filename")
		}
		if a.ObjectID == "" {
			a.ObjectID = firstStr(prop, "objectid")
		}
		if a.JobID == "" {
			a.JobID = firstStr(prop, "jobid", "_jobid")
		}
		if a.Module == "" {
			a.Module = strOf(prop["module"])
		}
		if a.PageNum == 0 {
			a.PageNum = int(int64Of(prop["pagenum"]))
		}
		if a.LiveID == 0 {
			a.LiveID = int64Of(prop["liveId"])
		}
		if a.StreamName == "" {
			a.StreamName = strOf(prop["streamName"])
		}
		if a.VDoid == "" {
			a.VDoid = strOf(prop["vdoid"])
		}
	}
	if a.Name == "" {
		a.Name = firstStr(m, "name", "filename")
	}
	if prop != nil {
		a.RT = strOf(prop["rt"])
	}
	if a.RT == "" {
		if mm := attRTRe.FindStringSubmatch(a.OtherInfo); len(mm) > 1 {
			if mm[1] == "d" {
				a.RT = "0.9"
			} else {
				// otherInfo carries the real rate, e.g. "-rt_0.7".
				a.RT = mm[1]
			}
		}
	}
	if a.RT == "" {
		a.RT = "0.9"
	}
	return a
}

func stripCourseID(other string) string {
	if i := strings.Index(other, "&courseId="); i >= 0 {
		return other[:i]
	}
	return other
}

// StudyPageURL is the original chapter study page (useful as a browser link).
func (c *Client) StudyPageURL(courseID, clazzID, cpi, chapterID int64) string {
	ctx, err := c.statContextCached(courseID, clazzID, cpi)
	if err != nil || ctx == nil {
		ctx = &StatContext{}
	}
	enc := c.courseEnc(courseID, clazzID, cpi, ctx)
	return fmt.Sprintf("%s/mycourse/studentstudy?chapterId=%d&courseId=%d&clazzid=%d&enc=%s&mooc2=1&cpi=%d&openc=%s",
		mooc1, chapterID, courseID, clazzID, enc, cpi, ctx.OpenC)
}

func (c *Client) courseEnc(courseID, clazzID, cpi int64, ctx *StatContext) string {
	key := fmt.Sprintf("course-enc:%d:%d", courseID, clazzID)
	enc, _ := cacheDo(c.cache, key, 5*time.Minute, func() (string, error) {
		st, err := c.taskSummary(courseID, clazzID, cpi, ctx)
		if err != nil {
			return "", nil // never cache transient failures
		}
		return st.Enc, nil
	})
	return enc
}

// MarkDocument completes a document task point. Unlike videos this is a single
// request; the PDF/PPT itself is never downloaded.
func (c *Client) MarkDocument(courseID, clazzID, chapterID int64, jobID, jtoken, microTopicID string) error {
	if jobID == "" || jtoken == "" {
		return errors.New("文档任务缺少 jobid 或 jtoken")
	}
	params := jobCompleteParams(courseID, clazzID, chapterID, jobID, jtoken, microTopicID)
	return c.markTaskPoint("/mooc-ans/job/document", pdfRef, "文档", params)
}

// MarkHyperlink completes a hyperlink task point. The link itself is never
// opened: the ananas hyperlink module reports the click with a single GET to
// job/hyperlink, exactly like a document task point.
func (c *Client) MarkHyperlink(courseID, clazzID, chapterID int64, jobID, jtoken, microTopicID string) error {
	if jobID == "" || jtoken == "" {
		return errors.New("超链接任务缺少 jobid 或 jtoken")
	}
	params := jobCompleteParams(courseID, clazzID, chapterID, jobID, jtoken, microTopicID)
	return c.markTaskPoint("/mooc-ans/job/hyperlink", hyperlinkRef, "超链接", params)
}

// MarkRead completes a 阅读 task point (the insertreadV2 module). Like a
// document this is a single GET; the reading page itself is never opened.
// The module defaults microTopicId to 0 instead of the documentJob.js
// "undefined" placeholder, so the parameter is rewritten when absent.
func (c *Client) MarkRead(courseID, clazzID, chapterID int64, jobID, jtoken, microTopicID string) error {
	if jobID == "" || jtoken == "" {
		return errors.New("阅读任务缺少 jobid 或 jtoken")
	}
	return c.markTaskPoint("/mooc-ans/job/readv2", readRef, "阅读", readJobParams(courseID, clazzID, chapterID, jobID, jtoken, microTopicID))
}

// readJobParams builds the job/readv2 query. insertreadV2 starts microTopicId
// at 0 and only replaces it when the attachment carries one, unlike the
// document module's "undefined" placeholder.
func readJobParams(courseID, clazzID, chapterID int64, jobID, jtoken, microTopicID string) url.Values {
	params := jobCompleteParams(courseID, clazzID, chapterID, jobID, jtoken, microTopicID)
	if params.Get("microTopicId") == "undefined" {
		params.Set("microTopicId", "0")
	}
	return params
}

// ReadTimeTarget is the context a 专题阅读 page needs for its readlog
// heartbeats. The reading minutes of a course are credited from these logs
// (the task-point completion request alone does not add time).
type ReadTimeTarget struct {
	TopicID   string // reading topic id, readlog's courseid
	ChapterID string // initial portal chapter, readlog's chapterid
	Height    int    // content height reported by the page
	From      string // _from_ token (course/class/user + signature)
	PortalURL string // Referer for readlog
}

// ReadTimeTarget resolves the readlog context of one insertreadV2 task point.
// It reads the module's preview page (to get the _from_ token and the portal
// id) and then the portal itself (to get the initial chapter id).
func (c *Client) ReadTimeTarget(courseID, clazzID, cpi, chapterID int64, att Attachment) (*ReadTimeTarget, error) {
	if att.JobID == "" {
		return nil, errors.New("阅读任务缺少 jobid")
	}
	studyRef := c.StudyPageURL(courseID, clazzID, cpi, chapterID)
	previewParams := url.Values{
		"jobid":       {att.JobID},
		"djobid":      {att.JobID},
		"type":        {"read"},
		"knowledgeid": {i64(chapterID)},
		"ut":          {"s"},
		"isphone":     {"false"},
		"clazzId":     {i64(clazzID)},
		"enc":         {att.Enc},
		"utenc":       {""},
		"courseid":    {i64(courseID)},
	}
	resp, body, err := c.get(mooc1+"/mooc-ans/readv2job/preview", previewParams, studyRef)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, newHTTPError(resp, mooc1+"/mooc-ans/readv2job/preview", body)
	}
	from := readFromRe.FindStringSubmatch(string(body))
	if len(from) < 2 || from[1] == "" {
		return nil, errors.New("阅读页面缺少 _from_ 参数（可能需要先打开一次阅读任务）")
	}
	portalID := ""
	if m := readPortalIDRe.FindStringSubmatch(string(body)); len(m) > 1 {
		portalID = m[1]
	}
	if portalID == "" {
		return nil, errors.New("阅读页面缺少专题地址")
	}
	portalURL := mooc1 + "/mooc-ans/zt/portal/" + portalID
	portalParams := url.Values{
		"_from_":   {from[1]},
		"rtag":     {""},
		"_fromV2_": {""},
	}
	resp, body, err = c.get(portalURL, portalParams, mooc1+"/mooc-ans/readv2job/preview?"+previewParams.Encode())
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, newHTTPError(resp, portalURL, body)
	}
	chapter := readInitialChapterRe.FindStringSubmatch(string(body))
	chapterIDText := ""
	if len(chapter) > 1 {
		chapterIDText = chapter[1]
	}
	if chapterIDText == "" && len(chapter) > 2 {
		chapterIDText = chapter[2]
	}
	if chapterIDText == "" {
		return nil, errors.New("阅读专题缺少章节 id")
	}
	topicID := strOf(att.Property["id"])
	if topicID == "" {
		if m := readTopicIDRe.FindStringSubmatch(string(body)); len(m) > 1 {
			topicID = m[1]
		}
	}
	if topicID == "" {
		return nil, errors.New("阅读任务缺少专题 id")
	}
	return &ReadTimeTarget{
		TopicID:   topicID,
		ChapterID: chapterIDText,
		Height:    3000,
		From:      from[1],
		PortalURL: portalURL,
	}, nil
}

var (
	readFromRe           = regexp.MustCompile(`var from = "([^"]+)"`)
	readPortalIDRe       = regexp.MustCompile(`(?m)^\s*id = "([^"]+)";`)
	readInitialChapterRe = regexp.MustCompile(`var (?:ctid = (\d+)|initKid = "(\d+)")`)
	readTopicIDRe        = regexp.MustCompile(`courseid\s*:\s*"(\d+)"`)
)

// SendReadLog reports one scroll position of a 专题阅读 page. The server sums
// the intervals between logs into the course's 阅读累计 minutes (shown the
// next day). logs.js sends one every 5 seconds while the reader scrolls.
func (c *Client) SendReadLog(t *ReadTimeTarget, h int) error {
	if t == nil {
		return errors.New("缺少阅读时长上下文")
	}
	params := url.Values{
		"courseid":  {t.TopicID},
		"chapterid": {t.ChapterID},
		"height":    {strconv.Itoa(t.Height)},
		"h":         {strconv.Itoa(h)},
		"_from_":    {t.From},
	}
	var out map[string]any
	return c.getJSON(mooc1+"/mooc-ans/multimedia/readlog", params, t.PortalURL, &out)
}

// markTaskPoint performs the GET that completes a document/hyperlink/阅读 task
// point. These modules share the same parameters and response shape.
func (c *Client) markTaskPoint(path, referer, label string, params url.Values) error {
	var out struct {
		Status any    `json:"status"`
		Msg    string `json:"msg"`
	}
	if err := c.getJSON(mooc1+path, params, referer, &out); err != nil {
		return err
	}
	if !boolOf(out.Status) {
		if out.Msg != "" {
			return errors.New(out.Msg)
		}
		return fmt.Errorf("%s任务未确认完成", label)
	}
	return nil
}

// LiveInfo is the playback state of one insertlive task point. PlaybackTime
// and Duration are milliseconds and seconds respectively; PlaybackTime is the
// accumulated replay watch time the live service credits to this user.
type LiveInfo struct {
	Duration     int     `json:"duration"`
	PlaybackTime int64   `json:"playbackTimelong"`
	LiveStatus   int     `json:"liveStatus"`
	IfReview     int     `json:"ifReview"`
	Percent      float64 `json:"percentValue"`
	LiveID       int64   `json:"liveId"`
	StreamName   string  `json:"streamName"`
	VDoid        string  `json:"vdoid"`
	U            string  `json:"-"`
}

// LiveInfo reads the playback page state of a 直播 task point. It uses the
// same ananas endpoint as the live module (mooc1.chaoxing.com/ananas/live/
// liveinfo); the numeric liveid is the number after the live- job prefix.
func (c *Client) LiveInfo(courseID, clazzID, cpi, chapterID int64, att Attachment) (*LiveInfo, error) {
	liveID := att.LiveID
	if liveID == 0 {
		liveID, _ = strconv.ParseInt(strings.TrimPrefix(att.JobID, "live-"), 10, 64)
	}
	if liveID == 0 {
		return nil, errors.New("直播任务缺少 liveId")
	}
	me, err := c.Me()
	if err != nil {
		return nil, err
	}
	params := url.Values{
		"liveid":      {i64(liveID)},
		"userid":      {me.UID},
		"clazzid":     {i64(clazzID)},
		"knowledgeid": {i64(chapterID)},
		"courseid":    {i64(courseID)},
		"jobid":       {att.JobID},
		"ut":          {"s"},
	}
	var out struct {
		Status bool `json:"status"`
		Temp   struct {
			Data LiveInfo `json:"data"`
		} `json:"temp"`
		U string `json:"u"`
	}
	ref := c.StudyPageURL(courseID, clazzID, cpi, chapterID)
	if err := c.getJSON(mooc1+"/ananas/live/liveinfo", params, ref, &out); err != nil {
		return nil, err
	}
	if !out.Status {
		return nil, errors.New("直播信息读取失败")
	}
	info := out.Temp.Data
	info.U = out.U
	return &info, nil
}

// SaveLiveTime reports live/replay watching to the zhibo service. The browser
// calls it once with isStart=false, then every 30 seconds with isStart=true;
// the service credits real elapsed time, so callers must keep the interval.
func (c *Client) SaveLiveTime(att Attachment, courseID int64, userID string, isStart bool) error {
	if att.StreamName == "" || att.VDoid == "" {
		return errors.New("直播任务缺少流信息")
	}
	me, err := c.Me()
	if err != nil {
		return err
	}
	if userID == "" {
		userID = me.UID
	}
	start := "0"
	if isStart {
		start = "1"
	}
	params := url.Values{
		"streamName": {att.StreamName},
		"vdoid":      {att.VDoid},
		"userId":     {userID},
		"isStart":    {start},
		"t":          {strconv.FormatInt(time.Now().UnixMilli(), 10)},
		"courseId":   {i64(courseID)},
	}
	referer := zhibo
	if att.LiveID != 0 {
		referer = fmt.Sprintf("%s/%d", zhibo, att.LiveID)
	}
	var out struct {
		Result int    `json:"result"`
		Msg    string `json:"msg"`
	}
	if err := c.getJSON(zhibo+"/saveTimePc", params, referer, &out); err != nil {
		return err
	}
	if out.Result != 1 {
		if out.Msg != "" {
			return errors.New(out.Msg)
		}
		return errors.New("直播观看上报未被接受")
	}
	return nil
}

// TaskPointDone re-reads the progress API (bypassing the cache) and reports
// whether one task point is marked finished. Live task points do not expose a
// watch time, so completion has to be read from status0.
func (c *Client) TaskPointDone(courseID, clazzID, cpi int64, jobID string) (done, found bool, err error) {
	chapters, err := c.taskPoints(courseID, clazzID, cpi)
	if err != nil {
		return false, false, err
	}
	for _, ch := range chapters {
		for _, t := range ch.Tasks {
			if t.JobID == jobID {
				return t.Finished, true, nil
			}
		}
	}
	return false, false, nil
}

func jobCompleteParams(courseID, clazzID, chapterID int64, jobID, jtoken, microTopicID string) url.Values {
	if microTopicID == "" {
		// documentJob.js / the hyperlink module leave this undefined.
		microTopicID = "undefined"
	}
	return url.Values{
		"jobid":            {jobID},
		"knowledgeid":      {i64(chapterID)},
		"courseid":         {i64(courseID)},
		"clazzid":          {i64(clazzID)},
		"jtoken":           {jtoken},
		"checkMicroTopic":  {"true"},
		"microTopicId":     {microTopicID},
		"courseEngineInfo": {"false"},
	}
}

// --------------------------------------------------------------- video logs

type VideoStatus struct {
	DToken   string `json:"dtoken"`
	Duration int    `json:"duration"`
	Filename string `json:"filename"`
	Status   string `json:"status"`
}

func (c *Client) VideoStatus(objectID string) (*VideoStatus, error) {
	return c.mediaStatus(objectID, videoRef)
}

// AudioStatus is VideoStatus with the audio player Referer.
func (c *Client) AudioStatus(objectID string) (*VideoStatus, error) {
	return c.mediaStatus(objectID, audioRef)
}

func (c *Client) mediaStatus(objectID, referer string) (*VideoStatus, error) {
	me, err := c.Me()
	if err != nil {
		return nil, err
	}
	params := url.Values{
		"k":    {me.FID},
		"flag": {"normal"},
		"ro":   {"0"},
		"_dc":  {strconv.FormatInt(time.Now().UnixMilli(), 10)},
	}
	var st VideoStatus
	if err := c.getJSON(mooc1+"/ananas/status/"+url.PathEscape(objectID), params, referer, &st); err != nil {
		return nil, err
	}
	if st.DToken == "" {
		return nil, errors.New("无法获取播放凭证")
	}
	return &st, nil
}

type VideoLogParams struct {
	ClazzID             int64
	Cpi                 int64
	UserID              string
	CourseID            int64
	JobID               string
	ObjectID            string
	OtherInfo           string
	AttDuration         int
	AttDurationEnc      string
	VideoFaceCaptureEnc string
	DToken              string
	Duration            int
	PlayingTime         int
	IsDrag              int
	RT                  string
	DType               string // Video (default) or Audio
}

type VideoLogResult struct {
	IsPassed       bool `json:"isPassed"`
	VideoTimeLimit bool `json:"videoTimeLimit"`
	HasJobLimit    bool `json:"hasJobLimit"`
}

func (c *Client) SendVideoLog(p VideoLogParams) (*VideoLogResult, error) {
	if p.Duration <= 0 {
		return nil, errors.New("视频时长未知")
	}
	if p.PlayingTime < 0 {
		p.PlayingTime = 0
	}
	if p.PlayingTime > p.Duration {
		p.PlayingTime = p.Duration
	}
	if p.AttDuration <= 0 {
		p.AttDuration = p.Duration
	}
	params := videoLogQuery(p)
	referer := videoRef
	if params.Get("dtype") == "Audio" {
		referer = audioRef
	}
	u := fmt.Sprintf("%s/mooc-ans/multimedia/log/a/%d/%s", mooc1, p.Cpi, url.PathEscape(p.DToken))
	var out VideoLogResult
	if err := c.getJSON(u, params, referer, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// videoLogQuery builds the heartbeat GET query exactly like the ananas player
// (videojs-ext): `enc` is the md5 of
// `[clazzId][userid][jobid][objectId][playingTimeMs][salt][durationMs][clipTime]`,
// and the duration fields are only appended for videos.
func videoLogQuery(p VideoLogParams) url.Values {
	sign := fmt.Sprintf("[%d][%s][%s][%s][%d][d_yHJ!$pdA~5][%d][0_%d]",
		p.ClazzID, p.UserID, p.JobID, p.ObjectID, p.PlayingTime*1000, p.Duration*1000, p.Duration)
	sum := md5.Sum([]byte(sign))
	rt := p.RT
	if rt == "" {
		rt = "0.9"
	}
	params := url.Values{
		"clazzId":          {i64(p.ClazzID)},
		"playingTime":      {strconv.Itoa(p.PlayingTime)},
		"duration":         {strconv.Itoa(p.Duration)},
		"clipTime":         {"0_" + strconv.Itoa(p.Duration)},
		"objectId":         {p.ObjectID},
		"otherInfo":        {p.OtherInfo},
		"courseId":         {i64(p.CourseID)},
		"jobid":            {p.JobID},
		"userid":           {p.UserID},
		"isdrag":           {strconv.Itoa(p.IsDrag)},
		"view":             {"pc"},
		"enc":              {hex.EncodeToString(sum[:])},
		"rt":               {rt},
		"_t":               {strconv.FormatInt(time.Now().UnixMilli(), 10)},
		"courseEngineInfo": {"false"},
	}
	dtype := p.DType
	if dtype == "" {
		dtype = "Video"
	}
	params.Set("dtype", dtype)
	if dtype != "Audio" {
		params.Set("attDuration", strconv.Itoa(p.AttDuration))
		params.Set("attDurationEnc", p.AttDurationEnc)
		if p.VideoFaceCaptureEnc != "" {
			params.Set("videoFaceCaptureEnc", p.VideoFaceCaptureEnc)
		}
	}
	return params
}

// ------------------------------------------------------------------- helpers

func extractJSONAfter(html, marker string) map[string]any {
	idx := strings.Index(html, marker)
	if idx < 0 {
		return nil
	}
	start := strings.Index(html[idx:], "{")
	if start < 0 {
		return nil
	}
	start += idx
	depth, inStr, esc := 0, false, false
	for i := start; i < len(html); i++ {
		ch := html[i]
		if inStr {
			switch {
			case esc:
				esc = false
			case ch == '\\':
				esc = true
			case ch == '"':
				inStr = false
			}
			continue
		}
		switch ch {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				var out map[string]any
				if err := DecodeJSON([]byte(html[start:i+1]), &out); err != nil {
					return nil
				}
				return out
			}
		}
	}
	return nil
}

func firstStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s := strOf(v); s != "" {
				return s
			}
		}
	}
	return ""
}

func strOf(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		b, _ := json.Marshal(v)
		return string(b)
	}
}

func int64Of(v any) int64 {
	switch x := v.(type) {
	case json.Number:
		n, _ := x.Int64()
		return n
	case float64:
		return int64(x)
	case int:
		return int64(x)
	case int64:
		return x
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

func float64Of(v any) float64 {
	switch x := v.(type) {
	case json.Number:
		f, _ := x.Float64()
		return f
	case float64:
		return x
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	case bool:
		if x {
			return 1
		}
	}
	return 0
}

func boolOf(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x == "true" || x == "1"
	case float64:
		return x != 0
	}
	return false
}

func i64(v int64) string { return strconv.FormatInt(v, 10) }

// DecodeJSON decodes a JSON body, keeping numbers as json.Number.
func DecodeJSON(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(out)
}

// SetCredentials replaces the account credentials and clears the cached
// session. The next request will log in with the new credentials.
func (c *Client) SetCredentials(phone, password string) {
	c.mu.Lock()
	c.Phone = phone
	c.Password = password
	c.logout = false
	c.me = nil
	c.loggedAt = time.Time{}
	c.mu.Unlock()
	// Password auth replaces a pasted cookie session.
	c.cookiesMu.Lock()
	c.cookies = nil
	c.cookieHeader = ""
	c.cookiesMu.Unlock()
}

// LoginWith switches to a new account (or updates the current credentials).
func (c *Client) LoginWith(phone, password string) (*Me, error) {
	c.SetCredentials(phone, password)
	return c.Login(true)
}
