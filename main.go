package main

import (
	"bufio"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/imfiiish/chaoxing/cx"
)

//go:embed web
var embedded embed.FS

var (
	hub       *Hub
	imageHTTP = &http.Client{Timeout: 30 * time.Second}
)

func main() {
	loadDotEnv(".env")
	port := envOr("PORT", "8090")
	setupOCR()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	answerStore = newAnswerBank(answersFile)
	if err := answerStore.Load(); err != nil {
		log.Printf("读取 %s 失败，题库本次为空: %v", answersFile, err)
	}
	// Bulk quiz jobs reuse the same preset answer bank as the work drawer.
	cx.WorkAnswerFiller = answerStore.FillWork

	cx.ExamOCR = captchaOCR
	hub = NewHub()
	hub.RestoreJobs()
	hub.LoginAll()
	go hub.SaveJobsLoop(ctx)
	ocrSolver.start(context.Background())

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", handleStatus)

	mux.HandleFunc("GET /api/accounts", handleAccounts)
	mux.HandleFunc("POST /api/accounts", handleAddAccount)
	mux.HandleFunc("POST /api/accounts/sms", handleAddSMSAccount)
	mux.HandleFunc("DELETE /api/accounts/{id}", handleDeleteAccount)
	mux.HandleFunc("POST /api/accounts/{id}/login", handleAccountLogin)
	mux.HandleFunc("POST /api/accounts/{id}/relogin", handleAccountLogin)
	mux.HandleFunc("POST /api/accounts/{id}/cookies", handleAccountCookies)
	mux.HandleFunc("POST /api/accounts/{id}/logout", handleAccountLogout)
	mux.HandleFunc("GET /api/accounts/{id}/captcha", handleAccountCaptcha)
	mux.HandleFunc("GET /api/accounts/{id}/captcha/image", handleAccountCaptchaImage)
	mux.HandleFunc("POST /api/accounts/{id}/captcha", handleAccountCaptchaSolve)
	mux.HandleFunc("POST /api/accounts/{id}/captcha/auto", handleAccountCaptchaAuto)
	mux.HandleFunc("GET /api/ocr", handleOCRStatus)
	mux.HandleFunc("GET /api/accounts/{id}/courses", handleAccountCourses)
	mux.HandleFunc("GET /api/accounts/{id}/courses/{courseId}/{clazzId}/videos", handleAccountVideos)
	mux.HandleFunc("GET /api/accounts/{id}/courses/{courseId}/{clazzId}/overview", handleCourseOverview)
	mux.HandleFunc("GET /api/accounts/{id}/courses/{courseId}/{clazzId}/works", handleCourseWorks)
	mux.HandleFunc("GET /api/accounts/{id}/courses/{courseId}/{clazzId}/course-works", handleCourseWorkList)
	mux.HandleFunc("GET /api/accounts/{id}/courses/{courseId}/{clazzId}/course-works/{wrId}", handleCourseWorkPage)
	mux.HandleFunc("POST /api/accounts/{id}/courses/{courseId}/{clazzId}/course-works/{wrId}/submit", handleCourseWorkSubmit)
	mux.HandleFunc("GET /api/accounts/{id}/courses/{courseId}/{clazzId}/exams", handleCourseExams)
	mux.HandleFunc("POST /api/accounts/{id}/courses/{courseId}/{clazzId}/exams/{examId}/start", handleExamStart)
	mux.HandleFunc("POST /api/accounts/{id}/courses/{courseId}/{clazzId}/exams/{examId}/next", handleExamNext)
	mux.HandleFunc("POST /api/accounts/{id}/courses/{courseId}/{clazzId}/exams/{examId}/submit", handleExamSubmit)
	mux.HandleFunc("GET /api/accounts/{id}/courses/{courseId}/{clazzId}/chapter-exams", handleCourseChapterExams)
	mux.HandleFunc("GET /api/accounts/{id}/courses/{courseId}/{clazzId}/signs", handleCourseSigns)
	mux.HandleFunc("GET /api/accounts/{id}/courses/{courseId}/{clazzId}/activities", handleCourseActivities)
	mux.HandleFunc("GET /api/accounts/{id}/courses/{courseId}/{clazzId}/attachments", handleAccountAttachments)
	mux.HandleFunc("GET /api/accounts/{id}/courses/{courseId}/{clazzId}/works/{jobId}", handleWorkPage)
	mux.HandleFunc("POST /api/accounts/{id}/courses/{courseId}/{clazzId}/works/{jobId}/submit", handleWorkSubmit)
	mux.HandleFunc("POST /api/accounts/{id}/jobs", handleAccountStartJob)

	mux.HandleFunc("GET /api/answers", handleAnswers)
	mux.HandleFunc("POST /api/answers", handleAnswers)
	mux.HandleFunc("DELETE /api/answers", handleAnswers)
	mux.HandleFunc("PUT /api/answers", handleAnswers)

	mux.HandleFunc("GET /api/jobs", handleJobs)
	mux.HandleFunc("GET /api/jobs/{id}", handleJob)
	mux.HandleFunc("POST /api/jobs/{id}/stop", handleStopJob)
	mux.HandleFunc("POST /api/jobs/{id}/start", handleForceStartJob)
	mux.HandleFunc("POST /api/jobs/{id}/force-active", handleForceActiveJob)
	mux.HandleFunc("POST /api/jobs/{id}/concurrency", handleJobConcurrency)
	mux.HandleFunc("GET /api/img", handleImage)

	static, err := fs.Sub(embedded, "web")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", http.FileServer(http.FS(static)))

	addr := "0.0.0.0:" + port
	log.Printf("超星多账号刷课控制台: http://%s", addr)
	log.Printf("已加载 %d 个账号，数据保存在 %s（任务恢复数据 %s）", len(hub.List()), accountsFile, jobsFile)

	srv := &http.Server{Addr: addr, Handler: withCORS(mux)}
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	hub.SaveJobs()
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ----------------------------------------------------------------- handlers

func handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, hub.Summary())
}

func handleAccounts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"items":   hub.Views(),
		"summary": hub.Summary(),
	})
}

func handleAddAccount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Phone    string `json:"phone"`
		Password string `json:"password"`
		Cookies  string `json:"cookies"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	req.Phone = strings.TrimSpace(req.Phone)
	if cookies := strings.TrimSpace(req.Cookies); cookies != "" {
		addCookieAccount(w, req.Phone, cookies)
		return
	}
	if req.Phone == "" || req.Password == "" {
		writeErr(w, 400, "请输入手机号和密码，或粘贴浏览器 Cookie")
		return
	}
	acct := hub.Add(req.Phone, req.Password)
	_, err := acct.login(true)
	view := acct.view()
	writeJSON(w, 200, map[string]any{
		"ok":      err == nil,
		"account": view,
		"error":   view.Error,
	})
}

// handleAddSMSAccount logs in with a phone number and an SMS code obtained on
// Chaoxing's official login page, then persists the resulting session as cookie
// auth because the code itself cannot be reused for a later re-login.
func handleAddSMSAccount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Phone       string `json:"phone"`
		Code        string `json:"code"`
		CountryCode string `json:"countryCode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	req.Phone = strings.TrimSpace(req.Phone)
	req.Code = strings.TrimSpace(req.Code)
	if req.Phone == "" || req.Code == "" {
		writeErr(w, 400, "请输入手机号和短信验证码")
		return
	}
	probe := cx.New(req.Phone, "")
	me, err := probe.LoginWithSMSCode(req.Phone, req.Code, req.CountryCode)
	if err != nil {
		writeErr(w, 401, err.Error())
		return
	}
	cookies, err := probe.ExportCookieHeader()
	if err != nil {
		writeErr(w, 500, "登录成功，但无法保存会话："+err.Error())
		return
	}
	acct := hub.AddCookies(req.Phone, cookies)
	if err := acct.useCookies(cookies, me); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	acct.manager.Kick()
	_ = hub.save()
	writeJSON(w, 200, map[string]any{"ok": true, "account": acct.view()})
}

// addCookieAccount validates pasted cookies with a throwaway client, derives
// the account id from the returned profile and adopts that session, so the
// cookies are only sent to sso once.
func addCookieAccount(w http.ResponseWriter, wantedPhone, cookies string) {
	probe := cx.New("", "")
	me, err := probe.LoginWithCookies(cookies)
	if err != nil {
		writeErr(w, 401, err.Error())
		return
	}
	phone := strings.TrimSpace(me.Phone)
	if wantedPhone != "" {
		if phone != "" && phone != wantedPhone {
			writeErr(w, 409, "该 Cookie 属于另一个账号，请勿混用")
			return
		}
		phone = wantedPhone
	}
	if phone == "" {
		phone = strings.TrimSpace(me.StudentNo)
	}
	if phone == "" {
		phone = strings.TrimSpace(me.UID)
	}
	if phone == "" {
		writeErr(w, 400, "无法从 Cookie 识别账号，请同时填写手机号")
		return
	}
	acct := hub.AddCookies(phone, cookies)
	if err := acct.useCookies(cookies, me); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	acct.manager.Kick()
	_ = hub.save()
	view := acct.view()
	writeJSON(w, 200, map[string]any{"ok": true, "account": view})
}

// handleAccountCookies replaces an existing account's login with browser
// cookies (used when the session expired or the password was changed).
func handleAccountCookies(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	var req struct {
		Cookies string `json:"cookies"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	cookies := strings.TrimSpace(req.Cookies)
	if cookies == "" {
		writeErr(w, 400, "请粘贴浏览器 Cookie")
		return
	}
	probe := cx.New("", "")
	me, err := probe.LoginWithCookies(cookies)
	if err != nil {
		writeErr(w, 401, err.Error())
		return
	}
	phone, _, _ := acct.authState()
	if me.Phone != "" && phone != "" && me.Phone != phone && !strings.HasPrefix(phone, "cookie-") {
		writeErr(w, 409, fmt.Sprintf("该 Cookie 属于账号 %s，不是当前账号", me.Phone))
		return
	}
	if err := acct.useCookies(cookies, me); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	acct.manager.Kick()
	_ = hub.save()
	writeJSON(w, 200, map[string]any{"ok": true, "account": acct.view()})
}

func handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !hub.Remove(id) {
		writeErr(w, 404, "账号不存在")
		return
	}
	hub.SaveJobs()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func handleAccountLogin(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	me, err := acct.login(true)
	if err != nil {
		writeErr(w, 401, err.Error())
		return
	}
	// Resume jobs that were waiting for a valid session (for example after a
	// restart where the first login attempt failed).
	acct.manager.Kick()
	writeJSON(w, 200, map[string]any{"ok": true, "me": me, "account": acct.view()})
}

func handleAccountLogout(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	acct.logout()
	writeJSON(w, 200, map[string]any{"ok": true, "account": acct.view()})
}

// handleAccountCaptcha lists the pending anti-bot challenges of one account.
func handleAccountCaptcha(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"items": acct.client.Captchas(),
		"hint":  "超星风控只校验这一次：输入图片里的 4 位字符后，这个域名上的请求会立即恢复。",
	})
}

// handleAccountCaptchaImage proxies the captcha PNG of one host so the browser
// never has to reach chaoxing.com directly (and the cookies stay server side).
func handleAccountCaptchaImage(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	png, contentType, err := acct.client.CaptchaImage(r.URL.Query().Get("host"))
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Length", strconv.Itoa(len(png)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(png)
}

// handleAccountCaptchaSolve submits the typed answer and reports whether the
// block is gone.
func handleAccountCaptchaSolve(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	var req struct {
		Host string `json:"host"`
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "参数错误")
		return
	}
	if err := acct.client.SolveCaptcha(req.Host, req.Code); err != nil {
		status := http.StatusBadRequest
		if !errors.Is(err, cx.ErrCaptchaWrong) {
			status = http.StatusBadGateway
		}
		writeJSON(w, status, map[string]any{"error": err.Error(), "account": acct.view()})
		return
	}
	acct.manager.Kick()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "account": acct.view()})
}

func handleAccountCourses(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	if r.URL.Query().Get("refresh") == "1" {
		acct.client.InvalidateCourses()
	}
	courses, err := acct.client.Courses()
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	// One extra request gives every in-progress course its task-point rate.
	// Ended courses are not covered and simply keep the zero values.
	jobInfo, _ := acct.client.StuJobInfo(courses)
	includeEnded := r.URL.Query().Get("all") == "1"
	out := make([]cx.Course, 0, len(courses))
	for _, c := range courses {
		if c.State != 0 && !includeEnded {
			continue
		}
		if ji, ok := jobInfo[c.ClazzID]; ok {
			c.JobCount = ji.JobCount
			c.JobFinishCount = ji.JobFinishCount
			c.JobRate = ji.JobRate
		}
		out = append(out, c)
	}
	// Warm the overview stats in the background, like the Python dashboard's
	// /api/overview prefetch, so the first drawer open hits a warm cache.
	go acct.client.WarmCourseStats(out)
	writeJSON(w, 200, map[string]any{"items": out, "total": len(out)})
}

// courseParams parses the shared {courseId}/{clazzId} route values and the
// optional ?cpi= query. When cpi is missing it is resolved from the cached
// course list, so the drawer can open with a single request.
func courseParams(w http.ResponseWriter, r *http.Request, needCpi bool) (*Account, int64, int64, int64, bool) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return nil, 0, 0, 0, false
	}
	courseID, _ := strconv.ParseInt(r.PathValue("courseId"), 10, 64)
	clazzID, _ := strconv.ParseInt(r.PathValue("clazzId"), 10, 64)
	cpi, _ := strconv.ParseInt(r.URL.Query().Get("cpi"), 10, 64)
	if courseID == 0 || clazzID == 0 {
		writeErr(w, 400, "缺少课程参数")
		return nil, 0, 0, 0, false
	}
	if cpi == 0 {
		if base, found := acct.client.CourseDetail(courseID, clazzID); found {
			cpi = base.Cpi
		}
	}
	if needCpi && cpi == 0 {
		writeErr(w, 400, "缺少课程参数 cpi")
		return nil, 0, 0, 0, false
	}
	if r.URL.Query().Get("refresh") == "1" {
		acct.client.InvalidateCourse(courseID, clazzID)
		if cpi != 0 {
			acct.client.InvalidateTasks(courseID, clazzID, cpi)
		}
	}
	return acct, courseID, clazzID, cpi, true
}

func writeCXError(w http.ResponseWriter, err error) {
	if errors.Is(err, cx.ErrAuth) {
		writeErr(w, http.StatusUnauthorized, err.Error())
		return
	}
	writeErr(w, http.StatusBadGateway, err.Error())
}

// handleCourseOverview returns the overview tab: course base info + the stat2
// study-record modules. Works/exams/signs are loaded lazily by their own tabs.
func handleCourseOverview(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, ok := courseParams(w, r, false)
	if !ok {
		return
	}
	base, _ := acct.client.CourseDetail(courseID, clazzID)
	if cpi == 0 {
		cpi = base.Cpi
	}
	if cpi == 0 {
		writeErr(w, 400, "缺少课程参数 cpi")
		return
	}
	stats, err := acct.client.CourseStats(courseID, clazzID, cpi)
	if err != nil {
		writeCXError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"course": base,
		"stats":  stats,
	})
}

func handleCourseWorks(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, ok := courseParams(w, r, true)
	if !ok {
		return
	}
	data, err := acct.client.Works(courseID, clazzID, cpi)
	if err != nil {
		writeCXError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

// handleCourseWorkList returns the assignment list with an "openable" flag:
// course-level assignments (chapterId=0) cannot be opened through
// /works/{jobId}, they need the phone work module behind /course-works/{wrId}.
func handleCourseWorkList(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, ok := courseParams(w, r, true)
	if !ok {
		return
	}
	data, err := acct.client.CourseWorks(courseID, clazzID, cpi)
	if err != nil {
		writeCXError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func handleCourseWorkPage(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, ok := courseParams(w, r, true)
	if !ok {
		return
	}
	wrID, _ := strconv.ParseInt(r.PathValue("wrId"), 10, 64)
	if wrID == 0 {
		writeErr(w, 400, "缺少作业参数")
		return
	}
	page, err := acct.client.FetchCourseWork(courseID, clazzID, cpi, wrID)
	if err != nil {
		writeCXError(w, err)
		return
	}
	applyCourseWorkBank(acct, courseID, clazzID, page)
	writeJSON(w, http.StatusOK, page)
}

func handleCourseWorkSubmit(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, ok := courseParams(w, r, true)
	if !ok {
		return
	}
	wrID, _ := strconv.ParseInt(r.PathValue("wrId"), 10, 64)
	if wrID == 0 {
		writeErr(w, 400, "缺少作业参数")
		return
	}
	var req struct {
		Answers map[string]string `json:"answers"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if len(req.Answers) == 0 {
		writeErr(w, 400, "没有作答内容")
		return
	}
	result, err := acct.client.SubmitCourseWork(courseID, clazzID, cpi, wrID, req.Answers)
	if err != nil {
		writeCXError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func handleCourseExams(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, ok := courseParams(w, r, true)
	if !ok {
		return
	}
	data, err := acct.client.Exams(courseID, clazzID, cpi)
	if err != nil {
		writeCXError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func examRequestIDs(w http.ResponseWriter, r *http.Request) (*Account, int64, int64, int64, int64, bool) {
	acct, courseID, clazzID, cpi, ok := courseParams(w, r, true)
	if !ok {
		return nil, 0, 0, 0, 0, false
	}
	examID, _ := strconv.ParseInt(r.PathValue("examId"), 10, 64)
	if examID == 0 {
		writeErr(w, 400, "缺少考试参数")
		return nil, 0, 0, 0, 0, false
	}
	return acct, courseID, clazzID, cpi, examID, true
}

type examAnswerBody struct {
	QID     string            `json:"qid"`
	Values  []string          `json:"values"`
	Answers map[string]string `json:"answers"`
}

func (b examAnswerBody) answerValues(qid string) []string {
	if len(b.Values) > 0 {
		return b.Values
	}
	if b.Answers != nil {
		if v := strings.TrimSpace(b.Answers[qid]); v != "" {
			if v == "true" || v == "false" {
				return []string{v}
			}
			out := make([]string, 0, len(v))
			for _, r := range v {
				out = append(out, string(r))
			}
			return out
		}
	}
	return nil
}

func handleExamStart(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, examID, ok := examRequestIDs(w, r)
	if !ok {
		return
	}
	page, err := acct.client.StartExam(courseID, clazzID, cpi, examID)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	applyExamBank(acct, courseID, clazzID, page)
	writeJSON(w, http.StatusOK, page)
}

func handleExamNext(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, examID, ok := examRequestIDs(w, r)
	if !ok {
		return
	}
	var req examAnswerBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	page, err := acct.client.NextExamQuestion(courseID, clazzID, cpi, examID, req.QID, req.answerValues(req.QID))
	if err != nil {
		writeCXError(w, err)
		return
	}
	applyExamBank(acct, courseID, clazzID, page)
	writeJSON(w, http.StatusOK, page)
}

func handleExamSubmit(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, examID, ok := examRequestIDs(w, r)
	if !ok {
		return
	}
	var req examAnswerBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	res, err := acct.client.SubmitExam(courseID, clazzID, cpi, examID, req.QID, req.answerValues(req.QID))
	if err != nil {
		writeCXError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func handleCourseChapterExams(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, ok := courseParams(w, r, true)
	if !ok {
		return
	}
	data, err := acct.client.ChapterExams(courseID, clazzID, cpi)
	if err != nil {
		writeCXError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func handleCourseSigns(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, ok := courseParams(w, r, true)
	if !ok {
		return
	}
	data, err := acct.client.Signs(courseID, clazzID, cpi)
	if err != nil {
		writeCXError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func handleCourseActivities(w http.ResponseWriter, r *http.Request) {
	acct, courseID, clazzID, cpi, ok := courseParams(w, r, true)
	if !ok {
		return
	}
	data, err := acct.client.Activities(courseID, clazzID, cpi)
	if err != nil {
		writeCXError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func handleAccountVideos(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	courseID, _ := strconv.ParseInt(r.PathValue("courseId"), 10, 64)
	clazzID, _ := strconv.ParseInt(r.PathValue("clazzId"), 10, 64)
	cpi, _ := strconv.ParseInt(r.URL.Query().Get("cpi"), 10, 64)
	if courseID == 0 || clazzID == 0 || cpi == 0 {
		writeErr(w, 400, "缺少课程参数")
		return
	}
	if r.URL.Query().Get("refresh") == "1" {
		acct.client.InvalidateTasks(courseID, clazzID, cpi)
		acct.client.InvalidateCourse(courseID, clazzID)
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	const upstreamPagesPerView = 1
	taskPage, err := acct.client.TaskPointsPageCached(
		courseID, clazzID, cpi, page, upstreamPagesPerView)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	chapters := taskPage.Chapters
	type chapterOut struct {
		ID            int64          `json:"id"`
		Label         string         `json:"label"`
		Name          string         `json:"name"`
		CombineName   string         `json:"combineName"`
		Finished      int            `json:"finished"`
		Total         int            `json:"total"`
		WorkFinished  int            `json:"workFinished"`
		WorkTotal     int            `json:"workTotal"`
		OtherFinished int            `json:"otherFinished"`
		OtherTotal    int            `json:"otherTotal"`
		Videos        []cx.VideoTask `json:"videos"`
		Works         []cx.VideoTask `json:"works"`
		Others        []cx.VideoTask `json:"others"`
	}
	var out []chapterOut
	// The progress detail API can return the same chapter more than once when
	// its tasks span pages. Merge by chapter id instead of showing duplicates.
	index := map[int64]int{}
	for _, ch := range chapters {
		var vids, works, others []cx.VideoTask
		for _, t := range ch.Tasks {
			if t.Type == "" {
				t.Type = "视频"
			}
			switch {
			case t.Type == "视频" || t.Type == "文档" || cx.IsHyperlinkTask(t.Type) ||
				cx.IsReadTask(t.Type) || cx.IsLiveTask(t.Type):
				vids = append(vids, t)
			case isWorkTask(t):
				works = append(works, t)
			default:
				// 音频 / 图书等：展示但不自动刷（直播走直播回放心跳）。
				others = append(others, t)
			}
		}
		if len(vids) == 0 && len(works) == 0 && len(others) == 0 {
			continue
		}
		if i, ok := index[ch.ID]; ok {
			out[i].Videos = append(out[i].Videos, vids...)
			out[i].Works = append(out[i].Works, works...)
			out[i].Others = append(out[i].Others, others...)
			continue
		}
		index[ch.ID] = len(out)
		out = append(out, chapterOut{
			ID: ch.ID, Label: ch.Label, Name: ch.Name, CombineName: ch.CombineName,
			Videos: vids, Works: works, Others: others,
		})
	}
	finished, total := 0, 0
	workFinished, workTotal := 0, 0
	otherFinished, otherTotal := 0, 0
	for i := range out {
		out[i].Finished = countDone(out[i].Videos)
		out[i].Total = len(out[i].Videos)
		out[i].WorkFinished = countDone(out[i].Works)
		out[i].WorkTotal = len(out[i].Works)
		out[i].OtherFinished = countDone(out[i].Others)
		out[i].OtherTotal = len(out[i].Others)
		finished += out[i].Finished
		total += out[i].Total
		workFinished += out[i].WorkFinished
		workTotal += out[i].WorkTotal
		otherFinished += out[i].OtherFinished
		otherTotal += out[i].OtherTotal
	}
	// Resource/task totals come from the stat2 task page; failure to load them
	// must not hide the task-point list below.
	var courseSummary any
	if cs, err := acct.client.CourseSummary(courseID, clazzID, cpi); err == nil {
		courseSummary = cs
	}
	resp := map[string]any{
		"chapters": out,
		"summary": map[string]any{
			"finished": finished, "total": total,
			"workFinished": workFinished, "workTotal": workTotal,
			"otherFinished": otherFinished, "otherTotal": otherTotal,
		},
		"courseSummary":      courseSummary,
		"page":               taskPage.Page,
		"pageSize":           taskPage.PerPage,
		"totalPages":         taskPage.TotalPages,
		"totalUpstreamPages": taskPage.TotalUpstreamPages,
	}
	if taskPage.Stale {
		resp["warning"] = "超星暂时限制了进度接口（风控验证），下面是上次成功读取的数据，可稍后刷新重试。"
	}
	writeJSON(w, 200, resp)
}

// isWorkTask reports whether a progress item is a chapter quiz/assignment.
// These are displayed for completeness but never submitted automatically.
func isWorkTask(t cx.VideoTask) bool {
	switch t.Type {
	case "章节测验", "测验", "作业":
		return true
	}
	return t.WorkRelationID != 0 || strings.HasPrefix(t.JobID, "work-")
}

func countDone(v []cx.VideoTask) int {
	n := 0
	for _, t := range v {
		if t.Finished {
			n++
		}
	}
	return n
}

func handleAccountAttachments(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	courseID, _ := strconv.ParseInt(r.PathValue("courseId"), 10, 64)
	clazzID, _ := strconv.ParseInt(r.PathValue("clazzId"), 10, 64)
	cpi, _ := strconv.ParseInt(r.URL.Query().Get("cpi"), 10, 64)
	chapterID, _ := strconv.ParseInt(r.URL.Query().Get("chapterId"), 10, 64)
	if chapterID == 0 {
		writeErr(w, 400, "缺少 chapterId")
		return
	}
	atts, err := acct.client.ChapterAttachments(courseID, clazzID, cpi, chapterID)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": atts, "total": len(atts)})
}

func handleWorkPage(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	courseID, _ := strconv.ParseInt(r.PathValue("courseId"), 10, 64)
	clazzID, _ := strconv.ParseInt(r.PathValue("clazzId"), 10, 64)
	cpi, _ := strconv.ParseInt(r.URL.Query().Get("cpi"), 10, 64)
	chapterID, _ := strconv.ParseInt(r.URL.Query().Get("chapterId"), 10, 64)
	workID, _ := strconv.ParseInt(r.URL.Query().Get("workId"), 10, 64)
	jobID := r.PathValue("jobId")
	if courseID == 0 || clazzID == 0 || cpi == 0 || chapterID == 0 || jobID == "" {
		writeErr(w, 400, "缺少测验参数")
		return
	}
	page, err := acct.client.FetchWork(courseID, clazzID, cpi, chapterID, jobID, workID)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	applyWorkBank(acct, courseID, clazzID, page)
	writeJSON(w, 200, page)
}

func handleWorkSubmit(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	courseID, _ := strconv.ParseInt(r.PathValue("courseId"), 10, 64)
	clazzID, _ := strconv.ParseInt(r.PathValue("clazzId"), 10, 64)
	cpi, _ := strconv.ParseInt(r.URL.Query().Get("cpi"), 10, 64)
	chapterID, _ := strconv.ParseInt(r.URL.Query().Get("chapterId"), 10, 64)
	workID, _ := strconv.ParseInt(r.URL.Query().Get("workId"), 10, 64)
	jobID := r.PathValue("jobId")
	if courseID == 0 || clazzID == 0 || cpi == 0 || chapterID == 0 || jobID == "" {
		writeErr(w, 400, "缺少测验参数")
		return
	}
	var req struct {
		Answers map[string]string `json:"answers"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, 400, "请求格式错误")
		return
	}
	if len(req.Answers) == 0 {
		writeErr(w, 400, "没有作答内容")
		return
	}
	result, err := acct.client.SubmitWork(courseID, clazzID, cpi, chapterID, jobID, workID, req.Answers)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, result)
}

func handleJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"items": hub.Jobs()})
}

func handleJob(w http.ResponseWriter, r *http.Request) {
	snap, ok := hub.GetJob(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "任务不存在")
		return
	}
	writeJSON(w, 200, snap)
}

func handleStopJob(w http.ResponseWriter, r *http.Request) {
	if !hub.StopJob(r.PathValue("id")) {
		writeErr(w, 404, "任务不存在")
		return
	}
	hub.SaveJobs()
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleForceStartJob starts a queued job immediately, even while another job
// of the same account is still running.
func handleForceStartJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := hub.GetJob(id); !ok {
		writeErr(w, 404, "任务不存在")
		return
	}
	if err := hub.ForceStartJob(id); err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	hub.SaveJobs()
	writeJSON(w, 200, map[string]any{"ok": true})
}

// handleForceActiveJob lets a running job ignore the nightly pause window.
func handleForceActiveJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := hub.GetJob(id); !ok {
		writeErr(w, 404, "任务不存在")
		return
	}
	if err := hub.ForceActiveJob(id); err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	hub.SaveJobs()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func handleJobConcurrency(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Concurrency int `json:"concurrency"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if !hub.SetJobConcurrency(r.PathValue("id"), req.Concurrency) {
		writeErr(w, 404, "任务不存在")
		return
	}
	hub.SaveJobs()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func handleAccountStartJob(w http.ResponseWriter, r *http.Request) {
	acct, ok := lookupAccount(w, r)
	if !ok {
		return
	}
	var req struct {
		CourseID    int64    `json:"courseId"`
		ClazzID     int64    `json:"clazzId"`
		Cpi         int64    `json:"cpi"`
		ChapterID   int64    `json:"chapterId"`
		JobIDs      []string `json:"jobIds"`
		Interval    int      `json:"interval"`
		Concurrency int      `json:"concurrency"`
		CourseName  string   `json:"courseName"`
		AutoResolve bool     `json:"autoResolve"`
		ReadMinutes int      `json:"readMinutes"`
		Mode        string   `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	title := req.CourseName
	if title == "" {
		title = fmt.Sprintf("课程 %d", req.CourseID)
	}
	course := cx.Course{
		CourseID: req.CourseID, ClazzID: req.ClazzID, Cpi: req.Cpi,
		CourseName: title, Name: title,
	}
	if req.AutoResolve {
		resolved, found := resolveCourse(acct, req.CourseID, req.ClazzID, req.CourseName)
		if !found {
			writeErr(w, 404, "该账号下未找到这门课程")
			return
		}
		course = resolved
	}
	if course.CourseID == 0 || course.ClazzID == 0 || course.Cpi == 0 {
		writeErr(w, 400, "缺少课程参数")
		return
	}
	interval := time.Duration(req.Interval) * time.Second
	if interval == 0 {
		interval = 60 * time.Second
	}
	snap, err := acct.manager.Start(acct.client, course, cx.WatchOptions{
		ChapterID:   req.ChapterID,
		JobIDs:      req.JobIDs,
		Interval:    interval,
		Concurrency: req.Concurrency,
		ReadMinutes: req.ReadMinutes,
		Mode:        req.Mode,
	})
	if err != nil {
		if errors.Is(err, cx.ErrJobConflict) {
			writeErr(w, 409, err.Error())
			return
		}
		writeErr(w, 502, err.Error())
		return
	}
	hub.SaveJobs()
	writeJSON(w, 200, snap)
}

// resolveCourse finds the same course on another account, first by IDs and
// then by name, so the admin can start one course across several accounts.
func resolveCourse(acct *Account, courseID, clazzID int64, name string) (cx.Course, bool) {
	courses, err := acct.client.Courses()
	if err != nil {
		return cx.Course{}, false
	}
	for _, c := range courses {
		if c.CourseID == courseID && c.ClazzID == clazzID {
			return c, true
		}
	}
	name = strings.TrimSpace(name)
	if name != "" {
		for _, c := range courses {
			if c.CourseName == name || c.Name == name {
				return c, true
			}
		}
		for _, c := range courses {
			if c.CourseName != "" && strings.Contains(c.CourseName, name) {
				return c, true
			}
		}
	}
	return cx.Course{}, false
}

func lookupAccount(w http.ResponseWriter, r *http.Request) (*Account, bool) {
	acct, ok := hub.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "账号不存在")
		return nil, false
	}
	return acct, true
}

// ------------------------------------------------------------------- images

var imageHosts = []string{
	"chaoxing.com", "ananas.chaoxing.com", "cldisk.com", "cldisk.com.cn",
}

func handleImage(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("u")
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		writeErr(w, 400, "非法图片地址")
		return
	}
	if !hostAllowed(u.Host) {
		writeErr(w, 403, "不在允许的图片域名内")
		return
	}
	req, _ := http.NewRequest(http.MethodGet, u.String(), nil)
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "image/avif,image/webp,image/*,*/*;q=0.8")
	resp, err := imageHTTP.Do(req)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	defer resp.Body.Close()
	ctype := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ctype, "image/") {
		writeErr(w, 502, "不是图片")
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = io.Copy(w, resp.Body)
}

func hostAllowed(host string) bool {
	host = strings.ToLower(strings.Split(host, ":")[0])
	for _, h := range imageHosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------------ helpers

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		if os.Getenv(k) == "" {
			os.Setenv(k, v)
		}
	}
}
