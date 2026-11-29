package cx

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// OverallScore is the data from the course's 综合成绩 page plus the rank and
// the optional work-weight / offline-weight popups.
type OverallScore struct {
	Weights       map[string]float64 `json:"weights"`
	MyPoints      map[string]float64 `json:"myPoints"`
	AveragePoints map[string]float64 `json:"averagePoints"`
	Rank          int                `json:"rank"`
	StudentCount  int                `json:"studentCount"`
	ShowRank      bool               `json:"showRank"`

	PopTitle     string           `json:"popTitle,omitempty"`
	WeightDetail []map[string]any `json:"weightDetail,omitempty"`
	WorkDetail   map[string]any   `json:"workDetail,omitempty"`
}

var overallPairRe = regexp.MustCompile(`"([A-Za-z0-9_]+)":\s*(?:'([^']*)'|([0-9.]+))`)

// OverallScore fetches /stat2/overall-score/stu-score and parses the table
// rows that the page renders inline (weights, my points, class average), then
// adds rank and the optional work/offline weight popups.
func (c *Client) OverallScore(courseID, clazzID, cpi int64) (*OverallScore, error) {
	key := fmt.Sprintf("dash:%d:%d:overall-score", courseID, clazzID)
	return cacheDo(c.cache, key, courseStatsTTL, func() (*OverallScore, error) {
		ctx, err := c.statContextCached(courseID, clazzID, cpi)
		if err != nil {
			return nil, err
		}
		pageURL := fmt.Sprintf("%s/overall-score/stu-score?courseid=%d&cpi=%d&clazzid=%d&ut=s&pEnc=%s",
			statAPI, courseID, cpi, clazzID, url.QueryEscape(ctx.PEnc))
		_, body, err := c.get(pageURL, nil, ctx.Page)
		if err != nil {
			return nil, err
		}
		html := string(body)
		out := &OverallScore{
			Weights:       map[string]float64{},
			MyPoints:      map[string]float64{},
			AveragePoints: map[string]float64{},
		}
		parseRow := func(kind string) map[string]float64 {
			re := regexp.MustCompile(`(?s)"username":\s*I18N\.` + regexp.QuoteMeta(kind) + `.*?\}`)
			block := re.FindString(html)
			vals := map[string]float64{}
			if block == "" {
				return vals
			}
			for _, m := range overallPairRe.FindAllStringSubmatch(block, -1) {
				key := m[1]
				if key == "username" {
					continue
				}
				raw := m[2]
				if raw == "" {
					raw = m[3]
				}
				raw = strings.TrimSuffix(strings.TrimSpace(raw), "%")
				if raw == "" || raw == "-" || raw == "*" {
					continue
				}
				if f, err := strconv.ParseFloat(raw, 64); err == nil {
					vals[key] = f
				}
			}
			return vals
		}
		out.Weights = parseRow("Weight")
		out.MyPoints = parseRow("MyPoint")
		out.AveragePoints = parseRow("AveragePoint")

		common := studyParams(ctx, courseID, clazzID, cpi)
		var rank struct {
			ShowRank     bool `json:"showRank"`
			Rank         int  `json:"rank"`
			StudentCount int  `json:"studentCount"`
		}
		if err := c.getJSONOnce(statAPI+"/mobile/study/rank", common, pageURL, &rank); err == nil {
			out.ShowRank = rank.ShowRank
			out.Rank = rank.Rank
			out.StudentCount = rank.StudentCount
		}

		workForm := url.Values{
			"courseid": {i64(courseID)},
			"clazzid":  {i64(clazzID)},
			"cpi":      {i64(cpi)},
			"ut":       {"s"},
		}
		var work map[string]any
		if err := c.postJSON(statAPI+"/overall-score/stu-work-score-detail", nil, workForm, pageURL, &work); err == nil {
			out.WorkDetail = work
		}

		detailForm := url.Values{
			"courseId":       {i64(courseID)},
			"classId":        {i64(clazzID)},
			"personId":       {i64(cpi)},
			"ut":             {"s"},
			"customWeightId": {"0"},
		}
		var detail struct {
			PopTitle string           `json:"popTitle"`
			Data     []map[string]any `json:"data"`
			Status   bool             `json:"status"`
		}
		if err := c.postJSON(statAPI+"/overall-score/score/detail", nil, detailForm, pageURL, &detail); err == nil {
			out.PopTitle = detail.PopTitle
			out.WeightDetail = detail.Data
		}
		return out, nil
	})
}
