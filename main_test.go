package main

import (
	"testing"

	"github.com/imfiiish/chaoxing/cx"
)

func TestIsWorkTask(t *testing.T) {
	cases := []struct {
		name string
		task cx.VideoTask
		want bool
	}{
		{"chapter quiz", cx.VideoTask{Type: "章节测验", JobID: "work-abc"}, true},
		{"assignment", cx.VideoTask{Type: "作业", JobID: "work-abc"}, true},
		{"work id fallback", cx.VideoTask{Type: "未知", JobID: "work-abc"}, true},
		{"work relation fallback", cx.VideoTask{Type: "未知", JobID: "123", WorkRelationID: 51935037}, true},
		{"video", cx.VideoTask{Type: "视频", JobID: "123"}, false},
		{"document", cx.VideoTask{Type: "文档", JobID: "123"}, false},
	}
	for _, tc := range cases {
		if got := isWorkTask(tc.task); got != tc.want {
			t.Errorf("%s: isWorkTask = %v, want %v", tc.name, got, tc.want)
		}
	}
}
