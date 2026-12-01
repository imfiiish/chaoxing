package cx

// Course-list fallback.
//
// mooc1-api/mycourse/backclazzdata is the JSON endpoint the old course page
// uses. Chaoxing's anti-spider can block that endpoint for a single account
// while the rest of the site keeps working: it then answers 403 and redirects
// to antispiderShowMsg.ac with a 9020 "联系客服" message. The current course
// page (mooc2-ans/visit/interaction) uses a different endpoint, which is not
// affected by that lock and returns the same course ids as HTML.
//
// fetchCourses uses this fallback only when backclazzdata answers 403, so the
// normal fast path is unchanged.

import (
	stdhtml "html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const courseListURL = mooc2ans + "/mooc2-ans/visit/courselistdata"

// fetchCoursesFromWeb asks the mooc2 course page for the student's course list.
// The endpoint returns an HTML fragment; ids and names are read from the
// hidden inputs and the course card markup.
func (c *Client) fetchCoursesFromWeb() ([]Course, error) {
	form := url.Values{
		"courseType":         {"1"}, // 1 = 我学的课, 0 = 我教的课
		"courseFolderId":     {"0"},
		"query":              {""},
		"pageHeader":         {"-1"},
		"single":             {"0"},
		"superstarClass":     {"0"},
		"isFirefly":          {"0"},
		"courseLevelLabelId": {"0"},
		"fid":                {""},
		"from":               {""},
	}
	resp, body, err := c.post(courseListURL, nil, form,
		mooc2ans+"/mooc2-ans/visit/interaction")
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, newHTTPError(resp, courseListURL, body)
	}
	if looksLikeHTML(body) && isAntiBotPage(body) {
		return nil, c.antiBotError(courseListURL, body)
	}
	return parseWebCourseList(body), nil
}

var (
	webCourseBlockRe = regexp.MustCompile(`(?is)<div\s+class="course(?:\s[^"]*)?"`)
	webInputTagRe    = regexp.MustCompile(`(?is)<input\b[^>]*>`)
	webAttrValueRe   = regexp.MustCompile(`(?is)\bvalue="([^"]*)"`)
	webClassAttrRe   = regexp.MustCompile(`(?is)\bclass="([^"]*)"`)
	webImgSrcRe      = regexp.MustCompile(`(?is)<img\b[^>]*\bsrc="([^"]+)"`)
	webCourseNameRe  = regexp.MustCompile(`(?is)<span[^>]*class="[^"]*\bcourse-name\b[^"]*"[^>]*>(.*?)</span>`)
	webCourseTitleRe = regexp.MustCompile(`(?is)<span[^>]*class="[^"]*\bcourse-name\b[^"]*"[^>]*\btitle="([^"]*)"`)
	webTeacherRe     = regexp.MustCompile(`(?is)<p[^>]*class="[^"]*\bline2\b[^"]*"[^>]*\btitle="([^"]*)"`)
	webTeacherTextRe = regexp.MustCompile(`(?is)<p[^>]*class="[^"]*\bline2\b[^"]*"[^>]*>(.*?)</p>`)
	webDateRangeRe   = regexp.MustCompile(`开课时间\s*[：:]\s*([0-9./-]+)\s*[～~至-]+\s*([0-9./-]+)`)
	webCPILinkRe     = regexp.MustCompile(`(?:[?&]|&amp;)cpi=(\d+)`)
)

// parseWebCourseList extracts courses from the courselistdata HTML fragment.
// A course block is delimited by the next course card, which is enough because
// every field is looked up inside that slice.
func parseWebCourseList(body []byte) []Course {
	html := string(body)
	blocks := webCourseBlockRe.FindAllStringIndex(html, -1)
	out := make([]Course, 0, len(blocks))
	seen := map[[2]int64]bool{}
	for i, loc := range blocks {
		end := len(html)
		if i+1 < len(blocks) {
			end = blocks[i+1][0]
		}
		block := html[loc[0]:end]

		courseID := int64Of(webInputValue(block, "courseId"))
		clazzID := int64Of(webInputValue(block, "clazzId"))
		cpi := int64Of(webInputValue(block, "curPersonId"))
		if courseID == 0 || clazzID == 0 {
			continue
		}
		if cpi == 0 {
			if m := webCPILinkRe.FindStringSubmatch(block); len(m) > 1 {
				cpi = int64Of(m[1])
			}
		}
		key := [2]int64{courseID, clazzID}
		if seen[key] {
			continue
		}
		seen[key] = true

		name := htmlField(webCourseNameRe, block)
		if name == "" {
			name = htmlField(webCourseTitleRe, block)
		}
		if name == "" {
			name = "未命名课程"
		}
		teacher := htmlField(webTeacherRe, block)
		if teacher == "" {
			teacher = htmlField(webTeacherTextRe, block)
		}
		course := Course{
			Name:         name,
			CourseName:   name,
			CourseID:     courseID,
			ClazzID:      clazzID,
			Cpi:          cpi,
			Teacher:      teacher,
			StudentCount: nil,
			RoleType:     3, // student
		}
		if m := webImgSrcRe.FindStringSubmatch(block); len(m) > 1 {
			course.Image = decodeHTMLAttr(m[1])
		}
		if m := webDateRangeRe.FindStringSubmatch(block); len(m) > 2 {
			course.BeginDate = m[1]
			course.EndDate = m[2]
		}
		out = append(out, course)
	}
	return out
}

// webInputValue reads value="..." from the input whose class contains name.
func webInputValue(block, name string) string {
	for _, tag := range webInputTagRe.FindAllString(block, -1) {
		if !strings.Contains(tag, `class="`) {
			continue
		}
		m := webAttrValueRe.FindStringSubmatch(tag)
		if len(m) < 2 {
			continue
		}
		class := webClassAttrRe.FindStringSubmatch(tag)
		if len(class) < 2 {
			continue
		}
		for _, part := range strings.Fields(class[1]) {
			if part == name {
				return m[1]
			}
		}
	}
	return ""
}

func htmlField(re *regexp.Regexp, block string) string {
	m := re.FindStringSubmatch(block)
	if len(m) < 2 {
		return ""
	}
	return strings.Join(strings.Fields(decodeHTMLAttr(m[1])), " ")
}

func decodeHTMLAttr(s string) string {
	return stdhtml.UnescapeString(strings.TrimSpace(s))
}
