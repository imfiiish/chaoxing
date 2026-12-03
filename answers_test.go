package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/imfiiish/chaoxing/cx"
)

func shuffledChoice() cx.WorkQuestion {
	return cx.WorkQuestion{
		ID:    "q1",
		Type:  0,
		Title: "以下关于五年规划的表述正确的有（）。",
		Options: []cx.WorkOption{
			{Value: "D", Label: "A", Text: "错误选项一"},
			{Value: "A", Label: "B", Text: "正确选项"},
			{Value: "C", Label: "C", Text: "错误选项二"},
			{Value: "B", Label: "D", Text: "错误选项三"},
		},
	}
}

func TestAnswerBankMapsVisibleLabelsToSubmitValues(t *testing.T) {
	b := newAnswerBank(filepath.Join(t.TempDir(), "answers.json"))
	page := &cx.WorkPage{
		Title:     "2.1",
		JobID:     "work-1",
		WorkID:    11,
		Questions: []cx.WorkQuestion{shuffledChoice()},
	}
	if _, err := b.Upsert(answerUpsertRequest{
		CourseID: 100, Course: "形势与政策（2026年秋）", Quiz: "2.1", JobID: "work-1", WorkID: 11,
		Questions: []answerQuestion{{Title: page.Questions[0].Title, Type: 0, Answer: "B"}},
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if n := b.FillWork(100, "", page); n != 1 {
		t.Fatalf("matched %d, want 1", n)
	}
	q := page.Questions[0]
	if !q.Preset || q.PresetValue != "A" || q.PresetAnswer != "B" {
		t.Fatalf("preset = %+v, want value A label B", q)
	}
	if page.PresetCount != 1 {
		t.Fatalf("page preset count = %d", page.PresetCount)
	}
}

func TestAnswerBankMultiAndJudgeMapping(t *testing.T) {
	b := newAnswerBank(filepath.Join(t.TempDir(), "answers.json"))
	multi := cx.WorkQuestion{
		ID: "m", Type: 1, Title: "多选",
		Options: []cx.WorkOption{
			{Value: "C", Label: "A", Text: "甲"},
			{Value: "A", Label: "B", Text: "乙"},
			{Value: "D", Label: "C", Text: "丙"},
			{Value: "B", Label: "D", Text: "丁"},
		},
	}
	judge := cx.WorkQuestion{
		ID: "j", Type: 3, Title: "判断",
		Options: []cx.WorkOption{
			{Value: "true", Label: "B", Text: "对"},
			{Value: "false", Label: "A", Text: "错"},
		},
	}
	page := &cx.WorkPage{Title: "2.2", JobID: "work-2", Questions: []cx.WorkQuestion{multi, judge}}
	if _, err := b.Upsert(answerUpsertRequest{
		CourseID: 100, Course: "形势与政策（2026年秋）", Quiz: "2.2", JobID: "work-2",
		Questions: []answerQuestion{
			{Title: "多选", Type: 1, Answer: "AB"},
			{Title: "判断", Type: 3, Answer: "对"},
		},
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if n := b.FillWork(100, "", page); n != 2 {
		t.Fatalf("matched %d, want 2", n)
	}
	if got := page.Questions[0].PresetValue; got != "AC" {
		t.Fatalf("multi value = %q, want AC", got)
	}
	if got := page.Questions[1].PresetValue; got != "true" {
		t.Fatalf("judge value = %q, want true", got)
	}
	if got := page.Questions[1].PresetAnswer; got != "对" {
		t.Fatalf("judge label = %q, want 对", got)
	}
}

func TestAnswerBankPersistsAndMatchesByName(t *testing.T) {
	path := filepath.Join(t.TempDir(), "answers.json")
	b := newAnswerBank(path)
	if _, err := b.Upsert(answerUpsertRequest{
		CourseID: 200, Course: "形势与政策（2026年秋）", Quiz: "2.3", JobID: "old-job",
		Questions: []answerQuestion{{Title: "问题  一，。", Type: 0, Answer: "C"}},
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 {
		t.Fatalf("bank file not written: %v", err)
	}

	loaded := newAnswerBank(path)
	if err := loaded.Load(); err != nil {
		t.Fatalf("load: %v", err)
	}
	// Different account / course id, same course name: the name fallback keeps
	// the bank usable, and punctuation/whitespace in the title is ignored.
	page := &cx.WorkPage{
		Title: "2.3", JobID: "new-job",
		Questions: []cx.WorkQuestion{{
			ID: "x", Type: 0, Title: "问题一",
			Options: []cx.WorkOption{{Value: "A", Label: "A", Text: "a"}, {Value: "C", Label: "C", Text: "c"}},
		}},
	}
	if n := loaded.FillWork(999, "形势与政策 (2026年秋)", page); n != 1 {
		t.Fatalf("matched %d, want 1", n)
	}
	if page.Questions[0].PresetValue != "C" {
		t.Fatalf("preset value = %q", page.Questions[0].PresetValue)
	}
}

func TestAnswerBankUpsertMergesAndUpdates(t *testing.T) {
	b := newAnswerBank(filepath.Join(t.TempDir(), "answers.json"))
	req := answerUpsertRequest{
		CourseID: 300, Course: "课程", Quiz: "2.4",
		Questions: []answerQuestion{
			{Title: "第一题", Type: 0, Answer: "A"},
			{Title: "第二题", Type: 1, Answer: "BC"},
		},
	}
	if _, err := b.Upsert(req); err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	req.Questions = []answerQuestion{{Title: "第二题", Type: 1, Answer: "AB"}, {Title: "第三题", Type: 3, Answer: "错"}}
	if _, err := b.Upsert(req); err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	entries := b.Entries()
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	if got := len(entries[0].Questions); got != 3 {
		t.Fatalf("questions = %d, want 3", got)
	}
	for _, q := range entries[0].Questions {
		if q.Title == "第二题" && q.Answer != "AB" {
			t.Fatalf("merge did not update answer: %+v", q)
		}
	}
	if removed, err := b.Remove(answerDeleteRequest{CourseID: 300, Quiz: "2.4"}); err != nil || removed != 1 {
		t.Fatalf("remove = %d, %v", removed, err)
	}
	if got := len(b.Entries()); got != 0 {
		t.Fatalf("entries after remove = %d", got)
	}
}

func TestQuizMatchesChapterPrefix(t *testing.T) {
	cases := []struct {
		bank, page string
		want       bool
	}{
		{"2.1", "2.1", true},
		{"2.1", "2.1、制定和实施五年规划", true},
		{"2.1", "2.10、不应匹配", false},
		{"2.1", "2.2", false},
	}
	for _, tc := range cases {
		if got := quizMatches(tc.bank, tc.page); got != tc.want {
			t.Fatalf("quizMatches(%q,%q) = %v, want %v", tc.bank, tc.page, got, tc.want)
		}
	}
}

// A visible label and another option's submit value can be the same letter.
// The label must win, otherwise an all-correct answer like ABCD degrades to
// ACD (D matches option C's data value before option D's label).
func TestAnswerBankLabelBeatsOptionValue(t *testing.T) {
	b := newAnswerBank(filepath.Join(t.TempDir(), "answers.json"))
	q := cx.WorkQuestion{
		ID: "q", Type: 1, Title: "全选",
		Options: []cx.WorkOption{
			{Value: "A", Label: "A", Text: "甲"},
			{Value: "C", Label: "B", Text: "乙"},
			{Value: "D", Label: "C", Text: "丙"},
			{Value: "B", Label: "D", Text: "丁"},
		},
	}
	page := &cx.WorkPage{Title: "2.1", JobID: "work-x", Questions: []cx.WorkQuestion{q}}
	if _, err := b.Upsert(answerUpsertRequest{
		CourseID: 1, Course: "课程", Quiz: "2.1", JobID: "work-x",
		Questions: []answerQuestion{{Title: "全选", Type: 1, Answer: "ABCD"}},
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	if n := b.FillWork(1, "", page); n != 1 {
		t.Fatalf("matched %d", n)
	}
	if got := page.Questions[0].PresetValue; got != "ABCD" {
		t.Fatalf("preset value = %q, want ABCD", got)
	}
}

func TestAnswersAPIUpsertListDelete(t *testing.T) {
	old := answerStore
	answerStore = newAnswerBank(filepath.Join(t.TempDir(), "answers.json"))
	defer func() { answerStore = old }()

	body := `{"courseId":1,"course":"课程","quiz":"2.1","jobId":"work-1","questions":[{"title":"题干","type":0,"answer":"A"}]}`
	rec := httptest.NewRecorder()
	handleAnswers(rec, httptest.NewRequest(http.MethodPost, "/api/answers", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("post status = %d, body = %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handleAnswers(rec, httptest.NewRequest(http.MethodGet, "/api/answers", nil))
	if !strings.Contains(rec.Body.String(), `"题干"`) {
		t.Fatalf("list body = %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	handleAnswers(rec, httptest.NewRequest(http.MethodDelete, "/api/answers", strings.NewReader(`{"jobId":"work-1"}`)))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"removed":1`) {
		t.Fatalf("delete status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// The seed file ships with the repository, so make sure it stays loadable and
// every entry has a usable title/answer pair.
func TestSeedAnswerBankFile(t *testing.T) {
	if _, err := os.Stat("answers.json"); err != nil {
		t.Skip("answers.json not present")
	}
	b := newAnswerBank("answers.json")
	if err := b.Load(); err != nil {
		t.Fatalf("load seed: %v", err)
	}
	entries := b.Entries()
	if len(entries) == 0 {
		t.Fatal("seed bank is empty")
	}
	for _, e := range entries {
		if e.Quiz == "" || len(e.Questions) == 0 {
			t.Fatalf("bad entry: %+v", e)
		}
		for _, q := range e.Questions {
			if strings.TrimSpace(q.Title) == "" || strings.TrimSpace(q.Answer) == "" {
				t.Fatalf("%s has an empty question/answer: %+v", e.Quiz, q)
			}
		}
	}
}

// The work page title is often the chapter label ("第一章") while the bank was
// written from the chapter exam name ("1.4、章节测验"). An exact work id must
// still match.
func TestAnswerBankWorkIDBeatsTitleMismatch(t *testing.T) {
	b := newAnswerBank(filepath.Join(t.TempDir(), "answers.json"))
	if _, err := b.Upsert(answerUpsertRequest{
		CourseID: 1, Course: "课程", Quiz: "1.4、章节测验", WorkID: 42,
		Questions: []answerQuestion{{Title: "题干", Type: 0, Answer: "A"}},
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	page := &cx.WorkPage{
		Title: "第一章", WorkID: 42,
		Questions: []cx.WorkQuestion{{
			ID: "q", Type: 0, Title: "题干",
			Options: []cx.WorkOption{{Value: "A", Label: "A", Text: "a"}, {Value: "B", Label: "B", Text: "b"}},
		}},
	}
	if n := b.FillWork(1, "课程", page); n != 1 {
		t.Fatalf("matched %d, want 1", n)
	}
}

// Course-level phone pages can omit the form type and parse as -1; the bank's
// own type should then drive both the preset mapping and the rendered input.
func TestAnswerBankFillsUnknownPageType(t *testing.T) {
	b := newAnswerBank(filepath.Join(t.TempDir(), "answers.json"))
	if _, err := b.Upsert(answerUpsertRequest{
		CourseID: 1, Course: "课程", Quiz: "作业一", WorkID: 77,
		Questions: []answerQuestion{{Title: "判断题", Type: 3, Answer: "错"}},
	}); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	page := &cx.CourseWorkPage{
		Title: "作业一", WrID: 77,
		Questions: []cx.WorkQuestion{{
			ID: "q", Type: -1, Title: "判断题",
			Options: []cx.WorkOption{{Value: "A", Label: "A", Text: "对"}, {Value: "B", Label: "B", Text: "错"}},
		}},
	}
	if n := b.FillCourseWork(1, "课程", page); n != 1 {
		t.Fatalf("matched %d, want 1", n)
	}
	q := page.Questions[0]
	if q.Type != 3 || q.PresetValue != "B" || q.PresetAnswer != "错" {
		t.Fatalf("question = %+v", q)
	}
}

func TestAnswerBankReplaceAllowsSameTitleDifferentWorkID(t *testing.T) {
	b := newAnswerBank(filepath.Join(t.TempDir(), "answers.json"))
	file := answerBankFile{Version: 1, Entries: []answerEntry{
		{CourseID: 1, Course: "课程", Quiz: "屋顶式样", WorkID: 11, Questions: []answerQuestion{{Title: "一", Answer: "A"}}},
		{CourseID: 1, Course: "课程", Quiz: "屋顶式样", WorkID: 12, Questions: []answerQuestion{{Title: "二", Answer: "B"}}},
	}}
	if err := b.Replace(file); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if got := len(b.Entries()); got != 2 {
		t.Fatalf("entries = %d", got)
	}
}

func TestUpsertKeepsLongerMultiAnswerUnlessAllowed(t *testing.T) {
	b := newAnswerBank(filepath.Join(t.TempDir(), "answers.json"))
	req := answerUpsertRequest{
		CourseID: 1, Course: "课程", Quiz: "2.1", WorkID: 9,
		Questions: []answerQuestion{{Title: "多选", Type: 1, Answer: "ABCD"}},
	}
	if _, err := b.Upsert(req); err != nil {
		t.Fatalf("first upsert: %v", err)
	}
	// Old frontend / truncated fill: ABC must not replace ABCD.
	req.Questions = []answerQuestion{{Title: "多选", Type: 1, Answer: "ABC"}}
	if _, err := b.Upsert(req); err != nil {
		t.Fatalf("second upsert: %v", err)
	}
	if got := b.Entries()[0].Questions[0].Answer; got != "ABCD" {
		t.Fatalf("answer = %q, want ABCD", got)
	}
	// An explicit user confirmation allows the smaller answer.
	req.AllowShrink = true
	if _, err := b.Upsert(req); err != nil {
		t.Fatalf("third upsert: %v", err)
	}
	if got := b.Entries()[0].Questions[0].Answer; got != "ABC" {
		t.Fatalf("answer = %q, want ABC", got)
	}
}
