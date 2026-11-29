# Chaoxing API Notes (Task Points)

This file keeps only parameters, fields and interpretation rules. It contains no
cookies, tokens, accounts or captured request URLs. It was distilled from the
captures under `chaoxing-dashboard/temp` and trimmed to the scope of this Go
project.

## Document task points: job/document

A document task point (PDF / PPT / Word) is completed with a single GET. Unlike
videos, it does not need continuous heartbeats.

```
GET https://mooc1.chaoxing.com/mooc-ans/job/document
```

| Parameter | Source | Description |
| --- | --- | --- |
| `jobid` | `mArg.attachments[].jobid` | Document task ID |
| `knowledgeid` | Chapter ID (`mArg.defaults.knowledgeid`) | Same as `chapterId` |
| `courseid` | Course ID | |
| `clazzid` | Class ID | |
| `jtoken` | `mArg.attachments[].jtoken` | Top-level attachment field, not under `property` |

Required headers:

| Header | Value |
| --- | --- |
| `Referer` | `https://mooc1.chaoxing.com/ananas/modules/pdf/index.html` |
| `X-Requested-With` | `XMLHttpRequest` |
| `Accept` | `*/*` |

Response:

```json
{
  "msg": "考核点已经完成",
  "status": true
}
```

Only `status=true` means success; `msg` is suitable for logs. If the task is
already complete, the server also returns `考核点已经完成`.

## Document metadata: ananas/status

`/ananas/status/{objectid}` serves both videos and documents, but the response
fields differ.

```
GET https://mooc1.chaoxing.com/ananas/status/{objectid}
```

Video response (excerpt): `dtoken`, `duration`, `filename`, `status`.

Document response (excerpt):

| Field | Description |
| --- | --- |
| `filename` | File name |
| `pagenum` | Page count / slide count |
| `length` | File size in bytes |
| `pdf` | Server-converted PDF URL (signed) |
| `http` | Online reading URL (signed) |
| `download` | Download URL (signed, with expiry parameters) |
| `thumb` | Thumbnail base URL |
| `key` | Document content access key |
| `objectid` | Document objectId |
| `status` | Usually `success` |

Note: `pdf` / `http` / `download` are signed media URLs and often return 403
when opened directly in a browser. Do not expose them to the frontend; showing
`pagenum`, the file name and similar metadata is enough.

## mArg.attachments: document

Taken from `mArg = {...}` embedded in the HTML returned by
`GET /mooc-ans/knowledge/cards`.

```json
{
  "type": "document",
  "jobid": "1726388733664811",
  "otherInfo": "nodeId_1110722621-cpi_499714365",
  "jtoken": "fb03f2c681658d0d4faafb8a4754d949",
  "enc": "3c005f183106512e3d2e54776152a2d0",
  "mid": "3301360011261726388732995",
  "begins": 0,
  "ends": 0,
  "aid": 2188333384,
  "property": {
    "module": "insertdoc",
    "name": "2.1  压花艺术的定义及特点.pptx",
    "title": "2.1  压花艺术的定义及特点.pptx",
    "objectid": "d2294020746f9ceeadd9c697ea672862",
    "pagenum": "11",
    "size": 57919027,
    "hsize": "55.24 MB",
    "type": ".pptx",
    "retract": "false"
  }
}
```

| Field | Description |
| --- | --- |
| `type` | Always `document` |
| `jobid` | Task ID, used by `job/document` |
| `jtoken` | Required by the document completion endpoint |
| `enc` | Document encryption context (not directly used by the completion endpoint) |
| `mid` | Module instance ID |
| `otherInfo` | Chapter/user context, e.g. `nodeId_<chapterId>-cpi_<cpi>` |
| `property.objectid` | Document file ID, used by `/ananas/status` |
| `property.pagenum` | Total page count |
| `property.name` / `title` | Display name |
| `property.size` / `hsize` | Size in bytes / human-readable size |
| `property.module` | Usually `insertdoc` |

## mArg.attachments: workid (chapter quiz/assignment)

The current project only reads this type and never submits it. The fields stay
in the attachment parser so the feature can be extended later.

```json
{
  "type": "workid",
  "jobid": "work-14fac1d707224a7ba6d6db4d8e79fcc8",
  "enc": "60cb661a423cc60fc09cd1ee353294a5",
  "mid": "12261148077991726622685008",
  "aid": 2188333390,
  "job": true,
  "otherInfo": "nodeId_1110722621-cpi_499714365",
  "property": {
    "module": "work",
    "worktype": "workA",
    "workid": "14fac1d707224a7ba6d6db4d8e79fcc8",
    "title": "随堂测试",
    "jobid": "work-14fac1d707224a7ba6d6db4d8e79fcc8"
  }
}
```

| Field | Description |
| --- | --- |
| `type` | Always `workid` |
| `jobid` | Task ID with a `work-` prefix |
| `enc` | Quiz/assignment encryption parameter |
| `property.workid` | Associated ID without the prefix |
| `property.worktype` | For example `workA` |
| `property.title` | Display name (e.g. "随堂测试") |

## mArg.defaults (excerpt)

| Field | Description |
| --- | --- |
| `cpi`, `userid` | User cpi / numeric UID |
| `clazzId`, `courseid`, `knowledgeid` | Current class, course and chapter |
| `cardid`, `state` | Card ID / state |
| `reportTimeInterval` | Default video report interval in seconds, commonly `60` |
| `reportUrl` | Video heartbeat base URL `/mooc-ans/multimedia/log/a/{cpi}` |
| `openc`, `enc` | Study page URL parameters |
| `ktoken`, `mtEnc`, `defenc`, `qnenc` | Chapter context tokens |
| `captureInterval`, `startCapture`, `endCapture` | Face/random capture settings; not needed for normal watching |

## Course task-point completion: stu-job-info

Returns completion rates for several courses in one request. Suitable for the
course list page.

```
GET https://mooc2-ans.chaoxing.com/mooc2-ans/mycourse/stu-job-info
```

| Parameter | Description |
| --- | --- |
| `clazzPersonStr` | Comma-separated `clazzId_cpi` pairs |

Response:

```json
{
  "status": true,
  "jobArray": [
    {"clazzId": 129592747, "jobCount": 62, "jobFinishCount": 18, "jobRate": 29.0}
  ]
}
```

This endpoint only covers **in-progress** courses; ended courses are not present
in `jobArray`.

## Course task/resource totals: task/s/index

```
GET https://stat2-ans.chaoxing.com/stat2/task/s/index
    ?courseid=...&cpi=...&clazzid=...&ut=s&pEnc={jobEnc}
```

In the response HTML:

```html
<p class="tDec">共 138 个学习资源，包括<span>120</span>个任务点<span>20</span>个已完成</p>
<input type="hidden" id="enc" value="02971bfc1779b1e974b3ae5d811fd4dc">
```

- `pEnc` comes from `var jobEnc` on `study-data/index` (not the page's
  `var pEnc`).
- `enc` is used to build the study page URL and is not part of task
  submission.
- The three numbers are, in order: total learning resources, total task points
  and completed task points.

## Chapter quiz / assignment: work flow

The project supports **manual answering** of chapter quizzes; it never guesses
answers. The flow is:

```
GET  /mooc-ans/work/doHomeWorkNew?...        -> form tokens + questions
GET  /mooc-ans/work/selectWorkQuestionYiPiYue?... -> plain-text questions / previous answer
GET  /mooc-ans/work/validate?...             -> {"status":3} means ready
POST /mooc-ans/work/addStudentWorkNewWeb?... -> submit answers
```

`doHomeWorkNew` parameters:

| Parameter | Source |
| --- | --- |
| `courseId`, `classId`, `knowledgeid`, `cpi` | Course / chapter context |
| `workId` | `progress/detail` `workRelationId` |
| `oldWorkId` | `mArg.attachments[].property.workid` |
| `jobid` | `work-...` attachment job id |
| `enc` | `mArg.attachments[].enc` |
| `api=1`, `isphone=false`, `submit=false`, `mooc2=1`, `skipHeader=true`, `wMicroNodeId=0` | Fixed |

The response form contains the real submission target and hidden fields:

- `workAnswerId` / `answerId`: current attempt id.
- `totalQuestionNum`: a token, **not** the number of questions.
- `enc_work`: token used in the form action.
- `answer{qid}` / `answertype{qid}`: one hidden input per question.
- `answerwqbid`: set at submit time to all question ids, comma-separated with a
  trailing comma.

Question markup uses `.TiMu` / `.Zy_TItle` / `.Zy_ulTop`. Each option has a
`data` attribute and a visible label:

```html
<span class="num_option" data="C">A</span>
<a class="fl after">文化</a>
```

- `data` is the **submitted value**. For randomized choices it is the original
  letter (e.g. visible A = submit C); for judge questions it is `true` / `false`.
- The span text is only the visible label (A/B/C/D) and must not be submitted.
- The main page applies the `font-cxsecret` subset font to obfuscate text; keep
  the embedded `@font-face` and apply it when the review page is unavailable.
  `selectWorkQuestionYiPiYue` renders the same questions as plain text and is
  also the review page (previous answer, `marking_dui` / `marking_cuo`, score).

Submission form (in addition to the hidden fields above):

| Field | Value |
| --- | --- |
| `pyFlag` | empty for a real submit, `1` for temp save |
| `answer{qid}` | e.g. `A`, `ACD`; multiple choice letters are sorted |
| `answertype{qid}` | kept from the page (`0` single, `1` multi, ...) |
| `answerwqbid` | `qid1,qid2,` |

The POST URL also gets `ua=pc&formType=post&saveStatus=1&version=1` and must be
sent as an AJAX form request (`X-Requested-With: XMLHttpRequest`). The JSON
response has `status`, `msg`, `stuStatus` (`5` = below pass line, redo), `url`
and `backUrl`.

Limitations: image/formula content is reduced to text; captcha
(`validate status=2`) is not supported; answer correctness is never guessed.

## Implementation map

| Capability | Code |
| --- | --- |
| Document attachment parsing (`jtoken` / `pageNum`) | `cx/client.go` `normalizeAttachment` |
| Document task-point submission | `cx/client.go` `MarkDocument` |
| Document task execution | `cx/watch.go` `completeDocument` |
| Course completion rate | `cx/client.go` `StuJobInfo` + `main.go` `handleAccountCourses` |
| Course task/resource totals | `cx/client.go` `CourseSummary` + `handleAccountVideos` |
| Quiz/assignment fetch + plain-text merge | `cx/work.go` `FetchWork` |
| Quiz answer normalization + submit | `cx/work.go` `SubmitWork` / `buildWorkSubmitForm` |
| Quiz API endpoints | `main.go` `handleWorkPage` / `handleWorkSubmit` |
| Quiz UI | `web/app.js` `openWork` / `renderWork` / `submitWork` |
