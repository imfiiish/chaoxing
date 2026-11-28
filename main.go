package main

import (
	"bufio"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"chaoxing/cx"
)

//go:embed web
var embedded embed.FS

var (
	client  *cx.Client
	manager = cx.NewManager()
)

func main() {
	loadDotEnv(".env")
	port := envOr("PORT", "8090")
	client = cx.New(os.Getenv("CX_PHONE"), os.Getenv("CX_PASSWORD"))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", handleStatus)
	mux.HandleFunc("POST /api/login", handleLogin)
	mux.HandleFunc("POST /api/logout", handleLogout)
	mux.HandleFunc("POST /api/relogin", handleRelogin)
	mux.HandleFunc("GET /api/courses", handleCourses)
	mux.HandleFunc("GET /api/courses/{courseId}/{clazzId}/videos", handleVideos)
	mux.HandleFunc("GET /api/courses/{courseId}/{clazzId}/attachments", handleAttachments)
	mux.HandleFunc("GET /api/jobs", handleJobs)
	mux.HandleFunc("POST /api/jobs", handleStartJob)
	mux.HandleFunc("GET /api/jobs/{id}", handleJob)
	mux.HandleFunc("POST /api/jobs/{id}/stop", handleStopJob)
	mux.HandleFunc("GET /api/img", handleImage)

	static, err := fs.Sub(embedded, "web")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", http.FileServer(http.FS(static)))

	addr := ":" + port
	log.Printf("超星刷课控制台: http://localhost%s", addr)
	if err := http.ListenAndServe(addr, withCORS(mux)); err != nil {
		log.Fatal(err)
	}
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ----------------------------------------------------------------- handlers

func handleStatus(w http.ResponseWriter, r *http.Request) {
	self := map[string]any{
		"hasCredentials": client.HasCredentials(),
		"phone":          client.Phone,
		"activeJob":      manager.Active(),
	}
	me, err := client.Me()
	if err != nil {
		self["loggedIn"] = false
		self["error"] = err.Error()
		writeJSON(w, 200, self)
		return
	}
	self["loggedIn"] = true
	self["me"] = me
	writeJSON(w, 200, self)
}

func handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Phone    string `json:"phone"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	req.Phone = strings.TrimSpace(req.Phone)
	if req.Phone == "" || req.Password == "" {
		writeErr(w, 400, "请输入手机号和密码")
		return
	}
	me, err := client.LoginWith(req.Phone, req.Password)
	if err != nil {
		writeErr(w, 401, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "me": me})
}

func handleLogout(w http.ResponseWriter, r *http.Request) {
	client.Logout()
	writeJSON(w, 200, map[string]any{"ok": true})
}

func handleRelogin(w http.ResponseWriter, r *http.Request) {
	me, err := client.Relogin()
	if err != nil {
		writeErr(w, 401, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "me": me})
}

func handleCourses(w http.ResponseWriter, r *http.Request) {
	courses, err := client.Courses()
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	includeEnded := r.URL.Query().Get("all") == "1"
	out := make([]cx.Course, 0, len(courses))
	for _, c := range courses {
		if c.State != 0 && !includeEnded {
			continue
		}
		out = append(out, c)
	}
	writeJSON(w, 200, map[string]any{"items": out, "total": len(out)})
}

func handleVideos(w http.ResponseWriter, r *http.Request) {
	courseID, _ := strconv.ParseInt(r.PathValue("courseId"), 10, 64)
	clazzID, _ := strconv.ParseInt(r.PathValue("clazzId"), 10, 64)
	cpi, _ := strconv.ParseInt(r.URL.Query().Get("cpi"), 10, 64)
	if courseID == 0 || clazzID == 0 || cpi == 0 {
		writeErr(w, 400, "缺少课程参数")
		return
	}
	chapters, err := client.TaskPoints(courseID, clazzID, cpi)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	type chapterOut struct {
		ID          int64          `json:"id"`
		Label       string         `json:"label"`
		Name        string         `json:"name"`
		CombineName string         `json:"combineName"`
		Finished    int            `json:"finished"`
		Total       int            `json:"total"`
		Videos      []cx.VideoTask `json:"videos"`
	}
	var out []chapterOut
	finished, total := 0, 0
	for _, ch := range chapters {
		var vids []cx.VideoTask
		for _, t := range ch.Tasks {
			if t.Type != "视频" && t.Type != "" {
				continue
			}
			vids = append(vids, t)
			total++
			if t.Finished {
				finished++
			}
		}
		if len(vids) == 0 {
			continue
		}
		out = append(out, chapterOut{
			ID: ch.ID, Label: ch.Label, Name: ch.Name, CombineName: ch.CombineName,
			Finished: countDone(vids), Total: len(vids), Videos: vids,
		})
	}
	writeJSON(w, 200, map[string]any{
		"chapters": out,
		"summary":  map[string]any{"finished": finished, "total": total},
	})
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

func handleAttachments(w http.ResponseWriter, r *http.Request) {
	courseID, _ := strconv.ParseInt(r.PathValue("courseId"), 10, 64)
	clazzID, _ := strconv.ParseInt(r.PathValue("clazzId"), 10, 64)
	cpi, _ := strconv.ParseInt(r.URL.Query().Get("cpi"), 10, 64)
	chapterID, _ := strconv.ParseInt(r.URL.Query().Get("chapterId"), 10, 64)
	if chapterID == 0 {
		writeErr(w, 400, "缺少 chapterId")
		return
	}
	atts, err := client.ChapterAttachments(courseID, clazzID, cpi, chapterID)
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"items": atts, "total": len(atts)})
}

func handleJobs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"items": manager.List()})
}

func handleJob(w http.ResponseWriter, r *http.Request) {
	snap, ok := manager.Get(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "任务不存在")
		return
	}
	writeJSON(w, 200, snap)
}

func handleStopJob(w http.ResponseWriter, r *http.Request) {
	if !manager.Stop(r.PathValue("id")) {
		writeErr(w, 404, "任务不存在")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func handleStartJob(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CourseID    int64    `json:"courseId"`
		ClazzID     int64    `json:"clazzId"`
		Cpi         int64    `json:"cpi"`
		ChapterID   int64    `json:"chapterId"`
		JobIDs      []string `json:"jobIds"`
		Interval    int      `json:"interval"`
		Concurrency int      `json:"concurrency"`
		CourseName  string   `json:"courseName"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if req.CourseID == 0 || req.ClazzID == 0 || req.Cpi == 0 {
		writeErr(w, 400, "缺少课程参数")
		return
	}
	interval := time.Duration(req.Interval) * time.Second
	if interval == 0 {
		interval = 60 * time.Second
	}
	title := req.CourseName
	if title == "" {
		title = fmt.Sprintf("课程 %d", req.CourseID)
	}
	course := cx.Course{CourseID: req.CourseID, ClazzID: req.ClazzID, Cpi: req.Cpi, CourseName: title, Name: title}
	snap, err := manager.Start(client, course, cx.WatchOptions{
		ChapterID:   req.ChapterID,
		JobIDs:      req.JobIDs,
		Interval:    interval,
		Concurrency: req.Concurrency,
	})
	if err != nil {
		writeErr(w, 502, err.Error())
		return
	}
	writeJSON(w, 200, snap)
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
	resp, err := client.HTTP().Do(req)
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
