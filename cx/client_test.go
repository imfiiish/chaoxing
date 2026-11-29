package cx

import "testing"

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
