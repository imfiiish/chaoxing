package cx

import (
	"encoding/json"
	"strings"
	"testing"
)

const testWorkPage = `<html><head><style id="cxSecretStyle">
@font-face{font-family:'font-cxsecret';src:url('data:font/ttf;base64,AAAA') format('truetype');}
</style></head><body>
<div class="ceyan_name"><h3>测验</h3><p><span>题量: 2</span><span>满分: 100.0</span></p></div>
<form action="addStudentWorkNewWeb?_classId=1&amp;courseid=2&amp;token=t&amp;totalQuestionNum=abc&amp;workid=3&amp;cpi=4&amp;jobid=work-x&amp;knowledgeid=5&amp;testmooc2=1&amp;originJobId=work-x&amp;wMicroNodeId=0" method="post" name="form1" id="form1">
  <input type="hidden" name="pyFlag" id="pyFlag" />
  <input type="hidden" name="courseId" id="courseId" value="2" />
  <input type="hidden" id="classId" name="classId" value="1" />
  <input type="hidden" name="workAnswerId" id="workAnswerId" value="99" />
  <input type="hidden" name="fullScore" id="fullScore" value="100.0" />
  <input type="hidden" name="knowledgeid" id="knowledgeid" value="5" />
  <input type="hidden" name="oldWorkId" id="oldWorkId" value="x" />
  <input type="hidden" name="jobid" id="jobid" value="work-x" />
  <input type="hidden" name="workRelationId" id="workRelationId" value="3" />
  <input type="hidden" name="enc_work" id="enc_work" value="t" />
  <input type="hidden" id="cpi" name="cpi" value="4" />
  <input type="hidden" name="answertype111" id="answertype111" value="0" />
  <input type="hidden" name="answertype222" id="answertype222" value="1" />
  <div class="singleQuesId" id="question111">
    <div class="TiMu newTiMu" data="0">
      <div class="Zy_TItle clearfix"><i class="fl">1</i>
        <div class="clearfix font-cxsecret fontLabel"><span class="newZy_TItle">【单选题】</span>obfuscated one</div>
      </div>
      <ul class="Zy_ulTop w-top">
        <li qid="111" qtype="0"><label><span class="num_option" data="A">A</span></label><a class="fl after">option A</a></li>
        <li qid="111" qtype="0"><label><span class="num_option" data="B">B</span></label><a class="fl after">option B</a></li>
      </ul>
      <input type="hidden" name="answer111" id="answer111" value="" />
    </div>
  </div>
  <div class="singleQuesId" id="question222">
    <div class="TiMu newTiMu" data="0">
      <div class="Zy_TItle clearfix"><i class="fl">2</i>
        <div class="clearfix font-cxsecret fontLabel"><span class="newZy_TItle">【多选题】</span>obfuscated two</div>
      </div>
      <ul class="Zy_ulTop w-top">
        <li qid="222" qtype="1"><label><span class="num_option" data="A">A</span></label><a class="fl after">option A</a></li>
        <li qid="222" qtype="1"><label><span class="num_option" data="B">B</span></label><a class="fl after">option B</a></li>
        <li qid="222" qtype="1"><label><span class="num_option" data="C">C</span></label><a class="fl after">option C</a></li>
      </ul>
      <input type="hidden" name="answer222" id="answer222" value="" />
    </div>
  </div>
  <input type="hidden" id="answerwqbid" name="answerwqbid" />
</form></body></html>`

const testWorkReview = `<html><body>
<div class="TiMu newTiMu singleQuesId" id="question111">
  <div class="Zy_TItle clearfix"><i class="fl">1</i>
    <div class="clearfix font-cxsecret fontLabel qtContent"><span class="newZy_TItle">【单选题】</span>plain one</div>
  </div>
  <ul class="Zy_ulTop qtDetail">
    <li><i class="fl">A、</i><a href="javascript:void(0)">plain A</a></li>
    <li><i class="fl">B、</i><a href="javascript:void(0)">plain B</a></li>
  </ul>
  <div class="newAnswerBx">
    <div class="myAnswer"><span class="answerFont fl">我的答案：</span><div class="fl answerCon">A</div></div>
    <div class="answerScore"><div class="CorrectOrNot fl"><span class="marking_dui"></span></div>
      <div class="fr newAnswerScore"><span class="scoreNum">50.0</span>分</div></div>
  </div>
  <!--新的答案结束-->
  <a href="javascript:;" onclick="initAssistantCeyan('question111', '0', '单选题', 'tok')">AI</a>
</div>
<div class="TiMu newTiMu singleQuesId" id="question222">
  <div class="Zy_TItle clearfix"><i class="fl">2</i>
    <div class="clearfix font-cxsecret fontLabel qtContent"><span class="newZy_TItle">【多选题】</span>plain two</div>
  </div>
  <ul class="Zy_ulTop qtDetail">
    <li><i class="fl">A、</i><a href="javascript:void(0)">plain A</a></li>
    <li><i class="fl">B、</i><a href="javascript:void(0)">plain B</a></li>
    <li><i class="fl">C、</i><a href="javascript:void(0)">plain C</a></li>
  </ul>
  <div class="newAnswerBx">
    <div class="myAnswer"><span class="answerFont fl">我的答案：</span><div class="fl answerCon">BD</div></div>
    <div class="answerScore"><div class="CorrectOrNot fl"><span class="marking_cuo"></span></div>
      <div class="fr newAnswerScore"><span class="scoreNum">0.0</span>分</div></div>
  </div>
  <!--新的答案结束-->
  <a href="javascript:;" onclick="initAssistantCeyan('question222', '1', '多选题', 'tok')">AI</a>
</div>
</body></html>`

func TestParseWorkPage(t *testing.T) {
	page := parseWorkPage([]byte(testWorkPage))
	if page.Title != "测验" {
		t.Fatalf("title = %q", page.Title)
	}
	if page.QuestionCount != 2 || page.FullScore != 100 {
		t.Fatalf("count/score = %d/%v", page.QuestionCount, page.FullScore)
	}
	if !strings.Contains(page.SubmitURL, "addStudentWorkNewWeb") {
		t.Fatalf("action = %q", page.SubmitURL)
	}
	if page.Fields["workAnswerId"] != "99" || page.Fields["cpi"] != "4" {
		t.Fatalf("fields = %#v", page.Fields)
	}
	if len(page.Questions) != 2 {
		t.Fatalf("questions = %d", len(page.Questions))
	}
	q1, q2 := page.Questions[0], page.Questions[1]
	if q1.ID != "111" || q1.Type != 0 || q1.Number != 1 {
		t.Fatalf("q1 = %#v", q1)
	}
	if q1.Title != "obfuscated one" || len(q1.Options) != 2 {
		t.Fatalf("q1 title/options = %q/%v", q1.Title, q1.Options)
	}
	if !q1.Obfuscated {
		t.Fatal("form-only question should be marked obfuscated")
	}
	if q2.ID != "222" || q2.Type != 1 || len(q2.Options) != 3 {
		t.Fatalf("q2 = %#v", q2)
	}
	if page.FontURL != "data:font/ttf;base64,AAAA" {
		t.Fatalf("font = %q", page.FontURL)
	}
	if !page.NeedsFont {
		t.Fatal("form-only page should require the secret font")
	}
}

func TestMergeWorkReview(t *testing.T) {
	page := parseWorkPage([]byte(testWorkPage))
	mergeWorkReview(page, []byte(testWorkReview))
	if page.NeedsFont {
		t.Fatal("plain review text should not need the secret font")
	}
	q1, q2 := page.Questions[0], page.Questions[1]
	if q1.Title != "plain one" || q1.Obfuscated {
		t.Fatalf("q1 = %#v", q1)
	}
	if q1.Answer != "A" || q1.Correct == nil || !*q1.Correct || q1.Score != 50 {
		t.Fatalf("q1 answer = %q correct=%v score=%v", q1.Answer, q1.Correct, q1.Score)
	}
	if q2.Title != "plain two" || q2.Answer != "BD" || q2.Correct == nil || *q2.Correct {
		t.Fatalf("q2 = %#v", q2)
	}
	if len(q2.Options) != 3 {
		t.Fatalf("q2 options = %v", q2.Options)
	}
}

func TestBuildWorkSubmitForm(t *testing.T) {
	page := parseWorkPage([]byte(testWorkPage))
	form := buildWorkSubmitForm(page, map[string]string{
		"111": " b ",
		"222": "c a",
	})
	if form.Get("pyFlag") != "" {
		t.Fatalf("pyFlag = %q", form.Get("pyFlag"))
	}
	if got := form.Get("answer111"); got != "B" {
		t.Fatalf("answer111 = %q", got)
	}
	if got := form.Get("answer222"); got != "AC" {
		t.Fatalf("answer222 = %q", got)
	}
	if got := form.Get("answerwqbid"); got != "111,222," {
		t.Fatalf("answerwqbid = %q", got)
	}
	if form.Get("answertype222") != "1" || form.Get("workAnswerId") != "99" {
		t.Fatalf("form lost original fields: %#v", form)
	}
}

func TestNormalizeWorkAnswer(t *testing.T) {
	cases := []struct {
		q    WorkQuestion
		in   string
		want string
	}{
		{WorkQuestion{Type: 0}, " b ", "B"},
		{WorkQuestion{Type: 0}, "AB", "A"},
		{WorkQuestion{Type: 1}, "c a", "AC"},
		{WorkQuestion{Type: 1}, "d,b,a", "ABD"},
		{WorkQuestion{Type: 2}, "  你好  ", "你好"},
		{WorkQuestion{Type: 3}, "true", "true"},
	}
	for _, tc := range cases {
		if got := normalizeWorkAnswer(tc.q, tc.in); got != tc.want {
			t.Errorf("type %d %q = %q, want %q", tc.q.Type, tc.in, got, tc.want)
		}
	}
}

func TestWorkSubmitURL(t *testing.T) {
	page := &WorkPage{SubmitURL: "addStudentWorkNewWeb?_classId=1&courseid=2"}
	u := workSubmitURL(page)
	if strings.Count(u, "?") != 1 {
		t.Fatalf("url has too many question marks: %q", u)
	}
	if !strings.Contains(u, "addStudentWorkNewWeb?_classId=1&courseid=2&") ||
		!strings.Contains(u, "ua=pc") || !strings.Contains(u, "version=1") {
		t.Fatalf("url = %q", u)
	}

	page.SubmitURL = "/mooc-ans/work/other"
	u = workSubmitURL(page)
	if !strings.Contains(u, "/mooc-ans/work/other?") || !strings.Contains(u, "ua=pc") {
		t.Fatalf("absolute path url = %q", u)
	}
}

func TestWorkScoreAcceptsStrings(t *testing.T) {
	var p progressTask
	if err := json.Unmarshal([]byte(`{"workScore":{"score":"4.0","status":"1","allowScore":"1"}}`), &p); err != nil {
		t.Fatal(err)
	}
	if p.WorkScore == nil || p.WorkScore.Score != 4 || p.WorkScore.Status != 1 || p.WorkScore.AllowScore != 1 {
		t.Fatalf("string workScore = %#v", p.WorkScore)
	}

	p = progressTask{}
	if err := json.Unmarshal([]byte(`{"workScore":{"score":5,"status":0,"allowScore":1}}`), &p); err != nil {
		t.Fatal(err)
	}
	if p.WorkScore == nil || p.WorkScore.Score != 5 {
		t.Fatalf("numeric workScore = %#v", p.WorkScore)
	}
}

func TestMergeReviewOnlyPage(t *testing.T) {
	page := &WorkPage{}
	mergeWorkReview(page, []byte(testWorkReview))
	if len(page.Questions) != 2 {
		t.Fatalf("review-only questions = %d", len(page.Questions))
	}
	if page.Questions[0].Type != 0 || page.Questions[1].Type != 1 {
		t.Fatalf("review types = %d/%d", page.Questions[0].Type, page.Questions[1].Type)
	}
	if page.Questions[0].Title != "plain one" || len(page.Questions[0].Options) != 2 {
		t.Fatalf("review q1 = %#v", page.Questions[0])
	}
	if page.Questions[0].Answer != "A" || page.Questions[0].Correct == nil || !*page.Questions[0].Correct {
		t.Fatalf("review q1 answer = %#v", page.Questions[0])
	}
}

func TestWorkPageNotice(t *testing.T) {
	deleted := `<html><head><title>提交失败</title></head><body><span>此作业已被老师删除！</span></body></html>`
	if got := workPageNotice(deleted); got != "此作业已被老师删除" {
		t.Fatalf("notice = %q", got)
	}
	other := `<html><head><title>提示</title></head><body>没有题目</body></html>`
	if got := workPageNotice(other); got != "提示" {
		t.Fatalf("fallback title = %q", got)
	}
}

func TestWorkHiddenValueByID(t *testing.T) {
	s := `<input type="hidden" id="workAnswerId" value="56067861" />`
	if got := workHiddenValueByID(s, "workAnswerId"); got != "56067861" {
		t.Fatalf("value = %q", got)
	}
	if got := workHiddenValueByID(s, "missing"); got != "" {
		t.Fatalf("missing value = %q", got)
	}
}

func TestWorkFormOptionsJudge(t *testing.T) {
	block := `<li qid="1" qtype="3"><span class="num_option" data="true">A</span><a class="fl after">对</a></li>
<li qid="1" qtype="3"><span class="num_option" data="false">B</span><a class="fl after">错</a></li>`
	opts := workFormOptions(block)
	if len(opts) != 2 {
		t.Fatalf("options = %v", opts)
	}
	if opts[0].Value != "true" || opts[0].Label != "A" || opts[0].Text != "对" {
		t.Fatalf("true option = %#v", opts[0])
	}
	if opts[1].Value != "false" || opts[1].Label != "B" || opts[1].Text != "错" {
		t.Fatalf("false option = %#v", opts[1])
	}
}

func TestMergeKeepsOptionValues(t *testing.T) {
	page := &WorkPage{Questions: []WorkQuestion{{
		ID: "111",
		Options: []WorkOption{
			{Value: "C", Label: "A", Text: "old A"},
			{Value: "D", Label: "B", Text: "old B"},
		},
	}}}
	mergeWorkReview(page, []byte(testWorkReview))
	opts := page.Questions[0].Options
	if opts[0].Value != "C" || opts[1].Value != "D" {
		t.Fatalf("submit values changed: %#v", opts)
	}
	if opts[0].Text != "plain A" || opts[1].Text != "plain B" {
		t.Fatalf("review text not merged: %#v", opts)
	}
}
