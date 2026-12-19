package cx

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"sync"
	"time"
)

// mobileLearn hosts the sign-in / in-class activity APIs.
const mobileLearn = "https://mobilelearn.chaoxing.com"

// These endpoints are read-only dashboard data, so a few minutes of caching is
// safe and cuts the number of scrapes when the drawer is reopened.
const (
	courseStatsTTL = 3 * time.Minute
	courseSignTTL  = 2 * time.Minute
	courseActTTL   = 2 * time.Minute
	courseWorkTTL  = 2 * time.Minute
	statContextTTL = 5 * time.Minute
)

// StatContext caches the stat2 tokens and page referer of a course. The same
// page is needed by every progress / quiz / stats request.
func (c *Client) statContextCached(courseID, clazzID, cpi int64) (*StatContext, error) {
	key := fmt.Sprintf("stat-context:%d:%d:%d", courseID, clazzID, cpi)
	return cacheDo(c.cache, key, statContextTTL, func() (*StatContext, error) {
		return c.StatContext(courseID, clazzID, cpi)
	})
}

// InvalidateCourse drops dashboard caches touched by a course, e.g. after a
// quiz was submitted. Task-point caches are kept short-lived by themselves.
func (c *Client) InvalidateCourse(courseID, clazzID int64) {
	if c.cache == nil {
		return
	}
	c.cache.invalidate(fmt.Sprintf("dash:%d:%d:", courseID, clazzID))
	c.cache.invalidate(fmt.Sprintf("stat-context:%d:%d:", courseID, clazzID))
	c.cache.invalidate(fmt.Sprintf("task-summary:%d:%d", courseID, clazzID))
	c.cache.invalidate(fmt.Sprintf("course-enc:%d:%d", courseID, clazzID))
}

// InvalidateCourses forces the next course-list read to hit the API again.
func (c *Client) InvalidateCourses() {
	if c.cache == nil {
		return
	}
	c.cache.invalidate("courses")
	c.cache.invalidate("jobinfo:")
}

const (
	warmCourseLimit = 12
	warmCooldown    = 2 * time.Minute
)

// WarmCourseStats prefetches the overview stats of active courses in the
// background, mirroring chaoxing-dashboard's /api/overview prefetch. Opening a
// course drawer then hits the 3-minute cache instead of doing 15 requests.
// Concurrency is kept low (2 courses x 6 modules) to stay gentle.
func (c *Client) WarmCourseStats(courses []Course) {
	c.warmMu.Lock()
	if time.Since(c.lastWarm) < warmCooldown {
		c.warmMu.Unlock()
		return
	}
	c.lastWarm = time.Now()
	c.warmMu.Unlock()

	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	warmed := 0
	for _, course := range courses {
		if warmed >= warmCourseLimit {
			break
		}
		if course.State != 0 || course.CourseID == 0 || course.ClazzID == 0 || course.Cpi == 0 {
			continue
		}
		warmed++
		wg.Add(1)
		sem <- struct{}{}
		go func(course Course) {
			defer wg.Done()
			defer func() { <-sem }()
			_, _ = c.CourseStats(course.CourseID, course.ClazzID, course.Cpi)
		}(course)
	}
	wg.Wait()
}

func studyParams(ctx *StatContext, courseID, clazzID, cpi int64) url.Values {
	// study-data/* and chapter-exam/* expect the page's pEnc. Only the task
	// progress endpoints use jobEnc (see temp/04_StudyData.md vs 06_ProgressDetail.md).
	return url.Values{
		"clazzid":  {i64(clazzID)},
		"courseid": {i64(courseID)},
		"cpi":      {i64(cpi)},
		"ut":       {"s"},
		"pEnc":     {ctx.PEnc},
	}
}

func pick(m map[string]any, keys ...string) any {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s, isStr := v.(string); !isStr || s != "" {
				return v
			}
		}
	}
	return nil
}

func pickStr(m map[string]any, keys ...string) string { return strOf(pick(m, keys...)) }

func errorBox(err error) map[string]any { return map[string]any{"error": err.Error()} }

// CourseStats aggregates the stat2 "学习记录" modules like studyData.js
// init() does. The set of requested modules depends on the flags embedded in
// the study-data page (showScore / showSelfExam / showCxClass /
// haveLivePlaybackTime / isDigitalTextbook / v). Requests run in parallel
// (max 6 at a time) and a failed module is reported inline instead of failing
// the whole tab.
func (c *Client) CourseStats(courseID, clazzID, cpi int64) (map[string]any, error) {
	key := fmt.Sprintf("dash:%d:%d:stats", courseID, clazzID)
	return cacheDo(c.cache, key, courseStatsTTL, func() (map[string]any, error) {
		ctx, err := c.statContextCached(courseID, clazzID, cpi)
		if err != nil {
			return nil, err
		}
		common := studyParams(ctx, courseID, clazzID, cpi)
		// Modules without explicit ut:"s" in studyData.js inherit the page's
		// #enc-ut, which is empty on study-data/index.
		noUT := cloneValues(common)
		noUT.Set("ut", "")
		scoreParams := cloneValues(noUT)
		scoreParams.Set("fromData", strconv.FormatBool(ctx.ShowScore))

		type endpoint struct {
			key, path string
			params    url.Values
			post      bool
		}
		endpoints := []endpoint{
			{"job", "job", noUT, false},
			{"work", "work", noUT, false},
			{"test", "test", noUT, false},
			{"point", "point", common, true},
			{"groupTask", "groupTask", common, false},
			{"weekPv", "weekPv", noUT, false},
			{"videoTest", "videoTest", common, false},
			{"score", "score", scoreParams, false},
		}
		if ctx.HaveLivePlaybackTime {
			endpoints = append(endpoints, endpoint{"live", "live", common, true})
		}
		if ctx.ShowCxClass {
			endpoints = append(endpoints, endpoint{"cxclass", "cxclass", common, true})
		}
		if ctx.ShowSelfExam {
			endpoints = append(endpoints, endpoint{"selfExam", "self-exam", common, false})
		}
		if ctx.V == 3 {
			endpoints = append(endpoints,
				endpoint{"nearTask", "nearTask", noUT, false},
				endpoint{"behindTask", "behindTask", noUT, false},
				endpoint{"weekTask", "weekTask", noUT, false},
				endpoint{"importWeekTask", "importWeekTask", noUT, false},
			)
			if !ctx.IsDigitalTextbook {
				endpoints = append(endpoints, endpoint{"aiEvaluateStat", "ai-evaluate-stat", common, false})
			}
		}

		out := make(map[string]any, len(endpoints)+4)
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 6)
		for _, ep := range endpoints {
			wg.Add(1)
			go func(ep endpoint) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				var payload map[string]any
				var res any
				var err error
				if ep.post {
					err = c.postJSON(statAPI+"/study-data/"+ep.path, nil, ep.params, ctx.Page, &payload)
				} else {
					err = c.getJSONOnce(statAPI+"/study-data/"+ep.path, ep.params, ctx.Page, &payload)
				}
				if err != nil {
					res = errorBox(err)
				} else {
					res = payload
				}
				mu.Lock()
				out[ep.key] = res
				mu.Unlock()
			}(ep)
		}
		// 签到模块是 POST，和 JS 一样带 semesterName/mixtureType。
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			form := cloneValues(common)
			form.Set("semesterName", "")
			form.Set("mixtureType", ctx.MixtureType)
			var payload map[string]any
			var res any
			if err := c.postJSON(statAPI+"/study-data/sign", nil, form, ctx.Page, &payload); err != nil {
				res = errorBox(err)
			} else {
				res = payload
			}
			mu.Lock()
			out["sign"] = res
			mu.Unlock()
		}()
		wg.Wait()

		// studyTaskRemind 是网页在 work/test/videoTest/groupTask 返回后追加的
		// POST，只在 v==3 时发送；失败不影响概览。
		if ctx.V == 3 {
			form := cloneValues(noUT)
			form.Set("finishData", buildFinishData(out, ctx))
			_, _, _ = c.post(statAPI+"/study-data/studyTaskRemind", nil, form, ctx.Page)
		}
		// 综合成绩页：权重、我的分、班级平均分、排名、作业加权/线下成绩说明。
		if overall, serr := c.OverallScore(courseID, clazzID, cpi); serr == nil {
			out["overallScore"] = overall
		} else {
			out["overallScore"] = errorBox(serr)
		}
		return out, nil
	})
}

// buildFinishData mirrors the finishData object passed to studyTaskRemind in
// studyData.js (including the original "testFinshNum" typo).
func buildFinishData(out map[string]any, ctx *StatContext) string {
	data := func(key string) map[string]any {
		box, _ := out[key].(map[string]any)
		if box == nil {
			return nil
		}
		d, _ := box["data"].(map[string]any)
		return d
	}
	work := data("work")
	test := data("test")
	videoTest := data("videoTest")
	group := data("groupTask")
	m := map[string]any{
		"workFinishNum":       int64Of(work["finishCount"]),
		"workPublishNum":      int64Of(work["receivedNum"]),
		"testFinshNum":        int64Of(test["testNum"]),
		"testPublishNum":      int64Of(test["receivedNum"]),
		"videoTestFinshNum":   int64Of(videoTest["finishCount"]),
		"videoTestPublishNum": int64Of(videoTest["count"]),
		"taskFinishNum":       int64Of(group["taskNum"]),
		"taskPublishNum":      int64Of(group["publishTaskNum"]),
		"examFinishNum":       ctx.ExamFinishNum,
		"examPublishNum":      ctx.ExamPublishNum,
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// ChapterExams lists chapter quizzes with their score/status.
func (c *Client) ChapterExams(courseID, clazzID, cpi int64) (map[string]any, error) {
	key := fmt.Sprintf("dash:%d:%d:chapter-exams", courseID, clazzID)
	return cacheDo(c.cache, key, courseSignTTL, func() (map[string]any, error) {
		ctx, err := c.statContextCached(courseID, clazzID, cpi)
		if err != nil {
			return nil, err
		}
		common := studyParams(ctx, courseID, clazzID, cpi)
		referer := fmt.Sprintf("%s/chapter-exam/s/index?courseid=%d&clazzid=%d&cpi=%d&ut=s&pEnc=%s",
			statAPI, courseID, clazzID, cpi, url.QueryEscape(ctx.PEnc))
		var results []map[string]any
		totalPage := 1
		for page := 1; page <= totalPage && page <= maxProgressPages; page++ {
			params := cloneValues(common)
			params.Set("page", strconv.Itoa(page))
			params.Set("pageSize", "16")
			params.Set("status", "0")
			var payload struct {
				Data struct {
					Results  []map[string]any `json:"results"`
					PageInfo struct {
						TotalPage int `json:"totalPage"`
					} `json:"pageInfo"`
				} `json:"data"`
			}
			if err := c.getJSONOnce(statAPI+"/chapter-exam/s/tests/data", params, referer, &payload); err != nil {
				return nil, err
			}
			results = append(results, payload.Data.Results...)
			totalPage = payload.Data.PageInfo.TotalPage
			if totalPage < 1 {
				totalPage = 1
			}
			if page < totalPage {
				time.Sleep(200 * time.Millisecond)
			}
		}
		items := make([]map[string]any, 0, len(results))
		for _, row := range results {
			if _, ok := row["workId"]; !ok {
				continue
			}
			items = append(items, map[string]any{
				"title":            pick(row, "title", "name"),
				"chapterName":      pick(row, "chapterName"),
				"score":            pick(row, "actualScore"),
				"scoreStr":         pick(row, "scoreStr"),
				"statusStr":        pick(row, "statusStr"),
				"status":           pick(row, "status"),
				"fullScore":        pick(row, "fullScore"),
				"reviewUserName":   pick(row, "reviewUserName", "markPerson"),
				"questionNum":      pick(row, "questionNum"),
				"redoHighestScore": pick(row, "redoHighestScore"),
				"redoUnSubmit":     pick(row, "redoUnSubmit"),
				"workAnswerId":     pick(row, "workAnswerId"),
				"chapterId":        pick(row, "chapterId"),
				"workId":           pick(row, "workId"),
			})
		}
		// results also carries one group header row per chapter; only rows
		// with workId are real quizzes. Report the filtered count, not the raw
		// row count, so the UI total matches the list.
		return map[string]any{"items": items, "total": len(items)}, nil
	})
}

// Works lists the course assignments. The real page requests 16 rows at a
// time and walks totalPage; pageSize=50 in one shot would silently drop
// everything after the first 50 assignments.
func (c *Client) Works(courseID, clazzID, cpi int64) (map[string]any, error) {
	key := fmt.Sprintf("dash:%d:%d:works", courseID, clazzID)
	return cacheDo(c.cache, key, courseWorkTTL, func() (map[string]any, error) {
		params := url.Values{
			"pageSize": {"16"},
			"courseid": {i64(courseID)},
			"clazzid":  {i64(clazzID)},
			"cpi":      {i64(cpi)},
			"personId": {i64(cpi)},
			"ut":       {"s"},
		}
		var all []map[string]any
		totalPage := 1
		var total any
		for page := 1; page <= totalPage && page <= maxProgressPages; page++ {
			params.Set("page", strconv.Itoa(page))
			var payload struct {
				Total     any              `json:"total"`
				Data      []map[string]any `json:"data"`
				TotalPage int              `json:"totalPage"`
			}
			if err := c.getJSONOnce(statAPI+"/work-stastics/stu-works", params,
				fmt.Sprintf("%s/work-stastics/stu-index?courseid=%d&clazzid=%d&cpi=%d&ut=s", stat, courseID, clazzID, cpi), &payload); err != nil {
				return nil, err
			}
			all = append(all, payload.Data...)
			if payload.Total != nil {
				total = payload.Total
			}
			totalPage = payload.TotalPage
			if totalPage < 1 {
				totalPage = 1
			}
			if page < totalPage {
				time.Sleep(200 * time.Millisecond)
			}
		}
		items := make([]map[string]any, 0, len(all))
		for _, w := range all {
			items = append(items, map[string]any{
				"id":          pick(w, "wrId", "workRelationAnswerId"),
				"title":       pick(w, "title"),
				"statusStr":   pick(w, "statusStr"),
				"status":      pick(w, "status"),
				"startTime":   pick(w, "startTime"),
				"endTime":     pick(w, "endTime"),
				"endTimeLong": pick(w, "endTimeLong"),
				"submitTime":  pick(w, "submitTime"),
				"totalScore":  pick(w, "totalScore"),
				"questionNum": pick(w, "questionNum"),
				"markPerson":  pick(w, "markPerson"),
				"selfScore":   pick(w, "selfScore", "score"),
				"workId":      pick(w, "workId"),
			})
		}
		if total == nil {
			total = len(items)
		}
		return map[string]any{"total": total, "items": items}, nil
	})
}

// Exams lists the course exams with the same 16-row pagination as the web page.
func (c *Client) Exams(courseID, clazzID, cpi int64) (map[string]any, error) {
	key := fmt.Sprintf("dash:%d:%d:exams", courseID, clazzID)
	return cacheDo(c.cache, key, courseWorkTTL, func() (map[string]any, error) {
		params := url.Values{
			"pageSize": {"16"},
			"courseid": {i64(courseID)},
			"clazzid":  {i64(clazzID)},
			"cpi":      {i64(cpi)},
			"personId": {i64(cpi)},
			"ut":       {"s"},
		}
		var all []map[string]any
		totalPage := 1
		var total any
		for page := 1; page <= totalPage && page <= maxProgressPages; page++ {
			params.Set("page", strconv.Itoa(page))
			var payload struct {
				Total     any              `json:"total"`
				Data      []map[string]any `json:"data"`
				TotalPage int              `json:"totalPage"`
			}
			if err := c.getJSONOnce(statAPI+"/exam-stastics/stu-exams", params,
				fmt.Sprintf("%s/exam-stastics/stu-index?courseid=%d&clazzid=%d&cpi=%d&ut=s", stat, courseID, clazzID, cpi), &payload); err != nil {
				return nil, err
			}
			all = append(all, payload.Data...)
			if payload.Total != nil {
				total = payload.Total
			}
			totalPage = payload.TotalPage
			if totalPage < 1 {
				totalPage = 1
			}
			if page < totalPage {
				time.Sleep(200 * time.Millisecond)
			}
		}
		items := make([]map[string]any, 0, len(all))
		for _, e := range all {
			items = append(items, map[string]any{
				"id":          pick(e, "examId", "wrId", "id"),
				"wrId":        pick(e, "wrId", "examRelationId"),
				"title":       pick(e, "title", "name"),
				"statusStr":   pick(e, "statusStr"),
				"status":      pick(e, "status"),
				"startTime":   pick(e, "startTime"),
				"endTime":     pick(e, "endTime"),
				"endTimeLong": pick(e, "endTimeLong"),
				"submitTime":  pick(e, "submitTime"),
				"totalScore":  pick(e, "totalScore", "score"),
				"score":       pick(e, "getScore", "examScore"),
				"questionNum": pick(e, "questionNum"),
				"markPerson":  pick(e, "markPerson"),
			})
		}
		if total == nil {
			total = len(items)
		}
		return map[string]any{"total": total, "items": items}, nil
	})
}

var signStatusText = map[int64]string{
	0: "缺勤(未参与)", 1: "已签到", 2: "教师代签", 4: "请假", 5: "缺勤",
	7: "病假", 8: "事假", 9: "迟到", 10: "早退", 11: "签到已过期", 12: "公假",
}

// Signs returns the attendance summary plus every sign-in record.
func (c *Client) Signs(courseID, clazzID, cpi int64) (map[string]any, error) {
	key := fmt.Sprintf("dash:%d:%d:signs", courseID, clazzID)
	return cacheDo(c.cache, key, courseSignTTL, func() (map[string]any, error) {
		me, err := c.Me()
		if err != nil {
			return nil, err
		}
		referer := fmt.Sprintf("%s/page/sign/signStatisticsDetail?courseId=%d&classId=%d&cpi=%d",
			mobileLearn, courseID, clazzID, cpi)
		base := url.Values{
			"classId":  {i64(clazzID)},
			"courseId": {i64(courseID)},
			"puid":     {me.UID},
			"duid":     {""},
			"denc":     {""},
		}
		statParams := cloneValues(base)
		actParams := cloneValues(base)
		actParams.Set("pageSize", "9999")
		var stat struct {
			Data map[string]any `json:"data"`
		}
		if err := c.getJSONOnce(mobileLearn+"/v2/apis/signStat/getUserStat2", statParams, referer, &stat); err != nil {
			return nil, err
		}
		var act struct {
			Data struct {
				List  []map[string]any `json:"list"`
				Total any              `json:"total"`
			} `json:"data"`
		}
		if err := c.getJSONOnce(mobileLearn+"/v2/apis/signStat/getActiveList", actParams, referer, &act); err != nil {
			return nil, err
		}
		activities := make([]map[string]any, 0, len(act.Data.List))
		for _, item := range act.Data.List {
			status := int64Of(item["userStatus"])
			statusStr, ok := signStatusText[status]
			if !ok {
				if item["userStatus"] == nil {
					statusStr = "未参与"
				} else {
					statusStr = "未知"
				}
			}
			activities = append(activities, map[string]any{
				"activeId":   pick(item, "activeid"),
				"name":       pick(item, "name"),
				"startTime":  pick(item, "starttime"),
				"submitTime": pick(item, "submittime"),
				"teacher":    pick(item, "creatorName"),
				"status":     item["userStatus"],
				"statusStr":  statusStr,
				"activeType": pick(item, "activeType"),
			})
		}
		return map[string]any{
			"summary":    stat.Data,
			"total":      act.Data.Total,
			"activities": activities,
		}, nil
	})
}

var activityTypeText = map[int64]string{
	0: "签到", 1: "签到", 2: "签到", 3: "抢答", 4: "抢答", 5: "分组任务",
	6: "投票", 7: "问卷", 8: "评分", 9: "讨论", 10: "评分", 11: "测验",
	14: "评分", 20: "讨论", 21: "抢答", 23: "章节测验", 35: "实践作业",
	36: "实践作业", 42: "随堂练习", 43: "作业", 44: "投票", 45: "问卷",
}

// Activities returns in-class activities (check-ins, questionnaires, group
// tasks, practice tasks, ...).
func (c *Client) Activities(courseID, clazzID, cpi int64) (map[string]any, error) {
	key := fmt.Sprintf("dash:%d:%d:activities", courseID, clazzID)
	return cacheDo(c.cache, key, courseActTTL, func() (map[string]any, error) {
		me, err := c.Me()
		if err != nil {
			return nil, err
		}
		referer := fmt.Sprintf("%s/page/active/stuActiveList?courseId=%d&classId=%d&cpi=%d",
			mobileLearn, courseID, clazzID, cpi)
		params := url.Values{
			"fid":                  {me.FID},
			"courseId":             {i64(courseID)},
			"classId":              {i64(clazzID)},
			"showNotStartedActive": {"1"},
		}
		var payload struct {
			Data struct {
				ActiveList []map[string]any `json:"activeList"`
			} `json:"data"`
		}
		if err := c.getJSONOnce(mobileLearn+"/v2/apis/active/student/activelist", params, referer, &payload); err != nil {
			return nil, err
		}
		items := make([]map[string]any, 0, len(payload.Data.ActiveList))
		for _, a := range payload.Data.ActiveList {
			typ := int64Of(a["type"])
			typeName, ok := activityTypeText[typ]
			if !ok {
				typeName = "活动" + strconv.FormatInt(typ, 10)
			}
			status := int64Of(a["status"])
			statusStr := "未开始"
			switch status {
			case 1:
				statusStr = "进行中"
			case 2:
				statusStr = "已结束"
			}
			name := pickStr(a, "nameOne", "nameTwo", "nameFour")
			if name == "" {
				name = "活动"
			}
			items = append(items, map[string]any{
				"id":         a["id"],
				"type":       a["type"],
				"typeName":   typeName,
				"name":       name,
				"startTime":  pick(a, "startTime"),
				"endTime":    pick(a, "endTime"),
				"status":     a["status"],
				"statusStr":  statusStr,
				"logo":       pick(a, "logo"),
				"attendNum":  pick(a, "attendNum"),
				"releaseNum": pick(a, "releaseNum"),
				"userStatus": pick(a, "userStatus"),
			})
		}
		sort.SliceStable(items, func(i, j int) bool {
			return int64Of(items[i]["startTime"]) > int64Of(items[j]["startTime"])
		})

		// 页面在 activelist 成功后还会请求 active/getData，把返回的
		// activeList3（任务引擎的学习任务）展示在“进行中”下面。
		var extra struct {
			Data []map[string]any `json:"data"`
		}
		extraParams := url.Values{
			"DB_STRATEGY": {"DEFAULT"},
			"courseId":    {i64(courseID)},
			"classId":     {i64(clazzID)},
		}
		groupTasks := []map[string]any{}
		if err := c.getJSONOnce(mobileLearn+"/v2/apis/active/getData", extraParams, referer, &extra); err == nil {
			for _, g := range extra.Data {
				groupTasks = append(groupTasks, g)
				items = append(items, map[string]any{
					"id":                    g["id"],
					"type":                  "task",
					"typeName":              "任务",
					"name":                  pick(g, "name"),
					"startTime":             nil,
					"endTime":               nil,
					"status":                1,
					"statusStr":             "进行中",
					"logo":                  pick(g, "cover"),
					"attendNum":             nil,
					"releaseNum":            nil,
					"userStatus":            nil,
					"planCount":             pick(g, "planCount"),
					"planFinishCount":       pick(g, "planFinishCount"),
					"taskStudyProgress":     pick(g, "taskStudyProgress"),
					"userTaskQualifyStatus": pick(g, "userTaskQualifyStatus"),
				})
			}
		}
		return map[string]any{"items": items, "total": len(items), "groupTasks": groupTasks}, nil
	})
}

// CourseDetail returns the course base information from the (cached) course
// list. It is used to fill the drawer header without another request.
func (c *Client) CourseDetail(courseID, clazzID int64) (Course, bool) {
	courses, err := c.Courses()
	if err != nil {
		return Course{}, false
	}
	for _, course := range courses {
		if course.CourseID == courseID && course.ClazzID == clazzID {
			return course, true
		}
	}
	return Course{}, false
}
