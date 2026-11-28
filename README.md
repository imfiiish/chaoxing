# chaoxing · 超星刷课控制台

用 Go 写的本地 Web 应用：登录自己的超星 / 学习通账号，列出每门课的视频任务点，
并在后台按真实播放节奏自动上报观看心跳，直到任务点完成。

> 只操作自己的账号。所有请求直接发往 `*.chaoxing.com`，没有第三方服务器。
> 账号密码只存在于当前进程内存（或本目录的 `.env`）。

## 快速开始

```bash
cd chaoxing
cp .env.example .env        # 可选：填手机号 / 密码，也可以启动后在网页登录
./run.sh                    # http://localhost:8090
```

`run.sh` 会在需要时自动 `go build`。也可以手动：

```bash
go build -o chaoxing .
PORT=8090 ./chaoxing
```

打开 <http://localhost:8090>：

1. 左侧课程卡片 → **查看视频**
2. 选择 **刷本章视频**、**刷这个** 或 **刷完本课程视频**
3. 任务面板会实时显示每个视频的心跳、状态和日志；可随时停止
   - 默认**并发观看 3 个视频**，可在课程页调整；全局并发上限 8
   - 并发越高速度越快，但同一账号同时上报过多视频更容易触发风控
4. 任务结束后点 **刷新进度** 查看服务端确认的观看时长

## 功能

| 功能 | 说明 |
| --- | --- |
| 登录 / 退出 / 重新登录 | AES-128-CBC 加密 `fanyalogin`，会话自动续期 |
| 课程列表 | 进行中 / 已结束课程、封面、教师 |
| 视频任务点 | 按章节列出视频、完成状态、已观看时长、时间轴覆盖率 |
| 自动刷视频 | 单个 / 单章 / 整门课；默认 3 路并发、可调到 6 路；后台任务、可停止、实时日志 |
| 图片代理 | 课程封面、头像走 `/api/img` 绕过 CDN Referer 防盗链 |
| 单页控制台 | 原生 HTML/CSS/JS，嵌入二进制，无 npm 依赖 |

## 关键实现（踩坑记录）

视频心跳接口：

```
GET https://mooc1.chaoxing.com/mooc-ans/multimedia/log/a/{cpi}/{dtoken}
```

查询参数里最容易错的两处：

1. **`otherInfo` 必须去掉 `&courseId=...` 后缀。**
   章节卡片 `mArg.attachments[].otherInfo` 的值形如
   `nodeId_...-enc_xxx&courseId=268046854`，但播放器真正发心跳时只发送
   `&courseId=` 之前的部分；带上后缀服务端会返回 403「没有权限访问这个页面 code=6」。

2. **`enc` 的公式**（`duration` 用 `ananas/status` 返回的秒数）：

   ```
   enc = MD5("[clazzId][userid][jobid][objectId][playingTime*1000][d_yHJ!$pdA~5][duration*1000][0_duration]")
   ```

   其中 `userid` 是账号的 `puid`（查询参数），URL 路径里的 `userid` 是课程的 `cpi`。

其他要点：

- `objectId` / `dtoken` 来自 `GET https://mooc1.chaoxing.com/ananas/status/{objectId}?k={fid}&flag=normal&ro=0&_dc=<ms>`。
- 视频时长、`attDurationEnc`、`videoFaceCaptureEnc` 来自章节卡片
  `GET https://mooc1.chaoxing.com/mooc-ans/knowledge/cards?...` 内联的 `mArg = {...}`。
- 心跳间隔默认 60 秒，`playingTime` 每次 +60；首个包 `isdrag=3`，之后 `isdrag=0`。
- 借鉴 [Samueli924/chaoxing](https://github.com/Samueli924/chaoxing) 的做法：
  - 开始前先发一次 `playingTime=duration&isdrag=4` 的“拖到结尾”请求，部分视频会瞬间完成；
  - `rt` 从 `property.rt` 或 `otherInfo` 里的 `-rt_d` / `-rt_1` 推导，而不是写死 `0.9`；
  - 403 时依次尝试 `rt=1`、`rt=0.9`、刷新 `dtoken`、重新登录；
  - 心跳间隔加 ±10% 随机抖动，并发 worker 错开 0~1.5 秒启动；
  - 识别章节页的“章节未开放”并标记为跳过。
- **超星按真实观看时长累计。** 直接把 `playingTime` 跳到结尾、或把 `_t` 改成未来时间，
  服务端要么不累计 `watchTime`，要么直接忽略。因此长视频需要真实地跑那么久。
- 服务端存在任务点数量 / 单次学习时长上限（`hasJobLimit`、`videoTimeLimit`），
  触发后任务会暂停或等待。
- 已结束课程（课程状态 `state != 0`）通常不允许继续学习，网页会禁用刷课按钮；
  强行调用接口一般会得到 403。
- 观看时长和任务点状态在服务端有延迟，任务结束不一定立刻变「已完成」，可稍后刷新。

## 配置

| 环境变量 | 默认 | 说明 |
| --- | --- | --- |
| `CX_PHONE` | 空 | 手机号 / 学习通账号；为空则网页登录 |
| `CX_PASSWORD` | 空 | 密码 |
| `PORT` | `8090` | HTTP 端口 |

也可以把 `CX_PHONE` / `CX_PASSWORD` 写进 `.env`，启动时读取（已被 `.gitignore` 忽略）。

## HTTP API

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/status` | 登录状态 + 当前用户 |
| POST | `/api/login` | `{"phone","password"}` |
| POST | `/api/logout` | 退出并清空本地会话 |
| POST | `/api/relogin` | 用当前凭据重新登录 |
| GET | `/api/courses?all=1` | 课程列表 |
| GET | `/api/courses/{courseId}/{clazzId}/videos?cpi=` | 视频任务点（按章节） |
| GET | `/api/courses/{courseId}/{clazzId}/attachments?cpi=&chapterId=` | 章节卡片资源（调试） |
| POST | `/api/jobs` | 启动刷课任务 |
| GET | `/api/jobs` | 任务列表 |
| GET | `/api/jobs/{id}` | 单个任务 |
| POST | `/api/jobs/{id}/stop` | 停止任务 |
| GET | `/api/img?u=` | 图片代理（域名白名单） |

启动任务示例：

```bash
curl -X POST localhost:8090/api/jobs -H 'Content-Type: application/json' -d '{
  "courseId": 268046854,
  "clazzId": 157135440,
  "cpi": 499714365,
  "courseName": "形势与政策（2026年秋）",
  "jobIds": ["1787803708536409"],
  "interval": 60,
  "concurrency": 3
}'
```

`chapterId` 不传 = 整门课；`jobIds` 不传 = 该范围内所有未完成视频。
`concurrency` 默认 3，最大 8（同时观看的视频数量）。

## 数据来源

| 数据 | 接口 |
| --- | --- |
| 登录 | `POST passport2.chaoxing.com/fanyalogin`（AES-128-CBC，key/iv `u2oh6Vu^HWe4_AES`） |
| 用户 | `GET sso.chaoxing.com/apis/login/userLogin4Uname.do` |
| 课程 | `GET mooc1-api.chaoxing.com/mycourse/backclazzdata` |
| 学习页上下文 | `GET stat2-ans.chaoxing.com/study-data/index` |
| 视频任务点 | `GET stat2-ans.chaoxing.com/stat2/task/s/progress/detail` |
| 章节卡片 / `mArg` | `GET mooc1.chaoxing.com/mooc-ans/knowledge/cards` |
| 视频元信息 / dtoken | `GET mooc1.chaoxing.com/ananas/status/{objectId}` |
| 视频心跳 | `GET mooc1.chaoxing.com/mooc-ans/multimedia/log/a/{cpi}/{dtoken}` |
| 图片 | `photo.chaoxing.com`、`p.ananas.chaoxing.com`、`*.cldisk.com` |

## 参考项目

[Samueli924/chaoxing](https://github.com/Samueli924/chaoxing) 是一个成熟的 Python 实现，
本项目参考了其中与视频相关的思路（`isdrag=4`、`rt` 推导、403 恢复、章节未开放、随机抖动）。
它还有一些本项目尚未实现、但有参考价值的能力：

| 能力 | 参考文件 | 价值 |
| --- | --- | --- |
| 文档任务点 | `api/base.py: study_document` | 一次 GET `/ananas/job/document` 即可完成 |
| 阅读任务点 | `api/base.py: study_read` | `/ananas/job/readv2` |
| 章节学习次数 | `process.py` / `_extract_and_send_setlog` | 重复访问章节并发送 `setlog` |
| 验证码自动识别 | `api/captcha.py` | `ddddocr` 识别 `/processVerifyPng.ac` 并提交 |
| 章节测验题库 | `api/answer.py` | 多题库 provider、搜题、自动提交/仅保存 |
| 字体混淆解码 | `api/cxsecret_font.py` | 解析自定义 TTF 字形映射，还原题目文本 |
| 直播任务 | `api/live.py` / `live_process.py` | 直播心跳与观看时长 |
| 章节级并发 | `main.py: JobProcessor` | 4 线程章节队列 + 重试队列 |

本项目当前只做**视频任务点**，没有引入 OCR、题库和字体解码依赖。

## 当前范围

已实现：**视频任务点**。

尚未实现：文档任务点、章节测验、讨论、签到等写操作。`chaoxing-dashboard` 里的
只读看板接口仍然可以参考。

## 目录

```
chaoxing/
├── main.go              HTTP 服务 + API + 静态资源
├── cx/
│   ├── client.go        登录、课程、任务点、章节卡片、视频心跳
│   └── watch.go         后台刷课任务 / 日志 / 停止
├── web/                 控制台前端（embed 进二进制）
├── run.sh
└── .env.example
```
