package cx

import (
	"errors"
	"testing"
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

func TestClampConcurrency(t *testing.T) {
	cases := map[int]int{
		-3: 4, 0: 4, 1: 1, 2: 2, 4: 4, 8: 8, 16: 16, 32: 32, 64: 64, 65: 64, 1000: 64,
	}
	for in, want := range cases {
		if got := clampConcurrency(in); got != want {
			t.Fatalf("clampConcurrency(%d) = %d, want %d", in, got, want)
		}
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
