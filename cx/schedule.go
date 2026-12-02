package cx

import (
	"context"
	"time"
)

// Nightly pause window (local time). While it is active no watch/report
// requests are sent; running jobs wait and continue automatically.
const (
	PauseStartHour = 23
	PauseEndHour   = 8
)

// PausedAt reports whether t falls inside the nightly pause window.
func PausedAt(t time.Time) bool {
	h := t.Hour()
	if PauseStartHour <= PauseEndHour {
		return h >= PauseStartHour && h < PauseEndHour
	}
	return h >= PauseStartHour || h < PauseEndHour
}

// nextActiveStart returns the first active moment at or after t.
func nextActiveStart(t time.Time) time.Time {
	y, m, d := t.Date()
	h := t.Hour()
	if h >= PauseStartHour {
		return time.Date(y, m, d+1, PauseEndHour, 0, 0, 0, t.Location())
	}
	if h < PauseEndHour {
		return time.Date(y, m, d, PauseEndHour, 0, 0, 0, t.Location())
	}
	return t
}

// nextPauseStart returns the next moment the nightly pause begins at/after t.
func nextPauseStart(t time.Time) time.Time {
	y, m, d := t.Date()
	start := time.Date(y, m, d, PauseStartHour, 0, 0, 0, t.Location())
	if !t.Before(start) {
		start = time.Date(y, m, d+1, PauseStartHour, 0, 0, 0, t.Location())
	}
	return start
}

// waitActive blocks while the nightly pause is active and returns false when
// ctx is canceled while waiting.
func waitActive(ctx context.Context, logf func(string, ...any)) bool {
	paused := false
	for PausedAt(time.Now()) {
		if !paused {
			if logf != nil {
				logf("  23:00-08:00 暂停刷课，%s 自动继续", nextActiveStart(time.Now()).Format("15:04"))
			}
			paused = true
		}
		if !sleepCtx(ctx, time.Until(nextActiveStart(time.Now()))) {
			return false
		}
	}
	return true
}

// FinishAfter estimates when `seconds` of active brushing will be done,
// skipping the nightly pause window.
func FinishAfter(now time.Time, seconds int) time.Time {
	if seconds <= 0 {
		return now
	}
	t := now
	left := time.Duration(seconds) * time.Second
	for {
		if PausedAt(t) {
			t = nextActiveStart(t)
			continue
		}
		untilPause := nextPauseStart(t)
		avail := untilPause.Sub(t)
		if left <= avail {
			return t.Add(left)
		}
		left -= avail
		t = untilPause
	}
}
