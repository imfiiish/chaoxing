package cx

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// WorkOption is one choice in a chapter quiz/assignment.
type WorkOption struct {
	Value    string `json:"value"`           // value submitted to the server (letter or true/false)
	Label    string `json:"label,omitempty"` // visible option label (A/B/C/D)
	Text     string `json:"text"`
	Selected bool   `json:"-"` // marked "checked" by the server (saved draft answer)
}

// WorkQuestion is one parsed question from a chapter quiz/assignment page.
// Only single-choice and multiple-choice questions are auto-normalized; other
// types fall back to a free-text input.
type WorkQuestion struct {
	ID            string       `json:"id"`
	Number        int          `json:"number,omitempty"`
	Type          int          `json:"type"`
	TypeName      string       `json:"typeName,omitempty"`
	Title         string       `json:"title"`
	Options       []WorkOption `json:"options,omitempty"`
	Answer        string       `json:"answer,omitempty"`
	Correct       *bool        `json:"correct,omitempty"`
	Score         float64      `json:"score,omitempty"`
	FullScore     float64      `json:"fullScore,omitempty"`
	CorrectAnswer string       `json:"correctAnswer,omitempty"`
	Obfuscated    bool         `json:"obfuscated,omitempty"`

	// Preset answers from the local answer bank (answers.json). PresetValue is
	// already mapped to this page's option values; PresetAnswer keeps the
	// visible labels for display.
	Preset       bool   `json:"preset,omitempty"`
	PresetAnswer string `json:"presetAnswer,omitempty"`
	PresetValue  string `json:"presetValue,omitempty"`
}

// WorkPage is a parsed chapter quiz/assignment ready to be rendered and
// submitted. Fields/SubmitURL/Referer are server-side state and never exposed
// to the browser.
type WorkPage struct {
	JobID         string         `json:"jobId"`
	WorkID        int64          `json:"workId"`
	ChapterID     int64          `json:"chapterId"`
	Title         string         `json:"title"`
	Status        string         `json:"status,omitempty"`
	QuestionCount int            `json:"questionCount"`
	FullScore     float64        `json:"fullScore"`
	Questions     []WorkQuestion `json:"questions"`
	FontURL       string         `json:"fontUrl,omitempty"`
	NeedsFont     bool           `json:"needsFont"`
	FontDecoded   bool           `json:"fontDecoded,omitempty"`
	FontMissing   int            `json:"fontMissing,omitempty"`
	FontError     string         `json:"fontError,omitempty"`
	ReadOnly      bool           `json:"readOnly"`
	PresetCount   int            `json:"presetCount,omitempty"`

	Fields    map[string]string `json:"-"`
	SubmitURL string            `json:"-"`
	Referer   string            `json:"-"`
}

// WorkSubmitResult is the server response after submitting a quiz.
type WorkSubmitResult struct {
	OK        bool    `json:"ok"`
	Passed    bool    `json:"passed"`
	StuStatus int     `json:"stuStatus"`
	Score     float64 `json:"score,omitempty"`
	Msg       string  `json:"msg"`
	URL       string  `json:"url,omitempty"`
	BackURL   string  `json:"backUrl,omitempty"`
}

var (
	workInputRe       = regexp.MustCompile(`(?is)<input\b[^>]*>`)
	workAttrRe        = regexp.MustCompile(`(?is)([a-zA-Z_:][-a-zA-Z0-9_:.]*)\s*=\s*"([^"]*)"`)
	workFormRe        = regexp.MustCompile(`(?is)<form\b[^>]*action="([^"]*addStudentWorkNew[^"]*)"`)
	workAnswerNameRe  = regexp.MustCompile(`(?is)(?:name|id)="answer(\d+)"`)
	workQuestionIDRe  = regexp.MustCompile(`id="question(\d+)"`)
	workNextQRe       = regexp.MustCompile(`id="question\d+"`)
	workOptionLiRe    = regexp.MustCompile(`(?is)<li\b[^>]*qid="\d+"[^>]*>.*?</li>`)
	workReviewLiRe    = regexp.MustCompile(`(?is)<li\b[^>]*>.*?</li>`)
	workOptionSpanRe  = regexp.MustCompile(`(?is)<span[^>]*data="([^"]*)"[^>]*>(.*?)</span>`)
	workOptionTextRe  = regexp.MustCompile(`(?is)<a\b[^>]*class="[^"]*\bafter\b[^"]*"[^>]*>(.*?)</a>`)
	workReviewKeyRe   = regexp.MustCompile(`<i[^>]*>\s*([A-Z])[、.．]?\s*</i>`)
	workReviewTextRe  = regexp.MustCompile(`(?is)<a\b[^>]*>(.*?)</a>`)
	workTypeLabelRe   = regexp.MustCompile(`(?s)<span class="newZy_TItle">【(.*?)】</span>`)
	workTitleDivRe    = regexp.MustCompile(`(?s)<div[^>]*class="[^"]*(?:fontLabel|qtContent)[^"]*"[^>]*>(.*?)</div>`)
	workAnyDivRe      = regexp.MustCompile(`(?s)<div[^>]*class="[^"]*Zy_TItle[^"]*"[^>]*>(.*?)</div>`)
	workNumberRe      = regexp.MustCompile(`(?s)<i[^>]*class="[^"]*\bfl\b[^"]*"[^>]*>\s*(\d+)\s*</i>`)
	workCountRe       = regexp.MustCompile(`题量[:：]\s*(\d+)`)
	workScoreRe       = regexp.MustCompile(`满分[:：]\s*([0-9.]+)`)
	workScoreNumRe    = regexp.MustCompile(`class="scoreNum">\s*([0-9.]+)\s*<`)
	workMyAnswerRe    = regexp.MustCompile(`(?s)<div[^>]*class="[^"]*answerCon[^"]*"[^>]*>(.*?)</div>`)
	workCorrectAnsRe  = regexp.MustCompile(`(?s)<div class="[^"]*correctAnswer[^"]*"[^>]*>.*?<div class="[^"]*answerCon[^"]*"[^>]*>(.*?)</div>`)
	workCorrectAns2Re = regexp.MustCompile(`(?s)<div class="[^"]*correctAnswerBx[^"]*"[^>]*>(.*?)</div>`)
	workFontRe        = regexp.MustCompile(`(?s)@font-face\s*\{[^}]*font-family:\s*['"]font-cxsecret['"][^}]*src:\s*url\(\s*['"]([^'"]+)['"]\s*\)`)
	workFontNoQuoteRe = regexp.MustCompile(`(?s)@font-face\s*\{[^}]*font-family:\s*['"]font-cxsecret['"][^}]*src:\s*url\(\s*(data:[^)\s]+)\s*\)`)
	workTitleRe       = regexp.MustCompile(`(?s)class="ceyan_name"[^>]*>\s*<h3>(.*?)</h3>`)
	workStatusRe      = regexp.MustCompile(`(?s)class="fr testTit_status"[^>]*>(.*?)</div>`)
	workPageTitleRe   = regexp.MustCompile(`(?is)<title>(.*?)</title>`)
	workAssistantRe   = regexp.MustCompile(`initAssistantCeyan\('question\d+'\s*,\s*'(\d+)'\s*,\s*'([^']*)'`)
	workTagRe         = regexp.MustCompile(`(?s)<[^>]*>`)
	workUtEncRe       = regexp.MustCompile(`utEnc\s*=\s*"([^"]+)"`)
)

// FetchWork loads a chapter quiz, parses its questions and (when possible)
// merges the plain-text version from the review page. The review page is what
// makes the questions readable: the main work page uses a subset font to
// obfuscate text.
func (c *Client) FetchWork(courseID, clazzID, cpi, chapterID int64, jobID string, workID int64) (*WorkPage, error) {
	if jobID == "" {
		return nil, errors.New("缺少测验 jobid")
	}
	atts, defaults, err := c.chapterCards(courseID, clazzID, cpi, chapterID)
	if err != nil {
		return nil, err
	}
	var att *Attachment
	for i := range atts {
		if atts[i].JobID == jobID {
			att = &atts[i]
			break
		}
	}
	if att == nil {
		return nil, errors.New("未找到该章节测验")
	}
	oldWorkID := strOf(att.Property["workid"])
	if oldWorkID == "" {
		oldWorkID = strings.TrimPrefix(jobID, "work-")
	}
	var body []byte
	var referer string
	if workID != 0 {
		body, referer, err = c.fetchWorkDirect(courseID, clazzID, cpi, chapterID, jobID, oldWorkID, workID, att)
	} else if body, referer, err = c.fetchWorkViaAPI(courseID, clazzID, cpi, chapterID, jobID, oldWorkID, att, defaults); err != nil {
		// The caller did not know the numeric work id (knowledge-point quizzes
		// report 0 in the progress API, and callers without a task list have no
		// id at all). Fall back to resolving it from the progress API.
		if workID = c.lookupWorkRelationID(courseID, clazzID, cpi, jobID); workID != 0 {
			body, referer, err = c.fetchWorkDirect(courseID, clazzID, cpi, chapterID, jobID, oldWorkID, workID, att)
		}
	}
	if err != nil {
		return nil, err
	}
	if strings.Contains(string(body), "此作业已被老师删除") {
		return nil, errors.New("该测验已被老师删除")
	}

	// The final URL carries the resolved work id (and workAnswerId), so it also
	// serves as the parameter base for the review request.
	reviewBase := url.Values{}
	if u, perr := url.Parse(referer); perr == nil {
		reviewBase = u.Query()
		if v := reviewBase.Get("workId"); v != "" {
			if n, cerr := strconv.ParseInt(v, 10, 64); cerr == nil && n != 0 {
				workID = n
			}
		}
	}
	page := parseWorkPage(body)
	page.JobID = jobID
	page.WorkID = workID
	page.ChapterID = chapterID
	page.Referer = referer

	// The page may already be a review page (redo disabled / graded). Parse it
	// directly before trying the dedicated review endpoint.
	if len(page.Questions) == 0 {
		mergeWorkReview(page, body)
	}

	// The review page renders the same questions as plain text and may expose
	// previous answers/scores. It is optional: fall back to the work page.
	answerID := page.Fields["workAnswerId"]
	if answerID == "" {
		answerID = workHiddenValueByID(string(body), "workAnswerId")
	}
	if answerID != "" {
		reviewParams := cloneValues(reviewBase)
		reviewParams.Set("workAnswerId", answerID)
		reviewURL := mooc1 + "/mooc-ans/work/selectWorkQuestionYiPiYue"
		if _, review, rerr := c.get(reviewURL, reviewParams, page.Referer); rerr == nil {
			mergeWorkReview(page, review)
		}
	}
	if len(page.Questions) == 0 {
		return nil, workParseError(page, string(body))
	}
	if page.SubmitURL == "" {
		page.ReadOnly = true
	}
	// Pages that carry the font-cxsecret @font-face write their Chinese text
	// with fake characters. Decode them into plain text so the questions can be
	// read, copied and answered. The class name also shows up on English-only
	// pages that never embed the font; those are already plain text.
	if page.FontURL == "" {
		page.NeedsFont = false
		for i := range page.Questions {
			page.Questions[i].Obfuscated = false
		}
		return page, nil
	}
	if decoded, missing := c.deobfuscateWork(page); decoded {
		page.FontDecoded = true
		page.FontMissing = missing
		return page, nil
	}
	// Fall back to rendering with the original font in the browser.
	page.NeedsFont = true
	return page, nil
}

// fetchWorkDirect opens the work page with the numeric work id taken from the
// progress API.
func (c *Client) fetchWorkDirect(courseID, clazzID, cpi, chapterID int64, jobID, oldWorkID string, workID int64, att *Attachment) (body []byte, referer string, err error) {
	doURL := mooc1 + "/mooc-ans/work/doHomeWorkNew"
	ref := "https://mooc1.chaoxing.com/ananas/modules/work/index.html"
	// Non-job chapter quizzes reject a non-empty jobid with HTTP 403, while
	// job-backed quizzes may require it. Try the attachment job id first and
	// fall back to an empty jobid when the page is not reachable.
	var lastResp *http.Response
	for _, jid := range []string{jobID, ""} {
		params := url.Values{
			"courseId":     {i64(courseID)},
			"workId":       {i64(workID)},
			"api":          {"1"},
			"knowledgeid":  {i64(chapterID)},
			"classId":      {i64(clazzID)},
			"oldWorkId":    {oldWorkID},
			"jobid":        {jid},
			"type":         {""},
			"isphone":      {"false"},
			"submit":       {"false"},
			"enc":          {att.Enc},
			"cpi":          {i64(cpi)},
			"mooc2":        {"1"},
			"skipHeader":   {"true"},
			"originJobId":  {jobID},
			"fromType":     {""},
			"wMicroNodeId": {"0"},
		}
		resp, b, gerr := c.get(doURL, params, ref)
		if gerr != nil {
			return nil, "", gerr
		}
		if workPageReached(resp, b) {
			return b, doURL + "?" + params.Encode(), nil
		}
		lastResp = resp
		body = b
	}
	return body, "", fmt.Errorf("打开测验失败（HTTP %d）：该测验可能已截止、没有权限或需要验证", statusOf(lastResp))
}

// fetchWorkViaAPI opens a work through the ananas module entry point
// (/mooc-ans/api/work), which resolves the numeric work id and redirects to the
// real page. Knowledge-point quizzes (worktype=workA) have no numeric work id
// in the progress API, so this is the only way in.
func (c *Client) fetchWorkViaAPI(courseID, clazzID, cpi, chapterID int64, jobID, hexWorkID string, att *Attachment, defaults map[string]any) (body []byte, referer string, err error) {
	workType := strOf(att.Property["worktype"])
	params := url.Values{
		"api":          {"1"},
		"workId":       {hexWorkID},
		"jobid":        {jobID},
		"originJobId":  {jobID},
		"needRedirect": {"true"},
		"skipHeader":   {"true"},
		"knowledgeid":  {i64(chapterID)},
		"cpi":          {i64(cpi)},
		"ut":           {"s"},
		"clazzId":      {i64(clazzID)},
		"type":         {""},
		"enc":          {att.Enc},
		"mooc2":        {"1"},
		"courseid":     {i64(courseID)},
	}
	if workType == "workB" {
		params.Set("type", "b")
	}
	if kt := strOf(defaults["ktoken"]); kt != "" {
		params.Set("ktoken", kt)
	}
	apiURL := mooc1 + "/mooc-ans/api/work"
	ref := c.StudyPageURL(courseID, clazzID, cpi, chapterID)
	// The real ananas module sends jobid from the iframe's data block, which
	// is empty for non-job knowledge-point quizzes. Passing the attachment
	// jobid makes those quizzes answer 403, so try both values.
	var resp *http.Response
	var ut string
	for _, jid := range []string{jobID, ""} {
		params.Set("jobid", jid)
		resp, body, err = c.get(apiURL, params, ref)
		if err != nil {
			return nil, "", err
		}
		// Most accounts do not need the page's utEnc token, but a rejected
		// request is cheap to retry with it.
		if !workPageReached(resp, body) {
			if ut == "" {
				ut = c.studyUtEnc(ref)
			}
			if ut != "" {
				params.Set("utenc", ut)
				if resp, body, err = c.get(apiURL, params, ref); err != nil {
					return nil, "", err
				}
			}
		}
		if workPageReached(resp, body) {
			return body, resp.Request.URL.String(), nil
		}
	}
	code := 0
	if resp != nil {
		code = resp.StatusCode
	}
	return nil, "", fmt.Errorf("打开测验失败（HTTP %d）：该测验可能已截止、没有权限或需要验证", code)
}

// workPageReached reports whether an api/work response is the real work page
// rather than a challenge or error page.
func workPageReached(resp *http.Response, body []byte) bool {
	if resp == nil || resp.StatusCode != http.StatusOK {
		return false
	}
	if strings.Contains(resp.Request.URL.Path, "doHomeWorkNew") {
		return true
	}
	s := string(body)
	return strings.Contains(s, "answerwqbid") || strings.Contains(s, "addStudentWorkNewWeb")
}

// studyUtEnc returns the utEnc token embedded in a chapter study page.
func (c *Client) studyUtEnc(studyURL string) string {
	_, page, err := c.get(studyURL, nil, "https://i.chaoxing.com/base")
	if err != nil {
		return ""
	}
	if m := workUtEncRe.FindSubmatch(page); len(m) > 1 {
		return string(m[1])
	}
	return ""
}

func (c *Client) lookupWorkRelationID(courseID, clazzID, cpi int64, jobID string) int64 {
	tasks, err := c.TaskPoints(courseID, clazzID, cpi)
	if err != nil {
		return 0
	}
	for _, ch := range tasks {
		for _, t := range ch.Tasks {
			if t.JobID == jobID {
				return t.WorkRelationID
			}
		}
	}
	return 0
}

func cloneValues(v url.Values) url.Values {
	out := url.Values{}
	for k, vals := range v {
		out[k] = append([]string(nil), vals...)
	}
	return out
}

func parseWorkPage(body []byte) *WorkPage {
	s := string(body)
	fields, action := parseWorkForm(s)
	page := &WorkPage{
		Title:     stripWorkText(workMeta(s, workTitleRe)),
		Status:    stripWorkText(workMeta(s, workStatusRe)),
		Fields:    fields,
		SubmitURL: action,
		FontURL:   workFontURL(s),
	}
	if m := workCountRe.FindStringSubmatch(s); len(m) > 1 {
		page.QuestionCount, _ = strconv.Atoi(m[1])
	}
	if m := workScoreRe.FindStringSubmatch(s); len(m) > 1 {
		page.FullScore, _ = strconv.ParseFloat(m[1], 64)
	}
	page.Questions = parseWorkQuestions(s, fields)
	recomputeWorkFont(page)
	if page.Title == "" {
		page.Title = "章节测验"
	}
	return page
}

func recomputeWorkFont(page *WorkPage) {
	page.NeedsFont = false
	for _, q := range page.Questions {
		if q.Obfuscated {
			page.NeedsFont = true
			return
		}
	}
}

func parseWorkForm(s string) (map[string]string, string) {
	fields := map[string]string{}
	for _, tag := range workInputRe.FindAllString(s, -1) {
		a := workAttrs(tag)
		if !strings.EqualFold(a["type"], "hidden") || a["name"] == "" {
			continue
		}
		fields[a["name"]] = a["value"]
	}
	action := ""
	if m := workFormRe.FindStringSubmatch(s); len(m) > 1 {
		action = html.UnescapeString(m[1])
	}
	return fields, action
}

func workAttrs(tag string) map[string]string {
	out := map[string]string{}
	for _, m := range workAttrRe.FindAllStringSubmatch(tag, -1) {
		out[strings.ToLower(m[1])] = html.UnescapeString(m[2])
	}
	return out
}

func parseWorkQuestions(s string, fields map[string]string) []WorkQuestion {
	var out []WorkQuestion
	seen := map[string]bool{}
	for _, m := range workAnswerNameRe.FindAllStringSubmatch(s, -1) {
		qid := m[1]
		if seen[qid] {
			continue
		}
		seen[qid] = true
		block := workQuestionBlock(s, qid)
		q := WorkQuestion{
			ID:         qid,
			Type:       atoiDefault(fields["answertype"+qid], -1),
			Obfuscated: true,
		}
		q.TypeName, q.Title = workQuestionTitle(block)
		if q.TypeName == "" {
			q.TypeName = workTypeName(q.Type)
		}
		if n := workNumberRe.FindStringSubmatch(block); len(n) > 1 {
			q.Number, _ = strconv.Atoi(n[1])
		}
		q.Options = workFormOptions(block)
		out = append(out, q)
	}
	// Fill-in-the-blank (and a few other subjective types) use
	// answerEditor<qid><n> textareas instead of an answer<qid> hidden input,
	// so they do not match workAnswerNameRe. Keep them in the question list so
	// answerwqbid includes their ids and they are not dropped on submit.
	for qid := range fields {
		if !strings.HasPrefix(qid, "answertype") {
			continue
		}
		id := strings.TrimPrefix(qid, "answertype")
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		block := workQuestionBlock(s, id)
		q := WorkQuestion{
			ID:         id,
			Type:       atoiDefault(fields["answertype"+id], -1),
			Obfuscated: true,
		}
		q.TypeName, q.Title = workQuestionTitle(block)
		if q.TypeName == "" {
			q.TypeName = workTypeName(q.Type)
		}
		if n := workNumberRe.FindStringSubmatch(block); len(n) > 1 {
			q.Number, _ = strconv.Atoi(n[1])
		}
		q.Options = workFormOptions(block)
		out = append(out, q)
	}
	// Keep question order aligned with the page so answerwqbid matches the
	// order the web form produces.
	order := map[string]int{}
	for i, m := range workQuestionIDRe.FindAllStringSubmatch(s, -1) {
		if _, ok := order[m[1]]; !ok {
			order[m[1]] = i
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		oi, iok := order[out[i].ID]
		oj, jok := order[out[j].ID]
		if iok && jok {
			return oi < oj
		}
		return false
	})
	return out
}

func workQuestionBlock(s, qid string) string {
	marker := `id="question` + qid + `"`
	i := strings.Index(s, marker)
	if i < 0 {
		return ""
	}
	rest := s[i:]
	offset := len(marker)
	if loc := workNextQRe.FindStringIndex(rest[offset:]); loc != nil {
		return rest[:offset+loc[0]]
	}
	return rest
}

func workQuestionTitle(block string) (string, string) {
	typeName := ""
	if m := workTypeLabelRe.FindStringSubmatch(block); len(m) > 1 {
		typeName = stripWorkText(m[1])
	}
	raw := ""
	for _, re := range []*regexp.Regexp{workTitleDivRe, workAnyDivRe} {
		if m := re.FindStringSubmatch(block); len(m) > 1 {
			raw = m[1]
			break
		}
	}
	title := stripWorkText(raw)
	if typeName != "" {
		title = strings.TrimSpace(strings.TrimPrefix(title, "【"+typeName+"】"))
	}
	return typeName, title
}

func workFormOptions(block string) []WorkOption {
	var out []WorkOption
	for _, li := range workOptionLiRe.FindAllString(block, -1) {
		sm := workOptionSpanRe.FindStringSubmatch(li)
		if len(sm) < 3 {
			continue
		}
		text := ""
		if tm := workOptionTextRe.FindStringSubmatch(li); len(tm) > 1 {
			text = stripWorkText(tm[1])
		}
		out = append(out, WorkOption{
			Value: sm[1],
			Label: stripWorkText(sm[2]),
			Text:  text,
		})
	}
	return out
}

func mergeWorkReview(page *WorkPage, body []byte) {
	review := parseWorkReview(string(body))
	if len(review) == 0 {
		return
	}
	if len(page.Questions) == 0 {
		for i := range review {
			review[i].Obfuscated = false
		}
		page.Questions = review
		page.NeedsFont = false
		return
	}
	byID := map[string]WorkQuestion{}
	for _, r := range review {
		byID[r.ID] = r
	}
	for i := range page.Questions {
		q := &page.Questions[i]
		r, ok := byID[q.ID]
		if !ok {
			continue
		}
		if r.Title != "" {
			q.Title = r.Title
			q.Obfuscated = false
		}
		if len(r.Options) > 0 {
			if len(q.Options) == 0 {
				q.Options = r.Options
			} else {
				// Keep the form's data values (true/false or randomized letters);
				// only take the readable text/label from the review page.
				for j := 0; j < len(q.Options) && j < len(r.Options); j++ {
					q.Options[j].Text = r.Options[j].Text
					q.Options[j].Label = r.Options[j].Label
				}
			}
			q.Obfuscated = false
		}
		if q.Type < 0 && r.Type >= 0 {
			q.Type = r.Type
		}
		if q.TypeName == "" {
			q.TypeName = r.TypeName
		}
		q.Answer = r.Answer
		q.Correct = r.Correct
		q.Score = r.Score
		q.CorrectAnswer = r.CorrectAnswer
	}
	page.NeedsFont = false
	for _, q := range page.Questions {
		if q.Obfuscated {
			page.NeedsFont = true
			break
		}
	}
}

func parseWorkReview(s string) []WorkQuestion {
	var out []WorkQuestion
	seen := map[string]bool{}
	for _, m := range workQuestionIDRe.FindAllStringSubmatch(s, -1) {
		qid := m[1]
		if seen[qid] {
			continue
		}
		seen[qid] = true
		block := workQuestionBlock(s, qid)
		q := WorkQuestion{ID: qid, Type: -1}
		q.TypeName, q.Title = workQuestionTitle(block)
		if t, name := workReviewType(block); t >= 0 {
			q.Type = t
			if name != "" {
				q.TypeName = name
			}
		}
		q.Options = workReviewOptions(block)
		q.Answer, q.Correct, q.Score, q.CorrectAnswer = workReviewAnswer(block)
		out = append(out, q)
	}
	return out
}

func workReviewType(block string) (int, string) {
	m := workAssistantRe.FindStringSubmatch(block)
	if len(m) < 3 {
		return -1, ""
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return -1, ""
	}
	return n, strings.TrimSpace(m[2])
}

func workParseError(page *WorkPage, body string) error {
	notice := workPageNotice(body)
	parts := []string{notice}
	if page.Title != "" && page.Title != notice {
		parts = append(parts, "页面标题："+page.Title)
	}
	if page.Status != "" {
		parts = append(parts, "状态："+page.Status)
	}
	return fmt.Errorf("未解析到题目（%s）", strings.Join(parts, "，"))
}

func workHiddenValueByID(s, id string) string {
	re := regexp.MustCompile(`(?is)<input[^>]*id="` + regexp.QuoteMeta(id) + `"[^>]*>`)
	tag := re.FindString(s)
	if tag == "" {
		return ""
	}
	return workAttrs(tag)["value"]
}

var workNoticeKeys = []string{
	"此作业已被老师删除", "作业已截止", "已过截止时间", "作业已过期",
	"未到开始时间", "还未开始", "未开放", "没有权限", "请重新登录", "提交失败",
}

func workPageNotice(s string) string {
	for _, key := range workNoticeKeys {
		if strings.Contains(s, key) {
			return key
		}
	}
	if title := stripWorkText(workMeta(s, workPageTitleRe)); title != "" {
		return title
	}
	return "页面中没有题目"
}

func workReviewOptions(block string) []WorkOption {
	var out []WorkOption
	for _, li := range workReviewLiRe.FindAllString(block, -1) {
		vm := workReviewKeyRe.FindStringSubmatch(li)
		if len(vm) < 2 {
			continue
		}
		text := ""
		if tm := workReviewTextRe.FindStringSubmatch(li); len(tm) > 1 {
			text = stripWorkText(tm[1])
		}
		out = append(out, WorkOption{Value: vm[1], Label: vm[1], Text: text})
	}
	return out
}

func workReviewAnswer(block string) (string, *bool, float64, string) {
	i := strings.Index(block, "newAnswerBx")
	if i < 0 {
		return "", nil, 0, ""
	}
	ansBlock := block[i:]
	if j := strings.Index(ansBlock, "<!--新的答案结束-->"); j > 0 {
		ansBlock = ansBlock[:j]
	}
	answer := ""
	myPart := ansBlock
	if j := strings.Index(myPart, "myAnswer"); j >= 0 {
		myPart = myPart[j:]
	}
	if m := workMyAnswerRe.FindStringSubmatch(myPart); len(m) > 1 {
		answer = stripWorkText(m[1])
	}
	var correct *bool
	switch {
	case strings.Contains(ansBlock, "marking_dui"):
		v := true
		correct = &v
	case strings.Contains(ansBlock, "marking_cuo"), strings.Contains(ansBlock, "marking_bandui"):
		v := false
		correct = &v
	}
	score := 0.0
	if m := workScoreNumRe.FindStringSubmatch(ansBlock); len(m) > 1 {
		score, _ = strconv.ParseFloat(m[1], 64)
	}
	right := ""
	for _, re := range []*regexp.Regexp{workCorrectAnsRe, workCorrectAns2Re} {
		if m := re.FindStringSubmatch(ansBlock); len(m) > 1 {
			right = stripWorkText(m[1])
			break
		}
	}
	return answer, correct, score, right
}

func workMeta(s string, re *regexp.Regexp) string {
	if m := re.FindStringSubmatch(s); len(m) > 1 {
		return m[1]
	}
	return ""
}

func workFontURL(s string) string {
	if m := workFontRe.FindStringSubmatch(s); len(m) > 1 {
		return html.UnescapeString(m[1])
	}
	if m := workFontNoQuoteRe.FindStringSubmatch(s); len(m) > 1 {
		return html.UnescapeString(m[1])
	}
	return ""
}

func stripWorkText(s string) string {
	s = workTagRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	return strings.Join(strings.Fields(s), " ")
}

func workTypeName(t int) string {
	switch t {
	case 0:
		return "单选题"
	case 1:
		return "多选题"
	case 2:
		return "填空题"
	case 3:
		return "判断题"
	case 4, 5, 6, 7, 8, 18, 26:
		return "主观题"
	}
	return "题目"
}

func atoiDefault(s string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}
	return def
}

// SubmitWork re-fetches the quiz (to get fresh tokens), validates the session,
// then posts all answers to addStudentWorkNewWeb.
func (c *Client) SubmitWork(courseID, clazzID, cpi, chapterID int64, jobID string, workID int64, answers map[string]string) (*WorkSubmitResult, error) {
	page, err := c.FetchWork(courseID, clazzID, cpi, chapterID, jobID, workID)
	if err != nil {
		return nil, err
	}
	if page.ReadOnly || page.SubmitURL == "" {
		return nil, errors.New("该测验当前不可作答（已完成或已截止）")
	}
	if len(page.Questions) == 0 {
		return nil, errors.New("未解析到题目，可能页面结构已变化")
	}
	if err := c.workValidate(page); err != nil {
		return nil, err
	}

	form := buildWorkSubmitForm(page, answers)
	u := workSubmitURL(page)
	_, body, err := c.post(u, nil, form, page.Referer)
	if err != nil {
		return nil, err
	}
	if looksLikeHTML(body) {
		return nil, c.antiBotError(u, body)
	}
	var payload struct {
		Status    any    `json:"status"`
		Msg       string `json:"msg"`
		StuStatus any    `json:"stuStatus"`
		URL       string `json:"url"`
		BackURL   string `json:"backUrl"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("测验提交返回异常: %.200s", string(body))
	}
	stuStatus := int(int64Of(payload.StuStatus))
	res := &WorkSubmitResult{
		OK:        boolOf(payload.Status),
		StuStatus: stuStatus,
		Msg:       payload.Msg,
		URL:       payload.URL,
		BackURL:   payload.BackURL,
	}
	// The web page treats anything except stuStatus=5 as a normal submission;
	// 5 means "below the pass line, redo".
	res.Passed = res.OK && stuStatus != 5
	if !res.OK && res.Msg == "" {
		res.Msg = "提交失败"
	}
	if res.OK {
		c.InvalidateCourse(courseID, clazzID)
	}
	return res, nil
}

// workSubmitURL joins the form action (which already carries its own query)
// with the AJAX parameters. Passing params to c.post would add a second "?".
func workSubmitURL(page *WorkPage) string {
	action := page.SubmitURL
	var u string
	switch {
	case strings.HasPrefix(action, "http://"), strings.HasPrefix(action, "https://"):
		u = action
	case strings.HasPrefix(action, "/"):
		u = mooc1 + action
	default:
		u = mooc1 + "/mooc-ans/work/" + action
	}
	params := url.Values{"ua": {"pc"}, "formType": {"post"}, "saveStatus": {"1"}, "version": {"1"}}
	sep := "?"
	if strings.Contains(u, "?") {
		sep = "&"
	}
	return u + sep + params.Encode()
}

func buildWorkSubmitForm(page *WorkPage, answers map[string]string) url.Values {
	form := url.Values{}
	for k, v := range page.Fields {
		form.Set(k, v)
	}
	form.Set("pyFlag", "")
	var qids []string
	for _, q := range page.Questions {
		qids = append(qids, q.ID)
		answer := ""
		if v, ok := answers[q.ID]; ok {
			answer = normalizeWorkAnswer(q, v)
		}
		if q.Type == 2 {
			n := atoiDefault(page.Fields["tiankongsize"+q.ID], 1)
			if n < 1 {
				n = 1
			}
			parts := strings.Split(answer, "||")
			for j := 1; j <= n; j++ {
				val := answer
				if len(parts) == n {
					val = parts[j-1]
				}
				form.Set(fmt.Sprintf("answerEditor%s%d", q.ID, j), val)
			}
			continue
		}
		form.Set("answer"+q.ID, answer)
	}
	form.Set("answerwqbid", strings.Join(qids, ",")+",")
	return form
}

func normalizeWorkAnswer(q WorkQuestion, answer string) string {
	answer = strings.TrimSpace(answer)
	if q.Type != 0 && q.Type != 1 {
		return answer
	}
	answer = strings.ToUpper(answer)
	var letters []rune
	for _, r := range answer {
		if r >= 'A' && r <= 'Z' {
			letters = append(letters, r)
		}
	}
	if q.Type == 0 && len(letters) > 1 {
		letters = letters[:1]
	}
	if q.Type == 1 {
		sort.Slice(letters, func(i, j int) bool { return letters[i] < letters[j] })
	}
	return string(letters)
}

func (c *Client) workValidate(page *WorkPage) error {
	params := url.Values{
		"classId":     {page.Fields["classId"]},
		"courseId":    {page.Fields["courseId"]},
		"knowledgeId": {page.Fields["knowledgeid"]},
		"cpi":         {page.Fields["cpi"]},
		"_":           {strconv.FormatInt(time.Now().UnixMilli(), 10)},
	}
	_, body, err := c.getAJAX(mooc1+"/mooc-ans/work/validate", params, page.Referer)
	if err != nil {
		return err
	}
	if looksLikeHTML(body) {
		return c.antiBotError(mooc1+"/mooc-ans/work/validate", body)
	}
	var payload struct {
		Status any    `json:"status"`
		Enc    string `json:"enc"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return fmt.Errorf("测验校验返回异常: %.200s", string(body))
	}
	switch int64Of(payload.Status) {
	case 1:
		return errors.New("账号异常，请重新登录")
	case 2:
		return errors.New("该测验需要验证码，暂不支持自动提交")
	case 3:
		if payload.Enc != "" {
			page.Fields["enc"] = payload.Enc
		}
		return nil
	default:
		return fmt.Errorf("测验校验失败（status=%v）", payload.Status)
	}
}
