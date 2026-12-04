package cx

import (
	"strings"
	"testing"
)

// The phone work module renders one question per page. These fixtures mirror
// the markup of a single-choice, multiple-choice and judgement page.
const courseWorkSinglePage = `<html><body>
<form id="submitTest" action="#" method="post">
<input type="hidden" id="workRelationAnswerId" name="workRelationAnswerId" value="56705284"/>
<input type="hidden" id="knowledgeid" name="knowledgeid" value="0"/>
<input type="hidden" id="enc" name="enc" value="6ddf5b157c00a3f44d90379284803e86"/>
<input type="hidden" id="source" name="source" value="0"/>
<input type="hidden" id="encWork" name="encWork" value="4d288089eb09f0eb8ef6ba146ceb9353"/>
<input type="hidden" id="courseId" name="courseId" value="265715818"/>
<input type="hidden" id="workRelationId" name="workRelationId" value="58486893"/>
<input type="hidden" id="classId" name="classId" value="154282308"/>
<div class="pad30">
  <div><h2 aria-hidden="true" class="titType">1. 单选题</h2></div>
  <div class="ans-cc timuStyle fontLabel workWrap"><span aria-label="题干"></span><p>国家安全是( )的根基。</p></div>
  <div class="Answer workTextWrap">
    <span data="answer216131411" class="choose check" aria-label="选项A.社会稳定" orichoice="A">A</span>
    <div aria-hidden="true" id="A" class="centerSpan workWrap"><p>社会稳定</p></div>
  </div>
</div>
<input type="hidden" name="answer216131411" id="answer216131411" value="" class="answerInput"/>
<input type="hidden" name="type216131411" value="0"/>
<input type="hidden" name="score216131411" value="10.0"/>
<input type="hidden" name="questionId" id="questionId" value="216131411"/>
<input type="hidden" name="index" id="index" value="0"/>
<input type="hidden" id="tempSave" name="tempSave" value="false">
</form></body></html>`

const courseWorkMultiPage = `<html><body>
<form id="submitTest" action="#" method="post">
<input type="hidden" id="workRelationAnswerId" name="workRelationAnswerId" value="56705284"/>
<input type="hidden" id="courseId" name="courseId" value="265715818"/>
<div class="pad30">
  <h2 class="titType">6. 多选题</h2>
  <div class="ans-cc timuStyle fontLabel workWrap"><p>总体国家安全观的基本特征有( )。</p></div>
  <div class="clearfix Answer workTextWrap">
    <span data="216131416" class="dxcheck" aria-label="选项A.全面性" orichoice="A">A</span>
    <div aria-hidden="true" id="A" class="centerSpan workWrap"><p>涵盖领域上的全面性</p></div>
  </div>
  <div class="clearfix Answer workTextWrap">
    <span data="216131416" class="dxcheck" aria-label="选项B.系统性" orichoice="B">B</span>
    <div aria-hidden="true" id="B" class="centerSpan workWrap"><p>认识方法上的系统性</p></div>
  </div>
</div>
<input type="hidden" name="answers216131416" value="" class="answerInput"/>
<input type="hidden" name="type216131416" value="1"/>
<input type="hidden" name="score216131416" value="10.0"/>
<input type="hidden" name="questionId" id="questionId" value="216131416"/>
<input type="hidden" name="index" id="index" value="5"/>
</form></body></html>`

const courseWorkJudgePage = `<html><body>
<form id="submitTest" action="#" method="post">
<input type="hidden" id="workRelationAnswerId" name="workRelationAnswerId" value="56705284"/>
<div class="pad30">
  <h2 class="titType">10. 判断题</h2>
  <div class="ans-cc timuStyle fontLabel workWrap"><p>国家安全是指一个国家没有外部威胁的状态。( )</p></div>
  <div class="clearfix Answer">
    <span data="true" class="check fl" aria-label="A.对">A</span><p aria-hidden="true" class="fl">对</p>
  </div>
  <div class="clearfix Answer">
    <span data="false" class="check fl" aria-label="B.错">B</span><p aria-hidden="true" class="fl">错</p>
  </div>
</div>
<input type="hidden" name="answer216131420" value="" class="answerInput"/>
<input type="hidden" name="type216131420" value="3"/>
<input type="hidden" name="score216131420" value="10.0"/>
<input type="hidden" name="questionId" id="questionId" value="216131420"/>
<input type="hidden" name="index" id="index" value="9"/>
</form></body></html>`

func TestParseCourseWorkSingle(t *testing.T) {
	form, qid, ok := parseCourseWorkQuestion([]byte(courseWorkSinglePage))
	if !ok || qid != "216131411" {
		t.Fatalf("ok=%v qid=%q", ok, qid)
	}
	if form.Get("enc") == "" || form.Get("workRelationAnswerId") == "" {
		t.Fatalf("missing tokens: %v", form)
	}
	q, ok := parseCourseWorkQuestionBody([]byte(courseWorkSinglePage), form, qid)
	if !ok {
		t.Fatal("question not parsed")
	}
	if q.Number != 1 || q.TypeName != "单选题" || q.Type != 0 {
		t.Fatalf("bad meta: %+v", q)
	}
	if q.Title != "国家安全是( )的根基。" {
		t.Fatalf("bad title: %q", q.Title)
	}
	if len(q.Options) != 1 || q.Options[0].Value != "A" || q.Options[0].Text != "社会稳定" {
		t.Fatalf("bad options: %+v", q.Options)
	}
}

func TestParseCourseWorkMulti(t *testing.T) {
	form, qid, ok := parseCourseWorkQuestion([]byte(courseWorkMultiPage))
	if !ok || qid != "216131416" {
		t.Fatalf("ok=%v qid=%q", ok, qid)
	}
	q, ok := parseCourseWorkQuestionBody([]byte(courseWorkMultiPage), form, qid)
	if !ok {
		t.Fatal("question not parsed")
	}
	if q.Type != 1 || q.TypeName != "多选题" || q.Number != 6 {
		t.Fatalf("bad meta: %+v", q)
	}
	if len(q.Options) != 2 {
		t.Fatalf("bad options: %+v", q.Options)
	}
	if q.Options[0].Value != "A" || q.Options[0].Text != "涵盖领域上的全面性" {
		t.Fatalf("bad option 0: %+v", q.Options[0])
	}
	if q.Options[1].Label != "B" || q.Options[1].Text != "认识方法上的系统性" {
		t.Fatalf("bad option 1: %+v", q.Options[1])
	}
	// Multiple choice answers are submitted through answers<qid>, not answer<qid>.
	if form.Get("answers"+qid) != "" {
		t.Fatalf("expected an empty answers field, got %q", form.Get("answers"+qid))
	}
}

func TestParseCourseWorkJudge(t *testing.T) {
	form, qid, ok := parseCourseWorkQuestion([]byte(courseWorkJudgePage))
	if !ok || qid != "216131420" {
		t.Fatalf("ok=%v qid=%q", ok, qid)
	}
	q, ok := parseCourseWorkQuestionBody([]byte(courseWorkJudgePage), form, qid)
	if !ok {
		t.Fatal("question not parsed")
	}
	if q.Type != 3 || q.TypeName != "判断题" {
		t.Fatalf("bad meta: %+v", q)
	}
	if len(q.Options) != 2 || q.Options[0].Value != "true" || q.Options[0].Text != "对" {
		t.Fatalf("bad options: %+v", q.Options)
	}
	if q.Options[1].Value != "false" || q.Options[1].Text != "错" {
		t.Fatalf("bad option 1: %+v", q.Options[1])
	}
}

func TestCourseWorkTokensFromList(t *testing.T) {
	page := `<li onclick="goTask(this);" data="https://mooc1.chaoxing.com/mooc-ans/android/mtaskmsgspecial?taskrefId=58486893&msgId=0&courseId=265715818&userId=462346157&clazzId=154282308&type=work&enc_task=a92f4234b69bfde8f222c6933fadf7f8">`
	m := courseWorkLinkRe.FindStringSubmatch(page)
	if len(m) < 2 {
		t.Fatal("link not matched")
	}
	if got := m[1]; got == "" || got[:8] != "https://" {
		t.Fatalf("bad link: %q", got)
	}
}

func TestCourseWorkEncFromIntro(t *testing.T) {
	intro := `<script>var url = location.origin + _CP_ + '/work/phone/doHomeWork?courseId=265715818&workId=58486893&classId=154282308&oldWorkId=&cpi=561694556&mooc=1&msgId=0&source=0&checkIntegrity=true&enc=6ddf5b157c00a3f44d90379284803e86' + '&' + ios_focus_problem;</script>`
	m := courseWorkEncRe.FindStringSubmatch(intro)
	if len(m) < 2 || m[1] != "6ddf5b157c00a3f44d90379284803e86" {
		t.Fatalf("bad enc match: %v", m)
	}
	if got := courseWorkNotice(intro); got != "" {
		t.Fatalf("intro wrongly blocked by %q", got)
	}
	if got := courseWorkNotice("作业已截止"); got != "作业已截止" {
		t.Fatalf("closed work not detected: %q", got)
	}
}

func TestCourseWorkTotalFromPage(t *testing.T) {
	page := `<ul><li><b aria-hidden="true">10/10</b>答题卡</li></ul>`
	m := courseTotalRe.FindStringSubmatch(page)
	if len(m) < 3 || m[2] != "10" {
		t.Fatalf("bad total match: %v", m)
	}
}

// The server marks saved draft answers in the rendered paper ("checked" class
// and an "已选择" aria-label suffix).
const courseWorkDraftJudgePage = `<html><body>
<form id="submitTest" action="#" method="post">
<input type="hidden" id="workRelationAnswerId" name="workRelationAnswerId" value="56705284"/>
<div class="pad30">
  <h2 class="titType">10. 判断题</h2>
  <div class="ans-cc timuStyle fontLabel workWrap"><p>国家安全是指一个国家没有外部威胁的状态。( )</p></div>
  <div class="clearfix Answer">
    <span data="true" class="check checked fl" aria-label="A.对已选择">A</span><p aria-hidden="true" class="fl">对</p>
  </div>
  <div class="clearfix Answer">
    <span data="false" class="check fl" aria-label="B.错">B</span><p aria-hidden="true" class="fl">错</p>
  </div>
</div>
<input type="hidden" name="answer216131420" value="true" class="answerInput"/>
<input type="hidden" name="type216131420" value="3"/>
<input type="hidden" name="score216131420" value="10.0"/>
<input type="hidden" name="questionId" id="questionId" value="216131420"/>
<input type="hidden" name="index" id="index" value="9"/>
</form></body></html>`

const courseWorkDraftSinglePage = `<html><body>
<form id="submitTest" action="#" method="post">
<input type="hidden" id="workRelationAnswerId" name="workRelationAnswerId" value="56705284"/>
<div class="pad30">
  <h2 class="titType">1. 单选题</h2>
  <div class="ans-cc timuStyle fontLabel workWrap"><p>国家安全是( )的根基。</p></div>
  <div class="Answer workTextWrap">
    <span data="answer216131411" class="choose check checked" aria-label="选项A.社会稳定已选择" orichoice="A">A</span>
    <div aria-hidden="true" id="A" class="centerSpan workWrap"><p>社会稳定</p></div>
  </div>
  <div class="Answer workTextWrap">
    <span data="answer216131411" class="choose check" aria-label="选项B.民族复兴" orichoice="B">B</span>
    <div aria-hidden="true" id="B" class="centerSpan workWrap"><p>民族复兴</p></div>
  </div>
</div>
<input type="hidden" name="answer216131411" value="A" class="answerInput"/>
<input type="hidden" name="type216131411" value="0"/>
<input type="hidden" name="score216131411" value="10.0"/>
<input type="hidden" name="questionId" id="questionId" value="216131411"/>
<input type="hidden" name="index" id="index" value="0"/>
</form></body></html>`

func TestParseCourseWorkDraftAnswers(t *testing.T) {
	form, qid, ok := parseCourseWorkQuestion([]byte(courseWorkDraftSinglePage))
	if !ok {
		t.Fatal("single page not parsed")
	}
	q, ok := parseCourseWorkQuestionBody([]byte(courseWorkDraftSinglePage), form, qid)
	if !ok {
		t.Fatal("single question not parsed")
	}
	if q.Answer != "A" {
		t.Fatalf("saved single answer = %q, want A", q.Answer)
	}
	if len(q.Options) != 2 || !q.Options[0].Selected || q.Options[0].Text != "社会稳定" {
		t.Fatalf("bad selected option: %+v", q.Options)
	}
	if q.Options[1].Selected {
		t.Fatalf("option B wrongly selected")
	}

	form, qid, ok = parseCourseWorkQuestion([]byte(courseWorkDraftJudgePage))
	if !ok {
		t.Fatal("judge page not parsed")
	}
	q, ok = parseCourseWorkQuestionBody([]byte(courseWorkDraftJudgePage), form, qid)
	if !ok {
		t.Fatal("judge question not parsed")
	}
	if q.Answer != "true" {
		t.Fatalf("saved judge answer = %q, want true", q.Answer)
	}
	if q.Options[0].Text != "对" {
		t.Fatalf("judge option text = %q, want 对", q.Options[0].Text)
	}
}

// Graded report pages ("作业报告" -> 查看详情) list every question in one page
// with the correct answer, the student's answer and the awarded score.
const courseWorkReviewPage = `<html><body>
<div class="swiper-slide">
  <div class="slideHeight ans-cc fontLabel singleQuesId" id="questionBlock216131411" data="216131411"
       questionid="a53cae2a" questiontypeid="0" relationtype="0" relationid="58486893" qType="0">
    <div class="padlr30 whiteBg">
      <div class="stemDiv">
        1.<span class="stemGray">(单选题，10  分)</span>
        <div class="Picdiv workTextWrap qtContent"> <p>国家安全是( )的根基。</p></div>
      </div>
      <div class="optionDiv">
        <div class="optionCon"><span class="wrIcon"></span><div class="ptag workTextWrap qtDetail">A.<p>社会稳定</p> </div></div>
        <div class="optionCon"><span class="wrIcon"><img src="//mooc1.chaoxing.com/mooc-ans/images/work/phone/right_v1.png"/></span><div class="ptag workTextWrap qtDetail">B.<p>民族复兴</p> </div></div>
      </div>
    </div>
    <div class="grayDiv">教师批阅</div>
    <div class="answerDiv noBg">
      <div class="answerPtit">
        <span role="option">正确答案<span aria-label=","></span><span class="greenColor rightAnswerContent">B</span></span>
        <span role="option">我的答案：<span class="greenColor stuAnswerContent">B</span></span>
        <span role="option">得<span class="font40"> 10 </span>分</span>
      </div>
    </div>
  </div>
</div>
<div class="swiper-slide">
  <div class="slideHeight ans-cc fontLabel singleQuesId" id="questionBlock216131416" data="216131416"
       questionid="b1" questiontypeid="0" relationtype="0" relationid="58486893" qType="1">
    <div class="padlr30 whiteBg">
      <div class="stemDiv">
        6.<span class="stemGray">(多选题， 10  分)</span>
        <div class="Picdiv workTextWrap qtContent"><p>总体国家安全观的基本特征有( )。</p></div>
      </div>
      <div class="optionDiv">
        <div class="optionCon"><div class="ptag workTextWrap qtDetail">A.<p>全面性</p> </div></div>
        <div class="optionCon"><div class="ptag workTextWrap qtDetail">B.<p>系统性</p> </div></div>
      </div>
    </div>
    <div class="answerDiv noBg">
      <div class="answerPtit">
        <span class="greenColor rightAnswerContent">AB</span>
        <span class="greenColor stuAnswerContent" >AB</span>
        <span role="option">，得<span class="font40"> 10 </span>分</span>
      </div>
    </div>
  </div>
</div>
<div class="swiper-slide">
  <div class="slideHeight ans-cc fontLabel singleQuesId" id="questionBlock216131420" data="216131420"
       questionid="c1" questiontypeid="0" relationtype="0" relationid="58486893" qType="3">
    <div class="padlr30 whiteBg">
      <div class="stemDiv">
        10.<span class="stemGray">(判断题， 10  分)</span>
        <div class="Picdiv workTextWrap qtContent"> <p>国家安全是指一个国家没有外部威胁的状态。( )</p></div>
      </div>
      <div class="optionDiv">
        <div class="optionCon"><span class="wrIcon"></span><p class="qtDetail">A. 对</p></div>
        <div class="optionCon"><span class="wrIcon"><img src="right_v1.png"/></span><p class="qtDetail">B. 错</p></div>
      </div>
    </div>
    <div class="answerDiv noBg">
      <div class="answerPtit">
        <span class="greenColor rightAnswerContent">错</span>
        <span class="greenColor stuAnswerContent">对</span>
        <span role="option">得<span class="font40"> 0 </span>分</span>
      </div>
    </div>
  </div>
</div>
</body></html>`

func TestParseCourseWorkReview(t *testing.T) {
	qs := parseCourseWorkReview([]byte(courseWorkReviewPage))
	if len(qs) != 3 {
		t.Fatalf("parsed %d questions, want 3", len(qs))
	}
	q := qs[0]
	if q.ID != "216131411" || q.Number != 1 || q.Type != 0 || q.TypeName != "单选题" {
		t.Fatalf("bad meta: %+v", q)
	}
	if q.Title != "国家安全是( )的根基。" {
		t.Fatalf("bad stem: %q", q.Title)
	}
	if q.Answer != "B" || q.CorrectAnswer != "B" || q.Correct == nil || !*q.Correct {
		t.Fatalf("bad answers: %+v", q)
	}
	if q.FullScore != 10 || q.Score != 10 {
		t.Fatalf("bad scores: full=%v got=%v", q.FullScore, q.Score)
	}
	if len(q.Options) != 2 || q.Options[1].Label != "B" || q.Options[1].Text != "民族复兴" {
		t.Fatalf("bad options: %+v", q.Options)
	}

	multi := qs[1]
	if multi.Type != 1 || multi.Number != 6 || multi.Answer != "AB" || !*multi.Correct {
		t.Fatalf("bad multi: %+v", multi)
	}

	judge := qs[2]
	if judge.Type != 3 || judge.Answer != "对" || judge.CorrectAnswer != "错" {
		t.Fatalf("bad judge answers: %+v", judge)
	}
	if judge.Correct == nil || *judge.Correct {
		t.Fatalf("wrong answer must not be marked correct")
	}
	if len(judge.Options) != 2 || judge.Options[0].Text != "对" || judge.Options[0].Label != "A" {
		t.Fatalf("bad judge options: %+v", judge.Options)
	}
	if judge.Score != 0 {
		t.Fatalf("judge score = %v, want 0", judge.Score)
	}
}

func TestCourseWorkReviewURL(t *testing.T) {
	intro := `var url = location.origin + _CP_ + '/work/phone/selectWorkQuestionYiPiYue?courseId=1&workAnswerId=2&workId=3&status=4&classId=4&ut=s';`
	m := courseReviewURLRe.FindString(intro)
	if m == "" || m[:len("/work/phone/")] != "/work/phone/" {
		t.Fatalf("bad review url match: %q", m)
	}
	intro2 := `_HOST_CP2_ + "/mooc-ans/work/phone/selectWorkQuestionYiPiYue?courseId=1&amp;workId=3"`
	if m := courseReviewURLRe.FindString(intro2); !strings.HasPrefix(m, "/mooc-ans/work/phone/selectWorkQuestionYiPiYue?courseId=1") {
		t.Fatalf("bad absolute review url: %q", m)
	}
}

func TestCourseWorkReportUnsubmitted(t *testing.T) {
	open := `<dl data="216131411"><span aria-label="未交"></span><dt class="nmuber_dt">未交</dt></dl>`
	if !courseWorkReportUnsubmitted(open) {
		t.Fatalf("an open attempt must be reported as unsubmitted")
	}
	graded := `<div id="questionBlock1"><span class="rightAnswerContent">B</span>` +
		`<span class="stuAnswerContent">B</span><span class="font40">10</span></div>`
	if courseWorkReportUnsubmitted(graded) {
		t.Fatalf("a graded report must not be reported as unsubmitted")
	}
}
