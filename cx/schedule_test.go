package cx

import (
	"testing"
	"time"
)

func TestPausedAt(t *testing.T) {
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
