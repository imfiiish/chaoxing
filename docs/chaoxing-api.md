# Chaoxing API Notes (Task Points)

This file records only parameters, fields and interpretation rules for the
Chaoxing endpoints used here. It contains no cookies, tokens, accounts or
captured request URLs.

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
| `checkMicroTopic` | fixed | `true` |
| `microTopicId` | `mArg.attachments[].microTopicId` | Usually absent; `documentJob.js` serialises the missing value as `undefined` |
| `courseEngineInfo` | fixed | `false` unless the page is inside the task engine |

Verified against `ananas/ueditor/documentJob.js` `finishJob()`:

```
/mooc-ans/job/document?jobid={0}&knowledgeid={1}&courseid={2}&clazzid={3}
  &jtoken={4}&checkMicroTopic=true&microTopicId={6}&courseEngineInfo=false
```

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

## Hyperlink task points: job/hyperlink

An outlink/external-link task point is completed by a single GET, like a
document. The link itself is never fetched. The ananas module lives at
`/ananas/modules/zt/hyperlink/index-pc.html`; its click handler calls:

```
GET https://mooc1.chaoxing.com/mooc-ans/job/hyperlink
    ?jobid=&knowledgeid=&courseid=&clazzid=&jtoken=
    &checkMicroTopic=true&microTopicId=<id|undefined>&courseEngineInfo=false
```

Same parameters and response as `job/document`:

```json
{ "msg": "添加考核点成功", "status": true }
```

Attachment (`mArg.attachments[]`):

```json
{
  "type": "hyperlink",
  "jobid": "1758787909589891",
  "otherInfo": "nodeId_1207858073-cpi_590049189",
  "jtoken": "4ef31843b9985cdb2dfb1bb80acda5bf",
  "enc": "6504fc8d347f7c1253437df9449998cc",
  "property": {
    "module": "hyperlink",
    "jobid": "1758787909589891",
    "linkType": 1,
    "href": "https://hxszjc.hxedu.com.cn/pheiwxpress/supportWxUrl?studyId=...",
    "title": "常见消防安全类型",
    "textValue": "常见消防安全类型",
    "type": "text",
    "target": "_blank"
  }
}
```

The progress API reports these as `type: "超链接"` with a normal `jobId`
(no `work-` prefix, no `workRelationId`). The `templates` in
`ueditor.parse.js` render `modules/zt/hyperlink/index-pc.html`, so
`/ananas/modules/hyperlink/...` does **not** exist.

## Reading task points: job/readv2

A 阅读 task point (the `insertreadV2` module) is completed with a single GET,
like a document; the reading page itself is never opened.

```
GET https://mooc1.chaoxing.com/mooc-ans/job/readv2
    ?jobid=&knowledgeid=&courseid=&clazzid=&jtoken=
    &checkMicroTopic=true&microTopicId=0&courseEngineInfo=false
```

| Parameter | Source | Description |
| --- | --- | --- |
| `jobid` | `mArg.attachments[].jobid` | `read-<id>` task ID |
| `knowledgeid` | Chapter ID (`mArg.defaults.knowledgeid`) | Same as `chapterId` |
| `courseid`, `clazzid` | Course / class IDs | |
| `jtoken` | `mArg.attachments[].jtoken` | Top-level attachment field |
| `checkMicroTopic` | fixed | `true` |
| `microTopicId` | `mArg.attachments[].microTopicId` | Defaults to `0` (the module starts at `0`, unlike documentJob.js's `undefined`) |
| `courseEngineInfo` | fixed | `false` unless inside the task engine |

Verified against `ananas/modules/read/indexV2.html` `finishJob()`. Required
`Referer` is that iframe URL (with its `?v=` cache-busting suffix):

```
https://mooc1.chaoxing.com/ananas/modules/read/indexV2.html?v=2026-0227-1121
```

Response:

```json
{ "msg": "添加考核点成功", "status": true }
```

Attachment (`mArg.attachments[]`), from a real course:

```json
{
  "type": "read",
  "jobid": "read-204574651",
  "otherInfo": "nodeId_1223637997-cpi_492422390",
  "jtoken": "<jtoken>",
  "enc": "<enc>",
  "mid": "5209054846081566970823477",
  "property": {
    "_jobid": "read-204574651",
    "jobid": "read-204574651",
    "id": "204574651",
    "mid": "5209054846081566970823477",
    "module": "insertreadV2",
    "read": true,
    "title": "设计商业模式内容介绍",
    "author": "周燕",
    "coverurl": "http://p.ananas.chaoxing.com/star3/origin/....jpg"
  }
}
```

The progress API reports these as `type: "阅读"` and job IDs prefixed with
`read-`. Marking one complete flips `status0` to `1` and `completeTime`.

The older `insertread` module (`/ananas/modules/read/index.html`) is a different
flow: its iframe opens `/mooc-ans/api/work?api=1&workId=&jobid=&needRedirect=true&type=read`,
so the `job/readv2` completion above only applies to `insertreadV2`.


## Live replay task points: insertlive

A 直播 task point (`insertlive`) is watched on `zhibo.chaoxing.com`; there is
no one-shot completion request. The course task flips to finished only after
the live service accumulates enough replay watch time.

### Attachment

The progress API reports these as `type: "直播"` with a `live-<id>` job id.
The chapter card carries the playback parameters:

```json
{
  "type": "live",
  "jobid": "live-8000292482101802",
  "otherInfo": "nodeId_1264422222-cpi_499714365",
  "authEnc": "...",
  "liveSetEnc": "...",
  "liveDragEnc": "...",
  "liveSwDsEnc": "...",
  "aid": 2444968295,
  "enc": "...",
  "property": {
    "module": "insertlive",
    "title": "形势与政策 第一次直播",
    "liveId": 8000292482101802,
    "streamName": "LIVENEW...",
    "vdoid": "vdoid...",
    "jobid": "live-8000292482101802",
    "live": true
  }
}
```

### Playback state: ananas/live/liveinfo

```
GET https://mooc1.chaoxing.com/ananas/live/liveinfo
    ?liveid=<property.liveId>&userid=<defaults.userid>
    &clazzid=&knowledgeid=&courseid=&jobid=<live-...>&ut=s
```

The response has `temp.data`:

| Field | Meaning |
| --- | --- |
| `duration` | Replay length in seconds |
| `playbackTimelong` | Watch time this user has accumulated, **milliseconds** |
| `percentValue` | `playbackTimelong / duration` as 0-100 |
| `liveStatus` | `4` means the live has ended (replay is available) |
| `ifReview` | `0` for replay, `1` when review is disabled |
| `liveId` | Internal live id used by `zhibo` (different from `property.liveId`) |
| `u` (top level) | Token used by `zhibo` watch-position calls |

Task-point completion is based on the live module's `rt` ratio, normally `0.9`:
the target is `duration * rt`.

### Watch heartbeats: zhibo saveTimePc

The playback page calls this once with `isStart=0`, then every 30 seconds with
`isStart=1`:

```
GET https://zhibo.chaoxing.com/saveTimePc
    ?streamName=<property.streamName>&vdoid=<property.vdoid>
    &userId=<defaults.userid>&isStart=0|1&t=<unix ms>&courseId=<courseid>
```

`t` is a millisecond timestamp. The service credits **real elapsed time**
between heartbeats, not a submitted watch position, so a replay cannot be
fast-forwarded by sending a large `t` or by calling the endpoint in a tight
loop. Heartbeats must continue for the remaining duration. Watch time is
cumulative per user and the service returns:

```json
{"result":1,"msg":"","data":{"accepted":true,"live":{"livestatus":4,"playback":true,"duration":3490}}}
```

The playback page also sends `/apis/live/put/watchMoment` for local resume
position, but it does not add watch time. `/mooc-ans/live/relation` only records
the course/live relation and is not needed for the replay watch-time path.

## Reading minutes: multimedia/readlog

Completing a 阅读 task point (`job/readv2`) only flips the task-point status.
The course's 阅读累计 minutes come from the reading page, which reports its
scroll position through `multimedia/readlog`:

```
GET https://mooc1.chaoxing.com/mooc-ans/multimedia/readlog
    ?courseid=<topic id>&chapterid=<portal chapter>&height=<px>&h=<scroll px>
    &_from_=<token>
```

The flow is:

1. `GET /mooc-ans/readv2job/preview?jobid=&djobid=&type=read&knowledgeid=&ut=s&isphone=false&clazzId=&enc=&utenc=&courseid=`
   returns a page that opens the topic portal. It contains
   `var from = "..."` and the encrypted portal id:
   `id = "xw...==";`
2. `GET /mooc-ans/zt/portal/<encrypted id>?_from_=<from>` contains
   `var ctid = <chapterid>;` (the first portal chapter).
3. `logs.js` then sends `readlog` immediately and every 5 seconds while the
   scroll position changes. `courseid` is the topic id from
   `mArg.attachments[].property.id` (for example `204574651`).

The server aggregates the intervals between logs into the course's reading
minutes. `stat2/task/s/index` explicitly says **数据次日更新**, so today's logs
do not change `累计阅读 X 分钟 / 要求时长 Y 分钟` until the next day. The
preview page shows the same rule for "您的阅读总时长（当天阅读时长，次日更新）".

`readlog` is sent while the reading page is open: `h` is the scroll position in
pixels and `height` the document height. Only `insertreadV2` topics expose this
readlog context.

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
when opened directly in a browser; `pagenum`, `filename` and similar metadata
are safe to read.

## Chapter study page and cards

The chapter page is loaded in two steps: `studentstudyAjax` returns the card
shell (and `#cardcount`), then `knowledge/cards` is loaded once per card
(`num` is 0-based) and embeds `mArg`.

```
GET https://mooc1.chaoxing.com/mooc-ans/mycourse/studentstudyAjax
    ?courseId=&clazzid=&chapterId=&cpi=
    &verificationcode=&mooc2=1&toComputer=false&microTopicId=0
    &editorPreview=0&isPreviewVideo=false&videoWidth=0&videoHeight=0
    &targetVideoJobId=&cardIndex=0

GET https://mooc1.chaoxing.com/mooc-ans/knowledge/cards
    ?clazzid=&courseid=&knowledgeid=&num=&ut=s&cpi=
    &v=2025-0424-1038-4&mooc2=1&isMicroCourse=false&editorPreview=0&crossId=0
```

The study page builds the cards URL with `v=2025-0424-1038-4` and
`crossId=0`; the server currently serves the same `mArg` for older `v` values,
but keep them in sync with the page.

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

Attachment for a chapter quiz/assignment. The quiz entry points are described
under [Chapter quiz / assignment: work flow](#chapter-quiz--assignment-work-flow).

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

## mArg.attachments: other module types

`type` is the module family, not the progress-API task type. Two mismatches are
worth remembering:

| `mArg.attachments[].type` | `property.module` | Progress-API `type` | Notes |
| --- | --- | --- | --- |
| `video` | `insertvideo` | 视频 | `attDuration`, `property.rt`, `isPassed`, `headOffset` |
| `video` | `insertaudio` | 音频 | No `attDuration` / `property.rt`; rate falls back to `otherInfo` `-rt_d` → `0.9`, duration comes from `/ananas/status` |
| `document` | `insertdoc` | 文档 | `jtoken`, `enc`; `property.pagenum` is a string |
| `read` | `insertreadV2` | 阅读 | `property.id` is the book id; `jtoken`, `enc`; no `objectId` |
| `workid` | `work` | 章节测验 | `property.workid` + `worktype`; see work flow |
| (missing) | `insertbbs` | 讨论 | No `jobid`/`objectid`; not a task point |

## mArg.defaults (excerpt)

| Field | Description |
| --- | --- |
| `cpi`, `userid` | User cpi / numeric UID |
| `clazzId`, `courseid`, `knowledgeid` | Current class, course and chapter |
| `cardid`, `state` | Card ID / state |
| `reportTimeInterval` | Default video report interval in seconds, commonly `60` |
| `reportUrl` | Video heartbeat base URL `/mooc-ans/multimedia/log/a/{cpi}` |
| `ktoken`, `mtEnc`, `defenc`, `qnenc` | Chapter context tokens |
| `captureInterval`, `startCapture`, `endCapture` | Face/random capture settings; not needed for normal watching |

`defaults` does **not** contain `enc` or `openc`. The course `enc` comes from
`id="enc"` on `stat2/task/s/index`, `openc` from `var openc` on
`stat2/study-data/index`. The heartbeat `userid` is `defaults.userid` (use it
before falling back to the SSO uid).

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

Endpoints used for reading and submitting chapter quizzes:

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
- The main page applies the `font-cxsecret` subset font to obfuscate text: the
  HTML carries rare characters (e.g. `夰国夳产党`) and the embedded `@font-face`
  maps those code points onto the glyphs of the real characters, so the page
  looks correct but copying yields garbage.
- The subset font is a Source Han Sans (Noto Sans CJK) subset, so each glyph can
  be identified by rasterising it and comparing it with a reference CJK font.
- `selectWorkQuestionYiPiYue` renders the same questions and is also the review
  page (previous answer, `marking_dui` / `marking_cuo`, score). It is not always
  plain text - graded pages can carry the same anti-copy font, so decode
  whenever the page embeds one instead of trusting the review text.

Entry points:

| Situation | URL |
| --- | --- |
| numeric `workId` known (progress API) | `GET /mooc-ans/work/doHomeWorkNew?courseId=&workId=&oldWorkId=&jobid=&enc=&cpi=&knowledgeid=&classId=...` |
| only the hex `workid` (knowledge-point quiz, `worktype=workA`) | `GET /mooc-ans/api/work?api=1&workId=<hex>&jobid=work-<hex>&originJobId=work-<hex>&needRedirect=true&skipHeader=true&knowledgeid=&ktoken=&cpi=&ut=s&clazzId=&enc=&courseid=` |

- The 32-hex id in `mArg.attachments[].property.workid` is the *work uuid*; it is
  what `oldWorkId` expects and what `work-<uuid>` job ids are built from, but it
  is not the numeric `workId`.
- `worktype=workA` quizzes that live in a normal chapter **do** report a numeric
  `workRelationId` in `stat2/task/s/progress/detail`, so `doHomeWorkNew` works
  directly. Only hex-only attachments (knowledge-point quizzes,
  `workRelationId: 0`) need `api/work`.
- The real work module builds `api/work` with just
  `api=1&workId=&jobid=&originJobId=&needRedirect=true&skipHeader=true`, but a
  replay of exactly that set is rejected (403) for already-attempted quizzes;
  the extra `knowledgeid/cpi/ut/clazzId/enc/mooc2/courseid/ktoken` parameters
  make the 302 reliable.
- `api/work` 302s to `doHomeWorkNew?...&workId=<numeric>&workAnswerId=<id>`, so
  the redirect target is both the page to parse and the parameter source for the
  review request. `ktoken` comes from `mArg.defaults.ktoken` in
  `knowledge/cards`; `utenc` (from the study page) is accepted and only needed
  by some accounts.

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
(`validate status=2`) is not supported.

### Progress API rate limit

`stat2/task/s/progress/detail` is paginated by 16 chapters and answers with an
HTML challenge page ("提示页面") when a course is paged too fast (a 118-chapter
course is 8 requests). Numbers above 16 for `pageSize` are rejected (empty
result), so the only options are pacing and caching:

- 200–340ms jitter between pages,
- retry the failed page with a fresh `pEnc` token (re-read `/study-data/index`),
  up to 3 attempts with a 1.5/3/4.5s backoff,
- reuse the last successful page list instead of re-reading the whole course;
  a second full read within a short window is challenged as well.

## Course-level assignment (作业 tab): phone work module

Assignments reported by `stat2/work-stastics/stu-works` with `chapterId=0`,
`workType=0` and no `jobid` are **not** chapter attachments: `progress/detail`
has no entry for them, and `doHomeWorkNew` / `api/work` answer 403
(`很抱歉，您没有权限访问这个页面`). They are only served by the phone work
module:

```
GET  /mooc-ans/work/stu-work?courseId=&classId=&cpi=
       -> list of all assignments; each <li data="...android/mtaskmsgspecial?...">
          carries taskrefId (= wrId) and enc_task (32 hex)
GET  /mooc-ans/android/mtaskmsgspecial?taskrefId=<wrId>&msgId=0&courseId=&userId=&clazzId=&type=work&enc_task=
       -> 302 to /mooc-ans/work/phone/task-work?...&enc_task=
GET  /mooc-ans/work/phone/task-work?...
       -> intro page; jump() contains
          /work/phone/doHomeWork?courseId=&workId=<wrId>&classId=&cpi=&enc=<32 hex>&...
GET  /mooc-ans/work/phone/doHomeWork?courseId=&classId=&cpi=&workId=<wrId>&knowledgeid=0
        &enc=&mooc=1&source=0&index=<n>&checkIntegrity=true[&workAnswerId=<id>]
       -> one question per page; the first call (no workAnswerId) creates the
          attempt and returns workRelationAnswerId / encWork / enc
POST /mooc-ans/work/phone/doNormalHomeWorkSubmit?tempSave=true|false
```

- Page markup differs from the desktop quiz page:

  | part | markup |
  | --- | --- |
  | type/number | `<h2 class="titType">6. 多选题</h2>` |
  | stem | `<div class="ans-cc ..."><p>…</p></div>` |
  | single | `<span data="answer{qid}" class="choose check" orichoice="A">A</span>` + `<div id="A" class="centerSpan"><p>text</p></div>` |
  | multiple | `<span data="{qid}" class="dxcheck" orichoice="A">A</span>`; submit field is `answers{qid}` |
  | judge | `<span data="true" class="check fl" aria-label="A.对">A</span>`; value is `true` / `false` |

- Hidden inputs per page: `workRelationAnswerId`, `knowledgeid`, `enc`,
  `encWork`, `source`, `courseId`, `workRelationId`, `classId`, `workTimesEnc`,
  `answer{qid}`, `type{qid}`, `score{qid}`, `questionId`, `index`, `tempSave`.
  Saving one question = POST that form with `tempSave=true`; the final question's
  POST uses `tempSave=false` and returns `status` / `stuStatus` / `msg`.
- **The current question number is server-session state, stored behind the
  `jrose` cookie.** The first request of a session honours `index`; every later
  request returns the pinned question, so `index=1..n` all come back as question
  1 unless each request uses a new session. Read every page with a throwaway
  client that shares the login cookies but not `jrose`; do the same for each
  `tempSave` POST (a save is accepted from any session).
- Reading a never-opened assignment creates an empty attempt: the works list
  flips from `status=8` (未查看) to `status=6` (已保存). Reading does not write
  answers; only the submit path does.
- A submitted assignment keeps the intro page but swaps the button for 查看详情
  and `look()` points at the report:

```
GET /mooc-ans/work/phone/selectWorkQuestionYiPiYue?courseId=&workAnswerId=&workId=<wrId>&knowledgeId=0&status=4&classId=&mooc=1&ut=s
     -> "作业报告": score, hidden times=<attempt index>, answer-card numbers
GET /mooc-ans/work/phone/selectWorkQuestionYiPiYue?courseId=&classId=&workAnswerId=&workId=&mooc=&ut=s&isReport=false&times=<times>
     -> "作业详情": every question in one page
```

  Each question is a
  `<div class="slideHeight ... singleQuesId" id="questionBlock{qid}" qType="0">`
  block with `<div class="stemDiv">{n}.<span class="stemGray">(单选题，10 分)</span>`
  + `qtContent`, options in `div.qtDetail` (or `p.qtDetail` for 判断题) and an
  `answerDiv` carrying `rightAnswerContent`, `stuAnswerContent` and
  `得<span class="font40"> N </span>分`. There is no `submitTest` form, so a
  missing form on the paper page means "submitted - read the report instead".
- A redoable attempt uses `doHomeWork?...&status=1&workAnswerId=` (the redo
  entry) and answers "不允许重做" when no attempts are left.
