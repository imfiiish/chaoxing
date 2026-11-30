# 实测对照：本项目 vs chaoxing.com（2026-11-30）

用真实账号（`accounts.json` 第 1 个）对
`*.chaoxing.com` 做了一轮**只读**抓取，把本项目发出的每个请求与真实网页
（学习页 JS / `studyData.js` / `task.js` / `videojs-ext` / `documentJob.js` /
work 模块）实际发出的请求逐项对比，并用项目自己的解析器回放了抓到的
HTML/JSON。

- 抓取脚本：`/tmp/cxprobe/probe*.py`（uv venv + httpx + cryptography），
  结构化结果在 `report*.json`；原始响应目录 `raw/` 已清理，重跑脚本即可重建。
- 临时用来回放固定的 Go 测试（`cx/zz_live_probe_test.go`）依赖这些 `raw/` 文件，
  验证完已删除；仓库里保留的是 `cx/client_test.go` 中不依赖网络的单元测试。
- 另外把项目本身编译到 `/tmp/cxprobe/cxprobe-bin`，用 `PORT=8099` 起服务，
  通过它自己的 HTTP API 走了一遍登录→课程→任务点→章节测验，确认端到端可用。
- 没有发任何视频心跳、没有提交测验、没有刷任务点；唯一一次写请求是对
  **已经完成**的文档任务点调用 `job/document`（服务端只会回“考核点已经完成”）。

---

## 一、结论摘要

| # | 出入 | 影响 | 位置 |
|---|------|------|------|
| 1 | `knowledge/cards` 的 `v` 落后一个小版本（`2025-0424-1038-3`），且没有 `crossId`；线上学习页 iframe 是 `2025-0424-1038-4&crossId=0` | 实测同一章节两者返回的 `mArg` 完全一致，暂不影响，但属于版本漂移 | `cx/client.go:1380` |
| 2 | `studentstudyAjax` 少发 9 个参数（`verificationcode/mooc2/toComputer/microTopicId/editorPreview/isPreviewVideo/videoWidth/videoHeight/targetVideoJobId/cardIndex`） | 实测仍返回 `cardcount` 和卡片，暂不影响 | `cx/client.go:1343` |
| 3 | `job/document` 少发 `checkMicroTopic=true&microTopicId=…&courseEngineInfo=false` | 对已完成任务点实测两种参数都返回 `status:true`；未完成的任务点未验证 | `cx/client.go:1524` |
| 4 | `task/s/index` 的“超过全班”两个正则匹配不到线上模板 | `videoOverPercent/readOverPercent` 永远是 0（后端字段形同虚设） | `cx/client.go:848,851` |
| 5 | 章节测验列表的 `total` 把章节分组行也 count 了（实测 total=26，真实测验 18 条） | UI 数字偏大 | `cx/dashboard.go:338` |
| 6 | 视频心跳只在 Video 时该带的 `attDuration/attDurationEnc` 也给 Audio 带了；没带真实播放器的 `Content-Type: application/json` | 服务端忽略，无影响 | `cx/client.go:1600+` |
| 7 | 视频心跳的 `userid` 取 `puid`（本项目 `Me.UID`），真实播放器取 `mArg.defaults.userid` | 本账号两者相同，换账号可能不同 | `cx/watch.go` `base.UserID` |

后端核心链路（登录、课程、任务点、进度、文档、视频心跳签名、章节测验打开/提交）
**与真实请求一致**，解析器在真实数据上全部通过。

---

## 二、完全对得上的部分

| 请求 | 真实页面实际发的 | 本项目 | 结果 |
| --- | --- | --- | --- |
| `GET /login?fid=&newversion=true…` | 浏览器先打开登录页 | 一致 | 200；实测直接 POST 也能登录，这一步只是补 Cookie |
| `POST passport2/fanyalogin` | `fid=-1&uname=<AES>&password=<AES>&refer=https%3A%2F%2Fwww.chaoxing.com%2F&t=true&forbidotherlogin=0&validate=&doubleFactorLogin=0&independentId=0&independentNameId=0` | 完全一致 | `{"url":"…","status":true}` |
| `GET sso…/userLogin4Uname.do` | AJAX GET | 一致 | `msg.puid/fid/uname/name/schoolname/pic` |
| `GET mooc1-api/mycourse/backclazzdata` | 无参数，Referer `i.chaoxing.com/base` | 一致 | 18 门课；`content.course.data[0]` 假设成立；`teacherfactor/studentcount/state/roletype` 都在 |
| `GET mooc2-ans/…/stu-job-info` | `clazzPersonStr=<clazz_cpi,…>` | 一致 | 只返回 `state=0` 的 2 门在修课程 |
| `GET stat2/study-data/index` | `courseid&clazzid&cpi`，普通页面请求 | 一致 | `#pEnc`/`jobEnc`/`openc`/`mixtureType`/`isDigitalTextbook`/`v`/4 个 bool/`exam*Num` 全部命中；`#enc-ut` 实测为空，本项目的 `noUT` 处理是对的 |
| `GET stat2/task/s/index` | `courseid&cpi&clazzid&ut=s&pEnc=<jobEnc>`（`studyData.js` 的 `toTask()`） | 一致（优先 `JobEnc`） | 130 资源 / 126 任务点 / 50 已完成；`enc`、累计观看 116 分钟、总时长 420 分钟 |
| `GET stat2/task/s/progress/detail` | `ut=s&page&pageSize=16&status=0` + `pEnc`（task 页 `#pEnc` 实测就是 `jobEnc`） | 一致 | 8 页 / 126 条；章节会跨页重复（第 1、2 页都含章节 1190997000），任务点 jobId 不重复 → 本项目 `handleAccountVideos` 按 chapter 合并是必要的 |
| `GET mooc1/mycourse/studentstudyAjax` | 12 个参数（见第一节） | 少 9 个 | 仍返回 HTML，`#cardcount=2` |
| `GET mooc1/mooc-ans/knowledge/cards` | `clazzid/courseid/knowledgeid/num/ut=s/cpi/v=2025-0424-1038-4/mooc2=1/isMicroCourse=false/editorPreview=0/crossId=0` | 少 `crossId`、`v` 差个小版本 | `mArg.attachments`、`mArg.defaults` 解析正确 |
| `GET mooc1/ananas/status/{objectid}` | `k=<fid>&flag=normal&ro=0&_dc=<ms>` | 一致 | 视频：`dtoken/duration`；文档：`pagenum/pdf/download`（无 dtoken）；音频：`dtoken/duration` |
| 视频/音频心跳 | `reportUrl/<dtoken>?clazzId=&playingTime=&duration=&clipTime=start_end&objectId=&otherInfo=&jobid=&userid=&isdrag=&view=pc&enc=md5&rt=&[videoFaceCaptureEnc=&dtype=]&_t=&[attDuration=&attDurationEnc=&]courseEngineInfo=` | 参数集合一致；签名 `[clazzId][userid][jobid][objectId][playingTime*1000][d_yHJ!$pdA~5][duration*1000][start_end]` 与 `videojs-ext` 完全一致 | 未发心跳请求，纯静态比对 |
| `GET pdf` 模块完成 | `/mooc-ans/job/document?jobid&knowledgeid&courseid&clazzid&jtoken&checkMicroTopic=true&microTopicId&courseEngineInfo=false`（`documentJob.js` `finishJob()`，`Ext.Ajax.request`） | 少后 3 个参数 | 已完成任务点：两种都返回 `{"msg":"考核点已经完成","status":true}` |
| 章节测验入口 | 数字 `workId` → `doHomeWorkNew`；只有 hex 的 `workid` → `api/work?api=1&workId=&jobid=&originJobId=&needRedirect=true&skipHeader=true` | 参数更全（`knowledgeid/cpi/clazzId/enc/mooc2/courseid/ktoken`…） | `doHomeWorkNew` 正常返回试卷；本项目 `api/work` 的加参数版本 302→试卷/评阅页，而照抄模块 URL 的极简参数回放反而 403（保留本项目参数更稳） |
| `GET mooc-ans/work/doHomeWorkNew` | 试卷页，隐藏域 `workAnswerId/answerId/totalQuestionNum(令牌)/enc_work/answer{qid}/answertype{qid}/answerwqbid(提交时才填)` | 一致 | 5 题 / 100 分 / `status=待完成` / 表单 action 带 `token&workid&knowledgeid&…` |
| `GET mooc-ans/work/validate` | `classId&courseId&knowledgeId&cpi`（`cache:false` → `_`） | 一致 | `{status:3}` 可作答 |
| `POST addStudentWorkNewWeb?…&ua=pc&formType=post&saveStatus=1&version=1` | 表单全部隐藏域 + `pyFlag=""` + `answer{qid}` + `answerwqbid=qid1,qid2,`，AJAX | 一致（`buildWorkSubmitForm`/`workSubmitURL`） | 未提交 |
| 综合成绩 | `overall-score/stu-score` + `mobile/study/rank` + `stu-work-score-detail` POST + `score/detail` POST | 一致 | 权重/我的分/班均/排名/总人数均解析到 |
| 学习记录模块 | `study-data/{job,work,test,point,groupTask,weekPv,videoTest,score,live,cxclass,self-exam,sign,nearTask,behindTask,weekTask,importWeekTask,ai-evaluate-stat,studyTaskRemind}` | 与 `studyData.js` 的路径/参数/GET-POST 完全一致 | 17 个模块全部返回数据（`sign` 是 POST 表单，`point/live/cxclass` 是 POST） |
| 手机端签到/活动 | `getUserStat2`、`getActiveList`、`active/student/activelist`、`active/getData` | 一致 | 返回结构命中；`getActiveList` 本课程返回 `result:0 无此用户数据`（真实页面同样如此） |

### 用项目自己的解析器回放真实响应

- `StatContext`：`pEnc/jobEnc/openc/mixtureType/isDigitalTextbook/v`、4 个 bool、2 个 exam 数字全部命中。
- `CourseSummary`：`130/126/50`、`enc`、`116/420`；`videoOver/readOver` 无匹配（见第三节）。
- `progressTask.videoTask`：`status0=1 → finished=true/progress=100`；`jobId` 线上是字符串，`workRelationId` 为 `null` 时 `int64` 也能解。
- `normalizeAttachment`：
  - 视频：`attDuration=258`、`property.rt=0.7`、`headOffset/playTime/videoFaceCaptureEnc/attDurationEnc/isPassed` 都在；`otherInfo` 里的 `&courseId=` 被正确去掉。
  - 文档：`jtoken/enc/mid/property.pagenum("1")` 正确。
  - 音频：附件 `type` 是 **`video`**、`property.module=insertaudio`，没有 `attDuration/rt`；`otherInfo` 为 `-rt_d-…`，本项目的 `attRTRe` 回退得到 `0.9`，再看 `/ananas/status` 拿 `duration=45`、`dtoken`，逻辑成立。
- 章节测验：`parseWorkPage` 得到 5 题、100 分、`SubmitURL`、`workAnswerId=<id>`、`totalQuestionNum` 令牌、`enc_work`；`font-cxsecret` 是 16.6 KB 的 `data:` TTF，`deobfuscateWork` 解码 5/5、`missing=0`（“党的十八大以来，以习近平同志为核心的党中央围绕建设什么样的长期执政的马克思主义政党…”）；`selectWorkQuestionYiPiYue` 为空时回退到原页面，合并正常。
- 通过项目自己的服务：`/api/accounts/{id}/courses`、`/videos`、`/overview`、`/works`、`/exams`、`/chapter-exams`、`/signs`、`/activities`、`/attachments`、`/works/{jobId}` 全部 200，无一个模块报错。

---

## 三、逐条出入

### 1. `knowledge/cards` 版本号与 `crossId`（低）

真实学习页 iframe：

```
/mooc-ans/knowledge/cards?clazzid=…&courseid=…&knowledgeid=…&num=…&ut=s&cpi=…
  &v=2025-0424-1038-4&mooc2=1&isMicroCourse=false&editorPreview=0&crossId=0
```

本项目 `cx/client.go:1374-1384` 发的是 `v=2025-0424-1038-3`，没有 `crossId`。
对同一章节分别请求 `-3` 和 `-4&crossId=0`，`mArg`（含 attachments/defaults）逐字节相同。
建议对齐线上值，避免将来模板切换时踩坑：

```go
"v":       {"2025-0424-1038-4"},
"crossId": {"0"},
```

### 2. `studentstudyAjax` 少参数（低）

真实页面（学习页 `jQuery.get`）：

```js
courseId, clazzid, chapterId, cpi,
verificationcode, mooc2:1, toComputer, microTopicId:"0",
editorPreview:'0', isPreviewVideo:'false',
videoWidth:'0', videoHeight:'0', targetVideoJobId:'', cardIndex:'0'
```

本项目只发前 4 个。实测服务端照常返回带 `#cardcount` 的 HTML，
所以可以不改；如果要“像浏览器”，把 `mooc2=1&editorPreview=0&microTopicId=0`
之类补上即可。

### 3. `job/document` 少参数（低-中）

`ananas/ueditor/documentJob.js` 的 `finishJob()`：

```
/mooc-ans/job/document?jobid={0}&knowledgeid={1}&courseid={2}&clazzid={3}
  &jtoken={4}&checkMicroTopic=true&microTopicId={6}&courseEngineInfo=false
```

本项目 `MarkDocument` 只发前 5 个。对**已完成**的文档实测两种参数都回
`考核点已经完成`，说明服务端不强制；但对未完成任务点没有验证（不想改账号状态）。
建议补齐（`microTopicId` 通常为空/`undefined`，`documentJob.js` 就是直接拼
`item.microTopicId`）：

```go
"checkMicroTopic":  {"true"},
"microTopicId":     {""},      // 有值时可从 attachment 取
"courseEngineInfo": {"false"},
```

### 4. “超过全班”字段永远匹配不到（低，但会误导 UI）

线上 `task/s/index`（统计页）只渲染“累计观看 116 分钟 / 总时长 420 分钟 /
累计阅读 0 分钟 / 要求时长 0 分钟”，**没有 “超过全班 xx%” 字样**，
所以

```go
taskVideoOverRe = `累计观看视频[^<]*?超过全班\s*([0-9.]+)%`
taskReadOverRe  = `累计阅读[^<]*?超过全班\s*([0-9.]+)%`
```

在真实页面上 `FindStringSubmatch == nil`，`VideoOverPercent/ReadOverPercent`
永远是 0（实测 `courseSummary` 两个字段都是 0）。这两个字段可以删掉，
或在模板带该文案时才展示。

### 5. 章节测验总数偏大（低）

`/chapter-exam/s/tests/data` 的 `results` 里混有两种行：

- 章节分组行：`{avgScore,rootId,name,identif,end,begin}`
- 测验行：`{workId,title,actualScore,statusStr,workAnswerId,chapterId,…}`

本项目用 `if _, ok := row["workId"]; !ok { continue }` 过滤是对的（18 条），
但 `total` 用的是 `len(results)`（26），所以 UI 显示 26。改成 `len(items)`。

### 6/7. 视频心跳的两处小差异（无影响）

- 真实播放器 `videojs-ext` 对 Video 才追加 `&attDuration=&attDurationEnc=`，
  Audio 不带；本项目 Audio 也会带上（值为 0/duration）。
- 真实播放器的 GET 额外带 `Content-Type: application/json`；本项目不带。
- 真实播放器签名里的 `userid` 来自 `mArg.defaults.userid`；本项目用
  `me.UID`（= `msg.puid`）。本账号 `defaults.userid == puid`，
  但语义上应优先用 `defaults.userid`，避免个别学校 `puid/uid` 不一致时签名错。

---

## 四、`docs/chaoxing-api.md` 需要修正的地方

1. **`mArg.defaults` 表**里写了 `openc`、`enc`，真实 `defaults` 没有这两个键
   （`enc` 在 `task/s/index` 的 `#enc`，`openc` 在 `study-data/index` 的 `var openc`）。
2. **“Knowledge-point quizzes report `workRelationId: 0` … `api/work` is the only way in”**：
   实测普通章节里 `worktype=workA` 的测验在 `progress/detail` 里
   `workRelationId` 是数字（57648492 / 56817242 …），`doHomeWorkNew` 直接可用；
   hex-only（`workRelationId=0`）才是 `api/work` 的场景。
3. **音频任务点没有记录**：`progress.type = "音频"`，但 `cards` 里的附件
   `type = "video"` + `property.module = "insertaudio"`，且没有 `attDuration/rt`，
   只能靠 `otherInfo` 的 `-rt_d` 回退 + `/ananas/status` 的 `duration`。
4. **`job/document` 参数表**少 `checkMicroTopic/microTopicId/courseEngineInfo`。
5. **章节测验入口**：真实 work 模块的 `api/work` 只带 6 个参数；本项目额外带
   `ktoken/knowledgeid/...` 才能稳定 302（照抄极简参数回放会 403），文档可注明“多加参数更稳”。
6. **`mArg.attachments` 视频样例** 中 `otherInfo` 的 `-rt_0.7` 说明 `normalizeAttachment`
   的 `-rt_([1d])` 回退只在没有 `property.rt` 时用；真实值可能是 `0.7/1/d`，
   现有代码优先读 `property.rt`，所以没问题，但正则只能识别 `1/d`，别把它当通用解。

---

## 五、没能验证 / 需要留意的

- 视频心跳、测验提交、未完成文档的 `job/document` 没有真发（会改账号状态）。
  心跳参数与签名是拿线上 `videojs-ext.min.js` 反混淆后逐项比对的。
- `progress/detail` 的 `pageSize>16` 被拒和 202 风控页没有复现（本次约 150 次请求、
  按 200–340ms 节流，全程 200；`ErrAntiBot` 重试逻辑未触发）。
- `taskBarWidthPx = 565`（进度条宽度→百分比）这次没抓到部分观看的视频
  （两个账号的未完成任务点 `width` 都是 0），沿用旧结论。
- `getActiveList` 在所选课程返回 `无此用户数据`；真实页面同样返回该值，未深究。
- `stu-job-info` 一次请求传了 18 门课仍正常；线上课程列表页可能只传当页课程，
  大批量时建议保持分批或依赖缓存。

---

## 附：复现方式

```bash
cd /tmp/cxprobe
uv venv .venv && . .venv/bin/activate && uv pip install httpx cryptography
python probe.py     # 登录/课程/学习页/任务点/附件/status
python probe2.py    # 章节测验（doHomeWorkNew + 评阅页 + 附件类型普查）
python probe3.py    # 音频附件 + cards 版本对比
python probe4.py    # 学习记录模块 / 统计 / 手机端 / 综合成绩
```

项目自身端到端：

```bash
go build -o /tmp/cxprobe/cxprobe-bin .
PORT=8099 /tmp/cxprobe/cxprobe-bin &
curl localhost:8099/api/accounts
curl "localhost:8099/api/accounts/<id>/courses"
curl "localhost:8099/api/accounts/<id>/courses/<courseId>/<clazzId>/videos?cpi=<cpi>"
curl "localhost:8099/api/accounts/<id>/courses/<courseId>/<clazzId>/works/<jobId>?cpi=<cpi>&chapterId=<chapterId>&workId=<workId>"
```

---

## 六、本次修正（抓取之后）

按上面第三节已做如下改动：

| 项 | 状态 |
| --- | --- |
| 1. `knowledge/cards` 版本号/`crossId` | ✅ `v=2025-0424-1038-4&crossId=0` |
| 2. `studentstudyAjax` 少参数 | ✅ 补齐 10 个（含 `mooc2/toComputer/editorPreview/...`） |
| 3. `job/document` 少参数 | ✅ 补 `checkMicroTopic/microTopicId/courseEngineInfo`；新增 `Attachment.MicroTopicID` |
| 4. “超过全班”正则 | ⏸ 保留原样（线上模板没有该文案，字段暂时只会是 0；如需可从 UI 隐藏） |
| 5. 章节测验 `total` | ✅ 改为过滤后的 `len(items)` |
| 6. Audio 心跳多带 `attDuration` | ✅ 仅 Video 带 |
| 7. 心跳 `userid` | ✅ 优先 `mArg.defaults.userid`，回退 SSO uid |
| 额外：`-rt_0.7` 这类速率 | ✅ 正则支持小数，不再一律写成 `1` |
| 文档 | ✅ `docs/chaoxing-api.md` 已按第四节修正 |
