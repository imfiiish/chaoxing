package cx

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"sync"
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
	// TopUp marks a task point the server already counts as finished but
	// whose watch time may still be short (for example because an older
	// build completed it with isdrag=4). It is only set for explicitly
	// requested videos, never for bulk runs.
	TopUp   bool   `json:"topUp,omitempty"`
	Status  string `json:"status"` // pending|running|done|skipped|failed|stopped
	Passed  bool   `json:"passed"`
	Message string `json:"message"`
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
	// sends readlog heartbeats for this many minutes.
	ReadMinutes int `json:"readMinutes,omitempty"`

	mu      sync.Mutex
	running bool
	queued  bool
	cancel  context.CancelFunc
	// run executes the job. It is installed by Start/startReadTime and only
	// called by Manager.dispatch, which guarantees jobs run one at a time.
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

// dispatch starts the oldest queued job when the account is idle. It is called
// after every insert and after every job finishes, so jobs of one account run
// strictly one after another.
func (m *Manager) dispatch() {
	m.mu.Lock()
	if m.active != "" {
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
	m.active = next.ID
	m.mu.Unlock()

	next.mu.Lock()
	if !next.queued {
		// Stopped between the scan and now; try the next job instead.
		next.mu.Unlock()
		m.mu.Lock()
		if m.active == next.ID {
			m.active = ""
		}
		m.mu.Unlock()
		m.dispatch()
		return
	}
	next.queued = false
	next.running = true
	run := next.run
	next.mu.Unlock()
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

// finish marks a job as no longer running and hands the account queue to the
// next job, if any.
func (m *Manager) finish(job *Job) {
	job.mu.Lock()
	job.running = false
	cancel := job.cancel
	job.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.mu.Lock()
	if m.active == job.ID {
		m.active = ""
	}
	m.mu.Unlock()
	m.dispatch()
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

// IsReadTask reports whether a progress task type is a 阅读 task point
// (insertreadV2). The reading page itself is never opened; a single GET to
// job/readv2 marks it complete, like a document.
func IsReadTask(typ string) bool {
	return typ == "阅读"
}

func isWatchableType(typ string) bool {
	switch typ {
	case "视频", "文档", "音频":
		return true
	}
	return IsHyperlinkTask(typ) || IsReadTask(typ)
}

// Manager owns every watch job of one account. Jobs run strictly one at a
// time: a second course started while another job is active is queued and
// launched as soon as the current job finishes.
const (
	// maxTopUpPasses bounds how many times a finished-but-short video is
	// replayed while waiting for the server to credit watch time.
	maxTopUpPasses = 3
)

type Manager struct {
	ownerID string
	mu      sync.Mutex
	active  string // id of the running job, empty when idle
	jobs    map[string]*Job
	order   []string
}

// NewManager creates a job manager for one account. Each account has its own
// queue, so accounts do not block each other, while a single account never
// reports more than one task point at a time.
func NewManager(ownerID string) *Manager {
	return &Manager{
		ownerID: ownerID,
		jobs:    map[string]*Job{},
	}
}

// WatchOptions selects which videos to watch.
type WatchOptions struct {
	ChapterID int64    // 0 = all chapters
	JobIDs    []string // empty = all unfinished videos
	Interval  time.Duration

	// ReadMinutes > 0 starts a 补阅读时长 job for the read task in ChapterID
	// (JobIDs[0] must be its read-... job id) instead of a normal task job.
	ReadMinutes int
}

// Start creates and launches a background job.
func (m *Manager) Start(c *Client, course Course, opts WatchOptions) (*JobSnapshot, error) {
	if opts.Interval <= 0 {
		opts.Interval = 60 * time.Second
	}
	if opts.Interval < 5*time.Second {
		opts.Interval = 5 * time.Second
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
	job := &Job{
		ID:        fmt.Sprintf("job-%d", time.Now().UnixNano()),
		AccountID: m.ownerID,
		Title:     course.CourseName,
		Created:   time.Now(),
		CourseID:  course.CourseID,
		ClazzID:   course.ClazzID,
		Cpi:       course.Cpi,
		queued:    true, // dispatched below
		cancel:    cancel,
		videos:    videos,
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
	}
	job.run = func() {
		// logs.js reports every 5 seconds; a longer interval would make the
		// server drop most of the elapsed time.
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

// needsTopUp reports whether a finished media task point still lacks watch
// time. DurationSeconds comes from the progress card's Intro; when it is
// unknown, only an explicit selection can trigger a top-up.
func needsTopUp(t VideoTask) bool {
	if t.DurationSeconds <= 0 {
		return false
	}
	return watchShortfall(t.WatchTime, t.DurationSeconds) > 0
}

// buildVideoJobs selects the task points a watch job will process. Hyperlinks,
// documents and 阅读 points are single-request task points.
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
				WatchTime:   t.WatchTime,
				Status:      "pending",
			}
			if t.Finished {
				// A finished task point can still show 0.0 minutes when it was
				// completed by a "drag to the end" request. Explicitly picked
				// videos are always checked; bulk chapter/course runs only
				// include the ones whose watch time is visibly short.
				if isMediaTaskType(typ) && (len(wanted) > 0 || needsTopUp(t)) {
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

// runJob processes the job's task points one after another. The account-wide
// queue guarantees that no two jobs (and therefore no two task points) report
// at the same time.
func runJob(ctx context.Context, c *Client, course Course, job *Job, interval time.Duration) {
	total := len(job.videos)
	for i, v := range job.videos {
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
		case IsReadTask(v.Type):
			runOne = completeRead
		case v.Type == "阅读时长":
			runOne = completeReadTime
		}
		var passed bool
		var err error
		for attempt := 1; attempt <= 3; attempt++ {
			passed, err = runOne(ctx, c, course, job, v, interval, job.log)
			if passed || errors.Is(err, ErrChapterLocked) ||
				errors.Is(err, context.Canceled) || ctx.Err() != nil {
				break
			}
			if attempt < 3 {
				if errors.Is(err, ErrAntiBot) {
					job.log("  %s 被超星风控拦下，等待 60 秒后重试", shortName(v.Name))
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
	job.log("任务结束")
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
	deadline := time.Now().Add(time.Duration(job.ReadMinutes) * time.Minute)
	started := time.Now()
	nextReport := time.Minute
	h := 0
	for {
		if ctx.Err() != nil {
			return false, context.Canceled
		}
		if err := c.SendReadLog(target, h); err != nil {
			return false, fmt.Errorf("上报阅读时长失败: %w", err)
		}
		elapsed := time.Since(started)
		if elapsed >= nextReport {
			logf("  已补阅读时长 %d/%d 分钟", int(elapsed.Minutes()), job.ReadMinutes)
			nextReport += time.Minute
		}
		if !time.Now().Before(deadline) {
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
	logf("  补阅读时长完成：%d 分钟（超星阅读数据次日更新）", job.ReadMinutes)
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
