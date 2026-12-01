package cx

import (
	"crypto/md5"
	"encoding/hex"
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

// The antispider page answers 202 with <title>提示页面</title>. Chapter card
// parsing used to treat it as "this chapter has no attachments", which surfaced
// as the bogus "未找到视频资源" message and also poisoned the 90s cache.
func TestIsAntiBotPage(t *testing.T) {
	challenge := []byte(`<!doctype html><html><head><title>提示页面</title></head>` +
		`<body><div class="warn"></div><p>【9010】操作异常，请输入图片中的验证码</p></body></html>`)
	if !isAntiBotPage(challenge) {
		t.Fatal("challenge page should be detected")
	}
	if !isAntiBotPage([]byte(`<script>location.href="/antispiderShowVerify.ac"</script>`)) {
		t.Fatal("antispider redirect should be detected")
	}
	// Normal study/cards HTML must not be mistaken for a challenge page.
	normal := []byte(`<html><body><p>提示 当前章节还有任务点未完成，是否去完成？</p>` +
		`<script>mArg = {"attachments":[]}</script></body></html>`)
	if isAntiBotPage(normal) {
		t.Fatal("normal study page must not match")
	}

	err := htmlResponseError("https://mooc1.chaoxing.com/mooc-ans/knowledge/cards", challenge)
	msg := err.Error()
	for _, want := range []string{"超星暂时限制了这个接口", "【9010】操作异常", "等 1-2 分钟再试"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error %q should contain %q", msg, want)
		}
	}
	if strings.Contains(msg, "提示页面（提示页面") {
		t.Fatalf("duplicated title in %q", msg)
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

func TestNormalizeAudioAttachment(t *testing.T) {
	// Live insertaudio attachment: type=video, no attDuration and no property.rt.
	raw := map[string]any{
		"type":      "video",
		"jobid":     "1747905136141888",
		"objectId":  "626dab4025d088798022a8b6eb55f50d",
		"otherInfo": "nodeId_1190996989-cpi_499714365-rt_d-ds_d-ff_d-vt_0-v_5-enc_657ac9&courseId=265300170",
		"property": map[string]any{
			"module":   "insertaudio",
			"name":     "2-U1-Task2-Listen and complete.mp3",
			"objectid": "626dab4025d088798022a8b6eb55f50d",
		},
	}
	att := normalizeAttachment(raw, 0)
	if att.Module != "insertaudio" || att.Type != "video" {
		t.Fatalf("module/type = %q/%q", att.Module, att.Type)
	}
	if att.RT != "0.9" {
		t.Fatalf("rt = %q, want 0.9 fallback from -rt_d", att.RT)
	}
	if strings.Contains(att.OtherInfo, "courseId") {
		t.Fatalf("otherInfo still carries courseId: %q", att.OtherInfo)
	}
	if att.MicroTopicID != "" {
		t.Fatalf("microTopicId = %q", att.MicroTopicID)
	}
}

func TestNormalizeAttachmentRateFromOtherInfo(t *testing.T) {
	raw := map[string]any{
		"type":      "video",
		"jobid":     "1747151106100145",
		"objectId":  "96eee3e667ef2dfb1ce97032bbdb9c3e",
		"otherInfo": "nodeId_1190996981-cpi_499714365-rt_0.7-ds_1-ff_1",
	}
	if att := normalizeAttachment(raw, 0); att.RT != "0.7" {
		t.Fatalf("rt = %q, want the -rt_0.7 value", att.RT)
	}
	// property.rt keeps priority over otherInfo.
	raw["property"] = map[string]any{"rt": "0.5"}
	if att := normalizeAttachment(raw, 0); att.RT != "0.5" {
		t.Fatalf("rt = %q, want property.rt", att.RT)
	}
}

func TestNormalizeAttachmentMicroTopicID(t *testing.T) {
	raw := map[string]any{
		"type":         "document",
		"jobid":        "1792137406466244",
		"jtoken":       "jt",
		"microTopicId": 42,
		"property":     map[string]any{"module": "insertdoc", "objectid": "o"},
	}
	if att := normalizeAttachment(raw, 0); att.MicroTopicID != "42" {
		t.Fatalf("microTopicId = %q", att.MicroTopicID)
	}
}

func TestDocumentJobParams(t *testing.T) {
	p := jobCompleteParams(265300170, 158089650, 1190996981, "1792137406466244", "jt", "")
	if got := p.Get("microTopicId"); got != "undefined" {
		t.Fatalf("microTopicId = %q, want the documentJob.js placeholder", got)
	}
	for k, want := range map[string]string{
		"jobid": "1792137406466244", "knowledgeid": "1190996981",
		"courseid": "265300170", "clazzid": "158089650", "jtoken": "jt",
		"checkMicroTopic": "true", "courseEngineInfo": "false",
	} {
		if got := p.Get(k); got != want {
			t.Fatalf("%s = %q, want %q", k, got, want)
		}
	}
	if got := jobCompleteParams(1, 2, 3, "j", "t", "77").Get("microTopicId"); got != "77" {
		t.Fatalf("microTopicId = %q, want passthrough", got)
	}
}

func TestReadTimePagePatterns(t *testing.T) {
	preview := `var from = "266207272_152794866_258916419_hash";
		var id = data.id;
		id = "xwCc3l2EHtx-jZ7IsFZ5Xg==";`
	if m := readFromRe.FindStringSubmatch(preview); len(m) < 2 || m[1] != "266207272_152794866_258916419_hash" {
		t.Fatalf("from = %v", m)
	}
	if m := readPortalIDRe.FindStringSubmatch(preview); len(m) < 2 || m[1] != "xwCc3l2EHtx-jZ7IsFZ5Xg==" {
		t.Fatalf("portal id = %v", m)
	}
	portal := `var ctid = 161814379;`
	m := readInitialChapterRe.FindStringSubmatch(portal)
	if len(m) < 2 || m[1] != "161814379" {
		t.Fatalf("chapter = %v", m)
	}
	if m := readInitialChapterRe.FindStringSubmatch(`var initKid = "42";`); len(m) < 3 || m[2] != "42" {
		t.Fatalf("initKid = %v", m)
	}
	if m := readTopicIDRe.FindStringSubmatch(`courseid : "204574651",`); len(m) < 2 || m[1] != "204574651" {
		t.Fatalf("topic = %v", m)
	}
}

func TestReadJobParams(t *testing.T) {
	// insertreadV2 defaults microTopicId to 0, not documentJob.js's "undefined".
	p := readJobParams(266207272, 152794866, 1223637997, "read-204574651",
		"32d3bdd0dc4b3eac45221302ba44fe13", "")
	for k, want := range map[string]string{
		"jobid": "read-204574651", "knowledgeid": "1223637997",
		"courseid": "266207272", "clazzid": "152794866",
		"jtoken":          "32d3bdd0dc4b3eac45221302ba44fe13",
		"checkMicroTopic": "true", "microTopicId": "0", "courseEngineInfo": "false",
	} {
		if got := p.Get(k); got != want {
			t.Fatalf("%s = %q, want %q", k, got, want)
		}
	}
	if got := readJobParams(1, 2, 3, "j", "t", "77").Get("microTopicId"); got != "77" {
		t.Fatalf("microTopicId = %q, want passthrough", got)
	}
}

func TestHyperlinkJobParams(t *testing.T) {
	// The hyperlink module builds exactly the same query as documentJob.js.
	p := jobCompleteParams(265770268, 156730494, 1207858073, "1758787909589891",
		"4ef31843b9985cdb2dfb1bb80acda5bf", "")
	if got := p.Get("jobid"); got != "1758787909589891" {
		t.Fatalf("jobid = %q", got)
	}
	if got := p.Get("jtoken"); got != "4ef31843b9985cdb2dfb1bb80acda5bf" {
		t.Fatalf("jtoken = %q", got)
	}
	if got := p.Get("checkMicroTopic"); got != "true" {
		t.Fatalf("checkMicroTopic = %q", got)
	}
	if got := p.Get("courseEngineInfo"); got != "false" {
		t.Fatalf("courseEngineInfo = %q", got)
	}
}

func TestVideoLogQueryMatchesPlayer(t *testing.T) {
	p := VideoLogParams{
		ClazzID: 158089650, Cpi: 499714365, UserID: "416032688",
		CourseID: 265300170, JobID: "1747151106100145",
		ObjectID:  "96eee3e667ef2dfb1ce97032bbdb9c3e",
		OtherInfo: "nodeId_1190996981-cpi_499714365", AttDuration: 258,
		AttDurationEnc: "enc123", VideoFaceCaptureEnc: "face",
		DToken: "dt", Duration: 258, PlayingTime: 60, IsDrag: 3, RT: "0.7",
	}
	q := videoLogQuery(p)
	sign := "[158089650][416032688][1747151106100145]" +
		"[96eee3e667ef2dfb1ce97032bbdb9c3e][60000][d_yHJ!$pdA~5][258000][0_258]"
	sum := md5.Sum([]byte(sign))
	if got, want := q.Get("enc"), hex.EncodeToString(sum[:]); got != want {
		t.Fatalf("enc = %q, want %q", got, want)
	}
	for k, want := range map[string]string{
		"dtype": "Video", "clipTime": "0_258", "playingTime": "60",
		"duration": "258", "attDuration": "258", "attDurationEnc": "enc123",
		"videoFaceCaptureEnc": "face", "rt": "0.7", "view": "pc",
		"courseEngineInfo": "false", "isdrag": "3", "jobid": "1747151106100145",
	} {
		if got := q.Get(k); got != want {
			t.Fatalf("%s = %q, want %q", k, got, want)
		}
	}
}

func TestVideoLogQueryAudioOmitsDurationFields(t *testing.T) {
	q := videoLogQuery(VideoLogParams{
		ClazzID: 1, CourseID: 2, UserID: "3", JobID: "j", ObjectID: "o",
		Duration: 45, PlayingTime: 10, IsDrag: 3, DType: "Audio",
	})
	if got := q.Get("dtype"); got != "Audio" {
		t.Fatalf("dtype = %q", got)
	}
	for _, k := range []string{"attDuration", "attDurationEnc", "videoFaceCaptureEnc"} {
		if _, ok := q[k]; ok {
			t.Fatalf("audio heartbeat must not carry %s", k)
		}
	}
	if q.Get("enc") == "" {
		t.Fatal("enc missing")
	}
}

func TestParseDurationText(t *testing.T) {
	cases := map[string]int{
		"13.4分钟":  804,
		"2分钟":     120,
		"1小时2分钟":  3720,
		"2分钟30秒":  150,
		"45:00":   2700,
		"1:02:03": 3723,
		"2题":      0,
		"":        0,
	}
	for in, want := range cases {
		if got := parseDurationText(in); got != want {
			t.Fatalf("parseDurationText(%q) = %d, want %d", in, got, want)
		}
	}
}
