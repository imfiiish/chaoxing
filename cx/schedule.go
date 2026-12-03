package cx

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Nightly pause window (local time). While it is active no watch/report
// requests are sent; running jobs wait and continue automatically. Setting
// both hours to the same value disables the pause.
var (
	PauseStartHour = 23
	PauseEndHour   = 8
)

// SetPauseWindow sets the nightly pause window in local hours. start == end
// disables the pause; out-of-range hours are rejected.
func SetPauseWindow(start, end int) error {
	if start < 0 || start > 23 || end < 0 || end > 23 {
		return fmt.Errorf("暂停时段 %d-%d 超出 0-23 点", start, end)
	}
	PauseStartHour, PauseEndHour = start, end
	return nil
}

// ConfigurePauseWindow applies a "23-08" / "23:00-08:00" specification; an
// empty value or "off" disables the nightly pause.
func ConfigurePauseWindow(spec string) error {
	spec = strings.ToLower(strings.TrimSpace(spec))
	switch spec {
	case "", "off", "none", "disabled", "0":
		return SetPauseWindow(0, 0)
	}
	left, right, ok := strings.Cut(spec, "-")
	if !ok {
		return fmt.Errorf("暂停时段 %q 应形如 23-08", spec)
	}
	start, err := parsePauseHour(left)
	if err != nil {
		return err
	}
	end, err := parsePauseHour(right)
	if err != nil {
		return err
	}
	return SetPauseWindow(start, end)
}

func parsePauseHour(s string) (int, error) {
	s, _, _ = strings.Cut(strings.TrimSpace(s), ":")
	h, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("暂停时段小时 %q 不是数字", s)
	}
	return h, nil
}

// pauseEnabled reports whether a nightly pause window is configured.
func pauseEnabled() bool {
	return PauseStartHour != PauseEndHour
}

// PauseWindowLabel renders the configured window as "23:00-08:00", or an
// empty string when the pause is disabled.
func PauseWindowLabel() string {
	if !pauseEnabled() {
		return ""
	}
	return fmt.Sprintf("%02d:00-%02d:00", PauseStartHour, PauseEndHour)
}

// PausedAt reports whether t falls inside the nightly pause window.
func PausedAt(t time.Time) bool {
	if !pauseEnabled() {
		return false
	}
	h := t.Hour()
	if PauseStartHour < PauseEndHour {
		return h >= PauseStartHour && h < PauseEndHour
	}
	return h >= PauseStartHour || h < PauseEndHour
}

// nextActiveStart returns the first active moment at or after t.
func nextActiveStart(t time.Time) time.Time {
	if !pauseEnabled() {
		return t
	}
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
	if !pauseEnabled() {
		return t
	}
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
				logf("  %s 暂停刷课，%s 自动继续",
					PauseWindowLabel(), nextActiveStart(time.Now()).Format("15:04"))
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
	for pauseEnabled() {
		if PausedAt(t) {
			t = nextActiveStart(t)
			continue
		}
		untilPause := nextPauseStart(t)
		avail := untilPause.Sub(t)
		if left <= avail {
			break
		}
		left -= avail
		t = untilPause
	}
	return t.Add(left)
}
