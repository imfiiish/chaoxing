package cx

import (
	"context"
	"errors"
	"testing"
	"time"
)

func testJob(id string, targets ...string) *Job {
	j := &Job{ID: id, running: true}
	for _, target := range targets {
		j.videos = append(j.videos, &VideoJob{JobID: target, Status: "pending"})
	}
	return j
}

func TestManagerRejectsOverlappingTargets(t *testing.T) {
	m := NewManager("account")

	first := testJob("j1", "v1")
	if err := m.insert(first, map[string]bool{"v1": true}); err != nil {
		t.Fatal(err)
	}

	duplicate := testJob("j2", "v1")
	if err := m.insert(duplicate, map[string]bool{"v1": true}); !errors.Is(err, ErrJobConflict) {
		t.Fatalf("duplicate target should conflict, got %v", err)
	}

	other := testJob("j3", "v2")
	if err := m.insert(other, map[string]bool{"v2": true}); err != nil {
		t.Fatalf("different target should be allowed: %v", err)
	}

	// Once the first job no longer owns v1, it can be watched again.
	first.mu.Lock()
	first.running = false
	first.videos[0].Status = "done"
	first.mu.Unlock()

	retry := testJob("j4", "v1")
	if err := m.insert(retry, map[string]bool{"v1": true}); err != nil {
		t.Fatalf("retry after completion should be allowed: %v", err)
	}
}

func TestIsHyperlinkTask(t *testing.T) {
	for _, typ := range []string{"超链接", "链接", "外链"} {
		if !IsHyperlinkTask(typ) {
			t.Fatalf("IsHyperlinkTask(%q) = false", typ)
		}
	}
	for _, typ := range []string{"", "视频", "文档", "音频", "阅读", "章节测验", "作业", "讨论"} {
		if IsHyperlinkTask(typ) {
			t.Fatalf("IsHyperlinkTask(%q) = true", typ)
		}
	}
}

func TestIsReadTask(t *testing.T) {
	if !IsReadTask("阅读") {
		t.Fatal("IsReadTask(阅读) = false")
	}
	for _, typ := range []string{"", "图书", "视频", "文档", "超链接", "章节测验"} {
		if IsReadTask(typ) {
			t.Fatalf("IsReadTask(%q) = true", typ)
		}
	}
}

func TestIsLiveTask(t *testing.T) {
	if !IsLiveTask("直播") {
		t.Fatal("IsLiveTask(直播) = false")
	}
	for _, typ := range []string{"", "视频", "音频", "文档", "阅读", "超链接", "章节测验"} {
		if IsLiveTask(typ) {
			t.Fatalf("IsLiveTask(%q) = true", typ)
		}
	}
}

func TestBuildVideoJobsIncludesLive(t *testing.T) {
	tasks := []ChapterTasks{
		{ID: 8, CombineName: "8.1、第一次直播", Tasks: []VideoTask{
			{Type: "直播", JobID: "live-1", DurationSeconds: 3490},
			{Type: "直播", JobID: "live-done", Finished: true},
		}},
	}
	jobs := buildVideoJobs(tasks, WatchOptions{})
	if len(jobs) != 1 {
		t.Fatalf("bulk jobs = %+v", jobs)
	}
	if jobs[0].Status != "pending" || jobs[0].Type != "直播" || jobs[0].Duration != 3490 {
		t.Fatalf("pending live job = %+v", jobs[0])
	}

	// Explicitly selecting a finished live point must not replay it.
	jobs = buildVideoJobs(tasks, WatchOptions{JobIDs: []string{"live-done"}})
	if len(jobs) != 1 || jobs[0].Status != "skipped" || !jobs[0].Passed {
		t.Fatalf("wanted finished live = %+v", jobs)
	}
}

func TestLiveTargetMs(t *testing.T) {
	cases := []struct {
		duration int
		rt       string
		want     int64
	}{
		{3490, "0.9", 3141000},
		{3490, "", 3141000},
		{3490, "1", 3490000},
		{2503, "0.5", 1251500},
		{3490, "bad", 3141000},
		{0, "0.9", 0},
	}
	for _, c := range cases {
		if got := liveTargetMs(c.duration, c.rt); got != c.want {
			t.Fatalf("liveTargetMs(%d, %q) = %d, want %d", c.duration, c.rt, got, c.want)
		}
	}
}

func TestNormalizeLiveAttachment(t *testing.T) {
	a := normalizeAttachment(map[string]any{
		"type":        "live",
		"jobid":       "live-8000292482101802",
		"liveSetEnc":  "set",
		"liveDragEnc": "drag",
		"liveSwDsEnc": "swds",
		"authEnc":     "auth",
		"aid":         float64(2444968295),
		"property": map[string]any{
			"module":     "insertlive",
			"liveId":     float64(8000292482101802),
			"streamName": "LIVENEWstream",
			"vdoid":      "vdoidstream",
		},
	}, 0)
	if a.Type != "live" || a.Module != "insertlive" || a.LiveID != 8000292482101802 {
		t.Fatalf("live attachment = %+v", a)
	}
	if a.StreamName != "LIVENEWstream" || a.VDoid != "vdoidstream" || a.AID != 2444968295 {
		t.Fatalf("live stream fields = %+v", a)
	}
	if a.LiveSetEnc != "set" || a.LiveDragEnc != "drag" || a.LiveSwDsEnc != "swds" || a.AuthEnc != "auth" {
		t.Fatalf("live enc fields = %+v", a)
	}
}

func TestBuildVideoJobsIncludesOneShotTasks(t *testing.T) {
	tasks := []ChapterTasks{
		{ID: 1, CombineName: "ch1", Tasks: []VideoTask{
			{Type: "视频", JobID: "v1"},
			{Type: "文档", JobID: "d1"},
			{Type: "音频", JobID: "a1"},
			{Type: "超链接", JobID: "l1"},
			{Type: "超链接", JobID: "l2", Finished: true},
			{Type: "阅读", JobID: "r1"},
			{Type: "阅读", JobID: "r2", Finished: true},
			{Type: "章节测验", JobID: "work-1", WorkRelationID: 5},
			{Type: "讨论", JobID: "disc"},
			{Type: "视频", JobID: "v2", Finished: true},
		}},
		{ID: 2, CombineName: "ch2", Tasks: []VideoTask{{Type: "超链接", JobID: "l3"}}},
	}

	ids := func(jobs []*VideoJob) []string {
		out := make([]string, 0, len(jobs))
		for _, j := range jobs {
			out = append(out, j.JobID)
		}
		return out
	}

	jobs := buildVideoJobs(tasks, WatchOptions{})
	if got := ids(jobs); len(got) != 6 || got[0] != "v1" || got[1] != "d1" ||
		got[2] != "a1" || got[3] != "l1" || got[4] != "r1" || got[5] != "l3" {
		t.Fatalf("jobs = %v", got)
	}
	if jobs[3].Type != "超链接" || jobs[3].ChapterID != 1 {
		t.Fatalf("hyperlink job = %+v", jobs[3])
	}
	if jobs[4].Type != "阅读" || jobs[4].ChapterID != 1 {
		t.Fatalf("read job = %+v", jobs[4])
	}

	// Chapter filter keeps the hyperlink of that chapter only.
	jobs = buildVideoJobs(tasks, WatchOptions{ChapterID: 2})
	if got := ids(jobs); len(got) != 1 || got[0] != "l3" {
		t.Fatalf("chapter jobs = %v", got)
	}

	// Explicitly requested finished links / reading points are kept as skipped.
	for _, id := range []string{"l2", "r2"} {
		jobs = buildVideoJobs(tasks, WatchOptions{JobIDs: []string{id}})
		if len(jobs) != 1 || jobs[0].JobID != id || jobs[0].Status != "skipped" || !jobs[0].Passed {
			t.Fatalf("wanted finished task %s = %+v", id, jobs)
		}
	}
}

func TestReadTimeJobRequiresReadTask(t *testing.T) {
	m := NewManager("account")
	if _, err := m.Start(nil, Course{}, WatchOptions{ReadMinutes: 10}); err == nil {
		t.Fatal("read-time job without chapter/job id should be rejected")
	}
	if _, err := m.Start(nil, Course{}, WatchOptions{ReadMinutes: 10, ChapterID: 1}); err == nil {
		t.Fatal("read-time job without job id should be rejected")
	}
}

func TestBuildVideoJobsTopUpForFinishedVideos(t *testing.T) {
	tasks := []ChapterTasks{{ID: 1, CombineName: "ch1", Tasks: []VideoTask{
		{Type: "视频", JobID: "short", Finished: true, WatchTime: 0, DurationSeconds: 600},
		{Type: "视频", JobID: "natural", Finished: true, WatchTime: 522000, DurationSeconds: 600},
		{Type: "视频", JobID: "full", Finished: true, WatchTime: 600000, DurationSeconds: 600},
		{Type: "视频", JobID: "unknown", Finished: true, WatchTime: 0},
		{Type: "视频", JobID: "pending", WatchTime: 0, DurationSeconds: 600},
	}}}

	// Bulk runs include finished videos only when the duration is known and
	// the watch time is genuinely short (< 85%, not a natural completion).
	jobs := buildVideoJobs(tasks, WatchOptions{})
	if len(jobs) != 2 || jobs[0].JobID != "short" || !jobs[0].TopUp || jobs[1].JobID != "pending" {
		t.Fatalf("bulk jobs = %+v", jobs)
	}

	// An explicitly requested finished video is always checked, even when the
	// duration is unknown or the watch time already looks complete.
	for _, id := range []string{"short", "natural", "full", "unknown"} {
		jobs := buildVideoJobs(tasks, WatchOptions{JobIDs: []string{id}})
		if len(jobs) != 1 || jobs[0].Status != "pending" || !jobs[0].TopUp {
			t.Fatalf("top-up job %s = %+v", id, jobs)
		}
	}
}

func TestWatchShortfall(t *testing.T) {
	cases := []struct {
		watchMs  int64
		duration int
		want     int
	}{
		{0, 802, 802},
		{426945, 744, 318},
		{632000, 744, 112}, // just below 85%
		{633000, 744, 0},   // just above 85%: natural completion
		{744000, 744, 0},
		{741000, 744, 0}, // 99.6%, effectively complete
		{522000, 600, 0}, // 87%: natural completion
		{0, 0, 0},
		{-5000, 100, 100},
	}
	for _, c := range cases {
		if got := watchShortfall(c.watchMs, c.duration); got != c.want {
			t.Fatalf("watchShortfall(%d, %d) = %d, want %d", c.watchMs, c.duration, got, c.want)
		}
	}
}

func TestManagerRunsJobsSequentially(t *testing.T) {
	m := NewManager("account")
	started := make(chan string, 4)
	release := make(chan struct{})

	add := func(id string, block bool) {
		j := &Job{ID: id, queued: true}
		j.videos = []*VideoJob{{JobID: id, Status: "pending"}}
		j.run = func() {
			started <- id
			if block {
				<-release
			}
		}
		if err := m.insert(j, map[string]bool{id: true}); err != nil {
			t.Fatal(err)
		}
	}

	add("j1", true)
	add("j2", false)
	m.dispatch()

	select {
	case got := <-started:
		if got != "j1" {
			t.Fatalf("first started job = %s, want j1", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first job did not start")
	}

	// While j1 is running, the queued j2 must not report anything.
	select {
	case got := <-started:
		t.Fatalf("job %s started while j1 was still running", got)
	case <-time.After(100 * time.Millisecond):
	}

	close(release)

	select {
	case got := <-started:
		if got != "j2" {
			t.Fatalf("second started job = %s, want j2", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued job did not start after the first one finished")
	}

	// Jobs keep their queue order.
	select {
	case got := <-started:
		t.Fatalf("unexpected extra job %s", got)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestStopQueuedJobNeverStarts(t *testing.T) {
	m := NewManager("account")
	started := make(chan string, 2)
	release := make(chan struct{})

	first := &Job{ID: "j1", queued: true}
	first.videos = []*VideoJob{{JobID: "j1", Status: "pending"}}
	first.run = func() {
		started <- "j1"
		<-release
	}
	if err := m.insert(first, map[string]bool{"j1": true}); err != nil {
		t.Fatal(err)
	}
	second := &Job{ID: "j2", queued: true}
	second.videos = []*VideoJob{{JobID: "j2", Status: "pending"}}
	second.run = func() { started <- "j2" }
	if err := m.insert(second, map[string]bool{"j2": true}); err != nil {
		t.Fatal(err)
	}

	m.dispatch()
	if got := <-started; got != "j1" {
		t.Fatalf("first started job = %s", got)
	}
	if !m.Stop("j2") {
		t.Fatal("stopping the queued job failed")
	}
	if snap, ok := m.Get("j2"); !ok || snap.Queued || snap.Running || snap.Videos[0].Status != "stopped" {
		t.Fatalf("stopped queued job snapshot = %+v", snap)
	}
	close(release)

	select {
	case got := <-started:
		t.Fatalf("stopped job %s still started", got)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestClampConcurrency(t *testing.T) {
	cases := map[int]int{
		-3: 1, 0: 1, 1: 1, 2: 2, 4: 4, 8: 8, 16: 16, 32: 32, 64: 64, 65: 64, 1000: 64,
	}
	for in, want := range cases {
		if got := clampConcurrency(in); got != want {
			t.Fatalf("clampConcurrency(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestForceStartBypassesQueue(t *testing.T) {
	m := NewManager("account")
	started := make(chan string, 4)
	release := make(chan struct{})

	add := func(id string, block bool) *Job {
		j := &Job{ID: id, queued: true, concurrencyChanged: make(chan struct{}, 1)}
		j.videos = []*VideoJob{{JobID: id, Status: "pending"}}
		j.run = func() {
			started <- id
			if block {
				<-release
			}
		}
		if err := m.insert(j, map[string]bool{id: true}); err != nil {
			t.Fatal(err)
		}
		return j
	}

	add("j1", true)
	add("j2", false)
	m.dispatch()
	if got := <-started; got != "j1" {
		t.Fatalf("first started job = %s, want j1", got)
	}

	// j2 is queued behind j1 but can be forced to run alongside it.
	if err := m.ForceStart("j2"); err != nil {
		t.Fatalf("ForceStart(j2) = %v", err)
	}
	select {
	case got := <-started:
		if got != "j2" {
			t.Fatalf("forced job = %s, want j2", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("forced job did not start while j1 was running")
	}

	// A running/finished job cannot be force-started again.
	if err := m.ForceStart("j1"); !errors.Is(err, ErrJobNotQueued) {
		t.Fatalf("ForceStart(running) = %v, want ErrJobNotQueued", err)
	}

	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if snap, ok := m.Get("j2"); ok && !snap.Running && !snap.Queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("forced job did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSetConcurrencyClamps(t *testing.T) {
	m := NewManager("account")
	j := &Job{ID: "j1", queued: true, concurrencyChanged: make(chan struct{}, 1)}
	j.run = func() {}
	if err := m.insert(j, map[string]bool{"v1": true}); err != nil {
		t.Fatal(err)
	}
	if snap, _ := m.Get("j1"); snap.Concurrency != 1 {
		t.Fatalf("default concurrency = %d, want 1", snap.Concurrency)
	}
	m.SetConcurrency("j1", 16)
	if snap, _ := m.Get("j1"); snap.Concurrency != 16 {
		t.Fatalf("concurrency = %d, want 16", snap.Concurrency)
	}
	m.SetConcurrency("j1", 999)
	if snap, _ := m.Get("j1"); snap.Concurrency != 64 {
		t.Fatalf("clamped concurrency = %d, want 64", snap.Concurrency)
	}
	m.SetConcurrency("j1", 0)
	if snap, _ := m.Get("j1"); snap.Concurrency != 1 {
		t.Fatalf("defaulted concurrency = %d, want 1", snap.Concurrency)
	}
	if m.SetConcurrency("missing", 4) {
		t.Fatal("SetConcurrency(missing) = true")
	}
}

func TestRemainingAccountsForConcurrency(t *testing.T) {
	mk := func(concurrency int) *Job {
		j := &Job{Concurrency: concurrency}
		for i := 0; i < 8; i++ {
			j.videos = append(j.videos, &VideoJob{Type: "视频", Duration: 400, Status: "pending"})
		}
		return j
	}
	one := mk(1).remainingLocked()
	// 8 videos * (400 + 2 overhead) seconds sequentially.
	if one != 8*402 {
		t.Fatalf("serial remaining = %d, want %d", one, 8*402)
	}
	four := mk(4).remainingLocked()
	// Parallel estimate is total/4 but never less than one task (402).
	if want := (8*402 + 3) / 4; four != want {
		t.Fatalf("parallel remaining = %d, want %d", four, want)
	}
	if four >= one {
		t.Fatalf("parallel remaining %d should be less than serial %d", four, one)
	}
}

func TestRunJobTerminatesWithHighConcurrency(t *testing.T) {
	for _, concurrency := range []int{1, 2, 8, 64} {
		job := &Job{Concurrency: concurrency, concurrencyChanged: make(chan struct{}, 1)}
		for i := 0; i < 3; i++ {
			job.videos = append(job.videos, &VideoJob{JobID: "v" + string(rune('a'+i)), Type: "视频", Status: "skipped"})
		}
		done := make(chan struct{})
		go func() {
			runJob(context.Background(), nil, Course{}, job, time.Second)
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatalf("runJob(concurrency=%d) did not terminate", concurrency)
		}
		if snap := job.snapshot(); snap.Done != snap.Total || snap.Total != 3 {
			t.Fatalf("concurrency=%d snapshot = %+v", concurrency, snap)
		}
	}
}

func TestRunJobCancelMarksPendingStopped(t *testing.T) {
	job := &Job{Concurrency: 4, concurrencyChanged: make(chan struct{}, 1)}
	for i := 0; i < 5; i++ {
		job.videos = append(job.videos, &VideoJob{JobID: "v" + string(rune('a'+i)), Type: "视频", Status: "pending"})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	runJob(ctx, nil, Course{}, job, time.Second)
	for _, v := range job.snapshot().Videos {
		if v.Status != "stopped" {
			t.Fatalf("canceled job left video %s as %q", v.JobID, v.Status)
		}
	}
}

func TestBuildVideoJobsQuizModes(t *testing.T) {
	tasks := []ChapterTasks{
		{ID: 1, CombineName: "ch1", Tasks: []VideoTask{
			{Type: "视频", JobID: "v1"},
			{Type: "章节测验", JobID: "work-1", WorkRelationID: 11},
			{Type: "章节测验", JobID: "work-done", WorkRelationID: 12, Finished: true},
		}},
		{ID: 2, CombineName: "ch2", Tasks: []VideoTask{
			{Type: "文档", JobID: "d1"},
			{Type: "作业", JobID: "work-2", WorkRelationID: 13},
		}},
	}
	ids := func(jobs []*VideoJob) []string {
		out := make([]string, 0, len(jobs))
		for _, j := range jobs {
			out = append(out, j.JobID)
		}
		return out
	}

	quiz := buildVideoJobs(tasks, WatchOptions{Mode: ModeQuiz})
	if got := ids(quiz); len(got) != 2 || got[0] != "work-1" || got[1] != "work-2" {
		t.Fatalf("quiz jobs = %v", got)
	}
	if quiz[0].WorkID != 11 || quiz[1].WorkID != 13 || quiz[0].ChapterID != 1 {
		t.Fatalf("quiz job fields = %+v", quiz)
	}

	// All mode follows the course order: video, quiz, document, quiz.
	all := buildVideoJobs(tasks, WatchOptions{Mode: ModeAll})
	if got := ids(all); len(got) != 4 || got[0] != "v1" || got[1] != "work-1" ||
		got[2] != "d1" || got[3] != "work-2" {
		t.Fatalf("all jobs = %v", got)
	}

	// Watch mode never picks quizzes.
	if got := ids(buildVideoJobs(tasks, WatchOptions{Mode: ModeWatch})); len(got) != 2 ||
		got[0] != "v1" || got[1] != "d1" {
		t.Fatalf("watch jobs = %v", got)
	}
}

func TestQuizThinkTimeBounds(t *testing.T) {
	cases := []struct {
		name      string
		questions []WorkQuestion
	}{
		{"none", nil},
		{"one-choice", []WorkQuestion{{Type: 0}}},
		{"five-choices", []WorkQuestion{{Type: 0}, {Type: 0}, {Type: 1}, {Type: 2}, {Type: 3}}},
		{"many", make([]WorkQuestion, 200)},
	}
	for _, tc := range cases {
		for i := 0; i < 50; i++ {
			d := quizThinkTime(tc.questions)
			if d < time.Minute || d > 30*time.Minute {
				t.Fatalf("%s think time = %v, want between 1m and 30m", tc.name, d)
			}
		}
	}
	// A subjective quiz should take longer than a single choice question.
	if quizThinkTime([]WorkQuestion{{Type: 0}}) >= quizThinkTime([]WorkQuestion{{Type: 7}}) {
		t.Fatal("subjective question should take longer than a single-choice question")
	}
	gap := quizSubmitGap()
	if gap < 20*time.Second || gap > 50*time.Second {
		t.Fatalf("quiz gap = %v", gap)
	}
}
