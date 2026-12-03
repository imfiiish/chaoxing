package cx

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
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
	// WorkID is the numeric work relation for a chapter quiz task point. It is
	// persisted so a restored quiz job can re-fetch the same work page.
	WorkID      int64 `json:"workId,omitempty"`
	Duration    int   `json:"duration"`
	PlayingTime int   `json:"playingTime"`
	WatchTime   int64 `json:"watchTime"`
	// TopUp marks a task point the server already counts as finished but
	// whose watch time may still be short (for example because an older
	// build completed it with isdrag=4). It is only set for explicitly
	// requested videos, never for bulk runs.
	TopUp   bool   `json:"topUp,omitempty"`
	Status  string `json:"status"` // pending|running|done|skipped|failed|stopped
	Passed  bool   `json:"passed"`
	Message string `json:"message"`

	// quizPrepared is set once a quiz has waited its human-like answering time,
	// so a retry does not sit through the same pause again.
	quizPrepared bool
}

type Job struct {
	ID        string    `json:"id"`
	AccountID string    `json:"accountId"`
	Title     string    `json:"title"`
	Created   time.Time `json:"created"`

	CourseID int64 `json:"courseId"`
	ClazzID  int64 `json:"clazzId"`
	Cpi      int64 `json:"cpi"`

	// ReadMinutes marks a 补阅读时长 job: instead of finishing task points it
	// sends readlog heartbeats for this many minutes. ReadElapsed tracks the
	// active minutes already reported, so a restart resumes the remainder.
	ReadMinutes int           `json:"readMinutes,omitempty"`
	ReadElapsed time.Duration `json:"-"`

	// IntervalSeconds is persisted so restored jobs keep their heartbeat rate.
	IntervalSeconds int `json:"intervalSeconds,omitempty"`

	// Concurrency is how many task points this job reports in parallel. The
	// default is 1; changing it at runtime is signalled through
	// concurrencyChanged so runJob can grow or shrink its worker pool.
	Concurrency int `json:"concurrency,omitempty"`

	// ForceActive lets this job keep reporting during the nightly pause window
	// after the user clicks 强行开始. It is persisted with the job.
	ForceActive bool `json:"forceActive,omitempty"`

	mu                 sync.Mutex
	running            bool
	queued             bool
	cancel             context.CancelFunc
	concurrencyChanged chan struct{}
	forceCh            chan struct{}
	// run executes the job. It is installed by Start/startReadTime and only
	// called by Manager.dispatch/ForceStart.
	run    func()
	videos []*VideoJob
	logs   []LogLine
	err    string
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
	CourseID  int64      `json:"courseId"`
	ClazzID   int64      `json:"clazzId"`
	Cpi       int64      `json:"cpi"`
	Error     string     `json:"error,omitempty"`
	Videos    []VideoJob `json:"videos"`
	Logs      []LogLine  `json:"logs"`
	Done      int        `json:"done"`
	Total     int        `json:"total"`

	// Restart support: ReadMinutes/ReadElapsed/IntervalSeconds are enough to
	// rebuild the job's run loop after a process restart.
	ReadMinutes     int `json:"readMinutes,omitempty"`
	ReadElapsed     int `json:"readElapsed,omitempty"` // seconds
	IntervalSeconds int `json:"intervalSeconds,omitempty"`
	Concurrency     int `json:"concurrency"`

	// ForceActive reports that the nightly pause is bypassed for this job, and
	// Paused reports that the pause window is active right now.
	ForceActive bool `json:"forceActive,omitempty"`
	Paused      bool `json:"paused,omitempty"`

	// Remaining is the estimated number of active seconds left (videos use
	// their duration minus credited watch time). EtaAt is filled by Hub and is
	// the estimated finish time once the account's earlier jobs are done,
	// skipping the nightly pause window.
	Remaining int       `json:"remaining"`
	EtaAt     time.Time `json:"etaAt,omitempty"`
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

// dispatch starts the oldest queued job when the account is idle. It is called
// after every insert and after every job finishes, so by default jobs of one
// account run strictly one after another.
func (m *Manager) dispatch() {
	m.mu.Lock()
	if m.active > 0 {
		m.mu.Unlock()
		return
	}
	// m.order is newest first, so scan from the end for the oldest queued job.
	var next *Job
	for i := len(m.order) - 1; i >= 0; i-- {
		j := m.jobs[m.order[i]]
		if j == nil {
			continue
		}
		j.mu.Lock()
		queued := j.queued
		j.mu.Unlock()
		if queued {
			next = j
			break
		}
	}
	if next == nil {
		m.mu.Unlock()
		return
	}
	next.mu.Lock()
	next.queued = false
	next.running = true
	run := next.run
	next.mu.Unlock()
	m.active++
	m.mu.Unlock()

	if run == nil {
		m.finish(next)
		return
	}
	next.log("任务开始")
	go func() {
		run()
		m.finish(next)
	}()
}

// ForceStart launches a queued job immediately, even when another job of the
// same account is still running. The account queue resumes when all running
// jobs have finished.
func (m *Manager) ForceStart(id string) error {
	m.mu.Lock()
	j := m.jobs[id]
	if j == nil {
		m.mu.Unlock()
		return ErrJobNotFound
	}
	j.mu.Lock()
	if !j.queued || j.running || j.run == nil {
		j.mu.Unlock()
		m.mu.Unlock()
		return ErrJobNotQueued
	}
	j.queued = false
	j.running = true
	run := j.run
	j.mu.Unlock()
	m.active++
	m.mu.Unlock()

	j.log("强行开始（跳过队列）")
	go func() {
		run()
		m.finish(j)
	}()
	return nil
}

// ForceActive makes an active job ignore the nightly pause window, so a paused
// task can keep reporting after the user clicks 强行开始.
func (m *Manager) ForceActive(id string) error {
	m.mu.Lock()
	j := m.jobs[id]
	m.mu.Unlock()
	if j == nil {
		return ErrJobNotFound
	}
	j.mu.Lock()
	if !j.running && !j.queued {
		j.mu.Unlock()
		return ErrJobNotQueued
	}
	already := j.ForceActive
	j.ForceActive = true
	j.mu.Unlock()
	if already {
		return nil
	}
	select {
	case j.forceCh <- struct{}{}:
	default:
	}
	j.log("强行开始：忽略 %s 夜间暂停", PauseWindowLabel())
	return nil
}

// SetConcurrency changes how many task points a job reports in parallel. The
// change is picked up by a running job's scheduler before it launches the next
// task point.
func (m *Manager) SetConcurrency(id string, n int) bool {
	m.mu.Lock()
	j := m.jobs[id]
	m.mu.Unlock()
	if j == nil {
		return false
	}
	n = clampConcurrency(n)
	j.mu.Lock()
	// Quiz submissions must stay sequential, so mixed/quiz jobs ignore any
	// concurrency increase and keep a single worker.
	hasQuiz := false
	for _, v := range j.videos {
		if isWorkTaskType(v.Type) {
			hasQuiz = true
			break
		}
	}
	if hasQuiz {
		n = 1
	}
	j.Concurrency = n
	j.mu.Unlock()
	select {
	case j.concurrencyChanged <- struct{}{}:
	default:
	}
	if hasQuiz {
		j.log("测验任务按顺序提交，并发保持为 1")
		return true
	}
	j.log("并发调整为 %d", n)
	return true
}

// finish marks a job as no longer running and hands the account queue to the
// next job once every running job is done.
func (m *Manager) finish(job *Job) {
	m.mu.Lock()
	job.mu.Lock()
	job.running = false
	cancel := job.cancel
	job.mu.Unlock()
	if m.active > 0 {
		m.active--
	}
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.dispatch()
}

// Kick starts the next queued job if the account is idle. It lets the caller
// queue restored jobs first and only start them once the account is ready.
func (m *Manager) Kick() {
	m.dispatch()
}

// Restore re-adds persisted jobs to the account queue without starting them.
// Task points that finished before the restart become skipped, interrupted
// ones are retried, and a 补阅读时长 job resumes its remaining minutes. The
// caller must invoke Kick after the account is ready (usually after login).
// It returns the number of jobs that still had work left.
func (m *Manager) Restore(c *Client, snaps []JobSnapshot) int {
	restored := 0
	for _, snap := range snaps {
		if snap.AccountID != "" && snap.AccountID != m.ownerID {
			continue
		}
		job := &Job{
			ID:              snap.ID,
			AccountID:       m.ownerID,
			Title:           snap.Title,
			Created:         snap.Created,
			CourseID:        snap.CourseID,
			ClazzID:         snap.ClazzID,
			Cpi:             snap.Cpi,
			ReadMinutes:     snap.ReadMinutes,
			ReadElapsed:     time.Duration(snap.ReadElapsed) * time.Second,
			IntervalSeconds: snap.IntervalSeconds,
			Concurrency:     clampConcurrency(snap.Concurrency),
			ForceActive:     snap.ForceActive,
			queued:          true,

			concurrencyChanged: make(chan struct{}, 1),
			forceCh:            make(chan struct{}, 1),
		}
		if job.ID == "" {
			job.ID = fmt.Sprintf("job-%d", time.Now().UnixNano())
		}
		for _, v := range snap.Videos {
			vv := v
			switch vv.Status {
			case "done":
				// Already completed before the restart: never replay it.
				vv.Status = "skipped"
				vv.Passed = true
				if vv.Message == "" {
					vv.Message = "已完成"
				}
			case "stopped":
				// Stopped by the user before the restart: do not resume.
				continue
			default:
				vv.Status = "pending"
			}
			job.videos = append(job.videos, &vv)
		}
		if job.ReadMinutes > 0 {
			if len(job.videos) == 0 {
				continue
			}
			if left := job.remainingLocked(); left <= 0 {
				continue
			}
		} else {
			pending := 0
			for _, v := range job.videos {
				if v.Status == "pending" {
					pending++
				}
			}
			if pending == 0 {
				continue
			}
		}

		interval := time.Duration(snap.IntervalSeconds) * time.Second
		if job.ReadMinutes > 0 {
			interval = 5 * time.Second
		} else if interval <= 0 {
			interval = 60 * time.Second
		}
		course := Course{
			CourseID:   snap.CourseID,
			ClazzID:    snap.ClazzID,
			Cpi:        snap.Cpi,
			CourseName: snap.Title,
			Name:       snap.Title,
		}
		ctx, cancel := context.WithCancel(context.Background())
		job.cancel = cancel
		job.run = func() {
			runJob(ctx, c, course, job, interval)
		}
		if len(snap.Logs) > 0 {
			job.logs = append(job.logs, snap.Logs...)
		}
		job.log("服务重启，恢复任务")

		m.mu.Lock()
		m.jobs[job.ID] = job
		m.order = append([]string{job.ID}, m.order...)
		m.mu.Unlock()
		restored++
	}
	return restored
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
		Queued: j.queued, CourseID: j.CourseID, ClazzID: j.ClazzID, Cpi: j.Cpi,
		Error: j.err, Videos: vids, Logs: logs, Done: done, Total: len(vids),
		ReadMinutes: j.ReadMinutes, ReadElapsed: int(j.ReadElapsed / time.Second),
		IntervalSeconds: j.IntervalSeconds, Concurrency: j.currentConcurrencyLocked(),
		ForceActive: j.ForceActive, Paused: PausedAt(time.Now()) && !j.ForceActive,
		Remaining: j.remainingLocked(),
	}
}

// currentConcurrency returns the job's worker count with the default applied.
func (j *Job) currentConcurrency() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.currentConcurrencyLocked()
}

// currentConcurrencyLocked is currentConcurrency for callers holding j.mu.
func (j *Job) currentConcurrencyLocked() int {
	return clampConcurrency(j.Concurrency)
}

// Estimated time costs used by Remaining when the real duration is unknown.
const (
	oneShotEstimate      = 8   // document / hyperlink / read: one request
	unknownVideoEstimate = 300 // media without a known duration (5 min)
	quizEstimate         = 180 // quiz: human-like answering time (3 min)
	taskOverheadEstimate = 2   // API bookkeeping per task point
)

// remainingLocked estimates the active seconds left in this job. The caller
// must hold j.mu.
func (j *Job) remainingLocked() int {
	if j.ReadMinutes > 0 {
		left := j.ReadMinutes*60 - int(j.ReadElapsed/time.Second)
		if left < 0 {
			left = 0
		}
		return left
	}
	total := 0
	longest := 0
	for _, v := range j.videos {
		switch v.Status {
		case "done", "skipped", "stopped":
			continue
		}
		task := 0
		if isTimedTaskType(v.Type) {
			seen := int(v.WatchTime / 1000)
			// PlayingTime advances every heartbeat while the server credits
			// watch time at its own pace; the further one is the better guess.
			if v.PlayingTime > seen {
				seen = v.PlayingTime
			}
			secs := v.Duration - seen
			if secs < 0 {
				secs = 0
			}
			if v.Duration <= 0 {
				secs = unknownVideoEstimate
			}
			task = secs
		} else if isWorkTaskType(v.Type) {
			task = quizEstimate
		} else {
			task = oneShotEstimate
		}
		task += taskOverheadEstimate
		total += task
		if task > longest {
			longest = task
		}
	}
	// With parallel workers the wall-clock estimate is roughly the total work
	// divided by the worker count, but never less than the longest single task.
	if c := j.currentConcurrencyLocked(); c > 1 {
		total = (total + c - 1) / c
		if total < longest {
			total = longest
		}
	}
	return total
}

// ErrJobConflict means another active job already covers the same videos.
var ErrJobConflict = errors.New("已有任务正在处理这些视频")

// ErrJobNotFound means the job id is unknown (usually already pruned).
var ErrJobNotFound = errors.New("任务不存在")

// ErrJobNotQueued means a job cannot be force-started because it is already
// running or no longer waiting in the queue.
var ErrJobNotQueued = errors.New("任务不在排队中")

// IsHyperlinkTask reports whether a progress task type is a hyperlink point.
// The progress API calls them 超链接; the attachment module is "hyperlink".
func IsHyperlinkTask(typ string) bool {
	switch typ {
	case "超链接", "链接", "外链":
		return true
	}
	return false
}

// IsReadTask reports whether a progress task type is a 阅读 task point
// (insertreadV2). The reading page itself is never opened; a single GET to
// job/readv2 marks it complete, like a document.
func IsReadTask(typ string) bool {
	return typ == "阅读"
}

// IsLiveTask reports whether a progress task type is a 直播 task point. Live
// task points are watched as a replay on zhibo.chaoxing.com; the service
// credits real elapsed time, so a job has to keep reporting for the duration.
func IsLiveTask(typ string) bool {
	return typ == "直播"
}

func isWatchableType(typ string) bool {
	switch typ {
	case "视频", "文档", "音频":
		return true
	}
	return IsHyperlinkTask(typ) || IsReadTask(typ) || IsLiveTask(typ)
}

// Manager owns every watch job of one account. By default jobs run strictly
// one at a time: a second course started while another job is active is queued
// and launched as soon as the account is idle. A queued job can also be forced
// to start immediately, in which case several jobs run side by side.
const (
	// maxTopUpPasses bounds how many times a finished-but-short video is
	// replayed while waiting for the server to credit watch time.
	maxTopUpPasses = 3

	// defaultConcurrency keeps one task point per account reporting at a time
	// unless the user explicitly raises the per-job concurrency.
	defaultConcurrency = 1
	maxConcurrency     = 64
)

// clampConcurrency bounds a job's worker count. The UI offers
// 1/2/4/8/16/32/64 and API callers get the same limits.
func clampConcurrency(n int) int {
	if n <= 0 {
		return defaultConcurrency
	}
	if n > maxConcurrency {
		return maxConcurrency
	}
	return n
}

type Manager struct {
	ownerID string
	mu      sync.Mutex
	active  int // number of running jobs; >1 only after a forced start
	jobs    map[string]*Job
	order   []string
}

// NewManager creates a job manager for one account. Each account has its own
// queue, so accounts do not block each other.
func NewManager(ownerID string) *Manager {
	return &Manager{
		ownerID: ownerID,
		jobs:    map[string]*Job{},
	}
}

// WatchOptions selects which videos to watch.
type WatchOptions struct {
	ChapterID   int64    // 0 = all chapters
	JobIDs      []string // empty = all unfinished videos
	Interval    time.Duration
	Concurrency int // task points reported in parallel, default 1

	// Mode selects what a bulk course run processes:
	// "watch" (default) skips quizzes, "quiz" only submits chapter quizzes
	// that have complete preset answers, "all" does both in course order.
	Mode string

	// ReadMinutes > 0 starts a 补阅读时长 job for the read task in ChapterID
	// (JobIDs[0] must be its read-... job id) instead of a normal task job.
	ReadMinutes int
}

// Bulk job modes. An empty mode is treated as ModeWatch.
const (
	ModeWatch = "watch"
	ModeQuiz  = "quiz"
	ModeAll   = "all"
)

// WorkAnswerFiller applies preset answers to a fetched quiz page and returns
// how many questions were matched. It is installed by the server so bulk jobs
// can reuse the local answer bank. A nil filler skips every quiz.
var WorkAnswerFiller func(courseID int64, courseName string, page *WorkPage) int

// Start creates and launches a background job.
func (m *Manager) Start(c *Client, course Course, opts WatchOptions) (*JobSnapshot, error) {
	if opts.Interval <= 0 {
		opts.Interval = 60 * time.Second
	}
	if opts.Interval < 5*time.Second {
		opts.Interval = 5 * time.Second
	}
	opts.Concurrency = clampConcurrency(opts.Concurrency)
	if opts.Mode != ModeQuiz && opts.Mode != ModeAll {
		opts.Mode = ModeWatch
	}
	if opts.Mode != ModeWatch {
		// Quiz submissions and mixed runs must stay in course order; parallel
		// workers would submit several quizzes at the same time.
		opts.Concurrency = 1
	}
	if opts.ReadMinutes > 0 {
		return m.startReadTime(c, course, opts)
	}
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
	title := course.CourseName
	switch opts.Mode {
	case ModeQuiz:
		title += " · 仅测验"
	case ModeAll:
		title += " · 全部"
	}
	job := &Job{
		ID:        fmt.Sprintf("job-%d", time.Now().UnixNano()),
		AccountID: m.ownerID,
		Title:     title,
		Created:   time.Now(),
		CourseID:  course.CourseID,
		ClazzID:   course.ClazzID,
		Cpi:       course.Cpi,
		queued:    true, // dispatched below
		cancel:    cancel,
		videos:    videos,

		IntervalSeconds:    int(opts.Interval / time.Second),
		Concurrency:        opts.Concurrency,
		concurrencyChanged: make(chan struct{}, 1),
		forceCh:            make(chan struct{}, 1),
	}
	job.run = func() {
		runJob(ctx, c, course, job, opts.Interval)
	}
	job.log("创建任务：%s，共 %d 个任务点", job.Title, len(videos))
	if err := m.insert(job, targets); err != nil {
		cancel()
		return nil, err
	}

	m.dispatch()

	snap := job.snapshot()
	return &snap, nil
}

// startReadTime launches a single-task job that reports readlog heartbeats
// for opts.ReadMinutes. The reading minutes are credited per course and only
// appear in the statistics the next day, so the job is separate from the
// one-shot task-point completion.
func (m *Manager) startReadTime(c *Client, course Course, opts WatchOptions) (*JobSnapshot, error) {
	if opts.ChapterID == 0 || len(opts.JobIDs) == 0 || opts.JobIDs[0] == "" {
		return nil, errors.New("缺少阅读任务参数")
	}
	minutes := opts.ReadMinutes
	if minutes < 1 {
		return nil, errors.New("补阅读时长至少 1 分钟")
	}
	if minutes > 600 {
		minutes = 600
	}
	v := &VideoJob{
		ChapterID: opts.ChapterID,
		Type:      "阅读时长",
		Name:      fmt.Sprintf("补阅读时长 %d 分钟", minutes),
		JobID:     opts.JobIDs[0],
		Status:    "pending",
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &Job{
		ID:          fmt.Sprintf("job-%d", time.Now().UnixNano()),
		AccountID:   m.ownerID,
		Title:       course.CourseName,
		Created:     time.Now(),
		CourseID:    course.CourseID,
		ClazzID:     course.ClazzID,
		Cpi:         course.Cpi,
		queued:      true, // dispatched below
		cancel:      cancel,
		videos:      []*VideoJob{v},
		ReadMinutes: minutes,

		// logs.js reports every 5 seconds; a longer interval would make the
		// server drop most of the elapsed time.
		IntervalSeconds:    5,
		Concurrency:        1,
		concurrencyChanged: make(chan struct{}, 1),
		forceCh:            make(chan struct{}, 1),
	}
	job.run = func() {
		runJob(ctx, c, course, job, 5*time.Second)
	}
	job.log("创建补阅读时长任务：%s，%d 分钟", job.Title, minutes)
	if err := m.insert(job, map[string]bool{v.JobID: true}); err != nil {
		cancel()
		return nil, err
	}
	m.dispatch()
	snap := job.snapshot()
	return &snap, nil
}

func isMediaTaskType(typ string) bool {
	return typ == "视频" || typ == "音频"
}

// isTimedTaskType marks task points whose duration is spent in real time.
func isTimedTaskType(typ string) bool {
	return isMediaTaskType(typ) || IsLiveTask(typ)
}

// needsTopUp reports whether a finished media task point still lacks watch
// time. DurationSeconds comes from the progress card's Intro; when it is
// unknown, only an explicit selection can trigger a top-up.
func needsTopUp(t VideoTask) bool {
	if t.DurationSeconds <= 0 {
		return false
	}
	return watchShortfall(t.WatchTime, t.DurationSeconds) > 0
}

// buildVideoJobs selects the task points a job will process. In watch mode it
// picks videos, documents, hyperlinks and 阅读 points; quiz mode picks chapter
// quizzes, and all mode picks both in the course's own chapter/task order.
func buildVideoJobs(tasks []ChapterTasks, opts WatchOptions) []*VideoJob {
	mode := opts.Mode
	if mode != ModeQuiz && mode != ModeAll {
		mode = ModeWatch
	}
	includeWatch := mode == ModeWatch || mode == ModeAll
	includeQuiz := mode == ModeQuiz || mode == ModeAll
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
			if isWorkTaskType(typ) {
				if !includeQuiz || t.Finished || t.JobID == "" {
					continue
				}
				if len(wanted) > 0 && !wanted[t.JobID] {
					continue
				}
				videos = append(videos, &VideoJob{
					ChapterID:   ch.ID,
					ChapterName: ch.CombineName,
					Type:        typ,
					Name:        t.Name,
					JobID:       t.JobID,
					WorkID:      t.WorkRelationID,
					Status:      "pending",
				})
				continue
			}
			if !includeWatch || !isWatchableType(typ) {
				continue
			}
			if len(wanted) > 0 && !wanted[t.JobID] {
				continue
			}
			if len(wanted) == 0 && t.Finished && !(isMediaTaskType(typ) && needsTopUp(t)) {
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
				Duration:    t.DurationSeconds,
				WatchTime:   t.WatchTime,
				Status:      "pending",
			}
			if t.Finished {
				// A finished task point can still show 0.0 minutes when it was
				// completed by a "drag to the end" request. Explicitly picked
				// videos are always checked; bulk chapter/course runs only
				// include the ones whose watch time is visibly short.
				if IsLiveTask(typ) {
					v.Status = "skipped"
					v.Passed = true
					v.Message = "已完成"
				} else if isMediaTaskType(typ) && (len(wanted) > 0 || needsTopUp(t)) {
					v.TopUp = true
					v.Message = "已完成，补观看时长"
				} else {
					v.Status = "skipped"
					v.Passed = true
					v.Message = "已完成"
				}
			}
			videos = append(videos, v)
		}
	}
	return videos
}

// isWorkTaskType reports whether a progress item is a chapter quiz/assignment.
// These are submitted through the work module instead of the heartbeat path.
func isWorkTaskType(typ string) bool {
	switch typ {
	case "章节测验", "测验", "作业":
		return true
	}
	return false
}

// Quiz submissions are throttled like a person working through the course: a
// short pause before moving to the next quiz, plus a per-quiz answering time in
// submitQuiz.
func quizSubmitGap() time.Duration {
	return 20*time.Second + time.Duration(rand.IntN(31))*time.Second
}

// quizThinkTime estimates how long a person would take to read and answer the
// quiz: opening the page, one pause per question by type, an occasional extra
// hesitation, clamped to 1-30 minutes.
func quizThinkTime(questions []WorkQuestion) time.Duration {
	sec := 20 + rand.IntN(21) // open the page and read the instructions
	for _, q := range questions {
		switch q.Type {
		case 0, 3: // 单选 / 判断
			sec += 12 + rand.IntN(14)
		case 1: // 多选
			sec += 18 + rand.IntN(18)
		case 2: // 填空
			sec += 25 + rand.IntN(26)
		default: // 主观题等
			sec += 45 + rand.IntN(76)
		}
	}
	sec += rand.IntN(31) // occasional pause
	if sec < 60 {
		sec = 60
	}
	if sec > 1800 {
		sec = 1800
	}
	return time.Duration(sec) * time.Second
}

// ErrWorkSkipped marks a quiz task that cannot be auto-submitted (no complete
// preset answer, already closed, ...). The job records it as skipped instead of
// retrying or treating it as a failure.
var ErrWorkSkipped = errors.New("测验已跳过")

// submitQuiz fetches one chapter quiz, fills the preset answers and submits it.
// Quizzes without a complete answer set are skipped rather than guessed.
func submitQuiz(ctx context.Context, c *Client, course Course, job *Job, v *VideoJob, interval time.Duration, logf func(string, ...any)) (bool, error) {
	if WorkAnswerFiller == nil {
		return false, fmt.Errorf("%w：未配置题库", ErrWorkSkipped)
	}
	page, err := c.FetchWork(course.CourseID, course.ClazzID, course.Cpi, v.ChapterID, v.JobID, v.WorkID)
	if err != nil {
		return false, fmt.Errorf("读取测验失败: %w", err)
	}
	if page.ReadOnly || page.SubmitURL == "" {
		return false, fmt.Errorf("%w：测验已完成或已截止", ErrWorkSkipped)
	}
	if len(page.Questions) == 0 {
		return false, fmt.Errorf("%w：未解析到题目", ErrWorkSkipped)
	}
	matched := WorkAnswerFiller(course.CourseID, course.CourseName, page)
	answers := make(map[string]string, len(page.Questions))
	for _, q := range page.Questions {
		if q.Preset && q.PresetValue != "" {
			answers[q.ID] = q.PresetValue
		}
	}
	if matched < len(page.Questions) || len(answers) < len(page.Questions) {
		return false, fmt.Errorf("%w：题库只有 %d/%d 题答案", ErrWorkSkipped, len(answers), len(page.Questions))
	}
	if !v.quizPrepared {
		think := quizThinkTime(page.Questions)
		logf("  %s 模拟真人作答 %d 秒后提交", shortName(v.Name), int(think/time.Second))
		if !sleepCtx(ctx, think) {
			return false, context.Canceled
		}
		v.quizPrepared = true
	}
	res, err := c.SubmitWork(course.CourseID, course.ClazzID, course.Cpi,
		v.ChapterID, v.JobID, v.WorkID, answers)
	if err != nil {
		return false, err
	}
	if !res.OK {
		msg := res.Msg
		if msg == "" {
			msg = "服务端未确认提交"
		}
		return false, fmt.Errorf("提交失败: %s", msg)
	}
	if !res.Passed {
		logf("  %s 已提交，但未达到及格线", shortName(v.Name))
	}
	return true, nil
}

// runJob processes the job's task points one after another. The account-wide
// queue guarantees that no two jobs (and therefore no two task points) report
// at the same time.
// runJob processes the job's task points with up to job.currentConcurrency()
// workers. The pool is dynamic: raising the concurrency spawns more workers
// before the next task point, lowering it lets the current ones finish.
func runJob(ctx context.Context, c *Client, course Course, job *Job, interval time.Duration) {
	total := len(job.videos)
	var next atomic.Int64
	done := make(chan struct{}, maxConcurrency)
	var wg sync.WaitGroup
	active := 0
	spawn := func() {
		wg.Add(1)
		go func() {
			defer func() {
				wg.Done()
				done <- struct{}{}
			}()
			for {
				i := int(next.Add(1)) - 1
				if i >= total {
					return
				}
				job.processVideo(ctx, c, course, job.videos[i], i+1, total, interval)
			}
		}()
	}

	canceled := ctx.Err() != nil
	for active > 0 || !canceled {
		if !canceled {
			limit := job.currentConcurrency()
			// Never start more workers than there is unclaimed work, so a
			// large concurrency on a small course does not spawn idle workers.
			for active < limit {
				remaining := total - int(next.Load())
				if remaining <= 0 || active >= remaining {
					break
				}
				spawn()
				active++
			}
			canceled = ctx.Err() != nil
		}
		if active == 0 {
			break
		}
		if canceled {
			<-done
			active--
			continue
		}
		select {
		case <-ctx.Done():
			canceled = true
		case <-done:
			active--
		case <-job.concurrencyChanged:
		}
	}
	wg.Wait()

	// Whatever the canceled workers did not claim is stopped, so stopping a
	// job never leaves pending task points behind (which would be resumed
	// after a restart).
	if ctx.Err() != nil {
		job.mu.Lock()
		for _, v := range job.videos {
			if v.Status == "pending" || v.Status == "running" {
				v.Status = "stopped"
				v.Message = "已停止"
			}
		}
		job.mu.Unlock()
	}
	job.log("任务结束")
}

// waitActive is waitActive for one job. A job marked ForceActive ignores the
// nightly pause window and keeps reporting; the force signal also wakes a job
// that is already waiting for the window to end.
func (j *Job) waitActive(ctx context.Context, logf func(string, ...any)) bool {
	paused := false
	for PausedAt(time.Now()) {
		j.mu.Lock()
		forced := j.ForceActive
		j.mu.Unlock()
		if forced {
			return true
		}
		if !paused {
			if logf != nil {
				logf("  %s 暂停刷课，%s 自动继续（可点“强行开始”）",
					PauseWindowLabel(), nextActiveStart(time.Now()).Format("15:04"))
			}
			paused = true
		}
		wait := time.Until(nextActiveStart(time.Now()))
		if wait <= 0 {
			continue
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-j.forceCh:
			timer.Stop()
		case <-timer.C:
		}
	}
	return true
}

// processVideo handles one task point, including retries, and records its
// final status. It is safe to call from several workers at once.
func (j *Job) processVideo(ctx context.Context, c *Client, course Course, v *VideoJob, index, total int, interval time.Duration) {
	if ctx.Err() != nil {
		j.mu.Lock()
		if v.Status == "pending" || v.Status == "running" {
			v.Status = "stopped"
			v.Message = "已停止"
		}
		j.mu.Unlock()
		return
	}
	if !j.waitActive(ctx, j.log) {
		j.mu.Lock()
		if v.Status == "pending" || v.Status == "running" {
			v.Status = "stopped"
			v.Message = "已停止"
		}
		j.mu.Unlock()
		return
	}
	j.mu.Lock()
	if v.Status == "skipped" {
		j.mu.Unlock()
		return
	}
	v.Status = "running"
	j.mu.Unlock()
	j.log("[%d/%d] %s %s", index, total, v.Type, shortName(v.Name))
	runOne := watchOne
	switch {
	case v.Type == "文档":
		runOne = completeDocument
	case IsHyperlinkTask(v.Type):
		runOne = completeHyperlink
	case IsReadTask(v.Type):
		runOne = completeRead
	case IsLiveTask(v.Type):
		runOne = completeLive
	case v.Type == "阅读时长":
		runOne = completeReadTime
	case isWorkTaskType(v.Type):
		runOne = submitQuiz
	}
	var passed bool
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		passed, err = runOne(ctx, c, course, j, v, interval, j.log)
		if passed || errors.Is(err, ErrChapterLocked) ||
			errors.Is(err, ErrWorkSkipped) ||
			errors.Is(err, context.Canceled) || ctx.Err() != nil {
			break
		}
		if attempt < 3 {
			if errors.Is(err, ErrAntiBot) {
				j.log("  %s 被超星风控拦下，等待 60 秒后重试", shortName(v.Name))
				if !sleepCtx(ctx, 60*time.Second) {
					err = context.Canceled
					break
				}
				continue
			}
			j.log("  %s 第 %d 次未完成，5 秒后重试", shortName(v.Name), attempt)
			if !sleepCtx(ctx, 5*time.Second) {
				err = context.Canceled
				break
			}
		}
	}
	j.mu.Lock()
	v.Passed = passed
	if err != nil {
		switch {
		case errors.Is(err, context.Canceled) || ctx.Err() != nil:
			v.Status = "stopped"
			v.Message = "已停止"
		case errors.Is(err, ErrChapterLocked):
			v.Status = "skipped"
			v.Message = "章节未开放（需先完成上一章检测）"
		case errors.Is(err, ErrWorkSkipped):
			v.Status = "skipped"
			v.Message = err.Error()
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
	j.mu.Unlock()
	if err != nil && !errors.Is(err, context.Canceled) {
		j.log("  %s ! %s", shortName(v.Name), err.Error())
	} else if passed {
		j.log("  %s ✓ 已完成", shortName(v.Name))
	}
	// Throttle bulk quiz runs: don't fire the next submission immediately.
	if passed && isWorkTaskType(v.Type) && index < total {
		if !sleepCtx(ctx, quizSubmitGap()) {
			return
		}
	}
}

func shortName(s string) string {
	r := []rune(s)
	if len(r) <= 22 {
		return s
	}
	return string(r[:22]) + "…"
}

// topUpBelowPercent is the watch-time ratio under which a finished task point
// is considered genuinely short. Chaoxing flips a task point to "finished" once
// the player reaches the end, and its watch-time counter normally lands around
// 85-98% of the video; the last minute or two is not actually missing time.
const topUpBelowPercent = 85

// watchShortfall returns the seconds still missing when a finished video is
// below topUpBelowPercent of its duration, or 0 when it is effectively done.
// The progress API reports milliseconds and Intro rounds to 0.1 minute, so the
// ratio is compared using whole seconds.
func watchShortfall(watchTimeMs int64, duration int) int {
	if duration <= 0 {
		return 0
	}
	seen := int(watchTimeMs / 1000)
	if seen < 0 {
		seen = 0
	}
	if seen*100 >= duration*topUpBelowPercent {
		return 0
	}
	return duration - seen
}

func watchOne(ctx context.Context, c *Client, course Course, job *Job, v *VideoJob, interval time.Duration, logf func(string, ...any)) (bool, error) {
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

	// A task point can be "passed" while its watch time is still 0.0 minutes
	// (the server only accumulates real heartbeat time). Such points are
	// re-watched from the beginning instead of being skipped.
	alreadyPassed := att.Passed() || v.TopUp
	missing := watchShortfall(v.WatchTime, duration)
	if alreadyPassed && missing == 0 {
		return true, nil
	}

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
	if alreadyPassed {
		// Always replay from 00:00. The server remembers the furthest play
		// position, and heartbeats behind it earn no watch time, so resuming
		// near the gap can silently credit nothing.
		start = 0
	} else if start < 0 || start >= duration-2 {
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
	if alreadyPassed {
		logf("  已完成但观看时长不足（%s / %s），从 %s 补看",
			mmss(int(v.WatchTime/1000)), mmss(duration), mmss(start))
	}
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

	// Never "drag to the end" (isdrag=4): the server may mark the task point
	// passed while watchTime stays 0, which shows up as "0.0 分钟 · 已完成".
	// Only real heartbeats accumulate watch time.
	stuckAtEnd := 0
	topUpPasses := 0
	for {
		if ctx.Err() != nil {
			return false, context.Canceled
		}
		if !job.waitActive(ctx, logf) {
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
		if res.IsPassed && !alreadyPassed {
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
			if alreadyPassed {
				// Replaying is not enough: the server credits watch time at
				// its own pace, so verify and run another pass if needed.
				if !sleepCtx(ctx, 6*time.Second) {
					return false, context.Canceled
				}
				latest, found, verr := c.TaskWatchTime(course.CourseID, course.ClazzID, course.Cpi, v.JobID)
				if verr != nil {
					logf("  无法确认观看时长（%v），按已上报处理", verr)
					return true, nil
				}
				if !found {
					return true, nil
				}
				job.mu.Lock()
				v.WatchTime = latest
				job.mu.Unlock()
				if watchShortfall(latest, duration) == 0 {
					return true, nil
				}
				if topUpPasses+1 >= maxTopUpPasses {
					// The progress API can lag minutes behind the heartbeat
					// stream, so poll a little before reporting failure.
					for attempt := 0; attempt < 3; attempt++ {
						if !sleepCtx(ctx, 20*time.Second) {
							return false, context.Canceled
						}
						polled, ok, perr := c.TaskWatchTime(course.CourseID, course.ClazzID, course.Cpi, v.JobID)
						if perr != nil || !ok {
							break
						}
						latest = polled
						job.mu.Lock()
						v.WatchTime = latest
						job.mu.Unlock()
						if watchShortfall(latest, duration) == 0 {
							return true, nil
						}
					}
					return false, fmt.Errorf("补看后观看时长仍不足（%s / %s），可稍后重试",
						mmss(int(latest/1000)), mmss(duration))
				}
				topUpPasses++
				logf("  观看时长仍不足（%s / %s），重新补看（%d/%d）",
					mmss(int(latest/1000)), mmss(duration), topUpPasses+1, maxTopUpPasses)
				pt = 0
				drag = 3
				if !sleepCtx(ctx, 2*time.Second) {
					return false, context.Canceled
				}
				continue
			}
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

// liveDefaultRatio is the share of the replay the live module requires before
// it marks the task point complete (the page uses progressRate = 0.9).
const liveDefaultRatio = 0.9

// liveTargetMs converts the replay duration and the attachment's rt ratio into
// the watch-time goal in milliseconds. The zhibo API reports playbackTimelong
// in milliseconds; Chaoxing's rt is a fraction such as 0.9.
func liveTargetMs(duration int, rt string) int64 {
	ratio := liveDefaultRatio
	if f, err := strconv.ParseFloat(rt, 64); err == nil && f > 0 && f <= 1 {
		ratio = f
	}
	if duration <= 0 {
		return 0
	}
	return int64(float64(duration) * ratio * 1000)
}

// completeLive watches a 直播 replay through zhibo.chaoxing.com. Unlike a
// video, the live service credits real elapsed time from saveTimePc
// heartbeats, so the job has to keep reporting for the replay's duration.
func completeLive(ctx context.Context, c *Client, course Course, job *Job, v *VideoJob, interval time.Duration, logf func(string, ...any)) (bool, error) {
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
		for i := range atts {
			if atts[i].Type == "live" || atts[i].Module == "insertlive" {
				att = &atts[i]
				break
			}
		}
	}
	if att == nil {
		return false, errors.New("未找到直播资源（可能需要在学习页手动打开）")
	}
	if att.Type != "live" && att.Module != "insertlive" {
		return false, fmt.Errorf("不支持的直播模块 %s（仅支持 insertlive）", att.Module)
	}

	info, err := c.LiveInfo(course.CourseID, course.ClazzID, course.Cpi, v.ChapterID, *att)
	if err != nil {
		return false, fmt.Errorf("读取直播信息失败: %w", err)
	}
	duration := info.Duration
	if duration <= 0 {
		duration = v.Duration
	}
	if duration <= 0 {
		return false, errors.New("直播时长未知")
	}
	target := liveTargetMs(duration, att.RT)
	seen := info.PlaybackTime
	if seen < 0 {
		seen = 0
	}
	job.mu.Lock()
	v.Duration = duration
	v.WatchTime = seen
	v.PlayingTime = int(seen / 1000)
	job.mu.Unlock()
	logf("  直播回放时长 %s，已观看 %s，目标 %s",
		mmss(duration), mmss(int(seen/1000)), mmss(int(target/1000)))
	if seen >= target {
		return confirmLiveDone(ctx, c, course, v, logf)
	}
	if info.LiveStatus != 4 && info.LiveStatus != 3 {
		return false, fmt.Errorf("直播尚未结束（状态 %d），暂时不能刷回放", info.LiveStatus)
	}

	me, err := c.Me()
	if err != nil {
		return false, err
	}
	// saveTimePc starts a session and credits the real elapsed time until the
	// last heartbeat. The live module sends one heartbeat every 30 seconds.
	start := time.Now()
	baseSeen := seen
	lastServerSeen := seen
	lastPoll := time.Now()
	noProgress := 0
	first := true
	for {
		if ctx.Err() != nil {
			return false, context.Canceled
		}
		if !job.waitActive(ctx, logf) {
			return false, context.Canceled
		}
		if first {
			if err := c.SaveLiveTime(*att, course.CourseID, me.UID, false); err != nil {
				return false, fmt.Errorf("直播观看开始失败: %w", err)
			}
			start = time.Now()
			baseSeen = seen
			first = false
		}
		if err := c.SaveLiveTime(*att, course.CourseID, me.UID, true); err != nil {
			return false, fmt.Errorf("直播观看上报失败: %w", err)
		}

		// Estimate progress locally for the UI; the authoritative value is
		// polled from liveinfo below.
		local := baseSeen + int64(time.Since(start)/time.Millisecond)
		if local > target {
			local = target
		}
		job.mu.Lock()
		v.WatchTime = local
		v.PlayingTime = int(local / 1000)
		job.mu.Unlock()

		if !sleepCtx(ctx, 30*time.Second) {
			return false, context.Canceled
		}
		now := time.Now()
		if now.Sub(lastPoll) < 55*time.Second && time.Since(start) < time.Duration(target-baseSeen)*time.Millisecond {
			continue
		}
		latest, err := c.LiveInfo(course.CourseID, course.ClazzID, course.Cpi, v.ChapterID, *att)
		if err != nil {
			noProgress++
			logf("  读取直播进度失败（%v），稍后重试", err)
			if noProgress >= 10 {
				return false, fmt.Errorf("连续读取直播进度失败: %w", err)
			}
			continue
		}
		info = latest
		lastPoll = now
		job.mu.Lock()
		v.WatchTime = info.PlaybackTime
		v.PlayingTime = int(info.PlaybackTime / 1000)
		job.mu.Unlock()
		if info.PlaybackTime >= target {
			logf("  直播回放已观看 %s（%0.1f%%），等待任务点确认",
				mmss(int(info.PlaybackTime/1000)), info.Percent)
			return confirmLiveDone(ctx, c, course, v, logf)
		}
		if info.PlaybackTime > lastServerSeen {
			lastServerSeen = info.PlaybackTime
			noProgress = 0
		} else {
			noProgress++
			// The live service commits playbackTimelong roughly every five
			// minutes, so allow several unchanged polls before giving up.
			if noProgress >= 10 {
				return false, fmt.Errorf("直播观看时长没有增加（%s / %s），可能被风控或需要在学习页打开一次",
					mmss(int(info.PlaybackTime/1000)), mmss(int(target/1000)))
			}
		}
		logf("  已观看 %s / %s（%0.1f%%）", mmss(int(info.PlaybackTime/1000)),
			mmss(int(target/1000)), info.Percent)
	}
}

// confirmLiveDone polls the task progress a few times after the live service
// reports the target watch time. The course progress API can lag behind the
// live service, so reaching the service's threshold is treated as success.
func confirmLiveDone(ctx context.Context, c *Client, course Course, v *VideoJob, logf func(string, ...any)) (bool, error) {
	for attempt := 0; attempt < 3; attempt++ {
		done, found, err := c.TaskPointDone(course.CourseID, course.ClazzID, course.Cpi, v.JobID)
		if err == nil && found && done {
			return true, nil
		}
		if attempt < 2 && !sleepCtx(ctx, 20*time.Second) {
			return false, context.Canceled
		}
	}
	if logf != nil {
		logf("  直播观看已达标，课程任务点状态可能稍后才更新")
	}
	return true, nil
}

// completeDocument finishes a document task point with a single job/document
// request. jtoken comes from the chapter's mArg attachment.
func completeDocument(ctx context.Context, c *Client, course Course, job *Job, v *VideoJob, _ time.Duration, logf func(string, ...any)) (bool, error) {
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
func completeHyperlink(ctx context.Context, c *Client, course Course, job *Job, v *VideoJob, _ time.Duration, logf func(string, ...any)) (bool, error) {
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

// completeRead completes a 阅读 task point (insertreadV2) with a single
// job/readv2 request. The jtoken comes from the chapter's mArg attachment.
func completeRead(ctx context.Context, c *Client, course Course, job *Job, v *VideoJob, _ time.Duration, logf func(string, ...any)) (bool, error) {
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
		return false, errors.New("未找到阅读资源（可能需要在学习页手动打开）")
	}
	if att.Passed() {
		return true, nil
	}
	if att.JToken == "" {
		return false, errors.New("阅读任务缺少 jtoken（可能需要在学习页手动打开一次）")
	}
	if att.Module != "" && att.Module != "insertreadV2" {
		return false, fmt.Errorf("不支持的阅读模块 %s（仅支持 insertreadV2）", att.Module)
	}
	name := att.Name
	if name == "" {
		name = v.Name
	}
	logf("  提交阅读任务：%s", shortName(name))
	if err := c.MarkRead(course.CourseID, course.ClazzID, v.ChapterID, v.JobID, att.JToken, att.MicroTopicID); err != nil {
		return false, fmt.Errorf("提交阅读任务失败: %w", err)
	}
	return true, nil
}

// completeReadTime keeps reporting readlog heartbeats for job.ReadMinutes.
// The task point is already complete; this only feeds the course's 阅读累计
// minutes (the server aggregates the intervals between logs and updates the
// visible statistics the next day).
func completeReadTime(ctx context.Context, c *Client, course Course, job *Job, v *VideoJob, interval time.Duration, logf func(string, ...any)) (bool, error) {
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
		for i := range atts {
			if atts[i].Type == "read" {
				att = &atts[i]
				break
			}
		}
	}
	if att == nil {
		return false, errors.New("未找到阅读资源（可能需要在学习页手动打开）")
	}
	if att.Module != "" && att.Module != "insertreadV2" {
		return false, fmt.Errorf("不支持的阅读模块 %s（仅支持 insertreadV2）", att.Module)
	}
	target, err := c.ReadTimeTarget(course.CourseID, course.ClazzID, course.Cpi, v.ChapterID, *att)
	if err != nil {
		return false, fmt.Errorf("读取阅读时长参数失败: %w", err)
	}
	interval = 5 * time.Second
	height := target.Height
	if height <= 0 {
		height = 3000
	}
	step := height / 60
	if step < 10 {
		step = 10
	}
	targetSeconds := job.ReadMinutes * 60
	job.mu.Lock()
	elapsedSeconds := int(job.ReadElapsed / time.Second)
	job.mu.Unlock()
	nextReport := elapsedSeconds/60*60 + 60
	h := 0
	for {
		if ctx.Err() != nil {
			return false, context.Canceled
		}
		if !job.waitActive(ctx, logf) {
			return false, context.Canceled
		}
		if err := c.SendReadLog(target, h); err != nil {
			return false, fmt.Errorf("上报阅读时长失败: %w", err)
		}
		job.mu.Lock()
		job.ReadElapsed += interval
		elapsedSeconds = int(job.ReadElapsed / time.Second)
		job.mu.Unlock()
		if elapsedSeconds >= nextReport {
			logf("  已补阅读时长 %d/%d 分钟", elapsedSeconds/60, job.ReadMinutes)
			nextReport += 60
		}
		if elapsedSeconds >= targetSeconds {
			break
		}
		if !sleepCtx(ctx, jitter(interval)) {
			return false, context.Canceled
		}
		h += step
		if h > height {
			h = 0
		}
	}
	logf("  补阅读时长完成：%d 分钟（超星阅读数据次日更新，重启后剩余时长会继续补）", job.ReadMinutes)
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
	if !ok {
		m.mu.Unlock()
		return false
	}
	j.mu.Lock()
	if j.queued {
		// Not started yet: drop it from the queue so dispatch never launches it.
		j.queued = false
		for _, v := range j.videos {
			if v.Status == "pending" || v.Status == "running" {
				v.Status = "stopped"
				v.Message = "已停止"
			}
		}
	}
	cancel := j.cancel
	j.mu.Unlock()
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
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
		if j.queued {
			j.queued = false
			for _, v := range j.videos {
				if v.Status == "pending" || v.Status == "running" {
					v.Status = "stopped"
					v.Message = "已停止"
				}
			}
		}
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
