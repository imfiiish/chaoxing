package cx

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// ErrCaptchaWrong means the submitted captcha answer was rejected. The block
// is still in place, so the caller can let the user try again.
var ErrCaptchaWrong = errors.New("验证码不正确")

const (
	// captchaTTL bounds how long a pending challenge is remembered. Chaoxing
	// lifts the limit on its own after a minute or two, so an old entry would
	// only make the UI ask for something that is no longer required.
	captchaTTL = 10 * time.Minute

	captchaImagePath  = "/processVerifyPng.ac"
	captchaVerifyPath = "/html/processVerify.ac"
	captchaPagePath   = "/antispiderShowVerify.ac"
)

// CaptchaChallenge is one pending anti-bot challenge. Chaoxing issues them per
// host (mooc1.chaoxing.com for cards/heartbeats, stat2-ans.chaoxing.com for the
// progress API), and the image plus the answer form live on that same host.
type CaptchaChallenge struct {
	Host     string    `json:"host"`
	Message  string    `json:"message"`
	SeenAt   time.Time `json:"seenAt"`
	Attempts int       `json:"attempts"`
	LastErr  string    `json:"lastError,omitempty"`
}

var (
	captchaCodeRe = regexp.MustCompile(`^[0-9A-Za-z]{4}$`)
	captchaMsgRe  = regexp.MustCompile(`(?is)<p[^>]*>(.*?)</p>`)
)

// captchaHostAllowed is a seam for tests; production uses hostAllowed.
var captchaHostAllowed = hostAllowed

// hostAllowed restricts the captcha endpoints to Chaoxing hosts: the host
// arrives through the HTTP API, and it ends up in a URL that the server
// requests, so it must not be able to point anywhere else.
func hostAllowed(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	if strings.ContainsAny(host, "/ \t\r\n@") {
		return false
	}
	if host == "chaoxing.com" {
		return true
	}
	return strings.HasSuffix(host, ".chaoxing.com")
}

// originOf returns scheme://host for an upstream URL, or "" when the URL is not
// a Chaoxing origin.
func originOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || !captchaHostAllowed(u.Host) {
		return ""
	}
	scheme := u.Scheme
	if scheme == "" {
		scheme = "https"
	}
	return scheme + "://" + u.Host
}

func normalizeHost(host string) (string, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return "", errors.New("缺少验证码来源")
	}
	if !strings.HasPrefix(host, "https://") && !strings.HasPrefix(host, "http://") {
		host = "https://" + host
	}
	origin := originOf(host)
	if origin == "" {
		return "", errors.New("验证码来源不是超星域名")
	}
	return origin, nil
}

// challengeMessage extracts the human readable tip of the challenge page
// (e.g. "【9010】操作异常，请输入图片中的验证码").
func challengeMessage(body []byte) string {
	for _, m := range captchaMsgRe.FindAllSubmatch(body, 6) {
		text := visibleText(m[1])
		if strings.Contains(text, "验证码") || strings.Contains(text, "操作异常") {
			return text
		}
	}
	text := visibleText(body)
	text = strings.TrimPrefix(text, "提示页面 ")
	return text
}

// noteAntiBot remembers that an endpoint answered with the challenge page, so
// the dashboard can fetch its captcha and post an answer.
func (c *Client) noteAntiBot(rawURL string, body []byte) {
	origin := originOf(rawURL)
	if origin == "" {
		return
	}
	msg := challengeMessage(body)
	c.captchaMu.Lock()
	defer c.captchaMu.Unlock()
	if c.captcha == nil {
		c.captcha = map[string]*CaptchaChallenge{}
	}
	ch := c.captcha[origin]
	if ch == nil {
		ch = &CaptchaChallenge{Host: origin}
		c.captcha[origin] = ch
	}
	ch.SeenAt = time.Now()
	if msg != "" {
		ch.Message = msg
	}
}

// antiBotError records the challenge and returns the error the caller should
// propagate.
func (c *Client) antiBotError(rawURL string, body []byte) error {
	c.noteAntiBot(rawURL, body)
	return htmlResponseError(rawURL, body)
}

// hasPendingCaptcha reports whether that origin has a recorded challenge. It
// takes an already normalised origin so the hot path (every upstream request)
// does not re-parse URLs.
func (c *Client) hasPendingCaptcha(origin string) bool {
	if origin == "" {
		return false
	}
	c.captchaMu.Lock()
	defer c.captchaMu.Unlock()
	_, ok := c.captcha[origin]
	return ok
}

// noteUpstreamOK drops a challenge as soon as the same origin serves real data
// again: Chaoxing lifts the block on its own after a minute or two, and a stale
// captcha would otherwise keep asking the user for a code that no longer
// matters.
func (c *Client) noteUpstreamOK(rawURL string, status int, body []byte) {
	if strings.Contains(rawURL, captchaImagePath) || strings.Contains(rawURL, captchaVerifyPath) {
		// The captcha image and the answer POST are part of the challenge
		// itself: a 200 there says nothing about the block being lifted.
		return
	}
	origin := originOf(rawURL)
	if !c.hasPendingCaptcha(origin) || status < 200 || status >= 300 {
		return
	}
	if isAntiBotPage(body) {
		return
	}
	c.clearCaptcha(origin)
}

// Captchas returns the pending challenges, newest first. Expired ones are
// dropped on the way out.
func (c *Client) Captchas() []CaptchaChallenge {
	c.captchaMu.Lock()
	defer c.captchaMu.Unlock()
	now := time.Now()
	out := make([]CaptchaChallenge, 0, len(c.captcha))
	for host, ch := range c.captcha {
		if now.Sub(ch.SeenAt) > captchaTTL {
			delete(c.captcha, host)
			continue
		}
		out = append(out, *ch)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SeenAt.After(out[j].SeenAt) })
	return out
}

// HasCaptcha reports whether a challenge from that host is pending.
func (c *Client) HasCaptcha(host string) bool {
	origin, err := normalizeHost(host)
	if err != nil {
		return false
	}
	for _, ch := range c.Captchas() {
		if ch.Host == origin {
			return true
		}
	}
	return false
}

func (c *Client) clearCaptcha(host string) {
	c.captchaMu.Lock()
	defer c.captchaMu.Unlock()
	delete(c.captcha, host)
}

// ClearCaptchas forgets every pending challenge; called when the session is
// replaced because the cookies (and therefore the block) belong to the old one.
func (c *Client) ClearCaptchas() {
	c.captchaMu.Lock()
	defer c.captchaMu.Unlock()
	c.captcha = nil
}

// CaptchaImage downloads the current captcha image for one challenge host.
func (c *Client) CaptchaImage(host string) ([]byte, string, error) {
	origin, err := normalizeHost(host)
	if err != nil {
		return nil, "", err
	}
	if !c.HasCaptcha(origin) {
		return nil, "", errors.New("该账号当前没有待输入的验证码")
	}
	referer := origin + captchaPagePath
	u := fmt.Sprintf("%s%s?t=%d", origin, captchaImagePath, time.Now().UnixMilli())
	resp, body, err := c.raw(http.MethodGet, u, nil, nil, referer)
	if err != nil {
		return nil, "", err
	}
	if resp == nil {
		return nil, "", errors.New("获取验证码失败：没有响应")
	}
	ct := resp.Header.Get("Content-Type")
	switch {
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return nil, "", fmt.Errorf("获取验证码失败：超星返回 HTTP %d", resp.StatusCode)
	case !strings.HasPrefix(strings.ToLower(ct), "image/"):
		return nil, "", fmt.Errorf("获取验证码失败：返回的不是图片（%s）", strings.TrimSpace(ct))
	case len(body) == 0:
		return nil, "", errors.New("获取验证码失败：图片为空")
	}
	return body, ct, nil
}

// SolveCaptcha posts a 4 character answer to the host that issued the
// challenge. On success the challenge is forgotten and the blocked requests
// work again; on failure ErrCaptchaWrong is returned and the attempt counter is
// bumped.
func (c *Client) SolveCaptcha(host, code string) error {
	origin, err := normalizeHost(host)
	if err != nil {
		return err
	}
	code = strings.TrimSpace(code)
	if !captchaCodeRe.MatchString(code) {
		return fmt.Errorf("%w：请输入 4 位字母或数字", ErrCaptchaWrong)
	}
	if !c.HasCaptcha(origin) {
		return errors.New("该账号当前没有待输入的验证码")
	}
	referer := origin + captchaPagePath
	// Deliberately not c.post: that path can re-login on an expired-session
	// hint, and a re-login replaces the cookie jar (and the challenge with it)
	// before the answer is even sent.
	resp, body, err := c.rawWith(http.MethodPost, origin+captchaVerifyPath, nil,
		url.Values{"app": {"0"}, "ucode": {code}}, referer, true)
	if err != nil {
		return err
	}
	if resp == nil {
		return errors.New("提交验证码失败：没有响应")
	}
	// The server serves the same 提示页面 (HTTP 202, title 提示页面) again when
	// the answer is wrong; a solved challenge answers with a normal page.
	stillBlocked := isAntiBotPage(body) || resp.StatusCode == http.StatusAccepted ||
		strings.HasSuffix(resp.Request.URL.Path, captchaPagePath)
	if !stillBlocked {
		c.clearCaptcha(origin)
		return nil
	}
	msg := challengeMessage(body)
	if msg == "" || strings.Contains(msg, "请输入图片中的验证码") {
		msg = "验证码不正确，请重新输入"
	}
	c.captchaMu.Lock()
	if ch := c.captcha[origin]; ch != nil {
		ch.Attempts++
		ch.LastErr = msg
		ch.SeenAt = time.Now()
	}
	c.captchaMu.Unlock()
	if strings.Contains(msg, "验证码不正确") {
		return ErrCaptchaWrong
	}
	return fmt.Errorf("%w：%s", ErrCaptchaWrong, msg)
}

// SolveCaptchaAuto fetches the captcha, recognises it and submits the answer.
// A wrong answer leaves the block in place and gets a fresh image, so tries is
// the number of recognitions to spend (Chaoxing counts the attempts). On
// success the recognised code is returned for the log / dashboard.
func (c *Client) SolveCaptchaAuto(ctx context.Context, host string, tries int, recognizer CaptchaRecognizer) (string, error) {
	if recognizer == nil {
		return "", errors.New("没有配置验证码识别器")
	}
	if tries <= 0 {
		tries = 1
	}
	var lastErr error
	for i := 0; i < tries; i++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		png, _, err := c.CaptchaImage(host)
		if err != nil {
			return "", err
		}
		code, err := recognizer.Recognize(ctx, png)
		if err != nil {
			return "", fmt.Errorf("自动识别失败：%w", err)
		}
		err = c.SolveCaptcha(host, code)
		if err == nil {
			return code, nil
		}
		lastErr = err
		if !errors.Is(err, ErrCaptchaWrong) {
			return code, err
		}
		// Wrong answer: Chaoxing already served a new image, so the next
		// iteration recognises that one instead of replaying the same code.
	}
	return "", lastErr
}

// captchaCodeLen is exported for the UI hint (4 characters, digits/letters).
const CaptchaCodeLen = 4
