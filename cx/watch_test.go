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
