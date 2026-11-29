package cx

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestNormalizeDocumentAttachment(t *testing.T) {
	raw := map[string]any{
		"type":      "document",
		"jobid":     "1726388733664811",
		"jtoken":    "fb03f2c681658d0d4faafb8a4754d949",
		"enc":       "3c005f183106512e3d2e54776152a2d0",
		"otherInfo": "nodeId_1110722621-cpi_499714365",
		"property": map[string]any{
			"name":     "2.1 压花艺术的定义及特点.pptx",
			"objectid": "d2294020746f9ceeadd9c697ea672862",
			"pagenum":  "11",
			"module":   "insertdoc",
		},
	}
	att := normalizeAttachment(raw, 2)
	if att.Type != "document" {
		t.Fatalf("type = %q", att.Type)
	}
	if att.JobID != "1726388733664811" {
		t.Fatalf("jobid = %q", att.JobID)
	}
	if att.JToken != "fb03f2c681658d0d4faafb8a4754d949" {
		t.Fatalf("jtoken = %q", att.JToken)
	}
	if att.Enc != "3c005f183106512e3d2e54776152a2d0" {
		t.Fatalf("enc = %q", att.Enc)
	}
	if att.ObjectID != "d2294020746f9ceeadd9c697ea672862" {
		t.Fatalf("objectid = %q", att.ObjectID)
	}
	if att.PageNum != 11 {
		t.Fatalf("pagenum = %d", att.PageNum)
	}
	if att.Name != "2.1 压花艺术的定义及特点.pptx" {
		t.Fatalf("name = %q", att.Name)
	}
	if att.Card != 2 {
		t.Fatalf("card = %d", att.Card)
	}
}

func TestNormalizeVideoFastForward(t *testing.T) {
	raw := map[string]any{
		"type":     "video",
		"jobid":    "1726625726815577",
		"objectId": "87f39157f14ae05e54700a30b2cf69e8",
		"property": map[string]any{
			"name":        "压花艺术的定义及特点.mp4",
			"objectid":    "87f39157f14ae05e54700a30b2cf69e8",
			"fastforward": "false",
		},
	}
	if att := normalizeAttachment(raw, 0); att.FastForward {
		t.Fatal("fastforward=false should disable instant-complete attempt")
	}

	// Missing flag keeps the previous optimistic behavior.
	delete(raw["property"].(map[string]any), "fastforward")
	if att := normalizeAttachment(raw, 0); !att.FastForward {
		t.Fatal("missing fastforward flag should default to true")
	}
}

func TestProgressTaskWorkFields(t *testing.T) {
	raw := `{
		"no": "任务点7",
		"type": "章节测验",
		"status": "未完成",
		"status0": -1,
		"intro": "2题",
		"chapterId": 1110722621,
		"jobId": "work-14fac1d707224a7ba6d6db4d8e79fcc8",
		"workRelationId": 51935037,
		"workLibraryId": "165f93e73fa6415ebf7d2f52b017d6a4",
		"workScore": {"score": 0.0, "status": 0, "allowScore": 1},
		"name": "随堂测试"
	}`
	var p progressTask
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	item := p.videoTask(999)
	if item.Type != "章节测验" {
		t.Fatalf("type = %q", item.Type)
	}
	if item.JobID != "work-14fac1d707224a7ba6d6db4d8e79fcc8" {
		t.Fatalf("jobId = %q", item.JobID)
	}
	if item.WorkRelationID != 51935037 {
		t.Fatalf("workRelationId = %d", item.WorkRelationID)
	}
	if item.WorkLibraryID != "165f93e73fa6415ebf7d2f52b017d6a4" {
		t.Fatalf("workLibraryId = %q", item.WorkLibraryID)
	}
	if item.WorkScore == nil || item.WorkScore.AllowScore != 1 {
		t.Fatalf("workScore = %#v", item.WorkScore)
	}
	if item.ChapterID != 1110722621 {
		t.Fatalf("chapterId = %d", item.ChapterID)
	}
	if item.Finished {
		t.Fatal("incomplete quiz should not be finished")
	}
}

func TestTaskSummaryParsing(t *testing.T) {
	html := `<p class="tDec">共 138 个学习资源，包括<span>120</span>个任务点<span>20</span>个已完成</p>
<input type="hidden" id="enc" value="02971bfc1779b1e974b3ae5d811fd4dc">`

	m := taskSummaryRe.FindStringSubmatch(html)
	if len(m) != 4 {
		t.Fatalf("summary match = %#v", m)
	}
	if m[1] != "138" || m[2] != "120" || m[3] != "20" {
		t.Fatalf("summary numbers = %#v", m[1:])
	}

	e := taskEncRe.FindStringSubmatch(html)
	if len(e) != 2 || e[1] != "02971bfc1779b1e974b3ae5d811fd4dc" {
		t.Fatalf("enc match = %#v", e)
	}
}

func TestLooksLikeHTML(t *testing.T) {
	if !looksLikeHTML([]byte("\n<!DOCTYPE html><html><body>x</body></html>")) {
		t.Fatal("doctype page should be detected")
	}
	if !looksLikeHTML([]byte("  <html><body>x</body></html>")) {
		t.Fatal("html page should be detected")
	}
	if looksLikeHTML([]byte(`{"data":{"pageInfo":{}}}`)) {
		t.Fatal("json should not be detected as html")
	}
}

func TestHTMLResponseError(t *testing.T) {
	err := htmlResponseError("https://example.test/api", []byte(`<html><head><title>安全验证</title></head></html>`))
	if err == nil || !strings.Contains(err.Error(), "安全验证") || !strings.Contains(err.Error(), "HTML 页面") {
		t.Fatalf("error = %v", err)
	}
}

func TestTaskPointsStaleCache(t *testing.T) {
	c := New("", "") // no credentials: every refetch fails
	c.storeTasks("1/2/3", []ChapterTasks{{ID: 7, Label: "1.1", Name: "绪论"}})

	ch, stale, err := c.TaskPointsCached(1, 2, 3)
	if err != nil || stale || len(ch) != 1 || ch[0].ID != 7 {
		t.Fatalf("fresh cache: chapters=%v stale=%v err=%v", ch, stale, err)
	}

	// Age the entry past the fresh window but keep it inside the stale window:
	// the refetch fails, so the cached list must be served with stale=true.
	c.tasksMu.Lock()
	entry := c.tasksCache["1/2/3"]
	entry.at = time.Now().Add(-time.Minute)
	c.tasksCache["1/2/3"] = entry
	c.tasksMu.Unlock()

	ch, stale, err = c.TaskPointsCached(1, 2, 3)
	if err != nil || !stale || len(ch) != 1 {
		t.Fatalf("stale cache: chapters=%v stale=%v err=%v", ch, stale, err)
	}

	// A different course has no cache and must surface the failure.
	if _, _, err := c.TaskPointsCached(1, 2, 4); err == nil {
		t.Fatal("expected an error without credentials and cache")
	}
}
