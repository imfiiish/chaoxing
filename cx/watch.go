package cx

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// VideoJob is one task point (video or document) inside a watch job.
type VideoJob struct {
	ChapterID   int64  `json:"chapterId"`
	ChapterName string `json:"chapterName"`
	Type        string `json:"type"` // 视频|文档
	Name        string `json:"name"`
	JobID       string `json:"jobId"`
	Duration    int    `json:"duration"`
	PlayingTime int    `json:"playingTime"`
	WatchTime   int64  `json:"watchTime"`
	Status      string `json:"status"` // pending|running|done|skipped|failed|stopped
	Passed      bool   `json:"passed"`
	Message     string `json:"message"`
}

type Job struct {
	ID        string    `json:"id"`
	AccountID string    `json:"accountId"`
	Title     string    `json:"title"`
	Created   time.Time `json:"created"`

	CourseID int64 `json:"courseId"`
	ClazzID  int64 `json:"clazzId"`
	Cpi      int64 `json:"cpi"`

	mu      sync.Mutex
	running bool
	queued  bool
	cancel  context.CancelFunc
	videos  []*VideoJob
	logs    []LogLine
	err     string
}

type LogLine struct {
	At   string `json:"at"`
	Text string `json:"text"`
}

type JobSnapshot struct {
	ID        string     `json:"id"`
	AccountID string     `json:"accountId"`
	Title     string     `json:"title"`
	Created   time.Time  `json:"created"`
	Running   bool       `json:"running"`
	Queued    bool       `json:"queued"`
	Error     string     `json:"error,omitempty"`
	Videos    []VideoJob `json:"videos"`
	Logs      []LogLine  `json:"logs"`
	Done      int        `json:"done"`
	Total     int        `json:"total"`
}

// insert adds the job after checking, atomically, that no other active job
// already covers one of its target videos. This makes repeated clicks on
// "刷这个" / "刷本章" idempotent instead of spawning duplicate heartbeat streams.
func (m *Manager) insert(job *Job, targets map[string]bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.order {
		other := m.jobs[id]
		other.mu.Lock()
		active := other.running || other.queued
		conflict := false
		if active {
			for _, v := range other.videos {
				if v.Status != "pending" && v.Status != "running" {
					continue
				}
				if targets[v.JobID] {
					conflict = true
					break
				}
			}
		}
		other.mu.Unlock()
		if conflict {
			return fmt.Errorf("%w（任务 %s）", ErrJobConflict, other.ID)
		}
	}
	m.jobs[job.ID] = job
	m.order = append([]string{job.ID}, m.order...)
	// Keep the job list bounded: finished jobs are only history, and every
	// snapshot copies their logs/videos on each poll.
	const maxJobsPerAccount = 60
	for len(m.order) > maxJobsPerAccount {
		id := m.order[len(m.order)-1]
		old := m.jobs[id]
		busy := false
		if old != nil {
			old.mu.Lock()
			busy = old.running || old.queued
			old.mu.Unlock()
		}
		if busy {
			break
		}
		delete(m.jobs, id)
		m.order = m.order[:len(m.order)-1]
	}
	return nil
}

func (j *Job) log(format string, args ...any) {
	line := LogLine{At: time.Now().Format("15:04:05"), Text: fmt.Sprintf(format, args...)}
	j.mu.Lock()
	j.logs = append(j.logs, line)
	if len(j.logs) > 800 {
		j.logs = j.logs[len(j.logs)-800:]
	}
	j.mu.Unlock()
}

func (j *Job) snapshot() JobSnapshot {
	j.mu.Lock()
	defer j.mu.Unlock()
	vids := make([]VideoJob, 0, len(j.videos))
	done := 0
	for _, v := range j.videos {
		vids = append(vids, *v)
		if v.Status == "done" || v.Status == "skipped" || v.Status == "failed" {
			done++
		}
	}
	logs := make([]LogLine, len(j.logs))
	copy(logs, j.logs)
	return JobSnapshot{
		ID: j.ID, AccountID: j.AccountID, Title: j.Title, Created: j.Created, Running: j.running,
		Queued: j.queued, Error: j.err, Videos: vids, Logs: logs, Done: done, Total: len(vids),
	}
}

// ErrJobConflict means another active job already covers the same videos.
var ErrJobConflict = errors.New("已有任务正在处理这些视频")

// IsHyperlinkTask reports whether a progress task type is a hyperlink point.
// The progress API calls them 超链接; the attachment module is "hyperlink".
func IsHyperlinkTask(typ string) bool {
	switch typ {
	case "超链接", "链接", "外链":
		return true
	}
	return false
}

func isWatchableType(typ string) bool {
	switch typ {
	case "视频", "文档", "音频":
		return true
	}
	return IsHyperlinkTask(typ)
}

// Manager owns every running watch job.
const (
	maxAccountConcurrency = 64
	defaultConcurrency    = 4
)

// clampConcurrency bounds the per-job worker count. The UI offers
// 1/2/4/8/16/32/64; API callers get the same limits.
func clampConcurrency(n int) int {
	if n <= 0 {
		return defaultConcurrency
	}
	if n > maxAccountConcurrency {
		return maxAccountConcurrency
	}
	return n
}

type Manager struct {
	ownerID string
	mu      sync.Mutex
	sem     chan struct{}
	jobs    map[string]*Job
	order   []string
}

// NewManager creates a job manager for one account. Each account gets its own
// semaphore so multiple accounts can watch videos at the same time without
// sharing (and starving) a single global concurrency pool.
func NewManager(ownerID string) *Manager {
	return &Manager{
		ownerID: ownerID,
		sem:     make(chan struct{}, maxAccountConcurrency),
		jobs:    map[string]*Job{},
	}
}

// WatchOptions selects which videos to watch.
type WatchOptions struct {
	ChapterID   int64    // 0 = all chapters
	JobIDs      []string // empty = all unfinished videos
	Interval    time.Duration
	Concurrency int // videos watched in parallel, default 4
}

// Start creates and launches a background job.
func (m *Manager) Start(c *Client, course Course, opts WatchOptions) (*JobSnapshot, error) {
	if opts.Interval <= 0 {
		opts.Interval = 60 * time.Second
	}
	if opts.Interval < 5*time.Second {
		opts.Interval = 5 * time.Second
	}
	opts.Concurrency = clampConcurrency(opts.Concurrency)
	tasks, err := c.TaskPoints(course.CourseID, course.ClazzID, course.Cpi)
	if err != nil {
		return nil, err
	}
	videos := buildVideoJobs(tasks, opts)
	if len(videos) == 0 {
		return nil, errors.New("没有需要完成的任务点")
	}
	targets := map[string]bool{}
	for _, v := range videos {
		if v.Status != "skipped" {
			targets[v.JobID] = true
		}
	}
	if len(targets) == 0 {
		return nil, errors.New("这些任务点都已完成，无需再刷")
	}

	ctx, cancel := context.WithCancel(context.Background())
	job := &Job{
		ID:        fmt.Sprintf("job-%d", time.Now().UnixNano()),
		AccountID: m.ownerID,
		Title:     course.CourseName,
		Created:   time.Now(),
		CourseID:  course.CourseID,
		ClazzID:   course.ClazzID,
		Cpi:       course.Cpi,
		queued:    false,
		running:   true, // active from the moment it is inserted
		cancel:    cancel,
		videos:    videos,
	}
	job.log("创建任务：%s，共 %d 个任务点，并发 %d", job.Title, len(videos), opts.Concurrency)
	if err := m.insert(job, targets); err != nil {
		cancel()
		return nil, err
	}

	go func() {
		job.log("任务开始")
		runJob(ctx, c, course, job, opts.Interval, opts.Concurrency, m.sem)
		job.mu.Lock()
		job.running = false
		job.mu.Unlock()
		cancel()
	}()

	snap := job.snapshot()
	return &snap, nil
}

// buildVideoJobs selects the task points a watch job will process. Hyperlinks
// are single-request task points like documents.
func buildVideoJobs(tasks []ChapterTasks, opts WatchOptions) []*VideoJob {
	wanted := map[string]bool{}
	for _, id := range opts.JobIDs {
		wanted[id] = true
	}
	var videos []*VideoJob
	for _, ch := range tasks {
		if opts.ChapterID != 0 && ch.ID != opts.ChapterID {
			continue
		}
		for _, t := range ch.Tasks {
			typ := t.Type
			if typ == "" {
				typ = "视频"
			}
			if !isWatchableType(typ) {
				continue
			}
			if len(wanted) > 0 && !wanted[t.JobID] {
				continue
			}
			if len(wanted) == 0 && t.Finished {
				continue
			}
			if t.JobID == "" {
				continue
			}
			v := &VideoJob{
				ChapterID:   ch.ID,
				ChapterName: ch.CombineName,
				Type:        typ,
				Name:        t.Name,
				JobID:       t.JobID,
				WatchTime:   t.WatchTime,
				Status:      "pending",
			}
			if t.Finished {
				v.Status = "skipped"
				v.Passed = true
				v.Message = "已完成"
			}
			videos = append(videos, v)
		}
	}
	return videos
}

func runJob(ctx context.Context, c *Client, course Course, job *Job, interval time.Duration, concurrency int, sem chan struct{}) {
	total := len(job.videos)
	workers := concurrency
	if workers < 1 {
		workers = 1
	}
	if workers > total {
		workers = total
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= total {
					return
				}
				v := job.videos[i]
				if ctx.Err() != nil {
					job.mu.Lock()
					if v.Status == "pending" || v.Status == "running" {
						v.Status = "stopped"
						v.Message = "已停止"
					}
					job.mu.Unlock()
					continue
				}
				job.mu.Lock()
				if v.Status == "skipped" {
					job.mu.Unlock()
					continue
				}
				v.Status = "running"
				job.mu.Unlock()
				job.log("[%d/%d] %s %s", i+1, total, v.Type, shortName(v.Name))
				runOne := watchOne
				switch {
				case v.Type == "文档":
					runOne = completeDocument
				case IsHyperlinkTask(v.Type):
					runOne = completeHyperlink
				}
				var passed bool
				var err error
				for attempt := 1; attempt <= 3; attempt++ {
					passed, err = runOne(ctx, c, course, job, v, interval, sem, job.log)
					if passed || errors.Is(err, ErrChapterLocked) ||
						errors.Is(err, context.Canceled) || ctx.Err() != nil {
						break
					}
					if attempt < 3 {
						if errors.Is(err, ErrAntiBot) {
							job.log("  %s 被超星风控拦下，等待 60 秒后重试（并发建议降到 2-4）", shortName(v.Name))
							if !sleepCtx(ctx, 60*time.Second) {
								err = context.Canceled
								break
							}
							continue
						}
						job.log("  %s 第 %d 次未完成，5 秒后重试", shortName(v.Name), attempt)
						if !sleepCtx(ctx, 5*time.Second) {
							err = context.Canceled
							break
						}
					}
				}
				job.mu.Lock()
				v.Passed = passed
				if err != nil {
					switch {
					case errors.Is(err, context.Canceled) || ctx.Err() != nil:
						v.Status = "stopped"
						v.Message = "已停止"
					case errors.Is(err, ErrChapterLocked):
						v.Status = "skipped"
						v.Message = "章节未开放（需先完成上一章检测）"
					default:
						v.Status = "failed"
						v.Message = err.Error()
					}
				} else if passed {
					v.Status = "done"
					v.Message = "已完成"
				} else {
					v.Status = "failed"
					v.Message = "未通过（服务端未确认完成）"
				}
				job.mu.Unlock()
				if err != nil && !errors.Is(err, context.Canceled) {
					job.log("  %s ! %s", shortName(v.Name), err.Error())
				} else if passed {
					job.log("  %s ✓ 已完成", shortName(v.Name))
				}
			}
		}()
	}
	wg.Wait()
	job.log("任务结束")
}

func shortName(s string) string {
	r := []rune(s)
	if len(r) <= 22 {
		return s
	}
	return string(r[:22]) + "…"
}

func watchOne(ctx context.Context, c *Client, course Course, job *Job, v *VideoJob, interval time.Duration, sem chan struct{}, logf func(string, ...any)) (bool, error) {
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return false, context.Canceled
	}
	atts, defaults, err := c.chapterCardsCached(course.CourseID, course.ClazzID, course.Cpi, v.ChapterID)
	if err != nil {
		return false, fmt.Errorf("读取章节资源失败: %w", err)
	}
	var att *Attachment
	for i := range atts {
		a := &atts[i]
		if a.JobID == v.JobID {
			att = a
			break
		}
	}
	if att == nil {
		// fall back: the only video in the chapter
		for i := range atts {
			a := &atts[i]
			if a.Type == "video" || (a.ObjectID != "" && a.AttDuration > 0) {
				att = a
				break
			}
		}
	}
	if att == nil || att.ObjectID == "" {
		return false, errors.New("未找到视频资源（可能需要在学习页手动打开）")
	}
	if att.Passed() {
		return true, nil
	}

	var st *VideoStatus
	if v.Type == "音频" {
		st, err = c.AudioStatus(att.ObjectID)
	} else {
		st, err = c.VideoStatus(att.ObjectID)
	}
	if err != nil {
		return false, fmt.Errorf("读取音视频信息失败: %w", err)
	}
	duration := st.Duration
	if duration <= 0 {
		duration = att.AttDuration
	}
	if duration <= 0 {
		return false, errors.New("视频时长未知")
	}
	job.mu.Lock()
	v.Duration = duration
	job.mu.Unlock()

	me, err := c.Me()
	if err != nil {
		return false, err
	}
	// videojs-ext signs with mArg.defaults.userid, not with the sso uid.
	userID := strOf(defaults["userid"])
	if userID == "" {
		userID = me.UID
	}
	start := int(att.PlayTime / 1000)
	if start < 0 || start >= duration-2 {
		start = 0
	}
	// If resuming near the end would not leave enough wall-clock time for the
	// still-missing watch time, restart from the beginning instead.
	if start > 0 {
		stepGuess := int(interval.Seconds())
		if stepGuess < 5 {
			stepGuess = 5
		}
		remaining := (duration - start) + 10*stepGuess
		need := duration - int(v.WatchTime/1000)
		if need > 0 && remaining < need {
			logf("  剩余时间不足以补足观看时长，从 00:00 重新观看")
			start = 0
		}
	}
	job.mu.Lock()
	v.PlayingTime = start
	job.mu.Unlock()
	logf("  时长 %s，从 %s 开始", mmss(duration), mmss(start))

	pt := start
	drag := 3
	step := int(interval.Seconds())
	if step < 5 {
		step = 5
	}
	// Stagger concurrent workers a little so heartbeats do not arrive in a burst.
	if !sleepCtx(ctx, time.Duration(rand.IntN(1500))*time.Millisecond) {
		return false, context.Canceled
	}
	base := VideoLogParams{
		ClazzID:             course.ClazzID,
		Cpi:                 course.Cpi,
		UserID:              userID,
		CourseID:            course.CourseID,
		JobID:               att.JobID,
		ObjectID:            att.ObjectID,
		OtherInfo:           att.OtherInfo,
		AttDuration:         att.AttDuration,
		AttDurationEnc:      att.AttDurationEnc,
		VideoFaceCaptureEnc: att.VideoFaceCaptureEnc,
		DToken:              st.DToken,
		Duration:            duration,
		RT:                  att.RT,
		DType:               "Video",
	}
	if v.Type == "音频" {
		base.DType = "Audio"
	}

	// Some videos accept a single "drag to the end" event as completed.
	// It costs one request and often finishes short videos instantly. When
	// the attachment says fast-forward is disabled, skip the attempt: the
	// server rejects it and it only wastes a request.
	if att.FastForward {
		fast := base
		fast.PlayingTime = duration
		fast.IsDrag = 4
		if res, ferr := c.SendVideoLog(fast); ferr == nil {
			if res.IsPassed {
				logf("  瞬间完成（isdrag=4）")
				return true, nil
			}
			logf("  瞬间完成未通过，改为正常观看")
		} else {
			logf("  瞬间完成尝试失败：%v", ferr)
		}
	} else {
		logf("  该视频不允许快进，跳过瞬间完成尝试")
	}

	stuckAtEnd := 0
	for {
		if ctx.Err() != nil {
			return false, context.Canceled
		}
		p := base
		p.PlayingTime = pt
		p.IsDrag = drag
		res, err := sendLogWithRecovery(ctx, c, p, logf)
		if err != nil {
			return false, fmt.Errorf("上报失败: %w", err)
		}
		job.mu.Lock()
		v.PlayingTime = pt
		job.mu.Unlock()
		if res.IsPassed {
			return true, nil
		}
		if res.HasJobLimit {
			return false, errors.New("触发任务点数量上限，暂停本课程")
		}
		if res.VideoTimeLimit {
			logf("  本次学习时长已达上限，等待 5 分钟")
			if !sleepCtx(ctx, 5*time.Minute) {
				return false, context.Canceled
			}
			continue
		}
		if pt >= duration {
			stuckAtEnd++
			if stuckAtEnd >= 10 {
				return false, nil
			}
			logf("  已看完，等待服务端确认（%d/10）", stuckAtEnd)
		} else {
			next := pt + step
			if next > duration {
				next = duration
			}
			pt = next
			drag = 0
		}
		if !sleepCtx(ctx, jitter(interval)) {
			return false, context.Canceled
		}
	}
}

// completeDocument finishes a document task point with a single job/document
// request. jtoken comes from the chapter's mArg attachment.
func completeDocument(ctx context.Context, c *Client, course Course, job *Job, v *VideoJob, _ time.Duration, sem chan struct{}, logf func(string, ...any)) (bool, error) {
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return false, context.Canceled
	}
	atts, err := c.ChapterAttachments(course.CourseID, course.ClazzID, course.Cpi, v.ChapterID)
	if err != nil {
		return false, fmt.Errorf("读取章节资源失败: %w", err)
	}
	var att *Attachment
	for i := range atts {
		a := &atts[i]
		if a.JobID == v.JobID {
			att = a
			break
		}
	}
	if att == nil {
		return false, errors.New("未找到文档资源（可能需要在学习页手动打开）")
	}
	if att.Passed() {
		return true, nil
	}
	if att.JToken == "" {
		return false, errors.New("文档缺少 jtoken（可能需要在学习页手动打开一次）")
	}
	name := att.Name
	if name == "" {
		name = v.Name
	}
	logf("  提交文档任务：%s", shortName(name))
	if err := c.MarkDocument(course.CourseID, course.ClazzID, v.ChapterID, v.JobID, att.JToken, att.MicroTopicID); err != nil {
		return false, fmt.Errorf("提交文档任务失败: %w", err)
	}
	return true, nil
}

// completeHyperlink completes a hyperlink task point. The link is never
// fetched; the ananas module reports the click with one GET.
func completeHyperlink(ctx context.Context, c *Client, course Course, job *Job, v *VideoJob, _ time.Duration, sem chan struct{}, logf func(string, ...any)) (bool, error) {
	select {
	case sem <- struct{}{}:
		defer func() { <-sem }()
	case <-ctx.Done():
		return false, context.Canceled
	}
	atts, err := c.ChapterAttachments(course.CourseID, course.ClazzID, course.Cpi, v.ChapterID)
	if err != nil {
		return false, fmt.Errorf("读取章节资源失败: %w", err)
	}
	var att *Attachment
	for i := range atts {
		if atts[i].JobID == v.JobID {
			att = &atts[i]
			break
		}
	}
	if att == nil {
		// A chapter can contain several links; only guess when there is
		// exactly one, otherwise the wrong task point could be completed.
		var links []*Attachment
		for i := range atts {
			if atts[i].Type == "hyperlink" || atts[i].Module == "hyperlink" {
				links = append(links, &atts[i])
			}
		}
		if len(links) == 1 {
			att = links[0]
		}
	}
	if att == nil {
		return false, errors.New("未找到超链接资源（可能需要在学习页手动打开）")
	}
	if att.JToken == "" {
		return false, errors.New("超链接缺少 jtoken（可能需要在学习页手动打开一次）")
	}
	name := att.Name
	if name == "" {
		name = v.Name
	}
	logf("  提交超链接任务：%s", shortName(name))
	if err := c.MarkHyperlink(course.CourseID, course.ClazzID, v.ChapterID, v.JobID, att.JToken, att.MicroTopicID); err != nil {
		return false, fmt.Errorf("提交超链接任务失败: %w", err)
	}
	return true, nil
}

func sendLogWithRecovery(ctx context.Context, c *Client, p VideoLogParams, logf func(string, ...any)) (*VideoLogResult, error) {
	res, err := c.SendVideoLog(p)
	if err == nil {
		return res, nil
	}
	if errors.Is(err, ErrAuth) {
		if _, rerr := c.Relogin(); rerr == nil {
			res, err = c.SendVideoLog(p)
			if err == nil {
				return res, nil
			}
		}
	}
	var he *HTTPError
	if !errors.As(err, &he) || he.Code != http.StatusForbidden {
		return nil, err
	}

	logf("  上报 403，尝试切换 rt 重试")
	for _, rt := range []string{"1", "0.9"} {
		if rt == p.RT {
			continue
		}
		p.RT = rt
		if res, err = c.SendVideoLog(p); err == nil {
			logf("  rt=%s 重试成功", rt)
			return res, nil
		}
	}

	logf("  刷新视频令牌后重试")
	if st, serr := c.VideoStatus(p.ObjectID); serr == nil && st.DToken != "" {
		p.DToken = st.DToken
		if st.Duration > 0 {
			p.Duration = st.Duration
		}
		if res, err = c.SendVideoLog(p); err == nil {
			return res, nil
		}
	}

	logf("  重新登录后重试")
	if _, rerr := c.Relogin(); rerr == nil {
		if st, serr := c.VideoStatus(p.ObjectID); serr == nil && st.DToken != "" {
			p.DToken = st.DToken
			if st.Duration > 0 {
				p.Duration = st.Duration
			}
		}
		if res, err = c.SendVideoLog(p); err == nil {
			return res, nil
		}
	}
	return nil, err
}

func jitter(d time.Duration) time.Duration {
	if d <= 2*time.Second {
		return d
	}
	delta := int64(d) / 10
	return d + time.Duration(rand.Int64N(2*delta+1)) - time.Duration(delta)
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (m *Manager) Stop(id string) bool {
	m.mu.Lock()
	j, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return false
	}
	j.mu.Lock()
	if j.cancel != nil {
		j.cancel()
	}
	j.mu.Unlock()
	return true
}

func (m *Manager) Get(id string) (JobSnapshot, bool) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return JobSnapshot{}, false
	}
	return j.snapshot(), true
}

func (m *Manager) List() []JobSnapshot {
	m.mu.Lock()
	order := append([]string(nil), m.order...)
	m.mu.Unlock()
	out := make([]JobSnapshot, 0, len(order))
	for _, id := range order {
		if s, ok := m.Get(id); ok {
			out = append(out, s)
		}
	}
	return out
}

func (m *Manager) Active() bool {
	active, _ := m.Stats()
	return active > 0
}

// Stats returns the number of running/queued jobs and the total job count.
func (m *Manager) Stats() (active, total int) {
	m.mu.Lock()
	jobs := make([]*Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		jobs = append(jobs, j)
	}
	m.mu.Unlock()
	total = len(jobs)
	for _, j := range jobs {
		j.mu.Lock()
		busy := j.running || j.queued
		j.mu.Unlock()
		if busy {
			active++
		}
	}
	return active, total
}

// StopAll cancels every running or queued job of this account.
func (m *Manager) StopAll() {
	m.mu.Lock()
	jobs := make([]*Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		jobs = append(jobs, j)
	}
	m.mu.Unlock()
	for _, j := range jobs {
		j.mu.Lock()
		cancel := j.cancel
		j.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
}

func mmss(sec int) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}
