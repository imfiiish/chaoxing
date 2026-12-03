package cx

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestMain disables the nightly pause for the whole package: tests that run
// jobs must not depend on the wall clock, otherwise CI fails whenever it runs
// between 23:00 and 08:00 local time. Tests that need the window enable it
// explicitly.
func TestMain(m *testing.M) {
	if err := SetPauseWindow(0, 0); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// usePauseWindow enables a pause window for one test and restores the
// previous setting afterwards.
func usePauseWindow(t *testing.T, start, end int) {
	t.Helper()
	prevStart, prevEnd := PauseStartHour, PauseEndHour
	if err := SetPauseWindow(start, end); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { PauseStartHour, PauseEndHour = prevStart, prevEnd })
}

func TestPausedAt(t *testing.T) {
	usePauseWindow(t, 23, 8)
	day := time.Date(2024, 5, 1, 0, 0, 0, 0, time.Local)
	cases := map[int]bool{
		0: true, 3: true, 7: true, 8: false, 12: false, 22: false, 23: true,
	}
	for hour, want := range cases {
		at := day.Add(time.Duration(hour) * time.Hour)
		if got := PausedAt(at); got != want {
			t.Fatalf("PausedAt(%02d:00) = %v, want %v", hour, got, want)
		}
	}
}

func TestFinishAfterSkipsPauseWindow(t *testing.T) {
	usePauseWindow(t, 23, 8)
	day := time.Date(2024, 5, 1, 0, 0, 0, 0, time.Local)
	cases := []struct {
		start time.Time
		secs  int
		want  time.Time
	}{
		// 22:00 + 2h: 1h before the pause, 1h after it resumes.
		{day.Add(22 * time.Hour), 2 * 3600, day.Add(24*time.Hour + 9*time.Hour)},
		// Entirely inside the active window.
		{day.Add(8 * time.Hour), 14 * 3600, day.Add(22 * time.Hour)},
		// Inside the pause window: starts counting at 08:00.
		{day.Add(3 * time.Hour), 3600, day.Add(9 * time.Hour)},
		// Zero seconds finishes immediately.
		{day.Add(23*time.Hour + 30*time.Minute), 0, day.Add(23*time.Hour + 30*time.Minute)},
	}
	for _, c := range cases {
		if got := FinishAfter(c.start, c.secs); !got.Equal(c.want) {
			t.Fatalf("FinishAfter(%s, %d) = %s, want %s", c.start.Format("15:04"), c.secs, got.Format("01-02 15:04"), c.want.Format("01-02 15:04"))
		}
	}
}

func TestRestoreQueuesUnfinishedJobs(t *testing.T) {
	m := NewManager("acct")
	snaps := []JobSnapshot{{
		ID: "j1", AccountID: "acct", Title: "course", Created: time.Now(),
		CourseID: 1, ClazzID: 2, Cpi: 3, IntervalSeconds: 30,
		Videos: []VideoJob{
			{JobID: "v1", Type: "视频", Duration: 600, Status: "done", Passed: true},
			{JobID: "v2", Type: "视频", Duration: 600, Status: "running"},
		},
	}}
	if got := m.Restore(nil, snaps); got != 1 {
		t.Fatalf("Restore returned %d, want 1", got)
	}
	snap, ok := m.Get("j1")
	if !ok {
		t.Fatal("restored job missing")
	}
	if !snap.Queued || snap.Running {
		t.Fatalf("restored job should be queued, got %+v", snap)
	}
	if snap.Videos[0].Status != "skipped" || !snap.Videos[0].Passed {
		t.Fatalf("completed video should stay skipped: %+v", snap.Videos[0])
	}
	if snap.Videos[1].Status != "pending" {
		t.Fatalf("interrupted video should be pending: %+v", snap.Videos[1])
	}
	if snap.Remaining < 600 {
		t.Fatalf("Remaining = %d, want about 600", snap.Remaining)
	}

	// Kick starts the restored queue (replace the runner to avoid network).
	started := make(chan struct{}, 1)
	m.mu.Lock()
	j := m.jobs["j1"]
	m.mu.Unlock()
	j.mu.Lock()
	j.run = func() { started <- struct{}{} }
	j.mu.Unlock()
	m.Kick()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("restored job did not start")
	}
}

func TestRestoreReadTimeResumesRemaining(t *testing.T) {
	m := NewManager("acct")
	snaps := []JobSnapshot{{
		ID: "read", AccountID: "acct", Title: "course", Created: time.Now(),
		CourseID: 1, ClazzID: 2, Cpi: 3, ReadMinutes: 10, ReadElapsed: 240,
		Videos: []VideoJob{{JobID: "r1", Type: "阅读时长", Status: "running"}},
	}}
	if got := m.Restore(nil, snaps); got != 1 {
		t.Fatalf("Restore returned %d, want 1", got)
	}
	snap, _ := m.Get("read")
	if snap.Remaining != 360 {
		t.Fatalf("Remaining = %d, want 360", snap.Remaining)
	}
	if snap.Videos[0].Status != "pending" {
		t.Fatalf("read video = %+v", snap.Videos[0])
	}
}

func TestRestoreSkipsFinishedJobs(t *testing.T) {
	m := NewManager("acct")
	snaps := []JobSnapshot{{
		ID: "done", AccountID: "acct", Title: "course", Created: time.Now(),
		Videos: []VideoJob{{JobID: "v1", Type: "视频", Duration: 600, Status: "done"}},
	}, {
		ID: "stopped", AccountID: "acct", Title: "course", Created: time.Now(),
		Videos: []VideoJob{{JobID: "v2", Type: "视频", Duration: 600, Status: "stopped"}},
	}}
	if got := m.Restore(nil, snaps); got != 0 {
		t.Fatalf("Restore returned %d, want 0", got)
	}
	if _, ok := m.Get("done"); ok {
		t.Fatal("finished job should not be restored")
	}
	if _, ok := m.Get("stopped"); ok {
		t.Fatal("user-stopped job should not be restored")
	}
}

func TestPausedAtDisabledWindow(t *testing.T) {
	usePauseWindow(t, 0, 0)
	for _, hour := range []int{0, 6, 12, 23} {
		at := time.Date(2024, 5, 1, hour, 0, 0, 0, time.Local)
		if PausedAt(at) {
			t.Fatalf("PausedAt(%02d:00) = true with the pause disabled", hour)
		}
	}
	if got := PauseWindowLabel(); got != "" {
		t.Fatalf("PauseWindowLabel() = %q, want empty", got)
	}
	if got := FinishAfter(time.Date(2024, 5, 1, 23, 0, 0, 0, time.Local), 3600); !got.Equal(time.Date(2024, 5, 2, 0, 0, 0, 0, time.Local)) {
		t.Fatalf("FinishAfter with the pause disabled = %s", got.Format(time.RFC3339))
	}
}

func TestWaitActiveHonorsCancelWhilePaused(t *testing.T) {
	// A window that always contains "now", so the test does not depend on the
	// time of day.
	now := time.Now()
	usePauseWindow(t, now.Hour(), (now.Hour()+1)%24)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan bool, 1)
	go func() { done <- waitActive(ctx, nil) }()
	select {
	case ok := <-done:
		if ok {
			t.Fatal("waitActive returned true with a canceled context")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waitActive did not return after the context was canceled")
	}
}

func TestSetPauseWindowRejectsOutOfRange(t *testing.T) {
	usePauseWindow(t, 23, 8)
	if err := SetPauseWindow(24, 8); err == nil {
		t.Fatal("SetPauseWindow(24, 8) should fail")
	}
	if err := SetPauseWindow(23, -1); err == nil {
		t.Fatal("SetPauseWindow(23, -1) should fail")
	}
}

func TestJobWaitActiveHonorsForceActive(t *testing.T) {
	now := time.Now()
	usePauseWindow(t, now.Hour(), (now.Hour()+1)%24)
	job := &Job{ForceActive: true, forceCh: make(chan struct{}, 1)}
	if !job.waitActive(context.Background(), nil) {
		t.Fatal("forced job should not wait for the pause window")
	}
}

func TestForceActiveWakesPausedJob(t *testing.T) {
	now := time.Now()
	usePauseWindow(t, now.Hour(), (now.Hour()+1)%24)
	m := NewManager("acct")
	job := &Job{ID: "j1", running: true, forceCh: make(chan struct{}, 1)}
	m.jobs[job.ID] = job

	done := make(chan bool, 1)
	go func() { done <- job.waitActive(context.Background(), nil) }()
	time.Sleep(50 * time.Millisecond)

	if err := m.ForceActive(job.ID); err != nil {
		t.Fatalf("ForceActive = %v", err)
	}
	select {
	case ok := <-done:
		if !ok {
			t.Fatal("waitActive returned false after ForceActive")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ForceActive did not wake the paused job")
	}
	if !job.snapshot().ForceActive {
		t.Fatal("snapshot should report forceActive")
	}
}
