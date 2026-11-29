package cx

import (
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
	courseTodoTTL  = 4 * time.Minute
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

// CourseStats aggregates the stat2 "学习记录" modules shown on the overview
// tab. Requests run in parallel (max 6 at a time) and a failed module is
// reported inline instead of failing the whole tab.
func (c *Client) CourseStats(courseID, clazzID, cpi int64) (map[string]any, error) {
	key := fmt.Sprintf("dash:%d:%d:stats", courseID, clazzID)
	return cacheDo(c.cache, key, courseStatsTTL, func() (map[string]any, error) {
		ctx, err := c.statContextCached(courseID, clazzID, cpi)
		if err != nil {
			return nil, err
		}
		common := studyParams(ctx, courseID, clazzID, cpi)
		// Only the modules the overview actually renders. The Python dashboard
		// (and our first version) also fetched self-exam/score/ai-evaluate-stat/
		// cxclass, which the UI never uses.
		endpoints := []struct{ key, path string }{
			{"job", "job"},
			{"work", "work"},
			{"test", "test"},
			{"point", "point"},
			{"groupTask", "groupTask"},
			{"live", "live"},
			{"weekPv", "weekPv"},
		}
		out := make(map[string]any, len(endpoints)+4)
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 6)
		for _, ep := range endpoints {
			wg.Add(1)
			go func(ep struct{ key, path string }) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				var payload map[string]any
				var res any
				if err := c.getJSONOnce(statAPI+"/study-data/"+ep.path, common, ctx.Page, &payload); err != nil {
					res = errorBox(err)
				} else {
					res = payload
				}
				mu.Lock()
				out[ep.key] = res
				mu.Unlock()
			}(ep)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			form := cloneValues(common)
			form.Set("semesterName", "")
			form.Set("mixtureType", "")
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

		behind, near, terr := c.courseTodoBuckets(courseID, clazzID, cpi, ctx)
		if terr != nil {
			out["behindTask"] = errorBox(terr)
			out["nearTask"] = errorBox(terr)
		} else {
			out["behindTask"] = map[string]any{"data": behind}
			out["nearTask"] = map[string]any{"data": near}
		}
		return out, nil
	})
}

func (c *Client) courseTodoBuckets(courseID, clazzID, cpi int64, ctx *StatContext) (behind, near []map[string]any, err error) {
	type buckets struct {
		behind []map[string]any
		near   []map[string]any
	}
	key := fmt.Sprintf("dash:%d:%d:todos", courseID, clazzID)
	out, err := cacheDo(c.cache, key, courseTodoTTL, func() (buckets, error) {
		common := studyParams(ctx, courseID, clazzID, cpi)
		fetch := func(name string) ([]map[string]any, error) {
			var payload struct {
				Data []map[string]any `json:"data"`
			}
			if err := c.getJSONOnce(statAPI+"/study-data/"+name, common, ctx.Page, &payload); err != nil {
				return nil, err
			}
			return payload.Data, nil
		}
		var b buckets
		// A failing bucket should not hide the other one.
		b.behind, _ = fetch("behindTask")
		b.near, _ = fetch("nearTask")
		return b, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return out.behind, out.near, nil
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
		var results []map[string]any
		totalPage := 1
		for page := 1; page <= totalPage && page <= 20; page++ {
			params := cloneValues(common)
			params.Set("page", strconv.Itoa(page))
			params.Set("pageSize", "16")
			params.Set("status", "")
			var payload struct {
				Data struct {
					Results  []map[string]any `json:"results"`
					PageInfo struct {
						TotalPage int `json:"totalPage"`
					} `json:"pageInfo"`
				} `json:"data"`
			}
			if err := c.getJSONOnce(statAPI+"/chapter-exam/s/tests/data", params, ctx.Page, &payload); err != nil {
				return nil, err
			}
			results = append(results, payload.Data.Results...)
			totalPage = payload.Data.PageInfo.TotalPage
			if totalPage < 1 {
				totalPage = 1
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
				"redoHighestScore": pick(row, "redoHighestScore"),
				"chapterId":        pick(row, "chapterId"),
				"workId":           pick(row, "workId"),
			})
		}
		return map[string]any{"items": items, "total": len(results)}, nil
	})
}

// Works lists the course assignments.
func (c *Client) Works(courseID, clazzID, cpi int64) (map[string]any, error) {
	key := fmt.Sprintf("dash:%d:%d:works", courseID, clazzID)
	return cacheDo(c.cache, key, courseWorkTTL, func() (map[string]any, error) {
		params := url.Values{
			"page":     {"1"},
			"pageSize": {"50"},
			"courseid": {i64(courseID)},
			"clazzid":  {i64(clazzID)},
			"cpi":      {i64(cpi)},
			"personId": {i64(cpi)},
			"ut":       {"s"},
		}
		var payload struct {
			Total any              `json:"total"`
			Data  []map[string]any `json:"data"`
		}
		if err := c.getJSONOnce(statAPI+"/work-stastics/stu-works", params,
			stat+"/work-stastics/stu-index", &payload); err != nil {
			return nil, err
		}
		items := make([]map[string]any, 0, len(payload.Data))
		for _, w := range payload.Data {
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
		total := payload.Total
		if total == nil {
			total = len(items)
		}
		return map[string]any{"total": total, "items": items}, nil
	})
}

// Exams lists the course exams.
func (c *Client) Exams(courseID, clazzID, cpi int64) (map[string]any, error) {
	key := fmt.Sprintf("dash:%d:%d:exams", courseID, clazzID)
	return cacheDo(c.cache, key, courseWorkTTL, func() (map[string]any, error) {
		params := url.Values{
			"page":     {"1"},
			"pageSize": {"50"},
			"courseid": {i64(courseID)},
			"clazzid":  {i64(clazzID)},
			"cpi":      {i64(cpi)},
			"personId": {i64(cpi)},
			"ut":       {"s"},
		}
		var payload struct {
			Total any              `json:"total"`
			Data  []map[string]any `json:"data"`
		}
		if err := c.getJSONOnce(statAPI+"/exam-stastics/stu-exams", params,
			stat+"/exam-stastics/stu-index", &payload); err != nil {
			return nil, err
		}
		items := make([]map[string]any, 0, len(payload.Data))
		for _, e := range payload.Data {
			items = append(items, map[string]any{
				"id":          pick(e, "examId", "id"),
				"title":       pick(e, "title", "name"),
				"statusStr":   pick(e, "statusStr"),
				"status":      pick(e, "status"),
				"startTime":   pick(e, "startTime"),
				"endTime":     pick(e, "endTime"),
				"endTimeLong": pick(e, "endTimeLong"),
				"submitTime":  pick(e, "submitTime"),
				"totalScore":  pick(e, "totalScore", "score"),
				"score":       pick(e, "getScore", "examScore"),
			})
		}
		total := payload.Total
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
		referer := mobileLearn + "/page/sign/signStatisticsDetail"
		params := url.Values{
			"classId":  {i64(clazzID)},
			"courseId": {i64(courseID)},
			"puid":     {me.UID},
			"pageSize": {"9999"},
		}
		var stat struct {
			Data map[string]any `json:"data"`
		}
		if err := c.getJSONOnce(mobileLearn+"/v2/apis/signStat/getUserStat2", params, referer, &stat); err != nil {
			return nil, err
		}
		var act struct {
			Data struct {
				List  []map[string]any `json:"list"`
				Total any              `json:"total"`
			} `json:"data"`
		}
		if err := c.getJSONOnce(mobileLearn+"/v2/apis/signStat/getActiveList", params, referer, &act); err != nil {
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
		return map[string]any{"items": items, "total": len(items)}, nil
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
