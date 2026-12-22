package cx

import (
	"bytes"
	"context"
	"crypto"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"html"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ExamOCR is used to solve the 4 character risk-control captcha that appears
// when an exam page is fetched too quickly. main() wires in the shared
// CaptchaOCR instance; when it is nil the exam flow reports a clear error.
var ExamOCR CaptchaRecognizer

const (
	examMobileHost       = "https://mooc1.chaoxing.com"
	examMobileUABase     = "Mozilla/5.0 (Linux; Android 13; Pixel 7 Build/TQ3A; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/120.0.0.0 Mobile Safari/537.36"
	examMobileUASuffix   = " (device:Pixel 7) Language/zh_CN com.chaoxing.mobile/ChaoXingStudy_3_7.0.6_android_phone_10997_343 (@Kalimdor)_0123456789abcdef0123456789abcdef"
	examUASalt           = "ipL$TkeiEmfy1gTXb2XHrdLN0a@7c^vu"
	examPublicKey2Base64 = "MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQC79d8Ot0hCbxxSISC6x8SCwTBspFSzlLKHJUYqoFNu1TSRaw4hEYkOnvEaL1VyoxV6HXcDrzwYvaFZaZaPQPFnfCHZy5dQwxcmifgSHqS+oKXw40Ys4cVIqnU5d90S7EWSRdBglX489jlqVaNcQSkDx2TYmC+DbAq9FV/BU09ISQIDAQAB"
)

// ExamEntry is one exam shown in the mobile exam list.
type ExamEntry struct {
	ExamID   int64  `json:"examId"`
	Title    string `json:"title,omitempty"`
	EntryURL string `json:"-"`
}

// ExamSubmitResult is the result of finishing an exam.
type ExamSubmitResult struct {
	OK             bool   `json:"ok"`
	Status         string `json:"status,omitempty"`
	Msg            string `json:"msg,omitempty"`
	ConsumeMinutes int    `json:"consumeMinutes,omitempty"`
	SubmitTime     int64  `json:"submitTime,omitempty"`
}

// ExamSession keeps the current question page and the secrets needed to sign
// temp-save / submit requests for one account's active exam.
type ExamSession struct {
	CourseID   int64
	ClazzID    int64
	Cpi        int64
	ExamID     int64
	RelationID string
	Title      string
	CID        string
	SC         string
	HTML       string
}

func examSessionKey(courseID, clazzID, examID int64) string {
	return fmt.Sprintf("%d:%d:%d", courseID, clazzID, examID)
}

func examMobileUserAgent() string {
	sum := md5.Sum([]byte("(schild:" + examUASalt + ")" + examMobileUASuffix))
	return examMobileUABase + " (schild:" + hex.EncodeToString(sum[:]) + ")" + examMobileUASuffix
}

// examHTTP performs one HTTP request with the mobile App User-Agent. It does
// not retry risk-control challenges; examDo handles that.
func (c *Client) examHTTP(method, rawURL string, form url.Values, referer string, xrw string, ajax bool) (*http.Response, []byte, error) {
	var bodyReader io.Reader
	if form != nil {
		bodyReader = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, rawURL, bodyReader)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", examMobileUserAgent())
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	if ajax {
		req.Header.Set("Accept", "application/json, text/javascript, */*; q=0.01")
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
	} else {
		req.Header.Set("Accept", "*/*")
		if xrw != "" {
			req.Header.Set("X-Requested-With", xrw)
		}
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")
		req.Header.Set("Origin", examMobileHost)
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp, nil, err
	}
	return resp, b, nil
}

func examChallengePage(body []byte) bool {
	s := string(body)
	return isAntiBotPage(body) || strings.Contains(s, "processVerify.ac") || strings.Contains(s, "请输入图片中的验证码")
}

func (c *Client) examSolveRiskVerify() error {
	if ExamOCR == nil {
		return errors.New("触发风控验证码，但未配置 OCR 识别器")
	}
	imgURL := examMobileHost + "/exam-ans/processVerifyPng.ac?t=" + strconv.FormatInt(time.Now().UnixMilli(), 10)
	resp, img, err := c.examHTTP(http.MethodGet, imgURL, nil, examMobileHost+"/exam-ans/", "", false)
	if err != nil {
		return fmt.Errorf("获取风控验证码失败: %w", err)
	}
	if resp == nil || resp.StatusCode < 200 || resp.StatusCode >= 300 || len(img) == 0 {
		return fmt.Errorf("获取风控验证码失败（HTTP %d）", statusOf(resp))
	}
	code, err := ExamOCR.Recognize(context.Background(), img)
	if err != nil {
		return fmt.Errorf("识别风控验证码失败: %w", err)
	}
	verifyURL := examMobileHost + "/exam-ans/html/processVerify.ac?app=0&ucode=" + url.QueryEscape(code)
	resp2, vb, err := c.examHTTP(http.MethodGet, verifyURL, nil, examMobileHost+"/exam-ans/", "com.chaoxing.mobile", false)
	if err != nil {
		return fmt.Errorf("提交风控验证码失败: %w", err)
	}
	if resp2 != nil && (resp2.StatusCode < 200 || resp2.StatusCode >= 300) {
		return fmt.Errorf("提交风控验证码失败（HTTP %d）", resp2.StatusCode)
	}
	if examChallengePage(vb) {
		return ErrCaptchaWrong
	}
	return nil
}

func statusOf(resp *http.Response) int {
	if resp == nil {
		return 0
	}
	return resp.StatusCode
}

// examDo performs an exam request and transparently solves the 4 character
// risk-control challenge if it appears.
func (c *Client) examDo(method, rawURL string, form url.Values, referer, xrw string, ajax bool) (*http.Response, []byte, error) {
	var lastErr error
	for try := 0; try < 5; try++ {
		resp, body, err := c.examHTTP(method, rawURL, form, referer, xrw, ajax)
		if err != nil {
			return nil, nil, err
		}
		if !examChallengePage(body) {
			return resp, body, nil
		}
		lastErr = c.examSolveRiskVerify()
		if lastErr != nil {
			return resp, body, lastErr
		}
	}
	if lastErr == nil {
		lastErr = errors.New("风控验证次数过多")
	}
	return nil, nil, lastErr
}

// ------------------------------------------------------------ mobile exam list

// ExamEntries fetches the mobile exam list for a course. Each entry's EntryURL
// carries the one-time enc_task token needed by the task-exam page.
func (c *Client) ExamEntries(courseID, clazzID, cpi int64) ([]ExamEntry, error) {
	u := examMobileHost + "/exam-ans/exam/phone/task-list"
	q := url.Values{"courseId": {i64(courseID)}, "classId": {i64(clazzID)}, "cpi": {i64(cpi)}}
	_, body, err := c.examDo(http.MethodGet, u+"?"+q.Encode(), nil,
		examMobileHost+"/mooc2-ans/mycourse/stu", "com.chaoxing.mobile", false)
	if err != nil {
		return nil, err
	}
	re := regexp.MustCompile(`(?s)<li[^>]*\bdata="([^"]+)"`)
	titleRe := regexp.MustCompile(`(?s)<li[^>]*\bdata="([^"]+)"[^>]*>.*?<p>(.*?)</p>`)
	_ = titleRe
	var out []ExamEntry
	for _, m := range re.FindAllSubmatch(body, -1) {
		raw := html.UnescapeString(string(m[1]))
		parsed, err := url.Parse(raw)
		if err != nil {
			continue
		}
		idStr := parsed.Query().Get("taskrefId")
		id, _ := strconv.ParseInt(idStr, 10, 64)
		if id == 0 {
			continue
		}
		out = append(out, ExamEntry{ExamID: id, EntryURL: raw})
	}
	return out, nil
}

func examHidden(page, id string) string {
	re := regexp.MustCompile(`(?s)<input[^>]*\bid="` + regexp.QuoteMeta(id) + `"[^>]*>`)
	for _, tag := range re.FindAllString(page, -1) {
		if m := regexp.MustCompile(`\bvalue="([^"]*)"`).FindStringSubmatch(tag); len(m) > 1 {
			return html.UnescapeString(m[1])
		}
	}
	return ""
}

func examPageText(body []byte) string {
	if m := regexp.MustCompile(`(?s)class="blankTips"[^>]*>(.*?)</p>`).FindSubmatch(body); len(m) > 1 {
		return strings.TrimSpace(html.UnescapeString(string(m[1])))
	}
	return strings.TrimSpace(visibleText(body))
}

// ---------------------------------------------------------------- captcha

func examMD5(s string) string {
	h := md5.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}

func examUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func examUnwrapJSONP(b []byte) []byte {
	re := regexp.MustCompile(`(?s)^[^(]*\((.*)\)\s*$`)
	if m := re.FindSubmatch(bytes.TrimSpace(b)); len(m) > 1 {
		return m[1]
	}
	return bytes.TrimSpace(b)
}

func (c *Client) examFetchImage(rawURL, referer string) (image.Image, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", examMobileUserAgent())
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("下载验证码图片失败（HTTP %d）", resp.StatusCode)
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	return img, err
}

func examAbsDiff(a, b int) float64 {
	if a > b {
		return float64(a - b)
	}
	return float64(b - a)
}

// examSolveSlide compares the puzzle piece with the background image. The
// submitted x coordinate is the CSS left of the piece container, i.e. the
// background match position minus the cutout image's transparent left margin.
func examSolveSlide(shade, cut image.Image) (int, error) {
	sb := shade.Bounds()
	cb := cut.Bounds()
	minX, minY, maxX, maxY := cb.Max.X, cb.Max.Y, cb.Min.X, cb.Min.Y
	alpha := func(x, y int) uint32 { _, _, _, a := cut.At(x, y).RGBA(); return a }
	for y := cb.Min.Y; y < cb.Max.Y; y++ {
		for x := cb.Min.X; x < cb.Max.X; x++ {
			if alpha(x, y) > 0x8000 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if minX > maxX || minY > maxY {
		return 0, errors.New("验证码拼图片为空")
	}
	pw, ph := maxX-minX+1, maxY-minY+1
	bestX, bestScore := -1, 1e18
	for x := sb.Min.X; x+pw <= sb.Max.X; x++ {
		var sum, cnt float64
		for dy := 0; dy < ph; dy++ {
			for dx := 0; dx < pw; dx++ {
				if alpha(minX+dx, minY+dy) <= 0x8000 {
					continue
				}
				cr, cg, cb2, _ := cut.At(minX+dx, minY+dy).RGBA()
				sr, sg, sb2, _ := shade.At(x+dx, sb.Min.Y+minY+dy).RGBA()
				sum += examAbsDiff(int(cr>>8), int(sr>>8)) + examAbsDiff(int(cg>>8), int(sg>>8)) + examAbsDiff(int(cb2>>8), int(sb2>>8))
				cnt += 3
			}
		}
		if cnt == 0 {
			continue
		}
		score := sum / cnt
		if score < bestScore {
			bestScore = score
			bestX = x
		}
	}
	if bestX < 0 {
		return 0, errors.New("无法定位拼图缺口")
	}
	return bestX - minX, nil
}

func (c *Client) examCaptchaValidate(captchaID string) (string, error) {
	if strings.TrimSpace(captchaID) == "" {
		return "", errors.New("考试页面缺少验证码参数")
	}
	referer := examMobileHost + "/exam-ans/exam/phone/start"
	const typ = "slide"
	const version = "1.1.23"
	confURL := "https://captcha.chaoxing.com/captcha/v1/get/conf"
	_, body, err := c.get(confURL, url.Values{
		"captchaId": {captchaID}, "version": {version}, "callback": {"cx_captcha_function"},
	}, referer)
	if err != nil {
		return "", err
	}
	var conf struct {
		T int64 `json:"t"`
	}
	if err := json.Unmarshal(examUnwrapJSONP(body), &conf); err != nil {
		return "", fmt.Errorf("解析验证码配置失败: %w", err)
	}
	ts := strconv.FormatInt(conf.T, 10)
	for try := 0; try < 5; try++ {
		key := examMD5(ts + examUUID())
		token := examMD5(ts+captchaID+typ+key) + ":" + strconv.FormatInt(conf.T+300000, 10)
		iv := examMD5(captchaID + typ + strconv.FormatInt(time.Now().UnixMilli(), 10) + examUUID())
		imgURL := "https://captcha.chaoxing.com/captcha/v1/get/verification/image"
		_, imgBody, err := c.get(imgURL, url.Values{
			"captchaId": {captchaID}, "type": {typ}, "version": {version},
			"captchaKey": {key}, "token": {token}, "referer": {referer}, "iv": {iv},
			"callback": {"cx_captcha_function"},
		}, referer)
		if err != nil {
			return "", err
		}
		var ir struct {
			Token string `json:"token"`
			VO    struct {
				Type        string `json:"type"`
				ShadeImage  string `json:"shadeImage"`
				CutoutImage string `json:"cutoutImage"`
				OriginImage string `json:"originImage"`
				Context     string `json:"context"`
			} `json:"imageVerificationVo"`
		}
		if err := json.Unmarshal(examUnwrapJSONP(imgBody), &ir); err != nil {
			return "", fmt.Errorf("解析验证码图片信息失败: %w", err)
		}
		if ir.VO.Type != "" && ir.VO.Type != typ {
			return "", fmt.Errorf("暂不支持的考试验证码类型: %s", ir.VO.Type)
		}
		if ir.VO.ShadeImage == "" || ir.VO.CutoutImage == "" {
			return "", errors.New("验证码图片字段缺失")
		}
		shade, err := c.examFetchImage(ir.VO.ShadeImage, referer)
		if err != nil {
			return "", err
		}
		cut, err := c.examFetchImage(ir.VO.CutoutImage, referer)
		if err != nil {
			return "", err
		}
		x, err := examSolveSlide(shade, cut)
		if err != nil {
			continue
		}
		checkURL := "https://captcha.chaoxing.com/captcha/v1/check/verification/result"
		_, checkBody, err := c.get(checkURL, url.Values{
			"captchaId": {captchaID}, "type": {typ}, "token": {ir.Token}, "coordinate": {"[]"},
			"runEnv": {"10"}, "version": {version}, "t": {"c"}, "iv": {iv},
			"textClickArr": {fmt.Sprintf(`[{"x":%d}]`, x)}, "callback": {"cx_captcha_function"},
		}, referer)
		if err != nil {
			return "", err
		}
		var chk struct {
			Result    bool   `json:"result"`
			ExtraData string `json:"extraData"`
		}
		if err := json.Unmarshal(examUnwrapJSONP(checkBody), &chk); err != nil {
			return "", fmt.Errorf("解析验证码校验结果失败: %w", err)
		}
		if chk.Result {
			var extra struct {
				Validate string `json:"validate"`
			}
			_ = json.Unmarshal([]byte(chk.ExtraData), &extra)
			if extra.Validate == "" {
				return "", errors.New("验证码通过但没有返回 validate")
			}
			return extra.Validate, nil
		}
	}
	return "", errors.New("验证码自动识别多次未通过")
}

// ------------------------------------------------------------ SSO identity

func examLoadPublicKey() (*rsa.PublicKey, error) {
	der, err := base64.StdEncoding.DecodeString(examPublicKey2Base64)
	if err != nil {
		return nil, err
	}
	key, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	pub, ok := key.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("考试公钥不是 RSA 公钥")
	}
	return pub, nil
}

func examRSAEncryptChunks(pub *rsa.PublicKey, plain []byte) (string, error) {
	const chunk = 117 // 1024 bit key, PKCS#1 v1.5 padding -> 117 bytes plaintext
	var out []byte
	for len(plain) > 0 {
		n := chunk
		if len(plain) < n {
			n = len(plain)
		}
		enc, err := rsa.EncryptPKCS1v15(rand.Reader, pub, plain[:n])
		if err != nil {
			return "", err
		}
		out = append(out, enc...)
		plain = plain[n:]
	}
	return base64.StdEncoding.EncodeToString(out), nil
}

func examPublicDecryptStrip(pub *rsa.PublicKey, cipher []byte) []byte {
	k := pub.Size()
	if len(cipher) != k {
		return nil
	}
	c := new(big.Int).SetBytes(cipher)
	m := new(big.Int).Exp(c, big.NewInt(int64(pub.E)), pub.N)
	out := make([]byte, k)
	m.FillBytes(out)
	// PKCS#1 v1.5 type 1 padding: 00 01 FF ... FF 00 payload
	if len(out) < 11 || out[0] != 0 || out[1] != 1 {
		return nil
	}
	i := 2
	for i < len(out) && out[i] == 0xff {
		i++
	}
	if i >= len(out) || out[i] != 0 {
		return nil
	}
	return out[i+1:]
}

func (c *Client) examIdentity() (cid, sc string, err error) {
	c.identityMu.Lock()
	defer c.identityMu.Unlock()
	if c.examIdentityCache != nil && time.Since(c.examIdentityCache.at) < 12*time.Hour {
		return c.examIdentityCache.cid, c.examIdentityCache.sc, nil
	}
	pub, err := examLoadPublicKey()
	if err != nil {
		return "", "", err
	}
	dev := map[string]any{
		"platform": "android", "app_name": "com.chaoxing.mobile", "app_ver": "7.0.6",
		"mediaDrmId": "unknown", "cdtype": "phone", "os_name": "Android", "os_ver": "13",
		"os_lang": "zh_CN", "cpu_ar": "arm64-v8a", "resolution": "1080x2400",
		"brand": "google", "hardware": "panther", "board": "panther", "dpi": "420",
		"device_id": "0123456789abcdef", "oaid": "", "cdid": "",
		"time_stamp": time.Now().UnixMilli(),
	}
	plain, _ := json.Marshal(dev)
	data, err := examRSAEncryptChunks(pub, plain)
	if err != nil {
		return "", "", err
	}
	_, body, err := c.post("https://sso.chaoxing.com/apis/login/userLogin4Uname.do?_from=passport", nil,
		url.Values{"data": {data}}, "https://www.chaoxing.com/")
	if err != nil {
		return "", "", err
	}
	var root struct {
		Msg struct {
			ClientID string `json:"clientId"`
		} `json:"msg"`
	}
	if err := json.Unmarshal(body, &root); err != nil {
		return "", "", fmt.Errorf("解析 SSO 响应失败: %w", err)
	}
	if root.Msg.ClientID == "" {
		return "", "", errors.New("SSO 未返回 clientId")
	}
	raw, err := base64.StdEncoding.DecodeString(root.Msg.ClientID)
	if err != nil {
		return "", "", err
	}
	dec := examPublicDecryptStrip(pub, raw)
	var info struct {
		CID string `json:"cid"`
		SC  string `json:"sc"`
		T   string `json:"_t"`
	}
	if len(dec) == 0 || json.Unmarshal(dec, &info) != nil || info.CID == "" || info.SC == "" {
		return "", "", errors.New("无法解析 clientId")
	}
	c.examIdentityCache = &examIdentityCacheEntry{cid: info.CID, sc: info.SC, at: time.Now()}
	return info.CID, info.SC, nil
}

// ------------------------------------------------------------ signing

func examLoadPrivateKey() (*rsa.PrivateKey, error) {
	path := strings.TrimSpace(os.Getenv("CX_EXAM_KEY"))
	if path == "" {
		path = "exam_key.pem"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取考试签名私钥 %s 失败: %w（可通过 CX_EXAM_KEY 指定）", path, err)
	}
	block, _ := pem.Decode(b)
	if block == nil {
		return nil, fmt.Errorf("%s 不是有效的 PEM 私钥", path)
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if rk, ok := k.(*rsa.PrivateKey); ok {
			return rk, nil
		}
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	return nil, fmt.Errorf("%s 不是 RSA 私钥", path)
}

func examSignToken(priv *rsa.PrivateKey, data map[string]string) string {
	keys := make([]string, 0, len(data))
	for k := range data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb bytes.Buffer
	for _, k := range keys {
		sb.WriteString(k)
		sb.WriteString(data[k])
	}
	h := sha256.Sum256(sb.Bytes())
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, h[:])
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(sig)
}

func examMakeSignature(priv *rsa.PrivateKey, sc, cid, param string) (paramToken, cxtime, signt string) {
	data := map[string]string{"param": param}
	paramToken = examSignToken(priv, data)
	cxtime = strconv.FormatInt(time.Now().UnixMilli(), 10)
	m := map[string]string{
		"param": param, "paramToken": paramToken, "cxtime": cxtime, "cxcid": cid,
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb bytes.Buffer
	for _, k := range keys {
		sb.WriteString(k)
		sb.WriteString(m[k])
	}
	sb.WriteString(sc)
	signt = examMD5(sb.String())
	return
}

// ------------------------------------------------------------ HTML parsing

func examFormHTML(page string) string {
	i := strings.Index(page, `id="submitTest"`)
	if i < 0 {
		return page
	}
	start := strings.LastIndex(page[:i], "<form")
	if start < 0 {
		start = i
	}
	if j := strings.Index(page[i:], `</form>`); j >= 0 {
		return page[start : i+j]
	}
	return page[start:]
}

var examAttrRe = regexp.MustCompile(`(?is)([a-zA-Z_:][-a-zA-Z0-9_:.]*)\s*=\s*(?:"([^"]*)"|'([^']*)')`)

func examTagAttrs(tag string) map[string]string {
	out := map[string]string{}
	for _, m := range examAttrRe.FindAllStringSubmatch(tag, -1) {
		v := m[2]
		if v == "" {
			v = m[3]
		}
		out[strings.ToLower(m[1])] = html.UnescapeString(v)
	}
	return out
}

func examParseInputs(page string) url.Values {
	vals := url.Values{}
	form := examFormHTML(page)
	for _, tag := range workInputRe.FindAllString(form, -1) {
		attrs := examTagAttrs(tag)
		name := attrs["name"]
		if name == "" {
			continue
		}
		typ := strings.ToLower(attrs["type"])
		if typ == "checkbox" || typ == "radio" || typ == "submit" || typ == "button" {
			continue
		}
		vals.Add(name, attrs["value"])
	}
	return vals
}

func examStripTags(s string) string {
	s = regexp.MustCompile(`(?s)<[^>]*>`).ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	s = regexp.MustCompile(`\s+`).ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func examGrab(page, re string) string {
	if m := regexp.MustCompile(re).FindStringSubmatch(page); len(m) > 1 {
		return m[1]
	}
	return ""
}

func examAttrGrab(tag, attr string) string {
	re := regexp.MustCompile(`(?is)\b` + regexp.QuoteMeta(attr) + `\s*=\s*"([^"]*)"`)
	if m := re.FindStringSubmatch(tag); len(m) > 1 {
		return html.UnescapeString(m[1])
	}
	return ""
}

func examParseQuestion(page string) (q WorkQuestion, index int, indexOK bool) {
	q.ID = examGrab(page, `name="questionId"[^>]*value="([^"]+)"`)
	if q.ID == "" {
		q.ID = examGrab(page, `id="questionId"[^>]*value="([^"]+)"`)
	}
	typeStr := examGrab(page, `name="type`+regexp.QuoteMeta(q.ID)+`"[^>]*value="([^"]*)"`)
	q.Type, _ = strconv.Atoi(strings.TrimSpace(typeStr))
	q.TypeName = html.UnescapeString(examGrab(page, `name="typeName`+regexp.QuoteMeta(q.ID)+`"[^>]*value="([^"]*)"`))
	if s := examGrab(page, `name="start"[^>]*value="([^"]*)"`); s != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
			index = n
			indexOK = true
		}
	}
	// Stem: div.tit block. The optional phone-questionExplanation div holds
	// section notes such as "题型说明：1题1分" and must be removed first so the
	// non-greedy div match reaches the actual question text.
	examPage := regexp.MustCompile(`(?s)<div[^>]*class="[^"]*phone-questionExplanation[^"]*"[^>]*>.*?</div>`).ReplaceAllString(page, "")
	tit := examGrab(examPage, `(?s)<div class="tit">(.*?)</div>`)
	if tit != "" {
		tit = regexp.MustCompile(`(?s)<h3>.*?</h3>`).ReplaceAllString(tit, "")
		tit = regexp.MustCompile(`(?s)<span style="color: #999[^"]*"[^>]*>.*?</span>`).ReplaceAllString(tit, "")
		tit = examStripTags(tit)
		tit = regexp.MustCompile(`^(单选题|多选题|判断题|填空题)\s*（共\d+题，[\d.]+分）\s*`).ReplaceAllString(tit, "")
		tit = regexp.MustCompile(`^\d+\.\s*`).ReplaceAllString(tit, "")
		q.Title = strings.TrimSpace(tit)
	}
	optRe := regexp.MustCompile(`(?s)<div class="([^"]*(?:singleChoice|multiChoice|judge|trueOrFalse|answerList)[^"]*)"[^>]*\bname="([^"]*)"[^>]*>\s*(?:<span class="No">([^<]*)</span>)?\s*<div class="answerInfo">(.*?)</div>\s*</div>`)
	for _, m := range optRe.FindAllStringSubmatch(page, -1) {
		q.Options = append(q.Options, WorkOption{
			Value: m[2],
			Label: strings.TrimSpace(html.UnescapeString(m[3])),
			Text:  examStripTags(m[4]),
		})
	}
	return q, index, indexOK
}

func examParsePage(pageHTML string, session *ExamSession) (*ExamPage, error) {
	if !strings.Contains(pageHTML, "questionWrap") || !strings.Contains(pageHTML, "submitTest") {
		msg := examPageText([]byte(pageHTML))
		if msg == "" {
			msg = "考试页面格式异常"
		}
		return nil, errors.New(msg)
	}
	q, index, indexOK := examParseQuestion(pageHTML)
	if q.ID == "" {
		return nil, errors.New("未能解析到考试题目")
	}
	if !indexOK {
		index = 0
	}
	total := 0
	if m := regexp.MustCompile(`当前第\s*\d+\s*题[^0-9]*共\s*(\d+)\s*题`).FindStringSubmatch(pageHTML); len(m) > 1 {
		total, _ = strconv.Atoi(m[1])
	}
	if total == 0 {
		if m := regexp.MustCompile(`(?s)>\s*\d+\s*/\s*(\d+)\s*<`).FindStringSubmatch(pageHTML); len(m) > 1 {
			total, _ = strconv.Atoi(m[1])
		}
	}
	if total == 0 {
		total = index + 1
	}
	remaining := 0
	if m := regexp.MustCompile(`var\s+maxtime\s*=\s*(\d+)`).FindStringSubmatch(pageHTML); len(m) > 1 {
		remaining, _ = strconv.Atoi(m[1])
	}
	if remaining == 0 {
		if m := regexp.MustCompile(`id="remainTime"[^>]*value="(\d+)"`).FindStringSubmatch(pageHTML); len(m) > 1 {
			remaining, _ = strconv.Atoi(m[1])
		}
	}
	q.Number = index + 1
	title := ""
	if session != nil {
		title = session.Title
	}
	return &ExamPage{
		ExamID:        session.ExamID,
		Title:         title,
		Index:         index,
		Number:        index + 1,
		Total:         total,
		QuestionCount: total,
		Remaining:     remaining,
		Questions:     []WorkQuestion{q},
	}, nil
}

// ExamPage is the single current exam question returned to the console.
type ExamPage struct {
	ExamID        int64          `json:"examId"`
	Title         string         `json:"title,omitempty"`
	Status        string         `json:"status,omitempty"`
	Index         int            `json:"index"`
	Number        int            `json:"number"`
	Total         int            `json:"total"`
	QuestionCount int            `json:"questionCount"`
	Remaining     int            `json:"remaining"`
	ReadOnly      bool           `json:"readOnly,omitempty"`
	Questions     []WorkQuestion `json:"questions"`
	PresetCount   int            `json:"presetCount,omitempty"`
}

func examExtractQidAnswer(data string) string {
	re := regexp.MustCompile(`(?:^|&)questionId=(\d+(?:%2[Cc]\d+)*)(?:&|$)`)
	m := re.FindStringSubmatch(data)
	if len(m) < 2 {
		return ""
	}
	qidsStr, _ := url.QueryUnescape(m[1])
	vals := map[string]string{}
	for _, pair := range strings.Split(data, "&") {
		i := strings.Index(pair, "=")
		if i < 0 {
			continue
		}
		k, _ := url.QueryUnescape(strings.ReplaceAll(pair[:i], "+", " "))
		v, _ := url.QueryUnescape(strings.ReplaceAll(pair[i+1:], "+", " "))
		vals[k] = v
	}
	var parts []string
	for _, qid := range strings.Split(qidsStr, ",") {
		qid = strings.TrimSpace(qid)
		var val string
		if bn, ok := vals["blankNum"+qid]; ok {
			for _, bi := range strings.Split(bn, ",") {
				bi = strings.TrimSpace(bi)
				if bi == "" {
					continue
				}
				val += vals["answer"+qid+bi]
			}
		} else if v, ok := vals["answer"+qid]; ok {
			val = v
		} else if v, ok := vals["answers"+qid]; ok {
			val = v
		}
		if r := []rune(val); len(r) > 200 {
			val = string(r[:200])
		}
		parts = append(parts, qid+"-"+val)
	}
	return strings.Join(parts, "")
}

// ------------------------------------------------------------ start/next/submit

func examEntryURL(c *Client, courseID, clazzID, cpi, examID int64) (string, string, error) {
	entries, err := c.ExamEntries(courseID, clazzID, cpi)
	if err != nil {
		return "", "", err
	}
	for _, e := range entries {
		if e.ExamID == examID {
			return e.EntryURL, "", nil
		}
	}
	return "", "", fmt.Errorf("未在手机端考试列表中找到考试 %d", examID)
}

// StartExam enters an exam through the mobile H5 flow: solve the start
// captcha, obtain the session-bound cid/sc from SSO, sign the start request
// with the bundled RSA key and return the first question page.
func (c *Client) StartExam(courseID, clazzID, cpi, examID int64) (*ExamPage, error) {
	entryURL, _, err := examEntryURL(c, courseID, clazzID, cpi, examID)
	if err != nil {
		return nil, err
	}
	taskListReferer := examMobileHost + "/exam-ans/exam/phone/task-list?courseId=" + i64(courseID) + "&classId=" + i64(clazzID) + "&cpi=" + i64(cpi)
	_, taskPage, err := c.examDo(http.MethodGet, entryURL, nil, taskListReferer, "com.chaoxing.mobile", false)
	if err != nil {
		return nil, err
	}
	taskHTML := string(taskPage)
	if strings.Contains(taskHTML, "只允许") || strings.Contains(taskHTML, "无权限") {
		return nil, errors.New(examPageText(taskPage))
	}
	relationID := examHidden(taskHTML, "testUserRelationId")
	if relationID == "" {
		m := regexp.MustCompile(`examAnswerId=(\d+)`).FindStringSubmatch(taskHTML)
		if len(m) > 1 {
			relationID = m[1]
		}
	}
	if relationID == "" {
		return nil, errors.New("考试入口缺少 examAnswerId")
	}
	title := examGrab(taskHTML, `考试名称[^<]*</td>\s*<td[^>]*>\s*<span[^>]*>([^<]+)</span>`)
	if title == "" {
		title = examGrab(taskHTML, `aria-label='考试名称[：:]\s*([^']+)'`)
	}
	title = strings.TrimSpace(html.UnescapeString(title))

	captchaID := examHidden(taskHTML, "captchaCaptchaId")
	captchaCheck := examHidden(taskHTML, "captchaCheck")
	validate := ""
	if captchaCheck == "1" || captchaID != "" {
		validate, err = c.examCaptchaValidate(captchaID)
		if err != nil {
			return nil, err
		}
	}

	cid, sc, err := c.examIdentity()
	if err != nil {
		return nil, err
	}
	priv, err := examLoadPrivateKey()
	if err != nil {
		return nil, err
	}
	param := "startExam_" + relationID + "-" + i64(clazzID)
	paramToken, cxtime, signt := examMakeSignature(priv, sc, cid, param)
	q := url.Values{
		"courseId": {i64(courseID)}, "classId": {i64(clazzID)}, "examId": {i64(examID)},
		"source": {"0"}, "examAnswerId": {relationID}, "cpi": {i64(cpi)},
		"keyboardDisplayRequiresUserAction": {"1"}, "faceDetectionResult": {""},
		"captchavalidate": {validate}, "jt": {"0"}, "_v": {strconv.FormatInt(time.Now().UnixMilli(), 10)},
		"cxcid": {cid}, "cxtime": {cxtime}, "signt": {signt},
		"_signcode": {"1"}, "_signc": {"1"}, "_signe": {"0"}, "signk": {paramToken},
	}
	startURL := examMobileHost + "/exam-ans/exam/phone/start?" + q.Encode()
	_, pageBody, err := c.examDo(http.MethodGet, startURL, nil, taskListReferer, "com.chaoxing.mobile", false)
	if err != nil {
		return nil, err
	}
	pageHTML := string(pageBody)
	if strings.Contains(pageHTML, "访问异常") || strings.Contains(pageHTML, "安全验证不通过") || strings.Contains(pageHTML, "只允许手机") {
		return nil, errors.New(examPageText(pageBody))
	}
	session := &ExamSession{
		CourseID: courseID, ClazzID: clazzID, Cpi: cpi, ExamID: examID,
		RelationID: relationID, Title: title, CID: cid, SC: sc, HTML: pageHTML,
	}
	page, err := examParsePage(pageHTML, session)
	if err != nil {
		return nil, err
	}
	if title != "" {
		page.Title = title
	}
	c.examMu.Lock()
	if c.examSessions == nil {
		c.examSessions = map[string]*ExamSession{}
	}
	c.examSessions[examSessionKey(courseID, clazzID, examID)] = session
	c.examMu.Unlock()
	return page, nil
}

func (c *Client) examSession(courseID, clazzID, examID int64) (*ExamSession, error) {
	c.examMu.Lock()
	defer c.examMu.Unlock()
	key := examSessionKey(courseID, clazzID, examID)
	s := c.examSessions[key]
	if s == nil {
		return nil, errors.New("考试会话不存在（服务重启或尚未开始考试）")
	}
	return s, nil
}

func examBuildForm(pageHTML string, session *ExamSession, q WorkQuestion, values []string) (url.Values, string, error) {
	if q.Type == 1 {
		sort.Strings(values)
	}
	answer := strings.Join(values, "")
	fv := examParseInputs(pageHTML)
	fv.Del("answer" + q.ID)
	fv.Del("answers" + q.ID)
	if q.Type == 1 {
		fv.Set("answers"+q.ID, answer)
	} else {
		fv.Set("answer"+q.ID, answer)
	}
	serialized := fv.Encode()
	extracted := examExtractQidAnswer(serialized)
	enterPageTime := examHidden(pageHTML, "enterPageTime")
	if enterPageTime == "" {
		enterPageTime = examGrab(pageHTML, `name="enterPageTime"[^>]*value="([^"]*)"`)
	}
	param := "submitExam_" + session.RelationID + "-" + i64(session.ClazzID) + "-" + enterPageTime + "-" + extracted
	return fv, param, nil
}

func (c *Client) examPostSave(session *ExamSession, pageHTML string, fv url.Values, param string, tempSave bool) (string, []byte, error) {
	priv, err := examLoadPrivateKey()
	if err != nil {
		return "", nil, err
	}
	paramToken, cxtime, signt := examMakeSignature(priv, session.SC, session.CID, param)
	query := url.Values{
		"classId": {i64(session.ClazzID)}, "courseId": {i64(session.CourseID)},
		"testPaperId": {i64(session.ExamID)}, "testUserRelationId": {session.RelationID},
		"cpi": {i64(session.Cpi)}, "version": {"1"},
	}
	ts := "false"
	if tempSave {
		ts = "true"
	}
	postURL := examMobileHost + "/exam-ans/exam/test/reVersionSubmitTestNew?" + query.Encode() + "&tempSave=" + ts +
		"&_csign=1&_signcode=1&_signc=1&_signe=0&_signk=" + url.QueryEscape(paramToken) +
		"&_cxcid=" + session.CID + "&_cxtime=" + cxtime + "&_signt=" + signt
	bodyVals := fv
	bodyVals.Set("cxcid", session.CID)
	bodyVals.Set("cxtime", cxtime)
	bodyVals.Set("signt", signt)
	bodyVals.Set("signk", paramToken)
	referer := examMobileHost + "/exam-ans/exam/test/reVersionTestStartNew?courseId=" + i64(session.CourseID) +
		"&classId=" + i64(session.ClazzID) + "&tId=" + i64(session.ExamID) + "&id=" + session.RelationID + "&isphone=true"
	_, respBody, err := c.examDo(http.MethodPost, postURL, bodyVals, referer, "", true)
	if err != nil {
		return "", nil, err
	}
	var rj struct {
		Status any    `json:"status"`
		Msg    string `json:"msg"`
		Data   any    `json:"data"`
	}
	if err := json.Unmarshal(respBody, &rj); err != nil {
		return "", respBody, fmt.Errorf("考试保存接口返回异常: %.200s", string(respBody))
	}
	st := fmt.Sprint(rj.Status)
	if st != "success" {
		return "", respBody, fmt.Errorf("考试保存失败: %s", firstNonEmpty(rj.Msg, st))
	}
	switch d := rj.Data.(type) {
	case string:
		return d, respBody, nil
	case map[string]any:
		if _, ok := d["finalSubmitTime"].(float64); ok {
			return "", respBody, nil
		}
		return "", respBody, nil
	default:
		return "", respBody, nil
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// NextExamQuestion saves the current answer with tempSave=true and loads the
// next question.
func (c *Client) NextExamQuestion(courseID, clazzID, cpi, examID int64, qid string, values []string) (*ExamPage, error) {
	session, err := c.examSession(courseID, clazzID, examID)
	if err != nil {
		return nil, err
	}
	pageHTML := session.HTML
	q, index, _ := examParseQuestion(pageHTML)
	if q.ID == "" {
		return nil, errors.New("当前考试页面没有题目")
	}
	if qid != "" && qid != q.ID {
		return nil, fmt.Errorf("当前题目已变化（页面 %s，请求 %s）", q.ID, qid)
	}
	fv, param, err := examBuildForm(pageHTML, session, q, values)
	if err != nil {
		return nil, err
	}
	data, _, err := c.examPostSave(session, pageHTML, fv, param, true)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(data, "|")
	if len(parts) < 3 {
		return nil, fmt.Errorf("考试保存接口返回数据异常: %q", data)
	}
	nextURL := examMobileHost + "/exam-ans/exam/test/reVersionTestStartNew?keyboardDisplayRequiresUserAction=1" +
		"&courseId=" + i64(courseID) + "&classId=" + i64(clazzID) + "&source=0&imei=&tId=" + i64(examID) +
		"&id=" + session.RelationID + "&p=1&start=" + strconv.Itoa(index+1) + "&cpi=" + i64(cpi) + "&isphone=true" +
		"&remainTimeParam=" + url.QueryEscape(parts[1]) +
		"&relationAnswerLastUpdateTime=" + url.QueryEscape(parts[0]) +
		"&enc=" + url.QueryEscape(parts[2])
	_, nextBody, err := c.examDo(http.MethodGet, nextURL, nil,
		examMobileHost+"/exam-ans/exam/phone/task-list?courseId="+i64(courseID)+"&classId="+i64(clazzID)+"&cpi="+i64(cpi),
		"com.chaoxing.mobile", false)
	if err != nil {
		return nil, err
	}
	nextHTML := string(nextBody)
	page, err := examParsePage(nextHTML, session)
	if err != nil {
		return nil, err
	}
	session.HTML = nextHTML
	return page, nil
}

// SubmitExam saves the current question's answer and finalizes the exam.
func (c *Client) SubmitExam(courseID, clazzID, cpi, examID int64, qid string, values []string) (*ExamSubmitResult, error) {
	session, err := c.examSession(courseID, clazzID, examID)
	if err != nil {
		return nil, err
	}
	pageHTML := session.HTML
	q, _, _ := examParseQuestion(pageHTML)
	if q.ID == "" {
		return nil, errors.New("当前考试页面没有题目")
	}
	if qid != "" && qid != q.ID {
		return nil, fmt.Errorf("当前题目已变化（页面 %s，请求 %s）", q.ID, qid)
	}
	fv, param, err := examBuildForm(pageHTML, session, q, values)
	if err != nil {
		return nil, err
	}
	_, respBody, err := c.examPostSave(session, pageHTML, fv, param, false)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Status         string `json:"status"`
		Msg            string `json:"msg"`
		ConsumeMinutes int    `json:"consumeMinutes"`
		Data           struct {
			FinalSubmitTime int64 `json:"finalSubmitTime"`
		} `json:"data"`
	}
	_ = json.Unmarshal(respBody, &raw)
	c.examMu.Lock()
	delete(c.examSessions, examSessionKey(courseID, clazzID, examID))
	c.examMu.Unlock()
	c.InvalidateCourse(courseID, clazzID)
	return &ExamSubmitResult{
		OK:             raw.Status == "success",
		Status:         raw.Status,
		Msg:            raw.Msg,
		ConsumeMinutes: raw.ConsumeMinutes,
		SubmitTime:     raw.Data.FinalSubmitTime,
	}, nil
}
