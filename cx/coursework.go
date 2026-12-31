package cx

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Course-level assignments ("作业" tab) are not part of the chapter tree:
// stat2/work-stastics/stu-works reports chapterId=0 and no jobid, so
// progress/detail and therefore FetchWork can never open them. They are served
// by the phone work module instead:
//
//	GET  /mooc-ans/work/stu-work?courseId=&classId=&cpi=  -> list, links carry enc_task
//	GET  /mooc-ans/android/mtaskmsgspecial?taskrefId=...   -> 302 to task-work
//	GET  /mooc-ans/work/phone/task-work?...                -> intro page, jump() carries enc
//	GET  /mooc-ans/work/phone/doHomeWork?...&index=n       -> one question per page
//	POST /mooc-ans/work/phone/doNormalHomeWorkSubmit?tempSave=
//
// Answers are persisted per question with tempSave=true (that is exactly what
// the phone UI does when moving to the next question); the last POST with
// tempSave=false finalizes the assignment and returns the score.
// errCourseWorkUnsubmitted means the attempt exists but was never handed in.
var errCourseWorkUnsubmitted = errors.New("作业尚未提交")

const (
	courseWorkPageTTL  = 2 * time.Minute
	courseWorkTokenTTL = 5 * time.Minute

	// A single assignment is usually a handful of pages, but question banks can
	// legitimately run into the hundreds; refuse absurd counts instead of
	// hammering the server because a page was parsed wrong.
	maxCourseWorkQuestions = 500
)

// CourseWorkPage is a course-level assignment ready to be rendered and
// submitted. The token fields are server-side state and never reach the
// browser.
type CourseWorkPage struct {
	WrID          int64          `json:"wrId"`
	Title         string         `json:"title"`
	Status        string         `json:"status,omitempty"`
	QuestionCount int            `json:"questionCount"`
	FullScore     float64        `json:"fullScore"`
	Score         float64        `json:"score,omitempty"`
	Questions     []WorkQuestion `json:"questions"`
	ReadOnly      bool           `json:"readOnly"`
	FontURL       string         `json:"fontUrl,omitempty"`
	NeedsFont     bool           `json:"needsFont"`
	PresetCount   int            `json:"presetCount,omitempty"`

	answerID string
	enc      string
	encWork  string
	referer  string
	forms    []url.Values
}

var (
	courseWorkLinkRe  = regexp.MustCompile(`(?is)data\s*=\s*"([^"]*android/mtaskmsgspecial[^"]*)"`)
	courseWorkEncRe   = regexp.MustCompile(`(?i)phone/doHomeWork\?[^"'\s]*[?&]enc=([0-9a-f]{16,64})`)
	courseWorkCountRe = regexp.MustCompile(`共包含\s*(\d+)\s*道题`)
	courseWorkTitleRe = regexp.MustCompile(`(?is)<h3[^>]*>\s*(.*?)\s*</h3>`)
	courseTypeHeadRe  = regexp.MustCompile(`(?is)<h2[^>]*class="[^"]*titType[^"]*"[^>]*>(.*?)</h2>`)
	courseStemRe      = regexp.MustCompile(`(?is)<div[^>]*class="[^"]*\bans-cc\b[^"]*"[^>]*>(.*?)</div>`)
	courseFormRe      = regexp.MustCompile(`(?is)<form[^>]*id="submitTest"[^>]*>(.*?)</form>`)
	courseOptionRe    = regexp.MustCompile(`(?is)<span\b[^>]*\bdata="[^"]*"[^>]*>\s*[A-Z]?\s*</span>`)
	courseOptTextRe   = regexp.MustCompile(`(?is)<div[^>]*\bid="([A-Z])"[^>]*>(.*?)</div>`)
	courseTotalRe     = regexp.MustCompile(`(?is)<b[^>]*>\s*(\d+)\s*/\s*(\d+)\s*</b>`)
	courseReviewURLRe = regexp.MustCompile(`(?i)(?:/mooc-ans)?/work/phone/selectWorkQuestionYiPiYue\?[^"'\s<>]+`)
	courseReviewQRe   = regexp.MustCompile(`(?is)<div[^>]*\bid="questionBlock(\d+)"[^>]*>`)
	courseReviewMeta  = regexp.MustCompile(`(?is)\(([^，,()]*)[，,]\s*([0-9.]+)\s*分\)`)
	courseReviewStem  = regexp.MustCompile(`(?is)<div[^>]*class="[^"]*\bqtContent\b[^"]*"[^>]*>(.*?)</div>`)
	courseReviewOptD  = regexp.MustCompile(`(?is)<div[^>]*class="[^"]*\bqtDetail\b[^"]*"[^>]*>(.*?)</div>`)
	courseReviewOptP  = regexp.MustCompile(`(?is)<p[^>]*class="[^"]*\bqtDetail\b[^"]*"[^>]*>(.*?)</p>`)
	courseReviewRight = regexp.MustCompile(`(?is)class="[^"]*\brightAnswerContent\b[^"]*"[^>]*>(.*?)</span>`)
	courseReviewMine  = regexp.MustCompile(`(?is)class="[^"]*\bstuAnswerContent\b[^"]*"[^>]*>(.*?)</span>`)
	courseReviewAward = regexp.MustCompile(`(?is)得\s*<span[^>]*\bfont40\b[^>]*>\s*([0-9.]+)\s*</span>\s*分`)
	courseReviewScore = regexp.MustCompile(`(?is)<h2[^>]*class="[^"]*\bnumberH2\b[^"]*"[^>]*>.*?<span>\s*([0-9.]+)\s*</span>`)
	courseReviewTimes = regexp.MustCompile(`(?is)id="times"[^>]*value="([0-9]*)"`)
	courseReviewLabel = regexp.MustCompile(`^([A-Z])[.、．]\s*(.*)$`)
	courseReviewNum   = regexp.MustCompile(`(?is)<div[^>]*class="[^"]*stemDiv[^"]*"[^>]*>\s*(\d+)\.`)
	courseAnswerKeyRe = regexp.MustCompile(`^answers?(\d+)$`)
	courseHeadRe      = regexp.MustCompile(`^(\d+)\.\s*(\S+)$`)
)

// courseWorkBlocked maps the "cannot open" notices of the work module to an
// error. It is only applied to the task-work intro page: the question page
// itself carries "已提交/已完成" inside its JavaScript strings, so scanning it
// would reject every normal assignment.
var courseWorkBlocked = []string{
	"此作业已被老师删除", "作业已截止", "已过截止时间", "作业已过期",
	"未到开始时间", "还未开始", "没有权限",
}

// CourseWorks returns the assignment list of a course and marks the entries
// that the phone module can open.
func (c *Client) CourseWorks(courseID, clazzID, cpi int64) (map[string]any, error) {
	data, err := c.Works(courseID, clazzID, cpi)
	if err != nil {
		return nil, err
	}
	items, _ := data["items"].([]map[string]any)
	if len(items) == 0 {
		return data, nil
	}
	// The phone list is a convenience only: if it cannot be read (anti-bot or
	// layout change) the works list itself is still useful.
	links, terr := c.courseWorkLinks(courseID, clazzID, cpi)
	for _, item := range items {
		wr, _ := strconv.ParseInt(strOf(item["id"]), 10, 64)
		item["wrId"] = wr
		link := ""
		if terr == nil {
			link = links[wr]
		}
		item["openable"] = link != ""
		delete(item, "encTask")
		if link != "" {
			parsed, _ := url.Parse(link)
			if parsed != nil {
				item["encTask"] = parsed.Query().Get("enc_task")
			}
		}
	}
	return data, nil
}

// courseWorkLinks reads the phone work list and returns wrId -> entry URL
// (mtaskmsgspecial with its enc_task token).
func (c *Client) courseWorkLinks(courseID, clazzID, cpi int64) (map[int64]string, error) {
	key := fmt.Sprintf("course-work-tokens:%d:%d:%d", courseID, clazzID, cpi)
	return cacheDo(c.cache, key, courseWorkTokenTTL, func() (map[int64]string, error) {
		params := url.Values{
			"courseId": {i64(courseID)},
			"classId":  {i64(clazzID)},
			"cpi":      {i64(cpi)},
		}
		u := mooc1 + "/mooc-ans/work/stu-work"
		body, _, err := c.courseWorkGet(u+"?"+params.Encode(), c.coursePageURL(courseID, clazzID, cpi))
		if err != nil {
			return nil, err
		}
		out := map[int64]string{}
		for _, m := range courseWorkLinkRe.FindAllStringSubmatch(string(body), -1) {
			link := html.UnescapeString(m[1])
			if !strings.HasPrefix(link, mooc1+"/") {
				continue
			}
			parsed, perr := url.Parse(link)
			if perr != nil {
				continue
			}
			q := parsed.Query()
			wr, _ := strconv.ParseInt(q.Get("taskrefId"), 10, 64)
			if wr != 0 && q.Get("enc_task") != "" {
				out[wr] = link
			}
		}
		if len(out) == 0 {
			return nil, errors.New("手机作业列表中没有可打开的作业")
		}
		return out, nil
	})
}

// courseWorkLink returns the mtaskmsgspecial entry of one assignment.
func (c *Client) courseWorkLink(courseID, clazzID, cpi, wrID int64) (string, error) {
	links, err := c.courseWorkLinks(courseID, clazzID, cpi)
	if err != nil {
		return "", err
	}
	if link, ok := links[wrID]; ok {
		return link, nil
	}
	return "", errors.New("该作业不在手机作业列表中（可能已归档或链接已过期）")
}

// FetchCourseWork opens a course-level assignment and reads every question.
// The phone module renders one question per page, so this walks index=0..n-1.
func (c *Client) FetchCourseWork(courseID, clazzID, cpi int64, wrID int64) (*CourseWorkPage, error) {
	key := fmt.Sprintf("course-work:%d:%d:%d:%d", courseID, clazzID, cpi, wrID)
	return cacheDo(c.cache, key, courseWorkPageTTL, func() (*CourseWorkPage, error) {
		return c.fetchCourseWork(courseID, clazzID, cpi, wrID)
	})
}

func (c *Client) fetchCourseWork(courseID, clazzID, cpi int64, wrID int64) (*CourseWorkPage, error) {
	link, err := c.courseWorkLink(courseID, clazzID, cpi, wrID)
	if err != nil {
		return nil, err
	}
	intro, introURL, err := c.courseWorkGet(link, c.coursePageURL(courseID, clazzID, cpi))
	if err != nil {
		return nil, err
	}
	if notice := courseWorkNotice(string(intro)); notice != "" {
		return nil, fmt.Errorf("该作业当前不可作答（%s）", notice)
	}
	title := stripWorkText(workMeta(string(intro), courseWorkTitleRe))
	if title == "" {
		// The submitted intro page no longer shows the assignment name.
		title = c.courseWorkTitle(courseID, clazzID, cpi, wrID)
	}
	// A submitted assignment has no paper to answer any more: the intro page
	// switches to the report entry (status=4). Read the graded report instead.
	// An opened-but-unsubmitted attempt also carries the review entry (the look()
	// handler), so fall through to the answering flow when the report still
	// shows "未交" for its questions.
	enc := ""
	if m := courseWorkEncRe.FindStringSubmatch(string(intro)); len(m) > 1 {
		enc = m[1]
	}
	// The intro of an opened-but-unsubmitted attempt still carries the look()
	// report link next to the "继续答题" entry (doHomeWork enc). Only read the
	// report when there is no way to continue answering; otherwise the report
	// page just answers "无权限操作".
	if enc == "" {
		if reviewURL := html.UnescapeString(courseReviewURLRe.FindString(string(intro))); reviewURL != "" {
			if !strings.HasPrefix(reviewURL, "/mooc-ans/") {
				reviewURL = "/mooc-ans" + reviewURL
			}
			page, rerr := c.fetchCourseWorkReview(courseID, clazzID, cpi, wrID, title, mooc1+reviewURL, introURL)
			if rerr == nil {
				return page, nil
			}
			if !errors.Is(rerr, errCourseWorkUnsubmitted) {
				return nil, rerr
			}
		}
		return nil, errors.New("未找到作业入口参数（该作业可能已提交或已被关闭）")
	}
	count := 0
	if m := courseWorkCountRe.FindStringSubmatch(string(intro)); len(m) > 1 {
		count, _ = strconv.Atoi(m[1])
	}

	page := &CourseWorkPage{WrID: wrID, Title: title, enc: enc, referer: introURL}
	var firstBody []byte
	for index := 0; count == 0 || index < count; index++ {
		if index >= maxCourseWorkQuestions {
			return nil, fmt.Errorf("题目数量异常（%d），已中止", index+1)
		}
		body, pageURL, gerr := c.courseWorkQuestion(courseID, clazzID, cpi, wrID, page, index)
		if gerr != nil {
			return nil, gerr
		}
		if index == 0 {
			firstBody = body
		}
		form, qid, ok := parseCourseWorkQuestion(body)
		if !ok {
			if index == 0 {
				return nil, errors.New("该作业当前不可作答（未解析到答题表单，可能已提交或已截止）")
			}
			// A missing form on a later page means the module stopped paging.
			break
		}
		if index == 0 {
			page.answerID = form.Get("workRelationAnswerId")
			page.encWork = form.Get("encWork")
			if page.encWork == "" {
				page.encWork = form.Get("enc_work")
			}
			if v := form.Get("enc"); v != "" {
				page.enc = v
			}
			// Every question page must carry the attempt id: answers are only
			// accepted together with it.
			if page.answerID == "" {
				return nil, errors.New("该作业没有答题记录（可能已提交或已截止）")
			}
		}
		q, ok := parseCourseWorkQuestionBody(body, form, qid)
		if !ok {
			if index == 0 {
				return nil, errors.New("未解析到题目，可能作业页面结构已变化")
			}
			break
		}
		if count == 0 {
			if m := courseTotalRe.FindStringSubmatch(string(body)); len(m) > 2 {
				count, _ = strconv.Atoi(m[2])
				if count > maxCourseWorkQuestions {
					count = maxCourseWorkQuestions
				}
			}
		}
		if v, perr := strconv.ParseFloat(strings.TrimSpace(form.Get("score"+qid)), 64); perr == nil {
			page.FullScore += v
		}
		page.forms = append(page.forms, form)
		page.Questions = append(page.Questions, q)
		page.referer = pageURL
		if count == 0 || index+1 < count {
			// Question banks can run into hundreds of pages; pace them so the
			// burst does not trip the anti-scrape challenge before submission.
			time.Sleep(350 * time.Millisecond)
		}
	}
	if len(page.Questions) == 0 {
		return nil, errors.New("未解析到题目")
	}
	if count > 0 && len(page.Questions) != count {
		return nil, fmt.Errorf("只读取到 %d/%d 道题，已中止（稍后重试，避免提交不完整答案）",
			len(page.Questions), count)
	}
	if page.answerID == "" {
		return nil, errors.New("该作业没有答题记录（可能已提交或已截止）")
	}
	if page.FontURL = workFontURL(string(firstBody)); page.FontURL != "" {
		page.NeedsFont = true
		for i := range page.Questions {
			page.Questions[i].Obfuscated = true
		}
	}
	page.QuestionCount = len(page.Questions)
	return page, nil
}

// courseWorkQuestion requests one question page (index starts at 0).
func (c *Client) courseWorkQuestion(courseID, clazzID, cpi, wrID int64, page *CourseWorkPage, index int) ([]byte, string, error) {
	params := url.Values{
		"courseId":       {i64(courseID)},
		"classId":        {i64(clazzID)},
		"cpi":            {i64(cpi)},
		"workId":         {i64(wrID)},
		"knowledgeid":    {"0"},
		"enc":            {page.enc},
		"mooc":           {"1"},
		"msgId":          {"0"},
		"source":         {"0"},
		"index":          {strconv.Itoa(index)},
		"checkIntegrity": {"true"},
	}
	if page.answerID != "" {
		params.Set("workAnswerId", page.answerID)
	}
	u := mooc1 + "/mooc-ans/work/phone/doHomeWork?" + params.Encode()
	// The phone module pins the question number to the first request of a
	// server session (the jrose cookie), so every page is read in a throwaway
	// session. Otherwise index=1..n would all return the first question.
	session, err := c.courseWorkSession()
	if err != nil {
		return nil, "", err
	}
	body, finalURL, err := session.courseWorkGet(u, page.referer)
	if err != nil {
		return nil, "", err
	}
	return body, finalURL, nil
}

// SubmitCourseWork saves every answer with tempSave=true and finalizes the
// assignment with the last question. Passing an empty answer skips the field
// exactly like the phone UI leaves it blank.
func (c *Client) SubmitCourseWork(courseID, clazzID, cpi int64, wrID int64, answers map[string]string) (*WorkSubmitResult, error) {
	return c.submitCourseWork(courseID, clazzID, cpi, wrID, answers, true)
}

// submitCourseWork is SubmitCourseWork with a test hook: finalize=false saves
// every answer with tempSave=true but never submits the assignment.
func (c *Client) submitCourseWork(courseID, clazzID, cpi int64, wrID int64, answers map[string]string, finalize bool) (*WorkSubmitResult, error) {
	// Reuse a page that was just fetched by the UI (2-minute cache) instead of
	// walking every question page again right before posting the answers. Large
	// question banks would otherwise double the request burst and trip the
	// anti-scrape challenge before the first answer is saved.
	page, err := c.FetchCourseWork(courseID, clazzID, cpi, wrID)
	if err != nil {
		return nil, err
	}
	if page.ReadOnly || len(page.forms) == 0 {
		return nil, errors.New("该作业当前不可作答（已完成或已截止）")
	}
	if len(page.Questions) == 0 || len(page.Questions) != len(page.forms) {
		return nil, errors.New("未解析到题目，可能页面结构已变化")
	}
	u := mooc1 + "/mooc-ans/work/phone/doNormalHomeWorkSubmit"
	last := len(page.Questions) - 1
	var result *WorkSubmitResult
	for i, q := range page.Questions {
		form := cloneValues(page.forms[i])
		key := "answer" + q.ID
		if _, ok := form["answers"+q.ID]; ok {
			key = "answers" + q.ID
		}
		form.Set(key, normalizeWorkAnswer(q, answers[q.ID]))
		form.Set("workRelationAnswerId", page.answerID)
		lastNow := finalize && i == last
		form.Set("tempSave", strconv.FormatBool(!lastNow))
		params := url.Values{"tempSave": {strconv.FormatBool(!lastNow)}}
		session, serr := c.courseWorkSession()
		if serr != nil {
			return result, serr
		}
		_, body, perr := session.post(u, params, form, page.referer)
		if perr != nil {
			return result, perr
		}
		if looksLikeHTML(body) {
			return result, c.antiBotError(u, body)
		}
		var payload struct {
			Status    any    `json:"status"`
			Msg       string `json:"msg"`
			AnswerID  any    `json:"answerId"`
			StuStatus any    `json:"stuStatus"`
			URL       string `json:"url"`
			BackURL   string `json:"backUrl"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return result, fmt.Errorf("作业提交返回异常: %.200s", string(body))
		}
		if id := int64Of(payload.AnswerID); id != 0 {
			page.answerID = i64(id)
		}
		if !lastNow {
			if !boolOf(payload.Status) {
				msg := payload.Msg
				if msg == "" {
					msg = "答案保存失败"
				}
				return result, errors.New(msg)
			}
			// Large banks require hundreds of sequential POSTs; a short pause
			// keeps the request rate below the risk-control threshold.
			time.Sleep(400 * time.Millisecond)
			continue
		}
		stuStatus := int(int64Of(payload.StuStatus))
		result = &WorkSubmitResult{
			OK:        boolOf(payload.Status),
			StuStatus: stuStatus,
			Msg:       payload.Msg,
			URL:       payload.URL,
			BackURL:   payload.BackURL,
			Passed:    boolOf(payload.Status) && stuStatus != 5,
		}
		if !result.OK && result.Msg == "" {
			result.Msg = "提交失败"
		}
	}
	if result != nil && result.OK {
		c.invalidateCourseWork(courseID, clazzID)
		c.InvalidateCourse(courseID, clazzID)
	}
	c.invalidateCourseWork(courseID, clazzID)
	if finalize {
		return result, nil
	}
	return &WorkSubmitResult{OK: true, Msg: "已保存草稿（未提交）"}, nil
}

func (c *Client) invalidateCourseWork(courseID, clazzID int64) {
	if c.cache == nil {
		return
	}
	c.cache.invalidate(fmt.Sprintf("course-work:%d:%d:", courseID, clazzID))
	c.cache.invalidate(fmt.Sprintf("course-work-tokens:%d:%d:", courseID, clazzID))
}

// courseWorkTitle looks the assignment name up in the cached works list.
func (c *Client) courseWorkTitle(courseID, clazzID, cpi, wrID int64) string {
	data, err := c.Works(courseID, clazzID, cpi)
	if err != nil {
		return ""
	}
	items, _ := data["items"].([]map[string]any)
	for _, item := range items {
		if strOf(item["id"]) == i64(wrID) {
			return stripWorkText(strOf(item["title"]))
		}
	}
	return ""
}

// courseWorkReportUnsubmitted reports whether the 作业报告 page still lists
// questions as "未交", i.e. the attempt was opened but never handed in.
func courseWorkReportUnsubmitted(report string) bool {
	return strings.Contains(report, "未交")
}

// fetchCourseWorkReview loads a submitted assignment: the report page carries
// the attempt number and the total score, the detail page renders every
// question with the correct answer, the student's answer and the awarded score.
func (c *Client) fetchCourseWorkReview(courseID, clazzID, cpi, wrID int64, title, reviewURL, referer string) (*CourseWorkPage, error) {
	report, reportURL, err := c.courseWorkFreshGet(reviewURL, referer)
	if err != nil {
		return nil, err
	}
	// The report marks each question "未交" while the attempt is still open and
	// carries no total score. Treat that as not submitted: sending an empty
	// attempt to the caller as read-only "已完成" hides real pending work.
	if courseWorkReportUnsubmitted(string(report)) {
		return nil, errCourseWorkUnsubmitted
	}
	times := "0"
	if m := courseReviewTimes.FindStringSubmatch(string(report)); len(m) > 1 && m[1] != "" {
		times = m[1]
	}
	page := &CourseWorkPage{WrID: wrID, Title: title, ReadOnly: true, Status: "已完成"}
	if page.Title == "" {
		page.Title = "作业报告"
	}
	if m := courseReviewScore.FindStringSubmatch(string(report)); len(m) > 1 {
		page.Score, _ = strconv.ParseFloat(m[1], 64)
	}
	base, perr := url.Parse(reviewURL)
	if perr != nil {
		return nil, perr
	}
	q := base.Query()
	if q.Get("workAnswerId") == "" || q.Get("workId") == "" {
		return nil, errors.New("作业报告缺少答题记录参数")
	}
	detail := url.Values{
		"courseId":     {q.Get("courseId")},
		"classId":      {q.Get("classId")},
		"workAnswerId": {q.Get("workAnswerId")},
		"workId":       {q.Get("workId")},
		"mooc":         {""},
		"ut":           {"s"},
		"isReport":     {"false"},
		"times":        {times},
	}
	detailURL := mooc1 + "/mooc-ans/work/phone/selectWorkQuestionYiPiYue?" + detail.Encode()
	body, _, err := c.courseWorkFreshGet(detailURL, reportURL)
	if err != nil {
		return nil, err
	}
	page.Questions = parseCourseWorkReview(body)
	if len(page.Questions) == 0 {
		return nil, errors.New("作业已完成，但没有解析到题目详情")
	}
	page.QuestionCount = len(page.Questions)
	for _, item := range page.Questions {
		page.FullScore += item.FullScore
	}
	return page, nil
}

// courseWorkFreshGet performs a GET in a throwaway session, like the question
// pages: the phone module keys progress on the server session.
func (c *Client) courseWorkFreshGet(u, referer string) ([]byte, string, error) {
	session, err := c.courseWorkSession()
	if err != nil {
		return nil, "", err
	}
	return session.courseWorkGet(u, referer)
}

// parseCourseWorkReview parses the graded report page: one singleQuesId block
// per question with the stem, options, correct answer and the student's answer.
func parseCourseWorkReview(body []byte) []WorkQuestion {
	s := string(body)
	blocks := courseReviewQRe.FindAllStringSubmatchIndex(s, -1)
	var out []WorkQuestion
	for i, m := range blocks {
		start := m[0]
		end := len(s)
		if i+1 < len(blocks) {
			end = blocks[i+1][0]
		}
		block := s[start:end]
		q := WorkQuestion{ID: s[m[2]:m[3]], Type: -1}
		if a := workAttrs(block[:strings.Index(block, ">")+1]); a["qtype"] != "" {
			q.Type = atoiDefault(a["qtype"], -1)
		}
		if m2 := courseReviewMeta.FindStringSubmatch(block); len(m2) > 2 {
			q.TypeName = strings.TrimSpace(m2[1])
			q.FullScore, _ = strconv.ParseFloat(m2[2], 64)
		}
		if q.TypeName == "" {
			q.TypeName = workTypeName(q.Type)
		}
		if m2 := courseReviewStem.FindStringSubmatch(block); len(m2) > 1 {
			q.Title = stripWorkText(m2[1])
		}
		if q.Title == "" {
			continue
		}
		// Numbers appear as "7." right before the type label inside stemDiv.
		if m2 := courseReviewNum.FindStringSubmatch(block); len(m2) > 1 {
			q.Number, _ = strconv.Atoi(m2[1])
		}
		q.Options = parseCourseWorkReviewOptions(block)
		if m2 := courseReviewRight.FindStringSubmatch(block); len(m2) > 1 {
			q.CorrectAnswer = stripWorkText(m2[1])
		}
		if m2 := courseReviewMine.FindStringSubmatch(block); len(m2) > 1 {
			q.Answer = stripWorkText(m2[1])
		}
		if m2 := courseReviewAward.FindStringSubmatch(block); len(m2) > 1 {
			q.Score, _ = strconv.ParseFloat(m2[1], 64)
		}
		if q.Answer != "" && q.CorrectAnswer != "" {
			// Choice answers are letter sets (order-insensitive); judgement
			// answers are words (对/错) and must be compared as text.
			var ok bool
			if mine, right := normalizeLetters(q.Answer), normalizeLetters(q.CorrectAnswer); mine != "" || right != "" {
				ok = mine == right
			} else {
				ok = strings.TrimSpace(q.Answer) == strings.TrimSpace(q.CorrectAnswer)
			}
			q.Correct = &ok
		}
		out = append(out, q)
	}
	return out
}

func parseCourseWorkReviewOptions(block string) []WorkOption {
	var raws []string
	for _, m := range courseReviewOptD.FindAllStringSubmatch(block, -1) {
		raws = append(raws, m[1])
	}
	if len(raws) == 0 {
		for _, m := range courseReviewOptP.FindAllStringSubmatch(block, -1) {
			raws = append(raws, m[1])
		}
	}
	var out []WorkOption
	for _, raw := range raws {
		text := stripWorkText(raw)
		label, body := "", text
		if m := courseReviewLabel.FindStringSubmatch(text); len(m) > 2 {
			label, body = m[1], strings.TrimSpace(m[2])
		}
		out = append(out, WorkOption{Value: label, Label: label, Text: body})
	}
	return out
}

// normalizeLetters upper-cases a choice answer and keeps only A-Z, so "a c"
// and "CA" compare as "AC".
func normalizeLetters(s string) string {
	var out []rune
	for _, r := range strings.ToUpper(s) {
		if r >= 'A' && r <= 'Z' {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return string(out)
}

// courseWorkSession builds a throwaway client that shares the login cookies but
// starts a fresh server session. The phone work module stores the current
// question number in the server session (jrose cookie) and only honours the
// index parameter on the first request of a session, so each question page and
// each save must use its own session.
func (c *Client) courseWorkSession() (*Client, error) {
	header, err := c.ExportCookieHeader()
	if err != nil || header == "" {
		header = c.CookieHeader()
	}
	if header == "" {
		return nil, errors.New("当前会话没有可用的 Cookie")
	}
	var parts []string
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if name, _, ok := strings.Cut(part, "="); ok && strings.TrimSpace(name) == "jrose" {
			continue
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return nil, errors.New("当前会话没有可用的 Cookie")
	}
	session := New("", "")
	if err := session.SetCookieHeader(strings.Join(parts, "; ")); err != nil {
		return nil, err
	}
	c.mu.Lock()
	me := c.me
	c.mu.Unlock()
	session.AdoptSession(me)
	return session, nil
}

func (c *Client) coursePageURL(courseID, clazzID, cpi int64) string {
	return fmt.Sprintf("%s/mooc-ans/mycourse/studentcourse?courseId=%d&clazzid=%d&cpi=%d",
		mooc1, courseID, clazzID, cpi)
}

// courseWorkGet performs a plain HTML GET and rejects challenge pages.
func (c *Client) courseWorkGet(u, referer string) ([]byte, string, error) {
	resp, body, err := c.get(u, nil, referer)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode == 202 || isAntiBotPage(body) {
		return nil, "", c.antiBotError(u, body)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", newHTTPError(resp, u, body)
	}
	final := u
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL.String()
	}
	return body, final, nil
}

func courseWorkNotice(s string) string {
	for _, key := range courseWorkBlocked {
		if strings.Contains(s, key) {
			return key
		}
	}
	return ""
}

// parseCourseWorkQuestion splits one phone question page into its form and
// question id.
func parseCourseWorkQuestion(body []byte) (url.Values, string, bool) {
	m := courseFormRe.FindStringSubmatch(string(body))
	if len(m) < 2 {
		return nil, "", false
	}
	form := url.Values{}
	for _, tag := range workInputRe.FindAllString(m[1], -1) {
		a := workAttrs(tag)
		if a["name"] == "" {
			continue
		}
		if a["type"] != "" && !strings.EqualFold(a["type"], "hidden") {
			continue
		}
		form.Set(a["name"], a["value"])
	}
	qid := form.Get("questionId")
	if qid == "" {
		for name := range form {
			if mm := courseAnswerKeyRe.FindStringSubmatch(name); len(mm) > 1 {
				qid = mm[1]
				break
			}
		}
	}
	if qid == "" {
		return nil, "", false
	}
	return form, qid, true
}

// parseCourseWorkQuestionBody parses the visible question of a phone page.
func parseCourseWorkQuestionBody(body []byte, form url.Values, qid string) (WorkQuestion, bool) {
	s := string(body)
	block := s
	if m := courseFormRe.FindStringSubmatch(s); len(m) > 1 {
		block = m[1]
	}
	q := WorkQuestion{
		ID:   qid,
		Type: atoiDefault(form.Get("type"+qid), -1),
	}
	head := stripWorkText(workMeta(block, courseTypeHeadRe))
	if m := courseHeadRe.FindStringSubmatch(head); len(m) > 2 {
		q.Number, _ = strconv.Atoi(m[1])
		q.TypeName = m[2]
	} else if head != "" {
		q.TypeName = head
	}
	if q.TypeName == "" {
		q.TypeName = workTypeName(q.Type)
	}
	stem := ""
	if m := courseStemRe.FindStringSubmatch(block); len(m) > 1 {
		stem = stripWorkText(m[1])
	}
	q.Title = stem
	if q.Title == "" {
		return WorkQuestion{}, false
	}
	q.Options = parseCourseWorkOptions(block)
	// The phone module renders the saved draft: the chosen option carries the
	// "checked" class and an "已选择" aria-label suffix. Restore it so the
	// dialog reopens with the previous answers instead of an empty form.
	var picked []string
	for _, o := range q.Options {
		if o.Selected {
			picked = append(picked, o.Value)
		}
	}
	q.Answer = strings.Join(picked, "")
	return q, true
}

// parseCourseWorkOptions reads the three phone option layouts:
//
//	single  <span data="answer<qid>" class="choose check" orichoice="A">A</span> + <div id="A">
//	multi   <span data="<qid>" class="dxcheck" orichoice="A">A</span> + <div id="A">
//	judge   <span data="true" class="check fl" aria-label="A.对">A</span> + <p>对</p>
func parseCourseWorkOptions(block string) []WorkOption {
	textByLabel := map[string]string{}
	for _, m := range courseOptTextRe.FindAllStringSubmatch(block, -1) {
		textByLabel[m[1]] = stripWorkText(m[2])
	}
	var out []WorkOption
	for _, tag := range courseOptionRe.FindAllString(block, -1) {
		a := workAttrs(tag)
		data := a["data"]
		if data == "" {
			continue
		}
		label := a["orichoice"]
		text := ""
		if label != "" {
			text = textByLabel[label]
		}
		if label == "" {
			if i := strings.Index(a["aria-label"], "."); i >= 0 {
				label = strings.TrimSpace(a["aria-label"][:i])
				text = strings.TrimSpace(a["aria-label"][i+1:])
			}
		}
		if len(label) > 1 {
			label = label[:1]
		}
		value := data
		if a["orichoice"] != "" && label != "" {
			value = label
		}
		if text == "" && label == "" {
			continue
		}
		selected := strings.Contains(a["class"], "checked") || strings.Contains(a["aria-label"], "已选择")
		text = strings.TrimSuffix(strings.TrimSuffix(text, "已选择"), "已选")
		out = append(out, WorkOption{Value: value, Label: label, Text: strings.TrimSpace(text), Selected: selected})
	}
	return out
}
