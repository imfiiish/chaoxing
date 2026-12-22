# 超星学习通（Chaoxing / Xuexitong）HTTP API 参考

本文档是一份**独立于任何具体客户端实现**的超星学习通 Web/移动端 HTTP 接口参考，记录平台各业务域的请求地址、参数、鉴权方式、签名算法、响应结构与风控机制。所有接口均直接访问超星自有域名（`*.chaoxing.com`、`*.chaoxing.com.cn` 等），不涉及任何第三方服务器。

> **说明**
> - 接口来自对超星 Web 端、H5 端与 App 端实际请求的观察整理，超星随时可能改版，字段与路径可能变化。
> - 文中“必须/可选”以观察到的最小可用请求为准；`ut=s` 表示学生视角。
> - 平台存在频率限制与风控，请保持合理请求间隔。
> - 仅用于学习与接口分析，请只操作自己的账号；因使用产生的风控、封号或平台规则风险由使用者自行承担。

---

## 目录

1. [域名与通用约定](#1-域名与通用约定)
2. [核心标识与公共参数](#2-核心标识与公共参数)
3. [登录与会话](#3-登录与会话)
4. [课程列表与课程概况](#4-课程列表与课程概况)
5. [学习统计（stat2 仪表盘）](#5-学习统计stat2-仪表盘)
6. [章节学习页与资源附件](#6-章节学习页与资源附件)
7. [任务点进度与完成上报](#7-任务点进度与完成上报)
8. [章节测验 / 章节作业（Web 端）](#8-章节测验--章节作业web-端)
9. [课程级作业（手机作业模块）](#9-课程级作业手机作业模块)
10. [考试（App H5 流程）](#10-考试app-h5-流程)
11. [签到与课堂活动](#11-签到与课堂活动)
12. [风控、验证码与反爬字体](#12-风控验证码与反爬字体)
13. [附录：算法细节与常见标记](#13-附录算法细节与常见标记)

---

## 1. 域名与通用约定

### 1.1 主要域名

| 域名 | 用途 |
| --- | --- |
| `passport2.chaoxing.com` | 账号密码 / 短信验证码登录 |
| `sso.chaoxing.com` | 用户信息、App 身份标识（clientId） |
| `mooc1-api.chaoxing.com` | 课程列表 JSON |
| `mooc1.chaoxing.com` | 章节学习、资源附件、任务点心跳、测验、作业、考试 H5 |
| `mooc2-ans.chaoxing.com` | 新版课程列表、任务点完成汇总 |
| `stat2-ans.chaoxing.com` | 学习进度、统计、成绩、作业/考试列表（`/stat2/...`） |
| `mobilelearn.chaoxing.com` | 签到与课堂活动 |
| `zhibo.chaoxing.com` | 直播回放观看时长上报 |
| `captcha.chaoxing.com` | 滑块验证码 |
| `i.chaoxing.com` | 个人中心 / 部分请求的 Referer |
| `www.chaoxing.com` | 主站 |

### 1.2 请求头

普通 Web 请求（页面导航）：

```http
User-Agent: Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36
Accept: */*
Accept-Language: zh-CN,zh;q=0.9
Referer: <对应页面 URL，见各接口说明>
```

jQuery `$.ajax` 请求（包括部分 GET）额外携带：

```http
Accept: application/json, text/javascript, */*; q=0.01
X-Requested-With: XMLHttpRequest
```

POST 请求体为 `application/x-www-form-urlencoded; charset=UTF-8`，并带同源 `Origin`。

考试 H5 接口使用 Android App 的 User-Agent（见 [10.1](#101-移动端请求头)）。

### 1.3 鉴权方式

- **Cookie 会话**：登录成功后由 `passport2` / `sso` 等域下发 Cookie（`cx_p_token`、`_uid`、`UID`、`uf`、`vc3` 等）。后续请求依赖 CookieJar，跨子域共享 `.chaoxing.com` Cookie。
- 过期识别：响应包含 `请重新登录`、`请先登录`、`无权限的操作`、`长时间没有操作`、`not login`、`未登录` 等提示时，需要重新登录。
- 大多数接口无 CSRF Token；少量页面会内嵌一次性令牌（`enc`、`pEnc`、`jobEnc`、`openc`、`ktoken`、`utEnc`、`enc_task` 等），需要从对应页面抓取后回传。

### 1.4 响应类型

| 类型 | 说明 |
| --- | --- |
| JSON | 大部分 `stat2`、`mobilelearn`、`mooc1` 接口 |
| JSONP | 滑块验证码接口（`callback=cx_captcha_function`），形如 `cx_captcha_function({...})` |
| HTML | 学习页、测验/作业页、卡片页；常以 `var mArg = {...}` 或隐藏 `<input>` 内嵌状态 |
| 二进制 | 验证码图片、课程封面等静态资源 |

### 1.5 常见非正常响应

| 现象 | 含义 |
| --- | --- |
| HTTP 202 + HTML 标题 `提示页面`，正文含 `【9010】`/`【9011】`/`请输入图片中的验证码` | 触发反爬/风控挑战（`antispiderShowVerify.ac`），需要按源站输入 4 位验证码，或等待 1–2 分钟自动解除 |
| 403 + 跳转 `antispiderShowMsg.ac` / JSON 含 `9020 访问异常` | 接口级反爬锁定，常见于频繁访问的进度接口 |
| 返回 HTML 而非 JSON | 很可能是风控页或登录失效页 |
| 章节页含 `章节未开放` | 章节被前置任务/测验锁定 |

---

## 2. 核心标识与公共参数

| 参数 | 说明 |
| --- | --- |
| `courseId` | 课程 ID |
| `clazzId` / `clazzid` / `classId` | 班级（教学班）ID。不同接口大小写不一致，按接口为准 |
| `cpi` | 学习人 ID（`curPersonId` / `personId`），通常等于学生在该课程下的 `personId` |
| `personId` | 部分统计接口使用的 `cpi` 别名 |
| `chapterId` / `knowledgeid` / `knowledgeId` | 章节（知识点）ID |
| `jobid` / `jobId` | 任务点 ID。常见前缀：`video-`、`work-`、`read-`、`live-`、`document-` 等 |
| `workId` | 测验/作业的数字关系 ID（`workRelationId` / `wrId`） |
| `examId` / `taskrefId` | 考试 ID |
| `ut` | 视角，学生端固定 `s` |
| `fid` | 学校/机构 ID |
| `uid` / `puid` | 用户 ID |
| `enc` | 页面内嵌的课程/资源加密标识 |
| `pEnc` | `study-data/index` 页内嵌令牌，用于 `study-data/*` 与章节测验列表 |
| `jobEnc` | `study-data/index` 页内嵌令牌，用于任务点进度接口（缺失时回退 `pEnc`） |
| `openc` | 任务点汇总页内嵌令牌 |
| `ktoken` | 章节卡片 `mArg.defaults` 中的知识点令牌，打开知识点测验时需要 |
| `jtoken` | 文档/超链接/阅读任务点完成上报所需的令牌 |
| `enc_task` | 手机作业/考试入口的一次性令牌 |

---

## 3. 登录与会话

### 3.1 账号密码登录

**Step 1 — 打开登录页（建立初始 Cookie）**

```http
GET https://passport2.chaoxing.com/login?fid=&newversion=true&refer=https%3A%2F%2Fwww.chaoxing.com%2F
```

**Step 2 — 提交账号密码**

```http
POST https://passport2.chaoxing.com/fanyalogin
Referer: https://passport2.chaoxing.com/login?fid=&newversion=true&refer=https%3A%2F%2Fwww.chaoxing.com%2F
Content-Type: application/x-www-form-urlencoded
```

表单字段：

| 字段 | 值 |
| --- | --- |
| `fid` | `-1` |
| `uname` | 手机号/账号经 AES-CBC 加密后的 Base64（见 [13.1](#131-aes-登录参数加密)） |
| `password` | 密码经同一算法加密后的 Base64 |
| `refer` | `https%3A%2F%2Fwww.chaoxing.com%2F` |
| `t` | `true` |
| `forbidotherlogin` | `0` |
| `validate` | 空 |
| `doubleFactorLogin` | `0` |
| `independentId` | `0` |
| `independentNameId` | `0` |

响应（JSON）：

```json
{ "status": true, "msg": "ok", "msg2": "" }
```

`status` 为 `false` 时，`msg2` / `msg` 为失败原因（账号密码错误、需要验证码等）。

### 3.2 短信验证码登录

短信验证码需要在超星官方登录页完成图形验证码后获取，验证码一次性有效。

**Step 1 — 打开短信登录页**

```http
GET https://passport2.chaoxing.com/login?loginType=2&newversion=true&fid=-1&refer=https%3A%2F%2Fwww.chaoxing.com%2F
```

**Step 2 — 提交验证码**

```http
POST https://passport2.chaoxing.com/fanyaloginbycode
Referer: <短信登录页 URL>
```

表单字段：

| 字段 | 说明 |
| --- | --- |
| `fid` | `-1` |
| `uname` | 手机号（明文） |
| `verCode` | 短信验证码经 AES-CBC 加密后的 Base64 |
| `refer` | `https%3A%2F%2Fwww.chaoxing.com%2F` |
| `doubleFactorLogin` | `0` |
| `independentNameId` | `0` |
| `countrycode` | 国家码，默认 `86` |

响应：

```json
{
  "status": true,
  "msg": "...",
  "msg2": "",
  "containTwoFactorLogin": false
}
```

- `containTwoFactorLogin: true` 表示账号启用了二次验证，短信登录无法完成
- `status: false` 时取 `msg2` / `msg` 作为错误信息

### 3.3 获取当前登录用户信息

```http
GET https://sso.chaoxing.com/apis/login/userLogin4Uname.do
Accept: application/json, text/javascript, */*; q=0.01
X-Requested-With: XMLHttpRequest
```

响应 JSON 中 `msg` 为用户对象：

```json
{
  "msg": {
    "puid": "12345678",
    "uid": "12345678",
    "name": "张三",
    "uname": "2026001",
    "phone": "13800000000",
    "schoolname": "示例大学",
    "fid": "1234",
    "pic": "https://..."
  }
}
```

| 字段 | 说明 |
| --- | --- |
| `puid` / `uid` | 用户 ID |
| `name` / `nick` / `uname` | 姓名/昵称；`uname` 也用作学号 |
| `phone` | 手机号 |
| `schoolname` | 学校名 |
| `fid` | 学校/机构 ID |
| `pic` | 头像 |

`msg` 缺失或非 JSON 视为登录失效。

### 3.4 Cookie 会话与导出

- 浏览器 Cookie 或登录后导出的 Cookie 可直接作为认证凭据使用。常见关键 Cookie：`cx_p_token`、`_uid`、`UID`、`uf`、`vc3`、`route`、`JSESSIONID` 等。
- 需要在多个域名下收集 Cookie：`passport2.chaoxing.com`、`passport2-api.chaoxing.com`、`sso.chaoxing.com`、`mooc1-api.chaoxing.com`、`mooc1.chaoxing.com`、`mooc2-ans.chaoxing.com`、`stat2-ans.chaoxing.com`、`i.chaoxing.com`、`www.chaoxing.com`、`mobilelearn.chaoxing.com`；按 Cookie 名去重后拼成 `name=value; name=value`。
- 会话过期后需要重新走登录流程；部分接口在会话失效时会返回登录提示页。

---

## 4. 课程列表与课程概况

### 4.1 课程列表（JSON，主路径）

```http
GET https://mooc1-api.chaoxing.com/mycourse/backclazzdata
Referer: https://i.chaoxing.com/base
```

响应结构（节选）：

```json
{
  "channelList": [
    {
      "content": {
        "id": 123456789,              // clazzId
        "cpi": 987654321,             // 学习人 ID
        "name": "班级显示名",
        "state": 0,                   // 0 进行中，非 0 已结束
        "studentcount": 120,
        "beginDate": "2026-01-01",
        "endDate": "2026-06-30",
        "roletype": 3,                // 3 学生
        "course": {
          "data": [
            {
              "id": 268046854,        // courseId
              "name": "高等数学",
              "teacherfactor": "李老师",
              "imageurl": "https://...",
              "belongSchoolId": 1234
            }
          ]
        }
      }
    }
  ]
}
```

只保留 `content.id != 0` 且 `course.data` 非空的条目。

### 4.2 课程列表（HTML 回退）

当 4.1 被 403/风控锁定（`antispiderShowMsg.ac`，9020）时，可改用 mooc2 新版课程页接口：

```http
POST https://mooc2-ans.chaoxing.com/mooc2-ans/visit/courselistdata
Referer: https://mooc2-ans.chaoxing.com/mooc2-ans/visit/interaction
Content-Type: application/x-www-form-urlencoded
```

表单字段：

| 字段 | 值 |
| --- | --- |
| `courseType` | `1`（我学的课；`0` 为我教的课） |
| `courseFolderId` | `0` |
| `query` | 空 |
| `pageHeader` | `-1` |
| `single` | `0` |
| `superstarClass` | `0` |
| `isFirefly` | `0` |
| `courseLevelLabelId` | `0` |
| `fid` | 空 |
| `from` | 空 |

返回 HTML 片段，每个课程卡片（`<div class="course ...">`）内的隐藏 `<input>` 携带 `courseId`、`clazzId`、`curPersonId`（即 `cpi`），另有 `course-name` 标题、`line2` 教师名、`开课时间` 等；链接参数中的 `cpi=` 可作补充。返回的 `clazzId` 与 `courseId` 与 4.1 一致。

### 4.3 课程任务点完成汇总

一次性批量查询多门进行中课程的完成任务点数量：

```http
GET https://mooc2-ans.chaoxing.com/mooc2-ans/mycourse/stu-job-info
Referer: https://mooc2-ans.chaoxing.com/mooc2-ans/visit/interaction
```

| 参数 | 说明 |
| --- | --- |
| `clazzPersonStr` | `clazzId_cpi,clazzId_cpi,...`（逗号分隔） |

响应：

```json
{
  "jobArray": [
    { "clazzId": 123456789, "jobCount": 30, "jobFinishCount": 12, "jobRate": 40.0 }
  ]
}
```

仅覆盖进行中课程；已结束课程不会出现在 `jobArray` 中。

---

## 5. 学习统计（stat2 仪表盘）

### 5.1 获取学习页令牌（StatContext）

几乎所有 `/stat2/*` 数据接口都依赖该页内嵌的令牌与 Referer。

```http
GET https://stat2-ans.chaoxing.com/study-data/index?courseid={courseId}&clazzid={clazzId}&cpi={cpi}
Referer: https://i.chaoxing.com/base
```

从返回 HTML 中提取：

| 字段 | 提取方式 | 用途 |
| --- | --- | --- |
| `pEnc` | `<input id="pEnc" value="...">` | `study-data/*`、章节测验列表 |
| `jobEnc` | `var jobEnc = '...'` | 任务点进度 `task/s/index`、`progress/detail`（为空时用 `pEnc`） |
| `openc` | `var openc = '...'` | 章节学习页 `studentstudy?openc=` |
| 布尔开关 | `showScore`、`showSelfExam`、`showCxClass`、`haveLivePlaybackTime`、`isDigitalTextbook` | 决定 5.2 需要请求哪些模块 |
| `v` | `var v = <数字>` | 学习记录页版本；`v == 3` 时有额外模块 |
| `mixtureType` | `mixtureType = '...'`（默认 `0`） | 签到模块表单 |
| `examFinishNum` / `examPublishNum` | `exam(Finish\|Publish)Num = n` | 已考/已发布考试数 |

- 必须保留该请求最终跳转后的 URL 作为后续请求的 `Referer`
- 若 `pEnc` 与 `jobEnc` 都为空，说明被风控（`提示页面`/antispider）或登录失效
- `stat2-ans` 风控时可能返回 HTTP 202 HTML 挑战页

### 5.2 学习记录模块（Overview）

```http
GET  https://stat2-ans.chaoxing.com/stat2/study-data/{module}   （部分模块）
POST https://stat2-ans.chaoxing.com/stat2/study-data/{module}   （部分模块）
Referer: <study-data/index 最终 URL>
```

公共参数（`GET` 走 query，`POST` 走表单）：

| 参数 | 说明 |
| --- | --- |
| `clazzid` / `courseid` / `cpi` | 课程与学习人 |
| `ut` | `s` |
| `pEnc` | 5.1 获取的 `pEnc` |
| `fromData` | 仅 `score` 模块：`true` / `false`（`showScore`） |
| `semesterName`、`mixtureType` | 仅 `sign` 模块 POST 时附加 |

模块清单：

| 模块 | 方法 | 路径 | 说明 |
| --- | --- | --- | --- |
| `job` | GET | `/job` | 任务点统计 |
| `work` | GET | `/work` | 作业统计 |
| `test` | GET | `/test` | 考试/测验统计 |
| `point` | POST | `/point` | 积分/积分项 |
| `groupTask` | GET | `/groupTask` | 小组任务 |
| `weekPv` | GET | `/weekPv` | 本周访问 |
| `videoTest` | GET | `/videoTest` | 视频测验 |
| `score` | GET | `/score` | 成绩 |
| `sign` | POST | `/sign` | 签到统计 |
| `live` | POST | `/live` | 直播回看（`haveLivePlaybackTime` 时） |
| `cxclass` | POST | `/cxclass` | 超星课堂（`showCxClass` 时） |
| `selfExam` | GET | `/self-exam` | 自测（`showSelfExam` 时） |
| `nearTask` / `behindTask` / `weekTask` / `importWeekTask` | GET | 同名路径 | 仅 `v == 3` |
| `aiEvaluateStat` | GET | `/ai-evaluate-stat` | 仅 `v == 3` 且非电子教材 |

注意：`ut` 为空时部分模块继承页面 `#enc-ut`（空值）；`v == 3` 时网页在取得 `work`/`test`/`videoTest`/`groupTask` 之后还会：

```http
POST https://stat2-ans.chaoxing.com/stat2/study-data/studyTaskRemind
```

表单含 `finishData`（JSON 字符串，字段：`workFinishNum`、`workPublishNum`、`testFinshNum`（原拼写）、`testPublishNum`、`videoTestFinshNum`、`videoTestPublishNum`、`taskFinishNum`、`taskPublishNum`、`examFinishNum`、`examPublishNum`），失败可忽略。

模块响应通常为 `{ "data": {...}, ... }` 的上游原始结构；单模块失败不影响其他模块。

### 5.3 任务点完成情况汇总页

```http
GET https://stat2-ans.chaoxing.com/stat2/task/s/index
Referer: <study-data/index 最终 URL>
```

| 参数 | 说明 |
| --- | --- |
| `courseid`、`cpi`、`clazzid` | 课程与学习人 |
| `ut` | `s` |
| `pEnc` | `jobEnc`（为空时用 `pEnc`） |

返回 HTML，可从文本提取：

- `id="enc" value="..."` → 章节学习页所需 `enc`
- `共 N 个学习资源 ... M 个任务点 ... K 个已完成`
- 视频：`累计观看 X 分钟`、`总时长 Y 分钟`、`累计观看视频…超过全班 Z%`
- 阅读：`累计阅读 X 分钟`、`要求时长 Y 分钟`、`累计阅读…超过全班 Z%`

### 5.4 任务点进度明细（分页）

```http
GET https://stat2-ans.chaoxing.com/stat2/task/s/progress/detail
X-Requested-With: XMLHttpRequest
Referer: https://stat2-ans.chaoxing.com/stat2/task/s/index?courseid={courseId}&cpi={cpi}&clazzid={clazzId}&ut=s&pEnc={jobEnc}
```

| 参数 | 说明 |
| --- | --- |
| `clazzid`、`courseid`、`cpi` | 课程与学习人 |
| `ut` | `s` |
| `pEnc` | `jobEnc`（为空时用 `pEnc`） |
| `page` | 页码，从 1 开始 |
| `pageSize` | `16` |
| `status` | `0` |

响应：

```json
{
  "data": {
    "results": [
      {
        "id": 1001,
        "label": "1",
        "name": "第1章 函数与极限",
        "combineName": "1 第1章 函数与极限",
        "completePercent": 50.0,
        "list": [
          {
            "name": "1.1 函数的概念",
            "type": "视频",
            "status": "已完成",
            "status0": 1,
            "intro": "13.4分钟",
            "completeTime": "2026-01-01 10:00",
            "chapterId": 1001,
            "jobId": "video-1001-01",
            "workRelationId": 0,
            "workLibraryId": "",
            "workScore": { "score": 4.0, "status": 1, "allowScore": 1 },
            "list": [
              {
                "watchTime": 804000,
                "watchTimeStr": "13.4分钟",
                "width": 565
              }
            ]
          }
        ]
      }
    ],
    "pageInfo": { "totalPage": 5 }
  }
}
```

要点：

- 任务 `type` 为中文：`视频`、`音频`、`文档`、`阅读`、`直播回放`、`章节测验`、`测验`、`作业` 等
- 完成任务判定：`status0 == 1` 或 `status == "已完成"`
- `list[0].watchTime` 单位毫秒；`watchTimeStr` 为展示文本
- `list[0].width` 是进度条像素宽度（上限约 `565`），不是百分比：百分比 ≈ `width / 565 * 100`
- 章节测验行的 `workRelationId` 为数字 `workId`（知识点测验可能为 0）
- `intro` 为可读时长（如 `13.4分钟`、`45:00`、`1小时2分钟`），可自行解析为秒
- 分页上限较大（几百个任务点的课程可达 30+ 页）；建议每页间隔 200–350ms，触发风控后间隔重试并刷新 5.1 令牌

### 5.5 综合成绩

**页面（HTML，内嵌权重/我的分/班级平均）**

```http
GET https://stat2-ans.chaoxing.com/stat2/overall-score/stu-score?courseid={courseId}&cpi={cpi}&clazzid={clazzId}&ut=s&pEnc={pEnc}
Referer: <study-data/index 最终 URL>
```

页面内嵌三类对象：`"username": I18N.Weight`、`I18N.MyPoint`、`I18N.AveragePoint`，每行含 `"键": 数值或字符串`（可能带 `%`）。

**排名**

```http
GET https://stat2-ans.chaoxing.com/stat2/mobile/study/rank?clazzid=&courseid=&cpi=&ut=s&pEnc=
Referer: <stu-score 页面 URL>
```

响应：

```json
{ "showRank": true, "rank": 12, "studentCount": 120 }
```

**作业加权明细**

```http
POST https://stat2-ans.chaoxing.com/stat2/overall-score/stu-work-score-detail
Referer: <stu-score 页面 URL>
```

表单：`courseid`、`clazzid`、`cpi`、`ut=s`。返回作业加权成绩明细 JSON。

**成绩构成弹窗**

```http
POST https://stat2-ans.chaoxing.com/stat2/overall-score/score/detail
Referer: <stu-score 页面 URL>
```

表单：`courseId`、`classId`、`personId`、`ut=s`、`customWeightId=0`。响应：

```json
{ "status": true, "popTitle": "成绩构成", "data": [ /* 权重明细 */ ] }
```

### 5.6 课程作业列表（stat2）

```http
GET https://stat2-ans.chaoxing.com/stat2/work-stastics/stu-works
Referer: https://stat2-ans.chaoxing.com/stat2/work-stastics/stu-index?courseid={courseId}&clazzid={clazzId}&cpi={cpi}&ut=s
```

| 参数 | 说明 |
| --- | --- |
| `pageSize` | `16` |
| `page` | 页码，从 1 开始 |
| `courseid`、`clazzid`、`cpi`、`personId` | 课程与人 |
| `ut` | `s` |

响应：

```json
{
  "total": 12,
  "totalPage": 1,
  "data": [
    {
      "wrId": 123456,
      "title": "第一次作业",
      "statusStr": "已提交",
      "status": 1,
      "startTime": 1735600000000,
      "endTime": 1735800000000,
      "endTimeLong": 1735800000000,
      "submitTime": 1735700000000,
      "totalScore": 100,
      "questionNum": 5,
      "markPerson": "教师",
      "selfScore": 95,
      "workId": 56820591
    }
  ]
}
```

`wrId` 为作业关系 ID，用于第 9 节手机作业模块；`chapterId=0` 且无 `jobid` 的课程级作业无法通过第 8 节 Web 测验流程打开。

### 5.7 考试列表（stat2）

```http
GET https://stat2-ans.chaoxing.com/stat2/exam-stastics/stu-exams
Referer: https://stat2-ans.chaoxing.com/stat2/exam-stastics/stu-index?courseid={courseId}&clazzid={clazzId}&cpi={cpi}&ut=s
```

参数同 5.6（`pageSize=16`、`page`、`courseid`、`clazzid`、`cpi`、`personId`、`ut=s`）。

响应 `data[]` 字段示例：

```json
{
  "examId": 123456,
  "wrId": 654321,
  "title": "期末考试",
  "statusStr": "未开始",
  "status": 0,
  "startTime": 1735600000000,
  "endTime": 1736000000000,
  "endTimeLong": 1736000000000,
  "submitTime": null,
  "totalScore": 100,
  "getScore": null,
  "examScore": null,
  "questionNum": 20,
  "markPerson": ""
}
```

`wrId`（缺省时使用 `examId` / `id`）作为第 10 节考试流程的 `examId`。

### 5.8 章节测验列表

```http
GET https://stat2-ans.chaoxing.com/stat2/chapter-exam/s/tests/data
Referer: https://stat2-ans.chaoxing.com/stat2/chapter-exam/s/index?courseid={courseId}&clazzid={clazzId}&cpi={cpi}&ut=s&pEnc={pEnc}
```

| 参数 | 说明 |
| --- | --- |
| `clazzid`、`courseid`、`cpi`、`ut=s`、`pEnc` | 公共 |
| `page` | 页码，从 1 开始 |
| `pageSize` | `16` |
| `status` | `0` |

响应：

```json
{
  "data": {
    "results": [
      {
        "title": "2.1 章节测验",
        "chapterName": "第2章 导数",
        "actualScore": 90,
        "scoreStr": "90",
        "statusStr": "已完成",
        "status": 1,
        "fullScore": 100,
        "reviewUserName": "",
        "questionNum": 5,
        "redoHighestScore": "",
        "redoUnSubmit": false,
        "workAnswerId": 111,
        "chapterId": 1002,
        "workId": 56820591
      }
    ],
    "pageInfo": { "totalPage": 1 }
  }
}
```

`results` 会混入章节分组表头行，只保留带 `workId` 的条目。

---

## 6. 章节学习页与资源附件

> 本章接口返回 HTML/JSON 混合内容，需正则或 DOM 解析。

### 6.1 学习页 URL（Referer 基础）

```text
https://mooc1.chaoxing.com/mycourse/studentstudy?chapterId={chapterId}&courseId={courseId}&clazzid={clazzId}&enc={enc}&mooc2=1&cpi={cpi}&openc={openc}
```

其中 `enc` 来自 5.3 的 `id="enc"`，`openc` 来自 5.1。该 URL 作为卡片、任务点上报的 Referer。

### 6.2 章节学习页 AJAX

```http
GET https://mooc1.chaoxing.com/mooc-ans/mycourse/studentstudyAjax
X-Requested-With: XMLHttpRequest
Referer: <6.1 学习页 URL>
```

| 参数 | 说明 |
| --- | --- |
| `courseId`、`clazzid`、`chapterId`、`cpi` | 必填 |
| `verificationcode` | 空 |
| `mooc2` | `1` |
| `toComputer` | `false` |
| `microTopicId` | `0` |
| `editorPreview` | `0` |
| `isPreviewVideo` | `false` |
| `videoWidth`、`videoHeight` | `0` |
| `targetVideoJobId` | 空 |
| `cardIndex` | `0` |

返回学习页 HTML。页面内 `<input id="cardcount" value="N">` 给出卡片数量（缺失时可探测 0–2，通常不超过 16）。受风控时返回挑战页。

### 6.3 章节卡片（获取附件列表与 ktoken）

对每个卡片序号 `num = 0 .. cardcount-1`：

```http
GET https://mooc1.chaoxing.com/mooc-ans/knowledge/cards
X-Requested-With: XMLHttpRequest
Referer: <6.1 学习页 URL>
```

| 参数 | 说明 |
| --- | --- |
| `clazzid`、`courseid`、`knowledgeid`、`cpi` | 必填 |
| `num` | 卡片序号，从 0 开始 |
| `ut` | `s` |
| `v` | 形如 `2025-0424-1038-4`（页面版本参数，随时间变化，按实际页面取值） |
| `mooc2` | `1` |
| `isMicroCourse` | `false` |
| `editorPreview` | `0` |
| `crossId` | `0` |

响应 HTML 中内嵌 `var mArg = { ... }`（JSON），关键结构：

```json
{
  "defaults": {
    "userid": "12345678",
    "clazzId": 123456789,
    "cpi": 987654321,
    "courseid": 268046854,
    "ktoken": "..."
  },
  "attachments": [
    {
      "type": "video",
      "objectId": "abc123",
      "jobid": "video-1001-01",
      "attDuration": 804,
      "attDurationEnc": "",
      "otherInfo": "-rt_0.9",
      "microTopicId": "",
      "videoFaceCaptureEnc": "",
      "playTime": 0,
      "isPassed": false,
      "mid": "",
      "jtoken": "",
      "enc": "...",
      "liveSetEnc": "",
      "liveDragEnc": "",
      "liveSwDsEnc": "",
      "authEnc": "",
      "aid": 0,
      "property": {
        "name": "1.1 函数的概念",
        "module": "video",
        "rt": "0.9",
        "pagenum": 0,
        "workid": "",
        "worktype": "workA",
        "liveId": 0,
        "streamName": "",
        "vdoid": "",
        "id": ""
      }
    }
  ]
}
```

字段说明：

| 字段 | 说明 |
| --- | --- |
| `type` | 资源类型字符串（如 `video`、`audio`、`document`、`read`、`work`、`insertlive` 等） |
| `objectId` | 媒体对象 ID，用于查询播放状态 |
| `jobid` | 任务点 ID |
| `attDuration` | 附件时长（秒） |
| `attDurationEnc` | 时长加密串，视频心跳需回传 |
| `otherInfo` | 附加信息，可能包含播放倍率 `-rt_0.7`；上报时需去掉 `&courseId=` 之后内容 |
| `playTime` / `headOffset` | 上次播放位置（毫秒） |
| `isPassed` | 是否已通过 |
| `jtoken` | 文档/超链接/阅读完成上报令牌 |
| `enc` | 资源加密标识（打开测验时需要） |
| `property.module` | 模块名：`video`、`audio`、`pdf`、`insertreadV2`、`zt`（超链接）、`work`、`insertlive` 等 |
| `property.rt` | 播放倍率，缺省时从 `otherInfo` 的 `-rt_x` 解析，默认 `0.9` |
| `defaults.userid` | 视频心跳签名使用的 `userid`（优先于 SSO `uid`） |
| `defaults.ktoken` | 打开知识点测验时的知识点令牌 |

同一章节可能出现重复附件，可按 `objectId|jobid` 去重。页面含 `章节未开放` 表示章节被锁定。

---

## 7. 任务点进度与完成上报

### 7.1 文档任务点

```http
GET https://mooc1.chaoxing.com/mooc-ans/job/document?{params}
Referer: https://mooc1.chaoxing.com/ananas/modules/pdf/index.html
```

### 7.2 超链接任务点

```http
GET https://mooc1.chaoxing.com/mooc-ans/job/hyperlink?{params}
Referer: https://mooc1.chaoxing.com/ananas/modules/zt/hyperlink/index-pc.html?v=2026-1125-2028
```

### 7.3 阅读任务点（单次完成）

```http
GET https://mooc1.chaoxing.com/mooc-ans/job/readv2?{params}
Referer: https://mooc1.chaoxing.com/ananas/modules/read/indexV2.html?v=2026-0227-1121
```

### 7.1–7.3 公共参数

| 参数 | 说明 |
| --- | --- |
| `jobid` | 任务点 ID |
| `knowledgeid` | 章节 ID |
| `courseid`、`clazzid` | 课程与班级 |
| `jtoken` | 附件 `jtoken` |
| `checkMicroTopic` | `true` |
| `microTopicId` | 附件 `microTopicId`；缺失时 Web 模块传字面量 `undefined`，`job/readv2` 需传 `0` |
| `courseEngineInfo` | `false` |

响应：

```json
{ "status": true, "msg": "" }
```

`status` 非 `true` 视为未完成，可读取 `msg`。

### 7.4 阅读时长（专题阅读 readlog）

阅读任务点完成后，课程“阅读累计分钟”由专题阅读页的心跳累计，次日更新展示。

**Step 1 — 读取预览页，解析 `_from_` 与专题 ID**

```http
GET https://mooc1.chaoxing.com/mooc-ans/readv2job/preview
Referer: <6.1 学习页 URL>
```

| 参数 | 说明 |
| --- | --- |
| `jobid`、`djobid` | 均为任务点 ID |
| `type` | `read` |
| `knowledgeid` | 章节 ID |
| `ut` | `s` |
| `isphone` | `false` |
| `clazzId` | 班级 ID |
| `enc` | 附件 `enc` |
| `utenc` | 空 |
| `courseid` | 课程 ID |

从 HTML 提取：

- `var from = "..."` → `_from_` 令牌
- `id = "...";`（行首的 portal id）→ 专题门户 ID

**Step 2 — 打开专题门户，获取初始章节 ID**

```http
GET https://mooc1.chaoxing.com/mooc-ans/zt/portal/{portalID}?_from_={from}&rtag=&_fromV2_=
Referer: <Step 1 请求 URL>
```

从 HTML 提取初始章节：`var ctid = <id>` 或 `var initKid = "<id>"`；专题 ID 可从 `courseid: "<id>"` 或附件 `property.id` 获取。

**Step 3 — 上报阅读心跳**

```http
GET https://mooc1.chaoxing.com/mooc-ans/multimedia/readlog
Referer: <Step 2 门户 URL>
```

| 参数 | 说明 |
| --- | --- |
| `courseid` | 专题 ID（`TopicID`） |
| `chapterid` | Step 2 得到的初始章节 ID |
| `height` | 内容高度，默认 `3000` |
| `h` | 当前滚动位置，周期性递增后回绕（页面约每 5 秒上报一次） |
| `_from_` | Step 1 的 `_from_` |

响应为 JSON（通常含 `status`/`msg`）。服务端按两次上报的时间间隔累计阅读时长。

### 7.5 音频/视频任务点

**Step 1 — 获取播放状态与播放凭证**

视频：

```http
GET https://mooc1.chaoxing.com/ananas/status/{objectId}?k={fid}&flag=normal&ro=0&_dc={毫秒时间戳}
Referer: https://mooc1.chaoxing.com/ananas/modules/video/index.html?v=2026-1113-2201
```

音频：

```http
GET https://mooc1.chaoxing.com/ananas/status/{objectId}?...
Referer: https://mooc1.chaoxing.com/ananas/modules/audio/index.html
```

响应：

```json
{
  "dtoken": "播放凭证",
  "duration": 804,
  "filename": "xxx.mp4",
  "status": "success"
}
```

`dtoken` 为空视为获取失败；`duration` 为秒，缺失时可用附件 `attDuration`。

**Step 2 — 发送心跳**

```http
GET https://mooc1.chaoxing.com/mooc-ans/multimedia/log/a/{cpi}/{dtoken}
X-Requested-With: XMLHttpRequest
Referer: <视频/音频模块 URL，同 Step 1>
```

| 参数 | 说明 |
| --- | --- |
| `clazzId` | 班级 ID |
| `playingTime` | 当前播放位置（秒），整数 |
| `duration` | 总时长（秒） |
| `clipTime` | `0_<duration>` |
| `objectId` | 媒体对象 ID |
| `otherInfo` | 附件 `otherInfo`（去掉 `&courseId=` 之后部分） |
| `courseId` | 课程 ID |
| `jobid` | 任务点 ID |
| `userid` | 优先取 `mArg.defaults.userid`，否则 SSO `uid` |
| `isdrag` | 播放方式标记；正常播放常用 `3`（`4` 表示拖拽到末尾） |
| `view` | `pc` |
| `enc` | MD5 签名，见下 |
| `rt` | 播放倍率，默认 `0.9` |
| `_t` | 毫秒时间戳 |
| `courseEngineInfo` | `false` |
| `dtype` | `Video`（默认）或 `Audio` |
| `attDuration` | 仅 `dtype != Audio`：附件时长（秒） |
| `attDurationEnc` | 仅 `dtype != Audio`：附件时长加密串 |
| `videoFaceCaptureEnc` | 仅视频且非空时携带 |

`enc` 计算（小写十六进制 MD5）：

```text
MD5("[clazzId][userid][jobid][objectId][playingTime*1000][d_yHJ!$pdA~5][duration*1000][0_<duration>]")
```

响应：

```json
{
  "isPassed": true,
  "videoTimeLimit": false,
  "hasJobLimit": false
}
```

- `isPassed: true`：任务点已通过
- `videoTimeLimit: true`：单次学习时长达到上限，需等待（常见 5 分钟）后继续
- `hasJobLimit: true`：触发任务点数量上限

行为要点（与平台校验相关）：

- 平台按心跳推进观看时长；仅靠 `isdrag=4` 可能把任务点标记为“已完成”但累计观看时长为 0
- 已完成但观看时长达标位置通常约 85%–98%，低于约 85% 时可重新完整播放补足；服务端进度更新有延迟（数秒到数分钟），需轮询 5.4 确认
- 403 时可尝试切换 `rt`（如 `1` / `0.9`）、重新获取 `dtoken`、重新登录后重试
- 同一账号并发过高易触发风控或任务点上限；心跳需带随机抖动

### 7.6 直播回放任务点

**Step 1 — 读取直播信息**

```http
GET https://mooc1.chaoxing.com/ananas/live/liveinfo
Referer: <6.1 学习页 URL>
```

| 参数 | 说明 |
| --- | --- |
| `liveid` | 直播 ID（`property.liveId`，或 `jobid` 去掉 `live-` 前缀） |
| `userid` | 用户 ID（SSO `uid`） |
| `clazzid`、`knowledgeid`、`courseid` | 课程/班级/章节 |
| `jobid` | 任务点 ID |
| `ut` | `s` |

响应：

```json
{
  "status": true,
  "temp": {
    "data": {
      "duration": 3600,
      "playbackTimelong": 1200000,
      "liveStatus": 4,
      "ifReview": 1,
      "percentValue": 33.3,
      "liveId": 111222,
      "streamName": "xxx",
      "vdoid": "yyy"
    }
  },
  "u": ""
}
```

- `duration` 单位秒，`playbackTimelong` 单位毫秒
- `liveStatus` 常见 `4` / `3` 表示直播已结束可看回放；其他值表示尚未结束

**Step 2 — 上报观看时长**

```http
GET https://zhibo.chaoxing.com/saveTimePc
Referer: https://zhibo.chaoxing.com/{liveId}（无 liveId 时为 https://zhibo.chaoxing.com）
```

| 参数 | 说明 |
| --- | --- |
| `streamName` | 流名 |
| `vdoid` | 录制流 ID |
| `userId` | 用户 ID |
| `isStart` | 首次 `0`（开始会话），之后 `1`（心跳） |
| `t` | 毫秒时间戳 |
| `courseId` | 课程 ID |

响应：

```json
{ "result": 1, "msg": "" }
```

平台按真实流逝时间累计观看时长，因此心跳需保持约 30 秒一次的真实间隔；进度以 `liveinfo` 的 `playbackTimelong` 为准，服务端提交有延迟（约 5 分钟级别），最终完成以 5.4 的 `status0` 为准。

---

## 8. 章节测验 / 章节作业（Web 端）

章节测验位于章节卡片中（附件 `type=work` 或 `property.module=work`），通过 `jobid`（如 `work-...`）和 `workId`（数字关系 ID，可为 0）打开。

### 8.1 打开测验页

**方式 A — 已知数字 `workId`（或从 5.4 的 `workRelationId` 解析）**

```http
GET https://mooc1.chaoxing.com/mooc-ans/work/doHomeWorkNew
Referer: https://mooc1.chaoxing.com/ananas/modules/work/index.html
```

| 参数 | 说明 |
| --- | --- |
| `courseId` | 课程 ID |
| `workId` | 数字关系 ID |
| `api` | `1` |
| `knowledgeid` | 章节 ID |
| `classId` | 班级 ID |
| `oldWorkId` | 附件 `property.workid`，缺失时取 `jobid` 去掉 `work-` 前缀 |
| `jobid`、`originJobId` | 任务点 ID |
| `type` | 空（`workB` 类型可传 `b`） |
| `isphone` | `false` |
| `submit` | `false` |
| `enc` | 附件 `enc` |
| `cpi` | 学习人 ID |
| `mooc2` | `1` |
| `skipHeader` | `true` |
| `fromType` | 空 |
| `wMicroNodeId` | `0` |

最终 URL（可能重定向）会携带解析后的 `workId` 与 `workAnswerId`，作为后续复习请求的参数基础与 Referer。

**方式 B — 知识点测验（`workId` 未知或为 0）**

```http
GET https://mooc1.chaoxing.com/mooc-ans/api/work
Referer: <6.1 学习页 URL>
```

| 参数 | 说明 |
| --- | --- |
| `api` | `1` |
| `workId` | 附件 `property.workid` |
| `jobid`、`originJobId` | 任务点 ID |
| `needRedirect` | `true` |
| `skipHeader` | `true` |
| `knowledgeid` | 章节 ID |
| `cpi` | 学习人 ID |
| `ut` | `s` |
| `clazzId` | 班级 ID |
| `type` | 空；`property.worktype == "workB"` 时为 `b` |
| `enc` | 附件 `enc` |
| `mooc2` | `1` |
| `courseid` | 课程 ID |
| `ktoken` | 卡片 `mArg.defaults.ktoken`（有则传） |
| `utenc` | 可选；从学习页 HTML 的 `utEnc = "..."` 提取，请求被拒时重试携带 |

成功判定：最终 URL 为 `doHomeWorkNew`，或响应含 `answerwqbid` / `addStudentWorkNewWeb`。页面含 `此作业已被老师删除` 表示已删除。

### 8.2 复习/批改页（可选）

```http
GET https://mooc1.chaoxing.com/mooc-ans/work/selectWorkQuestionYiPiYue
```

参数从 8.1 最终 URL 的 query 复制，并附加 `workAnswerId`（取自页面隐藏字段或 8.1 最终 URL）。该页以纯文本渲染题干、选项、正确答案与得分，合并后可获得已批改信息。

### 8.3 提交前校验

```http
GET https://mooc1.chaoxing.com/mooc-ans/work/validate
X-Requested-With: XMLHttpRequest
Referer: <8.1 最终 URL>
```

| 参数 | 说明 |
| --- | --- |
| `classId`、`courseId`、`knowledgeId`、`cpi` | 页面隐藏字段 |
| `_` | 毫秒时间戳 |

响应：

```json
{ "status": 3, "enc": "新的 enc 值" }
```

| `status` | 含义 |
| --- | --- |
| `1` | 账号异常，需要重新登录 |
| `2` | 需要验证码，自动提交无法继续 |
| `3` | 通过；如返回 `enc` 需覆盖表单中的 `enc` |
| 其他 | 校验失败 |

### 8.4 提交答案

提交至页面 `<form action="...addStudentWorkNew...">` 的 action（常为 `addStudentWorkNewWeb` / `addStudentWorkNew`），并附加查询参数 `ua=pc&formType=post&saveStatus=1&version=1`。

请求体为表单：

- 页面内所有隐藏字段（`Fields`）原样提交，例如 `courseId`、`classId`、`knowledgeid`、`cpi`、`enc`、`workAnswerId`、`answerwqbid` 等
- `pyFlag=""`
- 每题答案：`answer<qid>=<value>`；多选按页面 `value` 拼接，单选首字母，判断/填空为对应文本
- `answerwqbid=<qid1>,<qid2>,...,`（所有题目 ID 以逗号拼接并以逗号结尾）

答案映射注意：选项会随机打乱，页面提交值以题目选项的 `value` 为准，而不是可见标签（A/B/C/D）。多选题需将选中的多个 `value` 依次拼接。

响应：

```json
{
  "status": true,
  "msg": "",
  "stuStatus": 1,
  "url": "",
  "backUrl": ""
}
```

- `status: true` 为提交成功
- `stuStatus == 5` 表示低于及格线/需要重做（网页视为正常提交，但 `passed=false`）
- `status: false` 时 `msg` 为失败信息
- 返回 HTML 时为风控页或登录失效

已批改/已截止（页面无提交 action）不可提交，只展示 `readOnly` 信息。

### 8.5 反爬字体（`font-cxsecret`）

部分测验题干使用自定义子集字体 `font-cxsecret` 混淆：HTML 文本看起来是乱码或假汉字，通过 `@font-face` 的 `src: url(...)`（可内联 `data:`）加载字形。处理方式：

1. 解析 `@font-face` 中 `font-family: 'font-cxsecret'` 的 `src` URL
2. 下载字体（TTF/WOFF），按字形轮廓/码点与参考中文字体比对，还原真实字符
3. 将题目文本替换为明文后再渲染/匹配题库

参考字体需覆盖常用 CJK 字符集；未命中字形会缺失，可退回浏览器原字体渲染。

---

## 9. 课程级作业（手机作业模块）

课程级作业（`chapterId=0`、无 `jobid`）不在章节树中，需要通过手机作业模块读取与提交。

### 9.1 获取手机作业列表与入口令牌

```http
GET https://mooc1.chaoxing.com/mooc-ans/work/stu-work?courseId={courseId}&classId={clazzId}&cpi={cpi}
Referer: <课程作业页 URL>
```

从 HTML 中提取 `data="...android/mtaskmsgspecial..."` 链接，解析其 query 的 `taskrefId`（即 `wrId`）与 `enc_task` 令牌。二者组成作业入口：

```text
https://mooc1.chaoxing.com/mooc-ans/android/mtaskmsgspecial?taskrefId={wrId}&enc_task={enc_task}
```

### 9.2 打开作业介绍页

```http
GET <9.1 入口链接>
```

会 302 跳转至手机作业介绍页（`/mooc-ans/work/phone/task-work?...`）。从页面中提取：

- 标题：`<h3>...</h3>`
- 题目数量：`共包含 N 道题`
- 答题入口的 `enc`（`phone/doHomeWork?...&enc=<16–64位十六进制>`）
- 若作业已提交，页面会出现作业报告入口（`/work/phone/selectWorkQuestionYiPiYue?...`）

不可作答提示包括：`此作业已被老师删除`、`作业已截止`、`已过截止时间`、`作业已过期`、`未到开始时间`、`还未开始`、`没有权限`。

### 9.3 逐题读取

```http
GET https://mooc1.chaoxing.com/mooc-ans/work/phone/doHomeWork
```

| 参数 | 说明 |
| --- | --- |
| `courseId`、`classId`、`cpi` | 课程/班级/学习人 |
| `workId` | `wrId`（作业关系 ID） |
| `knowledgeid` | `0` |
| `enc` | 介绍页给出的 `enc` |
| `mooc` | `1` |
| `msgId` | `0` |
| `source` | `0` |
| `index` | 题号，从 `0` 开始逐题递增 |
| `checkIntegrity` | `true` |
| `workAnswerId` | 首题后从表单获得的答题记录 ID |

**会话隔离要求**：手机模块把当前题号绑定在服务器会话 Cookie（如 `jrose`）上；同一会话连续请求 `index=1..n` 会重复返回第一题。因此每一题都应使用独立的临时会话（复制登录 Cookie，丢弃该会话的新增 Cookie）。

从每题页面 `<form id="submitTest">` 解析：

- 所有隐藏字段（含 `workRelationAnswerId`、`enc`、`encWork` / `enc_work`、`score<qid>` 等）
- 题号、题型、题干、选项
- 首题可得到答题记录 `workRelationAnswerId`（后续提交必须携带）
- 总题数可从 `<b>当前/总数</b>` 回退解析

页面返回非答题表单时：首题失败视为不可作答；后续题表示分页结束。

### 9.4 逐题保存与最终提交

```http
POST https://mooc1.chaoxing.com/mooc-ans/work/phone/doNormalHomeWorkSubmit?tempSave={true|false}
Referer: <题目页最终 URL>
```

表单为当前题页面的隐藏字段，并设置：

- 答案字段 `answer<qid>`（若表单键为 `answers<qid>` 则用后者）
- `workRelationAnswerId=<answerID>`
- `tempSave=true`（保存草稿/下一题）或 `tempSave=false`（最后一题交卷）

每题建议使用独立临时会话。响应 JSON：

```json
{ "status": true, "msg": "", "answerId": 123, "stuStatus": 1, "url": "", "backUrl": "" }
```

- 非最后一题要求 `status: true`，并可用返回的 `answerId` 更新答题记录 ID
- 最后一题 `stuStatus == 5` 表示低于及格线；`status: true` 即提交成功

### 9.5 已提交作业的报告/详情

介绍页出现报告入口时：

```http
GET https://mooc1.chaoxing.com/mooc-ans/work/phone/selectWorkQuestionYiPiYue?{报告参数}
```

从报告页获取总得分（`h2.numberH2` 内 `span`）、尝试次数（`id="times"` 隐藏域）与题目详情入口，再请求：

```http
GET https://mooc1.chaoxing.com/mooc-ans/work/phone/selectWorkQuestionYiPiYue?courseId={courseId}&classId={clazzId}&workAnswerId={id}&workId={workId}&mooc=&ut=s&isReport=false&times={times}
```

每题区块（`id="questionBlock<n>"`）给出题干、选项、正确答案（`rightAnswerContent`）、学生答案（`stuAnswerContent`）与得分。报告页仍显示 `未交` 时表示草稿未提交，应回到作答流程。

---

## 10. 考试（App H5 流程）

考试使用移动端 App 的 User-Agent、滑块验证码、SSO 设备身份、RSA 签名与风控 4 位验证码。**进入考试即开始计时。**

### 10.1 移动端请求头

```text
UA = base + " (schild:" + MD5("(schild:" + SALT + ")" + SUFFIX) + ")" + SUFFIX
```

其中：

```text
base   = Mozilla/5.0 (Linux; Android 13; Pixel 7 Build/TQ3A; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/120.0.0.0 Mobile Safari/537.36
SUFFIX = " (device:Pixel 7) Language/zh_CN com.chaoxing.mobile/ChaoXingStudy_3_7.0.6_android_phone_10997_343 (@Kalimdor)_0123456789abcdef0123456789abcdef"
SALT   = "ipL$TkeiEmfy1gTXb2XHrdLN0a@7c^vu"
```

其他请求头：

```http
Accept-Language: zh-CN,zh;q=0.9
Origin: https://mooc1.chaoxing.com
X-Requested-With: com.chaoxing.mobile
```

AJAX 请求（如交卷）改为 `Accept: application/json, text/javascript, */*; q=0.01` 与 `X-Requested-With: XMLHttpRequest`。

### 10.2 获取手机端考试列表

```http
GET https://mooc1.chaoxing.com/exam-ans/exam/phone/task-list?courseId={courseId}&classId={clazzId}&cpi={cpi}
Referer: https://mooc1.chaoxing.com/mooc2-ans/mycourse/stu
X-Requested-With: com.chaoxing.mobile
```

从返回 HTML 的 `<li data="...">` 提取入口 URL，其 query 中 `taskrefId` 即考试 ID；入口 URL 携带一次性 `enc_task` 令牌。

### 10.3 打开考试入口与提取参数

```http
GET <task-list 中的入口 URL>
Referer: https://mooc1.chaoxing.com/exam-ans/exam/phone/task-list?courseId={courseId}&classId={clazzId}&cpi={cpi}
X-Requested-With: com.chaoxing.mobile
```

从返回页面提取：

| 字段 | 来源 | 说明 |
| --- | --- | --- |
| `relationID` | 隐藏字段 `testUserRelationId`，或 `examAnswerId=<id>` | 考试关系 ID（后续签名参数） |
| `title` | `考试名称</td><td><span>...</span>` 或 `aria-label='考试名称：...'` | 考试名称 |
| `captchaID` | 隐藏字段 `captchaCaptchaId` | 滑块验证码 ID |
| `captchaCheck` | 隐藏字段 `captchaCheck` | 为 `1` 或 `captchaID` 非空时需要完成滑块验证 |

页面含 `只允许`、`无权限` 时直接失败。

### 10.4 滑块验证码

第三方域名 `captcha.chaoxing.com`，响应为 JSONP（`callback=cx_captcha_function`）。

**Step 1 — 配置**

```http
GET https://captcha.chaoxing.com/captcha/v1/get/conf?captchaId={captchaID}&version=1.1.23&callback=cx_captcha_function
Referer: https://mooc1.chaoxing.com/exam-ans/exam/phone/start
```

返回 `{ "t": <时间戳> }`（去掉 JSONP 包裹后解析）。

**Step 2 — 获取验证码图片**

取 `ts = t`，随机 UUID：

```text
key   = MD5(ts + UUID)
token = MD5(ts + captchaID + "slide" + key) + ":" + (t + 300000)
iv    = MD5(captchaID + "slide" + 当前毫秒时间戳 + UUID)
```

```http
GET https://captcha.chaoxing.com/captcha/v1/get/verification/image
```

| 参数 | 值 |
| --- | --- |
| `captchaId` | 验证码 ID |
| `type` | `slide` |
| `version` | `1.1.23` |
| `captchaKey` | `key` |
| `token` | `token` |
| `referer` | `https://mooc1.chaoxing.com/exam-ans/exam/phone/start` |
| `iv` | `iv` |
| `callback` | `cx_captcha_function` |

响应解析 JSON 后取：

```json
{
  "token": "...",
  "imageVerificationVo": {
    "type": "slide",
    "shadeImage": "背景图 URL",
    "cutoutImage": "拼图片 URL",
    "originImage": "...",
    "context": "..."
  }
}
```

下载 `shadeImage` 与 `cutoutImage`，按像素匹配找出拼图片缺口：取拼图片非透明区域（alpha > 0x8000），在背景图同样 y 偏移处滑动窗口比较 RGB 平均绝对差，最优 x 减去拼图片透明左边界即为提交坐标。可多次重试（重新请求图片）。

**Step 3 — 校验**

```http
GET https://captcha.chaoxing.com/captcha/v1/check/verification/result
```

| 参数 | 值 |
| --- | --- |
| `captchaId` | 验证码 ID |
| `type` | `slide` |
| `token` | Step 2 返回的 `token` |
| `coordinate` | `[]` |
| `runEnv` | `10` |
| `version` | `1.1.23` |
| `t` | `c` |
| `iv` | 与 Step 2 相同 |
| `textClickArr` | `[{"x":<最优x>}]` |
| `callback` | `cx_captcha_function` |

返回 `{ "result": true, "extraData": "{\"validate\":\"...\"}" }`，`validate` 用于考试开始请求的 `captchavalidate`。

### 10.5 SSO 设备身份（cid / sc）

**固定公钥（1024-bit RSA，PKIX/Base64）：**

```text
MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQC79d8Ot0hCbxxSISC6x8SCwTBspFSzlLKHJUYqoFNu1TSRaw4hEYkOnvEaL1VyoxV6HXcDrzwYvaFZaZaPQPFnfCHZy5dQwxcmifgSHqS+oKXw40Ys4cVIqnU5d90S7EWSRdBglX489jlqVaNcQSkDx2TYmC+DbAq9FV/BU09ISQIDAQAB
```

**Step 1 — 构造设备信息并加密**

```json
{
  "platform": "android",
  "app_name": "com.chaoxing.mobile",
  "app_ver": "7.0.6",
  "mediaDrmId": "unknown",
  "cdtype": "phone",
  "os_name": "Android",
  "os_ver": "13",
  "os_lang": "zh_CN",
  "cpu_ar": "arm64-v8a",
  "resolution": "1080x2400",
  "brand": "google",
  "hardware": "panther",
  "board": "panther",
  "dpi": "420",
  "device_id": "0123456789abcdef",
  "oaid": "",
  "cdid": "",
  "time_stamp": 1735800000000
}
```

用该公钥做 RSA PKCS#1 v1.5 加密，明文按 117 字节分块，密文拼接后 Base64：

```http
POST https://sso.chaoxing.com/apis/login/userLogin4Uname.do?_from=passport
Referer: https://www.chaoxing.com/
Content-Type: application/x-www-form-urlencoded
```

表单：`data=<上述 Base64>`

响应：

```json
{ "msg": { "clientId": "<Base64>" } }
```

**Step 2 — 解密 `clientId`**

`clientId` Base64 解码后长度为公钥模长（128 字节）。平台使用同一 RSA 密钥对的“公钥解密”（即指数 `e` 次方，模 `n`）：`plain = cipher^e mod n`，输出应为 PKCS#1 v1.5 type 1 填充 `00 01 FF...FF 00 <payload>`，取 `<payload>` 作为 JSON：

```json
{ "cid": "...", "sc": "...", "_t": "..." }
```

`cid` 与 `sc` 用于后续签名，可缓存约 12 小时。

### 10.6 请求签名算法

使用本地 RSA 私钥（PKCS#8 或 PKCS#1 PEM，2048-bit）完成：

```text
signToken(data):
    text = 按 key 字典序升序，拼接 key + value（无分隔符）
    sig  = RSA-SHA256-PKCS1v15(text 的 SHA-256 摘要)
    return Base64(sig)
```

对一次业务请求：

```text
paramToken = signToken({ "param": param })
cxtime     = 当前毫秒时间戳（字符串）
signt      = MD5( 按 key 字典序拼接以下键值对 + sc )
```

其中参与 `signt` 的键值对为：`cxcid=cid`、`cxtime=...`、`param=param`、`paramToken=...`（即按 `cxcid`, `cxtime`, `param`, `paramToken` 顺序拼接 `key+value`，末尾直接追加 `sc`）。

`param` 取值：

| 操作 | `param` |
| --- | --- |
| 开始考试 | `startExam_{relationID}-{clazzID}` |
| 保存/交卷 | `submitExam_{relationID}-{clazzID}-{enterPageTime}-{extracted}` |

其中 `enterPageTime` 为页面隐藏字段值；`extracted` 由当前题表单序列化后按题提取：对每个 `questionId`（可为逗号分隔多题）输出 `qid + "-" + answer`，其中答案按 `answer<qid>`、`answers<qid>`、或填空题 `blankNum<qid>` + `answer<qid><n>` 拼接，多题直接相连。页面无 `enterPageTime` 时可从 `name="enterPageTime"` 的 input 读取。

### 10.7 开始考试

```http
GET https://mooc1.chaoxing.com/exam-ans/exam/phone/start?{query}
Referer: https://mooc1.chaoxing.com/exam-ans/exam/phone/task-list?courseId={courseId}&classId={clazzId}&cpi={cpi}
X-Requested-With: com.chaoxing.mobile
```

| 参数 | 说明 |
| --- | --- |
| `courseId`、`classId`、`examId`、`cpi` | 课程/班级/考试/学习人 |
| `source` | `0` |
| `examAnswerId` | `relationID` |
| `keyboardDisplayRequiresUserAction` | `1` |
| `faceDetectionResult` | 空 |
| `captchavalidate` | 滑块验证通过返回的 `validate`（未触发时为空） |
| `jt` | `0` |
| `_v` | 毫秒时间戳 |
| `cxcid` | `cid` |
| `cxtime` | 签名时间戳 |
| `signt` | 签名 |
| `_signcode` | `1` |
| `_signc` | `1` |
| `_signe` | `0` |
| `signk` | `paramToken` |

返回考试答题页 HTML。错误页含 `访问异常`、`安全验证不通过`、`只允许手机` 等提示。

**答题页解析要点：**

- 当前题 ID：`name="questionId"` 或 `id="questionId"` 的 `value`
- 题型：`name="type<qid>"`；题型名：`name="typeName<qid>"`
- 当前题序号（从 0 开始）：`name="start"` 的 `value`
- 题干：`<div class="tit">...</div>`（先移除 `phone-questionExplanation` 区块、`<h3>`、灰色提示 `span` 与题型说明/题号前缀）
- 选项：匹配 `class` 含 `singleChoice` / `mulChoice` / `multiChoice` / `judge` / `trueOrFalse` / `answerList` 且带 `name="..."` 的 div；内部 `<span class="No">` 为标签，`<div class="answerInfo">` 为选项文本
- 总题数：`当前第 N 题…共 M 题` 或 `N / M`
- 剩余时间：`var maxtime = <秒>` 或 `id="remainTime"` 的 `value`
- 表单：`id="submitTest"` 所在 `<form>` 内的所有 `input`

服务端会保存本次考试的会话状态（当前页 HTML、`relationID`、`cid`、`sc` 等）。

### 10.8 保存当前题并进入下一题

**Step 1 — 提交答案（tempSave=true）**

```http
POST https://mooc1.chaoxing.com/exam-ans/exam/test/reVersionSubmitTestNew
```

查询参数：

| 参数 | 说明 |
| --- | --- |
| `classId`、`courseId`、`cpi` | 课程/班级/学习人 |
| `testPaperId` | 考试 ID |
| `testUserRelationId` | `relationID` |
| `version` | `1` |
| `tempSave` | `true`（保存草稿）/ `false`（最终交卷） |
| `_csign` | `1` |
| `_signcode` | `1` |
| `_signc` | `1` |
| `_signe` | `0` |
| `_signk` | `paramToken` |
| `_cxcid` | `cid` |
| `_cxtime` | `cxtime` |
| `_signt` | `signt` |

请求体：当前页表单隐藏字段 + 当前题答案（多选使用 `answers<qid>` 且按字典序拼接，单选/其他使用 `answer<qid>`），并附加 `cxcid`、`cxtime`、`signt`、`signk`。

Referer：

```text
https://mooc1.chaoxing.com/exam-ans/exam/test/reVersionTestStartNew?courseId={courseId}&classId={clazzId}&tId={examId}&id={relationID}&isphone=true
```

请求头使用 AJAX 模式与移动端 UA。响应：

```json
{ "status": "success", "msg": "", "data": "relationAnswerLastUpdateTime|remainTimeParam|enc" }
```

（`data` 也可能是对象，含 `finalSubmitTime` 等字段。）`status` 不为 `success` 时取 `msg` 报错。

**Step 2 — 加载下一题**

按 `data` 以 `|` 拆分（至少 3 段）得到 `relationAnswerLastUpdateTime`、`remainTimeParam`、`enc`：

```http
GET https://mooc1.chaoxing.com/exam-ans/exam/test/reVersionTestStartNew
Referer: https://mooc1.chaoxing.com/exam-ans/exam/phone/task-list?courseId={courseId}&classId={clazzId}&cpi={cpi}
X-Requested-With: com.chaoxing.mobile
```

| 参数 | 说明 |
| --- | --- |
| `keyboardDisplayRequiresUserAction` | `1` |
| `courseId`、`classId` | 课程/班级 |
| `source` | `0` |
| `imei` | 空 |
| `tId` | 考试 ID |
| `id` | `relationID` |
| `p` | `1` |
| `start` | 当前题序号 + 1 |
| `cpi` | 学习人 ID |
| `isphone` | `true` |
| `remainTimeParam` | Step 1 返回第 2 段 |
| `relationAnswerLastUpdateTime` | Step 1 返回第 1 段 |
| `enc` | Step 1 返回第 3 段 |

返回下一题页面，解析方式同 10.7。

### 10.9 整卷预览

一次性获取整份试卷的全部题目，包括题干、题型、分值和选项，无需逐题调用 `next`。

```http
GET https://mooc1.chaoxing.com/exam-ans/exam/phone/preview
Referer: https://mooc1.chaoxing.com/exam-ans/exam/test/reVersionTestStartNew?courseId={courseId}&classId={clazzId}&tId={examId}&id={relationID}&isphone=true
X-Requested-With: com.chaoxing.mobile
```

| 参数 | 说明 |
| --- | --- |
| `courseId`、`classId`、`cpi` | 课程/班级/学习人 |
| `source` | 当前页隐藏字段 `source`，通常为 `0` |
| `imei` | 当前页隐藏字段 `imei`，可为空 |
| `start` | 当前页隐藏字段 `start`（当前题序号） |
| `examRelationId` | 考试 ID（`tId` / `testPaperId`） |
| `examRelationAnswerId` | `relationID` |
| `monitorStatus`、`monitorOp` | 当前页隐藏字段，可为空或 `0` / `-1` |
| `remainTimeParam` | 当前页隐藏字段 `encRemainTime` |
| `relationAnswerLastUpdateTime` | 当前页隐藏字段 `encLastUpdateTime` |
| `enc` | 当前页隐藏字段 `enc` |

返回 HTML，每道题位于 `<div class="allAnswerList questionWrap ..." data="{qid}">` 中，可按 10.7 的规则解析题型、题干与选项；每题均带 `name="start"` 给出从 0 开始的题号。

预览页会暴露 `saveUrl=/exam-ans/exam/test/preview-save`，可能是整卷预览模式下的保存接口；该接口尚未验证，暂不建议直接依赖。

### 10.10 任意题跳转 / 返回修改

当预览页或答题页的隐藏字段 `allowAnswerBack=1` 时，可在保存当前题后跳转到任意题号（`start` 为从 0 开始的题号）。

先按 10.8 Step 1 调用 `reVersionSubmitTestNew?tempSave=true`，取得新的 `relationAnswerLastUpdateTime|remainTimeParam|enc`，然后请求：

```http
GET https://mooc1.chaoxing.com/exam-ans/exam/test/reVersionTestStartNew
Referer: https://mooc1.chaoxing.com/exam-ans/exam/phone/task-list?courseId={courseId}&classId={clazzId}&cpi={cpi}
X-Requested-With: com.chaoxing.mobile
```

参数与 10.8 Step 2 相同，另加：

| 参数 | 说明 |
| --- | --- |
| `preViewToEdit` | `true`，从预览/答题卡返回编辑模式 |
| `start` | 目标题号（从 0 开始） |

该接口与普通下一题使用同一个地址，区别是本请求把 `start` 设为任意目标题号并带 `preViewToEdit=true`。

### 10.11 交卷

重复 10.8 Step 1，但 `tempSave=false`，签名的 `param` 使用当前页的 `enterPageTime` 与当前题答案。响应：

```json
{
  "status": "success",
  "msg": "",
  "consumeMinutes": 35,
  "data": { "finalSubmitTime": 1735800000000 }
}
```

`consumeMinutes` 为考试用时（分钟）；`finalSubmitTime` 为交卷时间戳（毫秒）。`status == "success"` 即交卷成功。

**最短交卷时间限制：** 开考后 40 分钟内交卷会失败，提示：

```text
限时提交：考试40分钟内不允许提交考试
```

最早可交卷时间可用答题页隐藏字段计算：`receiveTime`（开考毫秒时间戳）或 `testReceiveTime` 加 40 分钟。`testLimitTime` 为本次考试总时长（分钟，实测 84）。不要对限时错误立即重复提交，应等到可提交时间后再交卷。

### 10.12 答题页常用隐藏字段

以下字段出现在考试答题页或整卷预览页，可作为签名、预览、交卷与状态判断的依据：

| 字段 | 说明 |
| --- | --- |
| `receiveTime` | 实际开考毫秒时间戳，用于计算 40 分钟最短交卷时间 |
| `testReceiveTime` | 服务端格式的开考时间（如 `2026年12月22日14:23`） |
| `testLimitTime` | 考试总时长（分钟） |
| `remainTime` / `encRemainTime` | 剩余时间（秒） |
| `encLastUpdateTime` | 最近一次保存/更新毫秒时间戳 |
| `enc` | 当前答题页签名令牌，用于预览、跳题等请求 |
| `allowAnswerBack` | `1` 表示允许返回修改答案 |
| `randomOptions` | 选项是否随机 |
| `source`、`imei` | 预览/跳题等请求需要原样回传 |
| `monitorStatus`、`monitorOp` | 监考状态参数，预览/跳题时按页面值回传 |
| `qbanksystem`、`qbankbackurl` | 题库系统标记与回跳地址，通常为 `0` 和空 |

### 10.13 考试过程中的风控验证码

所有考试请求（`exam-ans/*`）都可能返回 4 位字母数字图片验证码页面（含 `processVerify.ac` / `请输入图片中的验证码` / 反爬标记）。处理流程：

1. 获取图片：`GET https://mooc1.chaoxing.com/exam-ans/processVerifyPng.ac?t={毫秒时间戳}`（移动端 UA，Referer 为 `https://mooc1.chaoxing.com/exam-ans/`）
2. OCR 识别 4 位码
3. 提交：`GET https://mooc1.chaoxing.com/exam-ans/html/processVerify.ac?app=0&ucode={code}`（`X-Requested-With: com.chaoxing.mobile`，Referer 同上）
4. 若返回的页面仍是挑战页则识别错误，可重试（建议最多 5 轮）

---

## 11. 签到与课堂活动

域名：`mobilelearn.chaoxing.com`。

### 11.1 签到统计与记录

**统计**

```http
GET https://mobilelearn.chaoxing.com/v2/apis/signStat/getUserStat2
Referer: https://mobilelearn.chaoxing.com/page/sign/signStatisticsDetail?courseId={courseId}&classId={classId}&cpi={cpi}
```

**签到记录列表**

```http
GET https://mobilelearn.chaoxing.com/v2/apis/signStat/getActiveList
Referer: https://mobilelearn.chaoxing.com/page/active/stuActiveList?courseId={courseId}&classId={clazzId}&cpi={cpi}
```

公共参数：

| 参数 | 说明 |
| --- | --- |
| `classId` | 班级 ID |
| `courseId` | 课程 ID |
| `puid` | 用户 ID（SSO `uid`） |
| `duid` | 空 |
| `denc` | 空 |
| `pageSize` | 仅记录列表：`9999`（拉取全部） |

响应：

```json
{
  "data": {
    "list": [
      {
        "activeid": 111,
        "name": "第1次签到",
        "starttime": 1735600000000,
        "submittime": 1735600100000,
        "creatorName": "李老师",
        "userStatus": 1,
        "activeType": 1
      }
    ],
    "total": 5
  }
}
```

`userStatus` 状态映射：

| 值 | 含义 |
| --- | --- |
| `0` | 缺勤(未参与) |
| `1` | 已签到 |
| `2` | 教师代签 |
| `4` | 请假 |
| `5` | 缺勤 |
| `7` | 病假 |
| `8` | 事假 |
| `9` | 迟到 |
| `10` | 早退 |
| `11` | 签到已过期 |
| `12` | 公假 |

`getUserStat2` 返回签到汇总统计对象（上游 `data` 结构）。

### 11.2 课堂活动列表

**活动列表**

```http
GET https://mobilelearn.chaoxing.com/v2/apis/active/student/activelist
Referer: https://mobilelearn.chaoxing.com/page/active/stuActiveList?courseId={courseId}&classId={clazzId}&cpi={cpi}
```

| 参数 | 说明 |
| --- | --- |
| `fid` | 学校/机构 ID |
| `courseId` | 课程 ID |
| `classId` | 班级 ID |
| `showNotStartedActive` | `1`（包含未开始活动） |

响应：

```json
{
  "data": {
    "activeList": [
      {
        "id": 111,
        "type": 6,
        "nameOne": "活动名称",
        "startTime": 1735600000000,
        "endTime": 1735700000000,
        "status": 1,
        "logo": "https://...",
        "attendNum": 10,
        "releaseNum": 100,
        "userStatus": 1
      }
    ]
  }
}
```

- 活动状态：`0` 未开始、`1` 进行中、`2` 已结束
- 活动类型映射常见值：

| 类型值 | 名称 |
| --- | --- |
| 6 | 投票 |
| 7 | 问卷 |
| 8、10、14 | 评分 |
| 9、20 | 讨论 |
| 11 | 测验 |
| 21 | 抢答 |
| 23 | 章节测验 |
| 35、36 | 实践作业 |
| 42 | 随堂练习 |
| 43 | 作业 |
| 44 | 投票 |
| 45 | 问卷 |

**任务引擎学习任务（补充）**

```http
GET https://mobilelearn.chaoxing.com/v2/apis/active/getData
Referer: 同活动列表
```

| 参数 | 说明 |
| --- | --- |
| `DB_STRATEGY` | `DEFAULT` |
| `courseId` | 课程 ID |
| `classId` | 班级 ID |

响应 `data` 数组为学习任务（通常含 `name`、`cover`、`planCount`、`planFinishCount`、`taskStudyProgress`、`userTaskQualifyStatus` 等）。

---

## 12. 风控、验证码与反爬字体

### 12.1 普通接口的 4 位图片验证码

当接口返回挑战页时，平台按**源站（origin）**记录待验证状态。以 `https://mooc1.chaoxing.com` 为例：

**1) 获取图片**

```http
GET {origin}/processVerifyPng.ac?t={毫秒时间戳}
Referer: {origin}/antispiderShowVerify.ac
```

返回 `image/*` 图片。

**2) 提交答案（4 位字母或数字）**

```http
POST {origin}/html/processVerify.ac
X-Requested-With: XMLHttpRequest
Content-Type: application/x-www-form-urlencoded
Referer: {origin}/antispiderShowVerify.ac
```

表单：

| 字段 | 说明 |
| --- | --- |
| `app` | `0` |
| `ucode` | 4 位验证码 |

- 成功后同一源站请求立即恢复
- 失败会重新返回挑战页；错误信息可能为“验证码不正确”
- 常见被挑战的源站：`mooc1.chaoxing.com`（章节卡片、心跳）、`stat2-ans.chaoxing.com`（进度接口）
- 挑战状态通常 1–2 分钟后也会自动解除；建议在出现挑战时暂停请求并刷新令牌

### 12.2 挑战页识别标记

| 标记 | 说明 |
| --- | --- |
| `antispider` | 挑战/风控页 URL 或内容 |
| `提示页面` | 挑战页标题 |
| `请输入图片中的验证码` | 4 位验证码页 |
| `【9010】` / `【9011】` | 操作异常提示码 |
| `antispiderShowMsg.ac` + `9020` | 接口级反爬锁定（如课程列表 JSON、部分统计接口） |
| `antispiderShowVerify.ac` | 验证页 URL |

### 12.3 反爬字体（`font-cxsecret`）

见 [8.5](#85-反爬字体font-cxsecret)。除章节测验外，部分页面（如课程作业、考试）也可能内嵌同一字体；只对声明了 `font-cxsecret` `@font-face` 的页面进行解码。

### 12.4 频率与稳定性建议

- 进度明细、卡片等接口应加 200–350ms 抖动间隔，避免突发并发
- 视频心跳间隔不低于 5 秒，常用 60 秒并带随机抖动；直播心跳约 30 秒
- 同一账号多任务串行执行，不同账号之间再并行
- 同步/进度类数据存在延迟（分钟级），完成判定应多次轮询而非立即报错
- 遇到 202/HTML 挑战页时刷新 5.1 令牌并退避重试（建议 1.5s × 次数，上限 5s）

---

## 13. 附录：算法细节与常见标记

### 13.1 AES 登录参数加密

```text
算法：AES-128-CBC
密钥：u2oh6Vu^HWe4_AES（16 字节，同时用作 IV）
填充：PKCS#7（块大小 16）
输出：Base64 标准编码
```

即对任意明文 `msg`，按块补足 PKCS#7，CBC 加密后 Base64。用于登录的 `uname`、`password`、短信登录的 `verCode`。

### 13.2 MD5 签名（视频心跳）

```text
enc = lowercase_hex( MD5( "[" + clazzId + "][" + userid + "][" + jobid + "][" + objectId + "][" + (playingTime*1000) + "][d_yHJ!$pdA~5][" + (duration*1000) + "][0_" + duration + "]" ) )
```

### 13.3 考试签名摘要

```text
signToken(data):
    text = concat( key + value )  # key 按字典序升序
    sig  = RSA-SHA256-PKCS1v15( SHA256(text) )
    return base64(sig)

signt = MD5( "cxcid" + cid + "cxtime" + cxtime + "param" + param + "paramToken" + paramToken + sc )
```

（`signt` 实际由所有键值对按 `key` 字典序拼接后追加 `sc` 再取 MD5；上述四个键的字典序即 `cxcid` < `cxtime` < `param` < `paramToken`。）

### 13.4 常用题型编码（测验/作业）

| `type` | 含义 |
| --- | --- |
| `0` | 单选题 |
| `1` | 多选题 |
| `2` | 填空题 |
| `3` | 判断题 |
| `4`–`8`、`18`、`26` 等 | 主观题/其他 |

### 13.5 常见任务类型与 `property.module`

| 任务 `type` | `module` | 上报方式 |
| --- | --- | --- |
| `视频` | `video` | `/ananas/status` + `/multimedia/log/a/...` 心跳 |
| `音频` | `audio` | 同上，`dtype=Audio` |
| `文档` | `pdf` 等 | `GET /mooc-ans/job/document` |
| 超链接 | `zt` | `GET /mooc-ans/job/hyperlink` |
| `阅读` | `insertreadV2` | `GET /mooc-ans/job/readv2`，阅读时长用 `readlog` |
| `直播回放` | `insertlive` | `liveinfo` + `zhibo/saveTimePc` |
| `章节测验` / `作业` / `测验` | `work` | 第 8 / 9 节流程 |

### 13.6 错误与提示速查

| 提示/状态 | 含义与处理 |
| --- | --- |
| `请重新登录` / `请先登录` / `长时间没有操作` | 会话失效，重新登录 |
| `章节未开放` | 章节被锁定，需先完成前置任务 |
| `该测验需要验证码，暂不支持自动提交` | `/work/validate` 返回 `status=2` |
| `账号异常，请重新登录` | `/work/validate` 返回 `status=1` |
| `此作业已被老师删除` | 测验/作业已删除 |
| `作业已截止` / `已过截止时间` / `还未开始` / `没有权限` | 作业当前不可作答 |
| `触发任务点数量上限，暂停本课程` | 心跳返回 `hasJobLimit=true` |
| `本次学习时长已达上限` | 心跳返回 `videoTimeLimit=true`，等待后继续 |
| `直播尚未结束` | `liveStatus` 非 3/4，暂不能刷回放 |
| `验证码不正确` | 4 位验证码错误，重新获取图片 |
| `访问异常` / `安全验证不通过` / `只允许手机` | 考试入口被拒或 UA/签名不符 |
| HTTP 202 + `提示页面` | 风控挑战，见 12.1 |
| HTTP 403 + `antispiderShowMsg.ac` | 接口反爬锁定，等待或切换回退接口 |

---

*文档版本：2026 年整理，基于当前平台行为。接口参数与页面结构可能随超星改版变化，请以实际抓包为准。*
