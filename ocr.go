package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/imfiiish/chaoxing/cx"
)

const (
	// ocrRetryCooldown keeps a failed host from being hammered: Chaoxing
	// counts wrong answers, and the block usually lifts on its own anyway.
	ocrRetryCooldown = 45 * time.Second
	ocrSweepInterval = 5 * time.Second
	ocrSolveTimeout  = 2 * time.Minute
)

var (
	// captchaOCR is shared by the manual API and the background solver so the
	// python path is resolved once. Both are created in setupOCR after .env is
	// loaded, otherwise a CX_OCR_PYTHON / CX_OCR_TRIES in .env would be missed.
	captchaOCR *cx.CaptchaOCR
	ocrSolver  *captchaAutoSolver
)

func setupOCR() {
	captchaOCR = cx.NewCaptchaOCR()
	ocrSolver = newCaptchaAutoSolver(captchaOCR)
}

// ocrEnabled reports whether automatic recognition is turned on. CX_OCR=0
// disables both the background solver and the manual "自动识别" button.
func ocrEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CX_OCR"))) {
	case "0", "false", "off", "no", "disabled":
		return false
	}
	return true
}

func ocrTries() int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv("CX_OCR_TRIES")))
	if err != nil || n <= 0 {
		return 3
	}
	if n > 5 {
		return 5
	}
	return n
}

// captchaAutoSolver watches pending challenges and clears them with OCR. It
// lives in package main because it needs to walk the hub's accounts.
type captchaAutoSolver struct {
	ocr   *cx.CaptchaOCR
	tries int

	mu    sync.Mutex
	busy  map[string]bool
	retry map[string]time.Time
}

func newCaptchaAutoSolver(ocr *cx.CaptchaOCR) *captchaAutoSolver {
	return &captchaAutoSolver{
		ocr:   ocr,
		tries: ocrTries(),
		busy:  map[string]bool{},
		retry: map[string]time.Time{},
	}
}

// start checks the OCR environment once, then sweeps every few seconds. It
// returns immediately; the check and the loop run in the background.
func (s *captchaAutoSolver) start(ctx context.Context) {
	if !ocrEnabled() {
		log.Printf("验证码自动识别已关闭（CX_OCR=0），仍可在网页里手动输入")
		return
	}
	go func() {
		checkCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		err := s.ocr.Available(checkCtx)
		cancel()
		if err != nil {
			log.Printf("验证码自动识别未启用：%v", err)
			return
		}
		log.Printf("验证码自动识别已启用（%s，每次最多识别 %d 次）", s.ocr.Python, s.tries)

		ticker := time.NewTicker(ocrSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.sweep(ctx)
			}
		}
	}()
}

// sweep starts one solve per (account, host) challenge. Challenges that failed
// recently are skipped until the cooldown expires.
func (s *captchaAutoSolver) sweep(ctx context.Context) {
	for _, acct := range hub.List() {
		for _, ch := range acct.client.Captchas() {
			key := acct.Phone + "|" + ch.Host
			if !s.due(key) || !s.begin(key) {
				continue
			}
			go func(acct *Account, host, key string) {
				solveCtx, cancel := context.WithTimeout(ctx, ocrSolveTimeout)
				defer cancel()
				code, err := acct.client.SolveCaptchaAuto(solveCtx, host, s.tries, s.ocr)
				s.end(key, err)
				if err != nil {
					log.Printf("[验证码] %s %s 自动识别未通过：%v", acct.Phone, host, err)
					return
				}
				log.Printf("[验证码] %s %s 自动识别 %q 通过", acct.Phone, host, code)
			}(acct, ch.Host, key)
		}
	}
}

// solveNow is the manual path. It shares the busy/cooldown bookkeeping with
// the background sweep so a click cannot race an in-flight recognition.
func (s *captchaAutoSolver) solveNow(ctx context.Context, acct *Account, host string, tries int) (string, error) {
	if tries <= 0 {
		tries = s.tries
	}
	key := acct.Phone + "|" + host
	if !s.begin(key) {
		return "", errors.New("该验证码正在自动识别中，请稍候")
	}
	code, err := acct.client.SolveCaptchaAuto(ctx, host, tries, s.ocr)
	s.end(key, err)
	return code, err
}

func (s *captchaAutoSolver) begin(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[key] {
		return false
	}
	s.busy[key] = true
	return true
}

func (s *captchaAutoSolver) end(key string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.busy, key)
	if err != nil {
		s.retry[key] = time.Now().Add(ocrRetryCooldown)
		return
	}
	delete(s.retry, key)
}

func (s *captchaAutoSolver) due(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[key] {
		return false
	}
	if at, ok := s.retry[key]; ok && time.Now().Before(at) {
		return false
	}
	return true
}

// ----------------------------------------------------------------- handlers

type ocrStatusView struct {
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
	Python    string `json:"python,omitempty"`
	Script    string `json:"script,omitempty"`
	Tries     int    `json:"tries"`
	Error     string `json:"error,omitempty"`
}

var (
	ocrStatusMu   sync.Mutex
	ocrStatusAt   time.Time
	ocrStatusLast ocrStatusView
)

// handleOCRStatus tells the dashboard whether the "自动识别" button can work.
// The python import check takes a moment, so the answer is cached briefly.
func handleOCRStatus(w http.ResponseWriter, r *http.Request) {
	status := ocrStatusView{
		Enabled: ocrEnabled(),
		Python:  captchaOCR.Python,
		Script:  captchaOCR.Script,
		Tries:   ocrTries(),
	}
	if !status.Enabled {
		status.Error = "已用 CX_OCR=0 关闭"
		writeJSON(w, http.StatusOK, status)
		return
	}

	ocrStatusMu.Lock()
	if time.Since(ocrStatusAt) < 30*time.Second {
		cached := ocrStatusLast
		ocrStatusMu.Unlock()
		cached.Enabled = status.Enabled
		cached.Tries = status.Tries
		writeJSON(w, http.StatusOK, cached)
		return
	}
	ocrStatusMu.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := captchaOCR.Available(ctx); err != nil {
		status.Error = err.Error()
	} else {
		status.Available = true
	}

	ocrStatusMu.Lock()
	ocrStatusAt = time.Now()
	ocrStatusLast = status
	ocrStatusMu.Unlock()
	writeJSON(w, http.StatusOK, status)
}

// handleAccountCaptchaAuto recognises one host's captcha and submits it.
func handleAccountCaptchaAuto(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	if !ocrEnabled() {
		writeErr(w, http.StatusBadRequest, "验证码自动识别已关闭（CX_OCR=0），请手动输入")
		return
	}
	var req struct {
		Host  string `json:"host"`
		Tries int    `json:"tries"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "参数错误")
		return
	}
	tries := req.Tries
	if tries <= 0 || tries > 5 {
		tries = ocrTries()
	}
	ctx, cancel := context.WithTimeout(r.Context(), ocrSolveTimeout)
	defer cancel()

	code, err := ocrSolver.solveNow(ctx, acct, req.Host, tries)
	if err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, cx.ErrCaptchaWrong) {
			status = http.StatusBadRequest
		}
		writeJSON(w, status, map[string]any{
			"error":   err.Error(),
			"code":    code,
			"account": acct.view(),
		})
		return
	}
	acct.manager.Kick()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"code":    code,
		"account": acct.view(),
	})
}
