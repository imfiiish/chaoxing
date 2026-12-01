package cx

import (
	"net/http"
	"net/url"
	"testing"
)

const webCourseListFixture = `
<div class="course-list" id="courseList">
  <div class="course clearfix  learnCourse stu_150650040" info="150650040_605267519" id="c_265479606">
    <div class="course-cover">
      <input type="hidden" class="clazzId" name="clazzId" value="150650040"/>
      <input type="hidden" class="courseId" name="courseId" value="265479606"/>
      <input type="hidden" class="curPersonId" value="605267519"/>
      <a href="https://mooc1.chaoxing.com/visit/stucoursemiddle?courseid=265479606&amp;clazzid=150650040&amp;cpi=605267519">
        <img src="http://p.ananas.chaoxing.com/star4/abc/240_130c.png">
      </a>
    </div>
    <div class="course-info">
      <span class="course-name overHidden2" title="高职语文">高职语文 &amp; 写作</span>
      <p class="line2 color3" title="陈波">陈波</p>
      <p>开课时间：2026-09-06～2027-01-16</p>
    </div>
  </div>
  <div class="course clearfix  learnCourse stu_152056239" info="152056239_605267519" id="c_266128626">
    <div class="course-cover">
      <input class="courseId" name="courseId" value="266128626"/>
      <input class="clazzId" name="clazzId" value="152056239"/>
      <a href="https://mooc1.chaoxing.com/visit/stucoursemiddle?courseid=266128626&amp;clazzid=152056239&amp;cpi=605267519">
        <img src="http://p.ananas.chaoxing.com/star4/def/240_130c.png">
      </a>
    </div>
    <div class="course-info">
      <span class="course-name overHidden2" title="大学英语">大学英语</span>
      <p class="line2 color3" title="李老师">李老师</p>
      <p>开课时间：2026-09-01～2027-01-10</p>
    </div>
  </div>
</div>
`

func TestParseWebCourseList(t *testing.T) {
	courses := parseWebCourseList([]byte(webCourseListFixture))
	if len(courses) != 2 {
		t.Fatalf("len = %d, want 2", len(courses))
	}
	first := courses[0]
	if first.CourseID != 265479606 || first.ClazzID != 150650040 || first.Cpi != 605267519 {
		t.Fatalf("ids = %d/%d/%d", first.CourseID, first.ClazzID, first.Cpi)
	}
	if first.Name != "高职语文 & 写作" || first.CourseName != first.Name {
		t.Fatalf("name = %q / %q", first.Name, first.CourseName)
	}
	if first.Teacher != "陈波" {
		t.Fatalf("teacher = %q", first.Teacher)
	}
	if first.Image != "http://p.ananas.chaoxing.com/star4/abc/240_130c.png" {
		t.Fatalf("image = %q", first.Image)
	}
	if first.BeginDate != "2026-09-06" || first.EndDate != "2027-01-16" {
		t.Fatalf("dates = %v / %v", first.BeginDate, first.EndDate)
	}
	if courses[1].Cpi != 605267519 {
		t.Fatalf("cpi fallback from link = %d", courses[1].Cpi)
	}
}

func TestParseWebCourseListEmpty(t *testing.T) {
	if courses := parseWebCourseList([]byte(`<div class="null-data">暂无课程</div>`)); len(courses) != 0 {
		t.Fatalf("len = %d, want 0", len(courses))
	}
}

func TestUpstreamReason(t *testing.T) {
	jsonBody := []byte(`{"error":"invalid_msg","error_description":"我们发现您的访问有异常，请联系客服解决！(9020-log)"}`)
	if got := upstreamReason(nil, jsonBody); got != "我们发现您的访问有异常，请联系客服解决！(9020-log)" {
		t.Fatalf("json reason = %q", got)
	}

	u := &url.URL{Path: "/antispiderShowMsg.ac", RawQuery: "msg=ZE6Z88Z91ZE4ZBBZACZE5Z8FZ91ZE7Z8EZB0ZE6Z82ZA8ZE7Z9AZ84ZE8ZAEZBFZE9Z97ZAEZE6Z9CZ89ZE5ZBCZ82ZE5ZB8ZB8ZEFZBCZ8CZE8ZAFZB7ZE8Z81Z94ZE7ZB3ZBBZE5ZAEZA2ZE6Z9CZ8DZE8ZA7ZA3ZE5Z86ZB3ZEFZBCZ81Z289020-logZ29"}
	resp := &http.Response{Request: &http.Request{URL: u}}
	if got := upstreamReason(resp, nil); got != "我们发现您的访问有异常，请联系客服解决！(9020-log)" {
		t.Fatalf("redirect reason = %q", got)
	}

	htmlBody := []byte(`<html><head><title>访问异常</title></head><body></body></html>`)
	if got := upstreamReason(nil, htmlBody); got != "访问异常" {
		t.Fatalf("html reason = %q", got)
	}
}
