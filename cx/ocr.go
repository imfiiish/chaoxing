package cx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// CaptchaRecognizer turns one captcha image into the text a human would type.
// The dashboard's auto solver uses CaptchaOCR; tests can plug in a fake.
type CaptchaRecognizer interface {
	Recognize(ctx context.Context, png []byte) (string, error)
}

// CaptchaOCR recognises Chaoxing's 4 character captcha with the optional
// Python helper (tools/captcha_ocr.py, ddddocr). The helper lives in a uv
// virtualenv so the Go binary has no OCR dependency of its own.
type CaptchaOCR struct {
	Python  string        // python interpreter inside the venv
	Script  string        // absolute path of tools/captcha_ocr.py
	Timeout time.Duration // per recognition, model loading included
	Charset string        // narrows ddddocr's output alphabet
}

// NewCaptchaOCR resolves the interpreter and helper script. It never fails:
// when the venv is missing the caller gets a recogniser whose errors explain
// how to install it (tools/setup_ocr.sh).
func NewCaptchaOCR() *CaptchaOCR {
	root := findOCRRoot()
	o := &CaptchaOCR{
		Python:  strings.TrimSpace(os.Getenv("CX_OCR_PYTHON")),
		Script:  strings.TrimSpace(os.Getenv("CX_OCR_SCRIPT")),
		Timeout: 45 * time.Second,
		Charset: strings.TrimSpace(os.Getenv("CX_OCR_CHARSET")),
	}
	if seconds, err := strconv.Atoi(strings.TrimSpace(os.Getenv("CX_OCR_TIMEOUT"))); err == nil && seconds > 0 {
		o.Timeout = time.Duration(seconds) * time.Second
	}
	if o.Script == "" && root != "" {
		o.Script = filepath.Join(root, "tools", "captcha_ocr.py")
	}
	if o.Python == "" && root != "" {
		if vendored := filepath.Join(root, ".venv", "bin", "python"); fileExists(vendored) {
			o.Python = vendored
		}
	}
	if o.Python == "" {
		o.Python = "python3"
	}
	return o
}

// findOCRRoot walks up from the working directory and the executable looking
// for tools/captcha_ocr.py, so `run.sh` and an installed binary both work.
func findOCRRoot() string {
	var starts []string
	if wd, err := os.Getwd(); err == nil {
		starts = append(starts, wd)
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		starts = append(starts, filepath.Dir(exe))
	}
	for _, dir := range starts {
		for i := 0; i < 5; i++ {
			if fileExists(filepath.Join(dir, "tools", "captcha_ocr.py")) {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return ""
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// Available checks that the interpreter can import ddddocr. It is meant for a
// status endpoint, not for the hot path.
func (o *CaptchaOCR) Available(ctx context.Context) error {
	if o == nil || o.Script == "" {
		return errors.New("找不到 tools/captcha_ocr.py")
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, o.Python, o.Script, "--check")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("检查验证码识别器超时（%s）", o.Timeout)
	}
	if err != nil {
		return fmt.Errorf("%s", ocrExecError(err, stderr.String()))
	}
	var res ocrResult
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &res); err != nil {
		return fmt.Errorf("验证码识别器返回了无法解析的结果：%s", truncateForError(stdout.String()))
	}
	if res.Error != "" {
		return errors.New(res.Error)
	}
	return nil
}

// Recognize runs the helper once and returns the recognised text.
func (o *CaptchaOCR) Recognize(ctx context.Context, png []byte) (string, error) {
	if o == nil || o.Script == "" {
		return "", errors.New("找不到 tools/captcha_ocr.py，无法自动识别验证码")
	}
	if len(png) == 0 {
		return "", errors.New("验证码图片为空")
	}
	ctx, cancel := context.WithTimeout(ctx, o.Timeout)
	defer cancel()

	args := []string{o.Script}
	if o.Charset != "" {
		args = append(args, "--charset", o.Charset)
	}
	cmd := exec.CommandContext(ctx, o.Python, args...)
	cmd.Stdin = bytes.NewReader(png)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return "", fmt.Errorf("验证码识别超时（%s）", o.Timeout)
	}

	var res ocrResult
	parseErr := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &res)
	if err != nil {
		return "", errors.New(ocrExecError(err, stderr.String()))
	}
	if parseErr != nil {
		return "", fmt.Errorf("验证码识别器返回了无法解析的结果：%s", truncateForError(stdout.String()+stderr.String()))
	}
	if res.Error != "" {
		return "", errors.New(res.Error)
	}
	code := strings.TrimSpace(res.Code)
	if !captchaCodeRe.MatchString(code) {
		return "", fmt.Errorf("识别结果不是 4 位字母或数字：%q", truncateForError(code))
	}
	return code, nil
}

type ocrResult struct {
	Code  string `json:"code"`
	Error string `json:"error"`
	OK    bool   `json:"ok"`
}

// ocrExecError turns a failed exec into something a dashboard user can act on.
func ocrExecError(err error, stderr string) string {
	detail := strings.TrimSpace(stderr)
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return fmt.Sprintf("找不到 python 解释器，请先运行 tools/setup_ocr.sh（或用 CX_OCR_PYTHON 指定）：%v", err)
	case detail != "":
		return fmt.Sprintf("验证码识别失败：%s", truncateForError(detail))
	default:
		return fmt.Sprintf("验证码识别失败：%v", err)
	}
}

func truncateForError(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		return s[:300] + "…"
	}
	return s
}
