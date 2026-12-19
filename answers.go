package main

// Preset answer bank ("题库").
//
// Chapter quizzes are often re-used across accounts and semesters, but their
// option order is randomised: the visible label A/B/C/D is not what the form
// submits. Answers are therefore stored as visible labels (A / AB / 对 / 错)
// and mapped onto the current page's option values when a quiz is rendered.
//
// The bank lives in answers.json next to accounts.json / jobs.json. It is
// plain JSON so it can be edited by hand or committed to a repository, and it
// is written atomically so a crash cannot truncate it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/imfiiish/chaoxing/cx"
)

const answersFile = "answers.json"

// answerBankFile is the on-disk form of the preset answer bank.
type answerBankFile struct {
	Version int           `json:"version"`
	Updated time.Time     `json:"updated,omitempty"`
	Entries []answerEntry `json:"entries"`
}

// answerEntry groups all known questions of one quiz. CourseID and JobID make
// the match exact; Course/Quiz keep it usable after the ids change (for
// example when the same course is copied for a new semester).
type answerEntry struct {
	CourseID  int64            `json:"courseId,omitempty"`
	Course    string           `json:"course"`
	Quiz      string           `json:"quiz"`
	JobID     string           `json:"jobId,omitempty"`
	WorkID    int64            `json:"workId,omitempty"`
	Updated   time.Time        `json:"updated,omitempty"`
	Questions []answerQuestion `json:"questions"`
}

// answerQuestion is one preset answer. Answer uses the visible labels of the
// quiz page (A/B/C/D, 对/错) so it survives option shuffling.
type answerQuestion struct {
	ID      string         `json:"id,omitempty"`
	Title   string         `json:"title"`
	Type    int            `json:"type,omitempty"`
	Answer  string         `json:"answer"`
	Options []answerOption `json:"options,omitempty"`
}

type answerOption struct {
	Label string `json:"label,omitempty"`
	Text  string `json:"text,omitempty"`
	Value string `json:"value,omitempty"`
}

type answerBank struct {
	mu      sync.RWMutex
	path    string
	entries []answerEntry
}

// answerStore is the process-wide bank, loaded in main().
var answerStore *answerBank

func newAnswerBank(path string) *answerBank {
	return &answerBank{path: path}
}

// Load reads the bank from disk. A missing file is not an error: the bank
// simply starts empty.
func (b *answerBank) Load() error {
	if b == nil || b.path == "" {
		return nil
	}
	data, err := os.ReadFile(b.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var file answerBankFile
	if err := json.Unmarshal(data, &file); err != nil {
		return fmt.Errorf("解析 %s: %w", b.path, err)
	}
	b.mu.Lock()
	b.entries = file.Entries
	b.mu.Unlock()
	return nil
}

// saveLocked writes the bank atomically. Callers must hold b.mu.
func (b *answerBank) saveLocked() error {
	if b == nil || b.path == "" {
		return nil
	}
	entries := b.entries
	if entries == nil {
		entries = []answerEntry{}
	}
	file := answerBankFile{Version: 1, Updated: time.Now(), Entries: entries}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		return err
	}
	tmp := b.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, b.path); err != nil {
		return err
	}
	return nil
}

// Save persists the bank.
func (b *answerBank) Save() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.saveLocked()
}

// Entries returns a copy of the stored entries.
func (b *answerBank) Entries() []answerEntry {
	if b == nil {
		return nil
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]answerEntry, len(b.entries))
	for i, e := range b.entries {
		e.Questions = append([]answerQuestion(nil), e.Questions...)
		out[i] = e
	}
	return out
}

// entryFor finds the best matching entry. JobID / WorkID win over CourseID,
// which wins over the course name; the quiz title must always match. This lets
// a bank written for one account keep working for another account that has the
// same course under a different course or job id.
func (b *answerBank) entryFor(courseID int64, courseName, quiz, jobID string, workID int64) *answerEntry {
	if b == nil {
		return nil
	}
	b.mu.RLock()
	defer b.mu.RUnlock()

	bestScore := 0
	var best *answerEntry
	for i := range b.entries {
		e := &b.entries[i]
		jobMatch := jobID != "" && e.JobID == jobID
		workMatch := workID != 0 && e.WorkID == workID
		// An exact job/work id is stronger than the page title: the same quiz
		// can be titled "1.4、章节测验" in the bank and "第一章" on the page.
		if !jobMatch && !workMatch && !quizMatches(e.Quiz, quiz) {
			continue
		}
		identity := false
		score := 0
		if jobMatch {
			identity = true
			score += 100
		}
		if workMatch {
			identity = true
			score += 50
		}
		if courseID != 0 && e.CourseID == courseID {
			identity = true
			score += 20
		}
		if courseName != "" && normKey(e.Course) == normKey(courseName) {
			identity = true
			score += 10
		}
		if !identity || score <= bestScore {
			continue
		}
		bestScore = score
		best = e
	}
	if best == nil {
		return nil
	}
	copyEntry := *best
	copyEntry.Questions = append([]answerQuestion(nil), best.Questions...)
	return &copyEntry
}

// FillWork applies preset answers to a chapter quiz.
func (b *answerBank) FillWork(courseID int64, courseName string, page *cx.WorkPage) int {
	if page == nil {
		return 0
	}
	entry := b.entryFor(courseID, courseName, page.Title, page.JobID, page.WorkID)
	n := fillQuestions(entry, page.Questions)
	page.PresetCount = n
	return n
}

// FillCourseWork applies preset answers to a course-level assignment.
func (b *answerBank) FillCourseWork(courseID int64, courseName string, page *cx.CourseWorkPage) int {
	if page == nil {
		return 0
	}
	entry := b.entryFor(courseID, courseName, page.Title, "", page.WrID)
	n := fillQuestions(entry, page.Questions)
	page.PresetCount = n
	return n
}

// FillExam applies preset answers to one exam question page.
func (b *answerBank) FillExam(courseID int64, courseName string, page *cx.ExamPage) int {
	if page == nil {
		return 0
	}
	entry := b.entryFor(courseID, courseName, page.Title, "", page.ExamID)
	n := fillQuestions(entry, page.Questions)
	page.PresetCount = n
	return n
}

// fillQuestions mutates questions in place and returns how many were matched.
func fillQuestions(entry *answerEntry, questions []cx.WorkQuestion) int {
	if entry == nil || len(entry.Questions) == 0 {
		return 0
	}
	byTitle := make(map[string]answerQuestion, len(entry.Questions))
	byID := make(map[string]answerQuestion, len(entry.Questions))
	for _, aq := range entry.Questions {
		if key := normKey(aq.Title); key != "" {
			byTitle[key] = aq
		}
		if aq.ID != "" {
			byID[aq.ID] = aq
		}
	}
	matched := 0
	for i := range questions {
		q := &questions[i]
		aq, ok := byTitle[normKey(q.Title)]
		if !ok && q.ID != "" {
			aq, ok = byID[q.ID]
		}
		if !ok {
			continue
		}
		// Course-level phone pages sometimes omit the form's type field and
		// parse as Type=-1. The bank already knows the type from the original
		// question, so use it for both mapping and rendering.
		if q.Type < 0 && aq.Type >= 0 {
			q.Type = aq.Type
		}
		value, label := presetSubmitValue(*q, aq.Answer)
		if value == "" {
			continue
		}
		q.Preset = true
		q.PresetAnswer = label
		q.PresetValue = value
		matched++
	}
	return matched
}

// presetSubmitValue converts a stored visible label (A / AB / 对) into the
// values the current page's form submits. Labels are mapped through the
// options of this page, so a shuffled quiz still gets the right answer.
func presetSubmitValue(q cx.WorkQuestion, answer string) (value, label string) {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return "", ""
	}

	switch q.Type {
	case 3:
		return judgeSubmitValue(q, answer)
	case 0, 1:
		return choiceSubmitValue(q, answer)
	default:
		return answer, answer
	}
}

func choiceSubmitValue(q cx.WorkQuestion, answer string) (string, string) {
	tokens := upperLetters(answer)
	if len(tokens) == 0 {
		// Allow a stored full option text as well, which is easier to type
		// when a question has no letter labels.
		for _, o := range q.Options {
			if normKey(o.Text) == normKey(answer) || normKey(o.Value) == normKey(answer) {
				return o.Value, optionLabel(o)
			}
		}
		return "", ""
	}

	values := make([]string, 0, len(tokens))
	labels := make([]string, 0, len(tokens))
	seen := map[string]bool{}
	for _, token := range tokens {
		found := ""
		foundLabel := ""
		// Match the visible label first. Values are also letters, so a token
		// like "D" could otherwise match another option whose data value is
		// "D" before reaching the option labelled D.
		for _, o := range q.Options {
			if strings.EqualFold(o.Label, token) {
				found = o.Value
				foundLabel = optionLabel(o)
				break
			}
		}
		if found == "" {
			for _, o := range q.Options {
				if strings.EqualFold(o.Value, token) {
					found = o.Value
					foundLabel = optionLabel(o)
					break
				}
			}
		}
		if found == "" {
			// Do not apply half an answer: a multi-choice question with an
			// unknown option is safer left blank.
			return "", ""
		}
		// Keep every visible label even if two labels happen to map to the
		// same submit value; only the submitted value list needs dedup.
		labels = append(labels, foundLabel)
		if !seen[found] {
			seen[found] = true
			values = append(values, found)
		}
	}
	if q.Type == 0 && len(values) > 1 {
		values = values[:1]
		labels = labels[:1]
	}
	sort.Strings(values)
	sort.Strings(labels)
	return strings.Join(values, ""), strings.Join(labels, "")
}

func judgeSubmitValue(q cx.WorkQuestion, answer string) (string, string) {
	want := strings.ToLower(strings.TrimSpace(answer))
	aliases := map[string]string{
		"对": "对", "正确": "对", "是": "对", "√": "对", "true": "对", "t": "对", "a": "A",
		"错": "错", "错误": "错", "否": "错", "×": "错", "false": "错", "f": "错", "b": "B",
	}
	if canonical, ok := aliases[want]; ok {
		want = canonical
	}
	for _, o := range q.Options {
		if strings.EqualFold(o.Text, want) || strings.EqualFold(o.Label, want) ||
			strings.EqualFold(o.Value, want) || normKey(o.Text) == normKey(want) {
			display := o.Text
			if display == "" {
				display = o.Label
			}
			return o.Value, display
		}
	}
	return "", ""
}

func optionLabel(o cx.WorkOption) string {
	if o.Label != "" {
		return o.Label
	}
	return o.Text
}

func upperLetters(s string) []string {
	var out []string
	for _, r := range strings.ToUpper(s) {
		if r >= 'A' && r <= 'Z' {
			out = append(out, string(r))
		}
	}
	return out
}

// normKey is the question-title fingerprint: letters and digits only, lower
// case. It removes the whitespace and punctuation differences between the work
// page, the review page and a hand-written bank file.
func normKey(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// quizMatches accepts both an exact quiz title and a chapter label prefix like
// "2.1" for a page titled "2.1、制定和实施五年规划……".
func quizMatches(bankQuiz, pageTitle string) bool {
	a := strings.TrimSpace(bankQuiz)
	b := strings.TrimSpace(pageTitle)
	if a == "" || b == "" {
		return false
	}
	if normKey(a) == normKey(b) {
		return true
	}
	if strings.HasPrefix(b, a) && prefixBoundary(b[len(a):]) {
		return true
	}
	if strings.HasPrefix(a, b) && prefixBoundary(a[len(b):]) {
		return true
	}
	return false
}

func prefixBoundary(rest string) bool {
	if rest == "" {
		return true
	}
	r := rune(rest[0])
	return r < '0' || r > '9'
}

// Upsert merges questions into the matching entry (or creates one) and saves
// the bank. Questions are matched by title; a re-save updates the answer
// instead of adding a duplicate.
func (b *answerBank) Upsert(req answerUpsertRequest) (*answerEntry, error) {
	if b == nil {
		return nil, errors.New("题库未初始化")
	}
	req.Course = strings.TrimSpace(req.Course)
	req.Quiz = strings.TrimSpace(req.Quiz)
	req.JobID = strings.TrimSpace(req.JobID)
	if req.Quiz == "" {
		return nil, errors.New("缺少测验名称")
	}
	if len(req.Questions) == 0 {
		return nil, errors.New("没有可保存的答案")
	}
	cleaned := make([]answerQuestion, 0, len(req.Questions))
	for _, q := range req.Questions {
		q.Title = strings.TrimSpace(q.Title)
		q.Answer = strings.TrimSpace(q.Answer)
		q.ID = strings.TrimSpace(q.ID)
		if q.Title == "" || q.Answer == "" {
			continue
		}
		cleaned = append(cleaned, q)
	}
	if len(cleaned) == 0 {
		return nil, errors.New("没有可保存的答案")
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	idx := -1
	bestScore := 0
	for i := range b.entries {
		e := &b.entries[i]
		jobMatch := req.JobID != "" && e.JobID == req.JobID
		workMatch := req.WorkID != 0 && e.WorkID == req.WorkID
		if !jobMatch && !workMatch && !quizMatches(e.Quiz, req.Quiz) {
			continue
		}
		score := 0
		if jobMatch {
			score += 100
		}
		if workMatch {
			score += 50
		}
		if req.CourseID != 0 && e.CourseID == req.CourseID {
			score += 20
		}
		if req.Course != "" && normKey(e.Course) == normKey(req.Course) {
			score += 10
		}
		if score > bestScore {
			bestScore = score
			idx = i
		}
	}

	now := time.Now()
	if idx < 0 {
		entry := answerEntry{
			CourseID:  req.CourseID,
			Course:    req.Course,
			Quiz:      req.Quiz,
			JobID:     req.JobID,
			WorkID:    req.WorkID,
			Updated:   now,
			Questions: cleaned,
		}
		b.entries = append(b.entries, entry)
		idx = len(b.entries) - 1
	} else {
		e := &b.entries[idx]
		if e.CourseID == 0 {
			e.CourseID = req.CourseID
		}
		if e.Course == "" {
			e.Course = req.Course
		}
		if e.JobID == "" {
			e.JobID = req.JobID
		}
		if e.WorkID == 0 {
			e.WorkID = req.WorkID
		}
		if req.Replace {
			e.Questions = cleaned
		} else {
			e.Questions = mergeAnswerQuestions(e.Questions, cleaned, req.AllowShrink)
		}
		e.Updated = now
	}
	if err := b.saveLocked(); err != nil {
		return nil, err
	}
	out := b.entries[idx]
	out.Questions = append([]answerQuestion(nil), out.Questions...)
	return &out, nil
}

func mergeAnswerQuestions(old, add []answerQuestion, allowShrink bool) []answerQuestion {
	out := append([]answerQuestion(nil), old...)
	index := make(map[string]int, len(out))
	for i, q := range out {
		index[answerKey(q)] = i
	}
	for _, q := range add {
		key := answerKey(q)
		if i, ok := index[key]; ok {
			// A multi-choice answer that suddenly loses options is almost
			// always a truncated preset fill (ABC -> AB). Keep the longer
			// stored answer unless the caller explicitly allows shrinking.
			if !allowShrink && isStrictMultiSubset(q.Answer, out[i].Answer, out[i].Type) {
				log.Printf("题库：拒绝把多选题答案从 %s 缩短为 %s（%s）", out[i].Answer, q.Answer, q.Title)
				merged := q
				merged.Answer = out[i].Answer
				out[i] = merged
				continue
			}
			out[i] = q
			continue
		}
		index[key] = len(out)
		out = append(out, q)
	}
	return out
}

// isStrictMultiSubset reports whether incoming is a proper, smaller subset of
// stored for a multi-choice question (both use visible labels such as ABD).
func isStrictMultiSubset(incoming, stored string, typ int) bool {
	if typ != 1 {
		return false
	}
	in := upperLetters(incoming)
	storedLabels := upperLetters(stored)
	if len(in) == 0 || len(storedLabels) == 0 {
		return false
	}
	inSet := map[string]bool{}
	for _, t := range in {
		inSet[t] = true
	}
	storedSet := map[string]bool{}
	for _, t := range storedLabels {
		storedSet[t] = true
	}
	if len(inSet) >= len(storedSet) {
		return false
	}
	for t := range inSet {
		if !storedSet[t] {
			return false
		}
	}
	return true
}

func answerKey(q answerQuestion) string {
	if key := normKey(q.Title); key != "" {
		return key
	}
	return "id:" + q.ID
}

// Remove deletes matching entries and saves the bank.
func (b *answerBank) Remove(req answerDeleteRequest) (int, error) {
	if b == nil {
		return 0, errors.New("题库未初始化")
	}
	if req.JobID == "" && req.CourseID == 0 && req.Course == "" && req.WorkID == 0 {
		return 0, errors.New("请指定要删除的课程或测验")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	kept := b.entries[:0]
	removed := 0
	for _, e := range b.entries {
		match := false
		if req.JobID != "" && e.JobID == req.JobID {
			match = true
		}
		if !match && req.WorkID != 0 && e.WorkID == req.WorkID {
			match = true
		}
		if !match && req.CourseID != 0 && e.CourseID == req.CourseID {
			match = true
		}
		if !match && req.Course != "" && normKey(e.Course) == normKey(req.Course) {
			match = true
		}
		if match && req.Quiz != "" && !quizMatches(e.Quiz, req.Quiz) {
			match = false
		}
		if match {
			removed++
			continue
		}
		kept = append(kept, e)
	}
	if removed == 0 {
		return 0, nil
	}
	b.entries = kept
	if err := b.saveLocked(); err != nil {
		return removed, err
	}
	return removed, nil
}

// Replace swaps the whole bank (used by the import endpoint). The payload is
// validated before anything is written.
func (b *answerBank) Replace(file answerBankFile) error {
	if b == nil {
		return errors.New("题库未初始化")
	}
	seen := map[string]bool{}
	for i := range file.Entries {
		e := &file.Entries[i]
		e.Course = strings.TrimSpace(e.Course)
		e.Quiz = strings.TrimSpace(e.Quiz)
		if e.Quiz == "" {
			return fmt.Errorf("第 %d 条缺少测验名称", i+1)
		}
		// Two quizzes in one course may share a title (for example two
		// "屋顶式样" chapters); the work id disambiguates them.
		key := fmt.Sprintf("%s|%d|%s|%s", e.JobID, e.WorkID, normKey(e.Course), normKey(e.Quiz))
		if seen[key] {
			return fmt.Errorf("第 %d 条与前面的条目重复", i+1)
		}
		seen[key] = true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.entries = file.Entries
	return b.saveLocked()
}

type answerUpsertRequest struct {
	CourseID    int64            `json:"courseId"`
	Course      string           `json:"course"`
	Quiz        string           `json:"quiz"`
	JobID       string           `json:"jobId"`
	WorkID      int64            `json:"workId"`
	Replace     bool             `json:"replace"`
	AllowShrink bool             `json:"allowShrink"`
	Questions   []answerQuestion `json:"questions"`
}

type answerDeleteRequest struct {
	CourseID int64  `json:"courseId"`
	Course   string `json:"course"`
	Quiz     string `json:"quiz"`
	JobID    string `json:"jobId"`
	WorkID   int64  `json:"workId"`
}

// ---------------------------------------------------------------- HTTP API

func handleAnswers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"version": 1,
			"file":    answersFile,
			"entries": answerStore.Entries(),
		})
	case http.MethodPost:
		var req answerUpsertRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		entry, err := answerStore.Upsert(req)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "entry": entry})
	case http.MethodDelete:
		var req answerDeleteRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		removed, err := answerStore.Remove(req)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "removed": removed})
	case http.MethodPut:
		var file answerBankFile
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&file); err != nil {
			writeErr(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		if err := answerStore.Replace(file); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "entries": len(file.Entries)})
	default:
		writeErr(w, http.StatusMethodNotAllowed, "不支持的方法")
	}
}

// courseNameFor returns the display name used to match banks written for
// another account. The course list is cached, so this adds no request in the
// normal drawer flow.
func courseNameFor(acct *Account, courseID, clazzID int64) string {
	if acct == nil || acct.client == nil {
		return ""
	}
	if base, ok := acct.client.CourseDetail(courseID, clazzID); ok {
		if base.CourseName != "" {
			return base.CourseName
		}
		return base.Name
	}
	return ""
}

func applyWorkBank(acct *Account, courseID, clazzID int64, page *cx.WorkPage) {
	if page == nil || answerStore == nil {
		return
	}
	n := answerStore.FillWork(courseID, courseNameFor(acct, courseID, clazzID), page)
	if n > 0 {
		log.Printf("题库：%s 预填 %d/%d 题", page.Title, n, len(page.Questions))
	}
}

func applyExamBank(acct *Account, courseID, clazzID int64, page *cx.ExamPage) {
	if page == nil || answerStore == nil {
		return
	}
	n := answerStore.FillExam(courseID, courseNameFor(acct, courseID, clazzID), page)
	if n > 0 {
		log.Printf("题库：%s 预填 %d 题", page.Title, n)
	}
}

func applyCourseWorkBank(acct *Account, courseID, clazzID int64, page *cx.CourseWorkPage) {
	if page == nil || answerStore == nil {
		return
	}
	n := answerStore.FillCourseWork(courseID, courseNameFor(acct, courseID, clazzID), page)
	if n > 0 {
		log.Printf("题库：%s 预填 %d/%d 题", page.Title, n, len(page.Questions))
	}
}
