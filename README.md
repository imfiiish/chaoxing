# chaoxing · 超星多账号刷课控制台

用 Go 写的本地 Web 应用（管理员视角）：同时管理多个学习通 / 超星账号，
每个账号独立登录、独立任务队列，可并行刷课；也可以在一门课上批量操作多个账号。

> 只操作自己的账号。所有请求直接发往 `*.chaoxing.com`，没有第三方服务器。
> 账号密码保存在本机 `accounts.json`，未完成任务保存在 `jobs.json`
> （都已加入 `.gitignore`），重启后会自动继续。

## 快速开始

```bash
cd chaoxing
./tools/setup_ocr.sh        # 可选：验证码自动识别（uv venv + ddddocr）
./run.sh                    # 自动编译并启动，http://localhost:8090
```

打开 <http://localhost:8090>：

1. 在 **账号管理** 里输入手机号 / 密码，点 **添加并登录**；可以添加任意多个账号
   - 密码登录被图形验证码 / 二次验证拦住时，可以展开 **手机验证码登录**：
     先在超星官方页面获取短信验证码，再回到控制台填写手机号和验证码
   - 也可以展开 **用浏览器 Cookie 登录**，粘贴浏览器里 `chaoxing.com` 请求的整段 Cookie（手机号可留空自动识别）
   - 已有账号的卡片上点 **Cookie** 可以随时替换过期会话
2. 每个账号卡片会显示登录状态、头像、运行中任务数
3. 点账号卡片 / **查看课程** → 选择课程 → **查看任务点**
4. 选择 **刷这个**、**刷本章** 或 **刷完本课程任务点**（视频 + 音频 + 文档 + 超链接 + 阅读）
   - 勾选 **所有账号一起刷** 后，会让每个已登录账号分别启动同一门课程
   - 同一账号启动多门课程时默认排队，依次完成；每门课的并发默认 1，可在任务卡片上
     改为 1/2/4/8/16/32/64
   - 排队中的课程可以点 **立即开始** 强行跳过队列，与当前任务同时运行
   - 每天 **23:00–08:00 自动暂停刷课**，08:00 自动继续；跨过暂停时段的任务会在
     任务卡片和账号分组上显示预计完成时间
   - 服务器重启后会自动恢复未完成任务，已完成的点不会重刷
   - 心跳间隔只影响视频（文档 / 超链接 / 阅读一次请求完成）
   - 阅读任务点完成只代表任务点通过，**不会自动增加「阅读累计」分钟数**；
     任务点页会显示 **补阅读时长**，按课程要求分钟数在后台按阅读页 5 秒心跳
     上报 `readlog`（超星次日更新，期间保持服务运行）
   - 已完成但观看时长不足 **85%** 的视频/音频（例如旧版本用 `isdrag=4` 留下的
     0.0 分钟记录）会自动补时长：任务点上会显示 **时长不足** 和 **补时长** 按钮，
     **刷本章**、**刷完本课程任务点** 也会一并带上这些任务点。服务端正常完成时
     观看时长通常就在 85–98%，这部分不会再补看。补看不会重新提交完成状态，
     最多重看 3 遍，并用进度接口确认服务端真的记上了时长
5. **任务队列** 汇总所有账号的任务，**同一账号的课程归在同一个分组**，显示队列
   顺序与预计完成时间；可按账号筛选，实时显示心跳与日志，可随时停止

多账号同时刷课：给账号 A 启动任务后，再切到账号 B 启动任务即可，两边会并行执行，
互不影响（登录态、Cookie、任务队列都是独立的）。同一账号内同一时间只刷 1 个任务点，
给同一账号启动多门课程时会按队列依次执行。

### 账号从哪里来

启动时会按以下顺序加载账号：

1. `accounts.json`（网页里添加的账号会自动持久化到这里）
2. 如果文件不存在：读取 `.env` 里的 `CX_ACCOUNTS`，格式 `手机号:密码,手机号:密码`
3. 兼容旧版单账号变量 `CX_PHONE` / `CX_PASSWORD`

也可以直接编辑 `accounts.json`：

```json
[
  { "phone": "13800000000", "password": "password", "auth": "password" },
  {
    "phone": "13900000000",
    "password": "password",
    "cookies": "_uid=...; _d=...; UID=...; uf=...",
    "auth": "cookie"
  }
]
```

同一个账号的 `password` 和 `cookies` 可以同时保存，不会互相覆盖；`auth`
决定下次登录先用哪一种（`password` 或 `cookie`）。`auth` 省略时兼容旧行为：
有 `cookies` 就用 Cookie，否则用密码。用网页添加密码 / Cookie / 验证码登录时，
只会切换当前使用的登录方式，已保存的另一种凭据会保留下来。想切回密码登录，
用同一手机号再添加一次密码即可；想切回 Cookie，点账号卡片上的 **Cookie**。

用网页添加时会先校验 Cookie，并把识别到的手机号一起存下来；手写的文件如果
只有 `cookies`，账号 ID 会退化为 `cookie-<uid>`。

手机验证码登录成功后，控制台会把这次会话导出成 `cookies` 保存（短信验证码
不能重复使用，无法像密码那样下次自动重登）。如果之前已经保存过密码，密码
会保留，不会因为验证码登录而丢失；Cookie 过期后可以重新用验证码登录一次，
或在账号卡片上粘贴新的浏览器 Cookie。

> Cookie 等同于登录凭证。抓取方法：浏览器开发者工具 → Network → 任意
> `chaoxing.com` 请求 → Request Headers → 复制整段 `Cookie`。需要包含登录态
> （常见为 `_uid`、`_d`、`UID`、`uf`、`fid`、`_tid`）；有效期跟浏览器会话一致，
> 过期后在账号卡片上点 **Cookie** 重新粘贴即可。

## 功能

| 功能 | 说明 |
| --- | --- |
| 多账号管理 | 添加 / 删除 / 重新登录 / 退出，账号持久化到 `accounts.json` |
| 手机验证码登录 | 密码登录被图形验证码拦住时，可在官方页面获取短信验证码，用手机号 + 验证码登录；登录后会话自动保存为 Cookie |
| Cookie 登录 | 密码登录被验证码拦截时，可粘贴浏览器 Cookie 登录；Cookie 失效后可在账号卡片上一键替换，也支持手写进 `accounts.json`；与密码可同时保存，不会互相覆盖 |
| 独立会话 | 每个账号独立 Cookie jar、独立登录态，互不干扰 |
| 任务队列 | 每个账号一条独立任务队列；不同账号可同时执行，同一账号的任务默认依次完成；前端按账号分组并估算完成时间 |
| 强行开始 | 排队中的课程可点「立即开始」跳过队列，与当前任务同时运行 |
| 课程并发 | 任务卡片上可把每门课的并发调成 1/2/4/8/16/32/64（默认 1），运行中调整即时生效 |
| 夜间暂停 | 每天 23:00–08:00 暂停刷课，08:00 自动继续；预计完成时间会跳过暂停时段 |
| 断点续刷 | 未完成任务持久化到 `jobs.json`，服务器重启后自动恢复队列，已完成的点不会重刷 |
| 课程 / 任务点 | 按账号读取课程、章节视频 / 文档、完成状态、已观看时长、时间轴覆盖率 |
| 课程右栏 | 点开课程弹出右侧抽屉，分「概览 / 任务点 / 作业 / 考试 / 章节测验 / 签到 / 互动」7 个标签，按需加载；作业标签可直接打开课程级作业 |
| 章节测验作答 | 单独列出章节测验 / 作业，显示状态与得分；可在线读题、手动选择答案并提交判分（不猜答案） |
| 预制答案题库 | 章节测验按「课程 + 测验 + 题干」匹配 `answers.json` 里的预制答案，打开即预填；随机选项按可见 A/B/C/D 映射到提交值 |
| 课程作业作答 | 作业标签里的课程级作业（`chapterId=0`、无 jobid）也能在线读题、作答并提交；已提交的作业按报告页只读展示答案、对错与得分 |
| 反爬字体解码 | 章节测验的题目文字用子集字体混淆，服务端按字形比对自动还原成明文，可直接阅读 / 复制 / 交给 AI |
| 课程完成率 | 课程卡片一次请求批量显示任务点完成数 / 完成率（`stu-job-info`） |
| 成绩 / 学习时长 | 概览显示综合成绩、考核权重、各板块得分、班级平均、排名、作业加权明细；任务点页显示音视频累计观看 / 总时长、阅读累计 / 要求时长 |
| 自动刷任务点 | 视频 + 音频 + 文档 + 超链接 + 阅读：单个 / 单章 / 整门课；每门课并发默认 1（可调 1–64 路），多门课按队列依次执行，也可强行开始；后台任务、可停止 |
| 重复任务防护 | 同一账号下相同任务点已有任务时拒绝重复启动（HTTP 409），前端点击防抖 |
| 批量开课 | 勾选“所有账号一起刷”后，按课程 ID 或课程名在其他账号上自动匹配并启动 |
| 文档 / 超链接 / 阅读任务点 | 通过 `job/document`、`job/hyperlink`、`job/readv2` 一键完成 PDF / PPT / Word、外链和阅读任务点，无需下载或打开页面 |
| 阅读时长 | 任务点页显示「补阅读时长」，后台按 `multimedia/readlog` 5 秒心跳补足课程要求的阅读分钟数；服务端统计次日更新 |
| 风控验证码 | 被超星返回「提示页面」（HTTP 202 + `antispiderShowVerify.ac`）时抓取验证码图片；默认用 ddddocr 自动识别全部域名（`tools/setup_ocr.sh`），失败才需手动输入，验证通过后不重登，被拦下的任务自动继续 |
| 任务看板 | 汇总所有账号任务，按账号筛选，保留左右栏滚动位置，实时日志 |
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

文档任务点只用一次 GET 完成（`job/document`），不需要心跳；`jtoken` 来自章节卡片
`mArg.attachments[].jtoken`，和视频附件一样需要先读取 `knowledge/cards`。

其他要点：

- `objectId` / `dtoken` 来自 `GET https://mooc1.chaoxing.com/ananas/status/{objectId}?k={fid}&flag=normal&ro=0&_dc=<ms>`。
- 视频时长、`attDurationEnc`、`videoFaceCaptureEnc` 来自章节卡片
  `GET https://mooc1.chaoxing.com/mooc-ans/knowledge/cards?...` 内联的 `mArg = {...}`。
- 心跳间隔默认 60 秒，`playingTime` 每次 +60；首个包 `isdrag=3`，之后 `isdrag=0`。
- 任务点进度接口返回的 `list[].width` 是**进度条像素宽度**（满宽 565px），
  不是百分比；后端会换算成 0–100，未确认完成的任务点最多显示 99.9%。
- 借鉴 [Samueli924/chaoxing](https://github.com/Samueli924/chaoxing) 的做法：
  - `rt` 从 `property.rt` 或 `otherInfo` 里的 `-rt_d` / `-rt_1` 推导，而不是写死 `0.9`；
  - 403 时依次尝试 `rt=1`、`rt=0.9`、刷新 `dtoken`、重新登录；
  - 心跳间隔加 ±10% 随机抖动，任务点启动错开 0~1.5 秒；
  - 识别章节页的“章节未开放”并标记为跳过。
- **超星按真实观看时长累计。** 直接把 `playingTime` 跳到结尾、或把 `_t` 改成未来时间，
  服务端要么不累计 `watchTime`，要么直接忽略。因此长视频需要真实地跑那么久。
  特别地，`isdrag=4` 的“拖到结尾”请求虽然可能把任务点标成已完成，但观看时长仍是
  0.0 分钟；本工具已不再发送该请求，只用真实心跳累计时长。对已经处于「已完成」
  但观看时长低于 **85%** 的任务点，点任务点上的 **补时长**，或者用 **刷本章** /
  **刷完本课程任务点** 都会从 00:00 重看（最多 3 遍，通常 1–2 遍即可），并回读进度
  接口确认 `watchTime` 已补足。服务端正常完成时通常停在 85–98%，最后 1–2 分钟不会
  计入观看时长，因此不会再补看这部分。服务端统计有延迟，补看刚结束时可能仍显示旧值。
  补看按视频原时长消耗真实时间，长视频可能较慢。
- 服务端存在任务点数量 / 单次学习时长上限（`hasJobLimit`、`videoTimeLimit`），
  触发后任务会暂停或等待。
- 重复点击“刷这个”不会创建多个任务：后端在插入任务时原子检查同账号下是否已有
  任务正在处理相同任务点，有则返回 409；前端也会在请求期间忽略重复点击。
- 已结束课程（课程状态 `state != 0`）通常不允许继续学习，网页会禁用刷课按钮；
  强行调用接口一般会得到 403。
- 观看时长和任务点状态在服务端有延迟，任务结束不一定立刻变「已完成」，可稍后刷新。
- 进度接口 `stat2-ans.chaoxing.com/stat2/task/s/progress/detail` 有频率限制：
  短时间内翻太多页（长课程一页 16 章，118 章就是 8 页）会返回一个 HTML「提示页面」，
  也就是控制台里的「返回 HTML 页面（可能触发风控或需要验证）」。处理方式：
  1. 分页之间加 200–340ms 抖动，不再连发；
  2. 单页失败时刷新 `study-data/index` 的 token（`pEnc`）后重试同一页，最多 3 次，退避 1.5s/3s/4.5s；
  3. 20 秒内的重复读取直接用内存缓存（同课程重复点开只发一轮请求）；
  4. 被限流时退回到上一次成功的数据，并在界面顶部提示「超星暂时限制了进度接口」，
     而不是直接报错。冷却 1–2 分钟后自动恢复正常（接口失败不会弹掉登录态）。

### 风控验证码（提示页面）

除了上面的进度接口，`multimedia/log`（视频心跳）、`knowledge/cards`（章节卡片）、
`study-data/index` 也会返回同一个 **HTTP 202 + `antispiderShowVerify.ac`** 页面：

```html
<title>提示页面</title>
<p>【9010】操作异常，请输入图片中的验证码</p>
<form action="/html/processVerify.ac"><input name="ucode" maxlength="4"></form>
<img src="/processVerifyPng.ac?t=...">
```

处理方式：

1. 所有上游响应都经过 `rawWith`，命中 `提示页面` / `antispider` / `【9010】` / `【9011】` /
   `请输入图片中的验证码` 时记为「该域名的待验证挑战」（按 `mooc1` / `stat2-ans` 分开记）；
2. 控制台轮询 `/api/accounts` 时账号卡片出现「需输入验证码」，自动弹窗显示
   `/processVerifyPng.ac` 图片（服务端带着该域名的 Cookie 去取，域名白名单限制在 `*.chaoxing.com`）；
3. 输入的 4 位字符提交给同域名的 `/html/processVerify.ac`（`app=0&ucode=`），
   错误答案返回 400 并累加尝试次数、换一张图；
4. 验证成功后不重新登录（重新登录会换 Cookie jar、把刚解开的验证也一起丢掉），
   刷课任务在下一次重试（最多 60 秒）时自动恢复；
5. 若风控自己解除，下一次成功请求会立刻清掉这条待验证记录，不会一直提示。

### 课程列表 403（`antispiderShowMsg.ac` / 9020）
有些账号会被单独限死在旧课程列表接口 `mooc1-api/mycourse/backclazzdata` 上：
它返回 **HTTP 403** 并跳转到 `antispiderShowMsg.ac`，JSON 版本还会给出
`{"error_description":"我们发现您的访问有异常，请联系客服解决！(9020-log)"}` 和
`locked_cookie` / `locked_ip`。这不是课程结束或登录失效，同一账号的
`i.chaoxing.com`、`mooc2-ans` 和课程详情接口仍然正常。

控制台会自动回退到新版课程页使用的 `mooc2-ans/visit/courselistdata`
（`courseType=1` 的我学的课），从 HTML 课程卡片里解析 `courseId` / `clazzId` /
`cpi`，所以课程列表仍能正常加载。只有回退也失败时才报错，并且错误信息会带上
超星返回的原始原因，而不是笼统的「课程可能已结束」。

#### 验证码自动识别（默认开启，Python + ddddocr）

安装到项目根目录的 `.venv`（需要 [uv](https://docs.astral.sh/uv/)）：

```bash
./tools/setup_ocr.sh      # uv venv --python 3.12 .venv + uv pip install ddddocr
```

装好后重启服务即可：

- **默认全部自动识别**：后台每 5 秒检查一次待验证挑战，前端发现新挑战也会立即请求识别；
  所有域名（`mooc1` / `stat2-ans` 等）都会自动取图 → 识别 → 提交，成功后任务自动恢复；
- 识别错误会换一张图重试，默认最多 3 次，同一域名失败后冷却 45 秒，避免连续答错；
- 只有自动识别失败时才弹出验证码窗口，可手动输入或点「自动识别 / 自动识别全部」重试；
- 未安装 ddddocr 时自动识别禁用，回退为手动输入流程；
- 识别器只把图片喂给本地 Python 脚本 `tools/captcha_ocr.py`，不联网、不上传图片。

每个账号同一时间只刷 1 个任务点。如果仍频繁被风控，可把心跳间隔调回 60 秒，
或减少同时刷课的账号数量。

## 配置

| 环境变量 | 默认 | 说明 |
| --- | --- | --- |
| `CX_ACCOUNTS` | 空 | 首次启动时导入的账号，`手机号:密码,手机号:密码` |
| `CX_PHONE` / `CX_PASSWORD` | 空 | 兼容旧版单账号写法 |
| `PORT` | `8090` | HTTP 端口 |
| `CX_CXSECRET_FONT` | 空 | 解码章节测验反爬字体用的参照字体，默认自动查找 Noto Sans CJK / 思源黑体 |
| `CX_OCR` | `1` | 设为 `0` 关闭验证码自动识别（后台自动解 + 手动按钮），仍可手动输入 |
| `CX_OCR_TRIES` | `3` | 每张验证码最多识别并提交几次（1–5） |
| `CX_OCR_PYTHON` | 自动查找 `.venv/bin/python` | 指定 Python 解释器 |
| `CX_OCR_SCRIPT` | `tools/captcha_ocr.py` | 指定识别脚本 |
| `CX_OCR_TIMEOUT` | `45` | 单次识别超时（秒） |

`accounts.json` 保存所有账号（含密码，权限 `0600`），`jobs.json` 保存未完成任务
（权限 `0600`），两者都已被 `.gitignore` 忽略。`answers.json` 保存预制答案题库，
是可读的 JSON（同样按 `0600` 原子写入），不含任何登录凭证。

### 任务队列模型

- 每个账号一个 `cx.Manager`，默认同一时间只运行 1 个任务，任务点也按课程并发数逐个处理。
- 不同账号的任务可以并行；同一账号启动多门课程时按启动顺序排队，账号空闲后自动开始下一个。
- **课程并发**：每门课默认 1 个任务点，任务卡片上可选 1/2/4/8/16/32/64；运行中调整时，
  调度器会在下一个任务点前增加 worker，降低时等当前任务点结束再收缩。
- **强行开始**：排队中的课程可以跳过队列立即启动，此时同一账号会有多个任务同时运行；
  队列在所有运行中任务结束后才继续。并发越高越容易被超星风控，默认 1 最稳。
- **夜间暂停**：每天 23:00–08:00 不发任何刷课请求，运行中的任务会等待并在 08:00
  自动继续；补阅读时长只累计实际活跃的分钟数。
- **预计完成时间**：按剩余视频时长（时长 − 已观看时长）+ 一次性任务点的固定开销
  估算，除以课程并发数（不低于单个最长任务），并跳过夜间暂停时段；账号分组显示
  整条队列的预计完成时间。
- **断点续刷**：未完成任务每 3 秒（有变化时）写入 `jobs.json`，正常退出时再保存一次；
  重启后登录完成即恢复队列，重启前已完成的点标记为跳过，中断的点重新执行。

## HTTP API（管理员）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/status` | 全局统计（账号数 / 已登录 / 运行中） |
| GET | `/api/accounts` | 账号列表 + 统计 |
| POST | `/api/accounts` | `{"phone","password"}` 添加账号并登录 |
| POST | `/api/accounts/sms` | `{"phone","code","countryCode?"}` 用手机验证码登录并保存会话 Cookie |
| DELETE | `/api/accounts/{id}` | 删除账号并停止其任务 |
| POST | `/api/accounts/{id}/login` | 重新登录 |
| POST | `/api/accounts/{id}/relogin` | 强制重新登录 |
| POST | `/api/accounts/{id}/logout` | 退出 |
| GET | `/api/accounts/{id}/captcha` | 待输入的风控验证码（`host` / `message` / 已尝试次数） |
| GET | `/api/accounts/{id}/captcha/image?host=` | 该域名的验证码 PNG（服务端代取，浏览器不直连超星） |
| POST | `/api/accounts/{id}/captcha` | `{"host","code"}` 提交 4 位验证码；错误返回 400 并累加尝试次数 |
| POST | `/api/accounts/{id}/captcha/auto` | `{"host","tries"}` 自动识别并提交该域名的验证码 |
| GET | `/api/ocr` | 验证码识别器状态（是否安装 / python 路径 / 最大尝试次数） |
| GET | `/api/accounts/{id}/courses?all=1` | 该账号的课程列表 |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/videos?cpi=&page=` | 视频 / 文档任务点（每页 4 个上游页）+ 课程任务总数 |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/overview?cpi=` | 课程概览（stat2 学习记录 + 待办） |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/works?cpi=` | 作业列表（stat2 统计接口） |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/course-works?cpi=` | 作业列表 + `openable`（能否在控制台打开） |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/exams?cpi=` | 考试列表 |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/chapter-exams?cpi=` | 章节测验列表（含得分） |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/signs?cpi=` | 签到统计 + 每次签到记录 |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/activities?cpi=` | 课堂互动（签到 / 抢答 / 投票 / 问卷 …） |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/attachments?cpi=&chapterId=` | 章节资源（调试） |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/works/{jobId}?cpi=&chapterId=&workId=` | 读取测验题目（反爬字体自动解码，失败则回退原字体渲染） |
| POST | `/api/accounts/{id}/courses/{courseId}/{clazzId}/works/{jobId}/submit?cpi=&chapterId=&workId=` | `{"answers":{"题目id":"A"}}` 提交测验 |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/course-works/{wrId}?cpi=` | 读取课程级作业（一页一题全部读完） |
| POST | `/api/accounts/{id}/courses/{courseId}/{clazzId}/course-works/{wrId}/submit?cpi=` | `{"answers":{"题目id":"A"}}` 提交课程级作业 |
| GET | `/api/answers` | 读取预制答案题库（`answers.json` 的解析结果） |
| POST | `/api/answers` | 新增 / 合并一份测验的预制答案（按题干去重） |
| DELETE | `/api/answers` | 删除题库条目（`courseId` / `course` / `quiz` / `jobId` / `workId`） |
| PUT | `/api/answers` | 用请求体整体替换题库（导入） |
| POST | `/api/accounts/{id}/jobs` | 为该账号启动刷课任务 |
| GET | `/api/jobs` | 所有账号的任务 |
| GET | `/api/jobs/{id}` | 单个任务 |
| POST | `/api/jobs/{id}/stop` | 停止任务 |
| POST | `/api/jobs/{id}/start` | 排队中的任务立即开始（跳过队列） |
| POST | `/api/jobs/{id}/concurrency` | `{"concurrency":4}` 调整该课程的并发（1–64，默认 1） |
| GET | `/api/img?u=` | 图片代理（域名白名单） |

课程标签页都支持 `&refresh=1` 跳过服务端缓存；`/courses?refresh=1` 同理。

### 网络请求优化

- **`pEnc` 用对地方**：`study-data/*`、`chapter-exam/*` 用学习记录页 HTML 里的 `pEnc`；
  只有 `task/s/index` 和 `progress/detail` 用 `jobEnc`（`temp/04_StudyData.md` / `06_ProgressDetail.md`）。
  用错 token 会拿到 HTML 提示页，看起来像风控。
- 课程列表 / `stu-job-info` 缓存 2 分钟，`study-data` 概览 3 分钟，作业 / 考试 / 签到 / 互动 2 分钟，
  `stat2` token 与课程 `enc` 5 分钟；同一个 key 的并发请求合并成一次（singleflight）。
- 课程列表返回后，后台最多预取 12 门进行中课程的概览（2 路并发，2 分钟冷却），
  打开课程右栏时直接命中缓存——与 `chaoxing-dashboard` 的 `/api/overview` 预热行为一致。
- 右栏打开时只请求「概览」，其余标签首次点击才加载，切回不会重复请求；
  标签接口使用单次请求，不再为 HTML 提示页等待 2s/6s 重试。
- 任务点有两级缓存：刷课任务用 20 秒（保证状态新鲜），右栏阅读用 4 分钟（避免重复翻页）；
  「刷新进度」会同时失效两者。
- 右栏「任务点」按每 4 个上游 `progress/detail` 页合成一页展示，翻页时只拉这 4 页；
  「刷完本课程任务点」后台任务仍会按顺序拉全量任务点。
- 章节卡片按「课程 + 章节」缓存 90 秒：同一章多个视频不再重复 4–6 个请求（学习页 token + 卡片列表）。
- 概览按 `study-data/index` 里的 `showScore` / `showSelfExam` / `showCxClass` / `haveLivePlaybackTime` /
  `isDigitalTextbook` / `v` 条件请求 12–17 个 `study-data/*` 模块（最多 6 路并行），
  并补上网页会发的 `studyTaskRemind` POST；单个失败只在该模块显示错误，不拖垮整页。
- 作业 / 考试按网页的 `pageSize=16` + `totalPage` 翻页，章节测验同样翻页；
  任务点 `status=0`、`chapter-exam` 用章节测验页作为 Referer，尽量贴近网页请求。
- `/api/jobs` 列表只返回最近 120 条日志（单任务详情仍为全量），前端轮询在后台标签页降频到 15 秒。
- 任务快照带有 `concurrency`、`remaining`（预计剩余秒数）和 `etaAt`（按账号队列与
  并发推算的预计完成时间，已跳过 23:00–08:00 暂停时段）；`jobs.json` 只保存仍有
  剩余工作的任务，并恢复每门课的并发设置。
- 任务历史每个账号最多保留 60 个，避免长期运行后任务看板和内存无限增长。
- 顶部状态栏显示累计「上游请求」数（`/api/status` 的 `requests`），方便和 Python 看板对比。

启动任务示例：

```bash
curl -X POST localhost:8090/api/accounts/13800000000/jobs \
  -H 'Content-Type: application/json' -d '{
  "courseId": 100000001,
  "clazzId": 200000002,
  "cpi": 300000003,
  "courseName": "课程名称",
  "jobIds": ["1700000000000000"],
  "interval": 60,
  "concurrency": 1,
  "autoResolve": false
}'
```

- `chapterId` 不传 = 整门课；`jobIds` 不传 = 该范围内所有未完成的视频和文档任务点。
- `autoResolve=true`：按 `courseId/clazzId`，找不到时按 `courseName`
  在该账号的课程里重新匹配，用于“所有账号一起刷”。
- `concurrency` 默认 1，最大 64；运行中可用 `POST /api/jobs/{id}/concurrency` 调整。
- 重复启动同一批任务点会返回 HTTP 409；启动其他课程会进入该账号的队列依次执行，
  也可以对排队中的任务调用 `POST /api/jobs/{id}/start` 强行开始。

### 章节测验作答

- 测验主页面 `doHomeWorkNew` 的题干/选项用子集字体反爬：页面文字里是
  `夰国夳产党` 这类生僻字，`@font-face` 再把这些码位画成真字的字形，
  所以人眼看着正常、复制出来却是乱码。
- 现在由服务端直接解码：取出页面内嵌的 `font-cxsecret` 字体，把每个字形
  渲染成位图，与本机的思源黑体 / Noto Sans CJK（同为 Adobe Source Han Sans
  字形）逐字比对，得到「假字 → 真字」映射后改写题干和选项，接口直接返回
  明文；`fontDecoded` / `fontMissing` 告诉前端解出了多少。
- 只接受「足够像且明显好于第二名」的匹配，识别不了的字符保持原样并计入
  `fontMissing`（通常一页 0–2 个，属于 Chaoxing 用了旧版字形的情况）。
- 参考字体默认在本机查找（`NotoSansCJK-*.ttc` / `SourceHanSans*`），也可以用
  `CX_CXSECRET_FONT=/path/to/font.ttc` 指定；找不到参考字体时会退回旧行为：
  把 `@font-face` 返回给前端用原字体渲染（看着正常，但复制仍是乱码）。
- 提交时先请求 `selectWorkQuestionYiPiYue` 取同一份题目的明文并合并；注意
  「已批阅」页面有时同样带反爬字体，所以只要页面里有字体就一律解码。
- 知识点里挂的测验（卡片 `worktype` 为 `workA`）在进度接口里
  `workRelationId` 恒为 `0`，只有 `workid` 这个 32 位十六进制串。这类测验要
  先走 `mooc-ans/api/work?api=1&workId=<hex>&needRedirect=true&ktoken=...`
  （`ktoken` 来自章节卡片 `mArg.defaults`），服务端 302 到真正的
  `doHomeWorkNew?...&workId=<数字>` 页面，从跳转后的 URL 里就能拿到数字
  workId 和 `workAnswerId`。号码未知时统一先试这条路，失败再回退到统计接口
  查 workId，因此打开测验不再需要扫全课程进度。
- 提交前调用 `work/validate`（`status=3` 才可提交），再 POST
  `addStudentWorkNewWeb`，表单里带 `answer{题目id}`、`answertype{题目id}`、
  `answerwqbid`（所有题目 id 逗号分隔）。
- 单选/多选会去掉空格并转大写，多选自动排序；判断题按“对/错”单选提交；
  填空、简答等题型退化为文本框。
- 随机选项的显示字母和提交值不同：页面用 `data` 作为提交值，界面显示的是
  `label`（A/B/C/D），提交时始终使用 `data`。
- **不猜答案。** 需要验证码（`validate status=2`）时会明确报错。
- 题目中的图片/公式目前只保留文字，可能显示不完整。

### 预制答案题库（answers.json）

章节测验的题目会从题库轮换抽取，选项顺序也会随机打乱，所以答案按**题干**保存，
值使用页面能看到的标签（`A` / `AB` / `对` / `错`），提交时再由服务端映射成当前页面的
`data` 值。题库文件与 `accounts.json` 放在同一目录：

```json
{
  "version": 1,
  "entries": [
    {
      "courseId": 268046854,
      "course": "形势与政策（2026年秋）",
      "quiz": "2.1",
      "jobId": "work-...",
      "workId": 56820591,
      "questions": [
        {
          "title": "中国共产党和中国政府能够一茬接着一茬干……",
          "type": 0,
          "answer": "C",
          "options": [{ "label": "A", "text": "……" }]
        }
      ]
    }
  ]
}
```

- 匹配顺序：`jobId` → `workId` → `courseId` → 课程名（忽略空格 / 标点）。
  同一门课换账号、换 clazzId 后仍能命中；`quiz` 既可以是 `2.1`，也可以是
  `2.1、制定和实施五年规划……` 这样的完整章节标题。`workId` 一致时优先于标题，
  所以题库写「1.4、章节测验」、页面显示「第一章」也能命中。
- 题干匹配会去掉空白和标点，所以从页面复制、手写或从报告页保存的题目都能对上；
  同一题干重复保存只更新答案，不会产生重复条目。
- 打开测验时命中的题目会直接预填，标题旁显示「题库预填 x/y」，每题下方标注
  「题库预制答案」；提交前仍可手动修改。
- 测验弹窗不提供「保存到题库」按钮；需要新增 / 修改题库时直接编辑 `answers.json`，
  或调用 `POST /api/answers`（按题干合并，答案使用可见标签）。
- 已内置 `形势与政策（2026年秋）` 的 `2.1`–`2.4` 四个章节小测（共 20 题），并合并了
  本机 `~/answer.json` 里 5 个账号、9 门课的历史作答（1154 题），以及 `~/answer.txt` 里
  陈林《国家安全教育》的作业一 / 作业二（20 题）。合计 **11 门课 / 342 份测验 / 1194 题**。
- 历史作答统一转换成页面可见标签：提交值（如 `true` / `false`、`B,C,D`）会按题目选项映射回
  `对` / `错` 或 `A` / `AB`；`~/answer.txt` 的纯文本答案按题号顺序对应到题库题目。
  题干、选项和 `workId` 从 pi 会话历史及课程接口中还原。
- 合并的是**当时实际提交的答案**，其中包含未满分的测验，因此只作为预填参考，
  不要把题库当成标准答案。
- 提交前请核对答案；抽到题库外的新题时可以在弹窗里手动作答，题库需要另外编辑文件或调用接口补充。
- 手动编辑 `answers.json` 后重启服务生效。
- 题库只用于**预填**，不会自动交卷；是否提交仍由使用者确认。

### 课程级作业（作业标签）

- 进度接口里 `chapterId=0`、没有 `jobid` 的作业（`work-stastics/stu-works` 的
  `wrId` + 32 位 `workId`）打不开章节测验入口：`doHomeWorkNew` / `api/work`
  对它们一律返回 403「您没有权限访问这个页面」。它们只能走手机 work 模块：
  `work/stu-work`（列表，链接带 `enc_task`）→ `android/mtaskmsgspecial`
  （302 到 `work/phone/task-work`）→ `work/phone/doHomeWork`（一页一题，
  `index` 从 0 到 n-1）→ `work/phone/doNormalHomeWorkSubmit`（`tempSave=true`
  保存单题，`tempSave=false` 交卷并返回 `stuStatus`）。
- 手机模块把「当前第几题」记在**服务端会话**里（`jrose` Cookie）：一个会话只有
  第一次请求认 `index`，之后 `index=1..n` 都会返回第一题。所以读题时每页都用
  一个临时 Client（共享登录 Cookie、去掉 `jrose`）各开一个会话；保存/交卷同理，
  每次 POST 用独立会话，不依赖会话里的题号。
- 题目结构：`h2.titType` → 题型与题号；`div.ans-cc` → 题干；
  单选 `<span data="answer{id}" orichoice="A">` + `<div id="A">`；
  多选 `class="dxcheck"`（提交字段是 `answers{id}`，不是 `answer{id}`）；
  判断 `data="true|false"` + `aria-label="A.对"`。
- 第一次读取一份没打开过的作业时，服务端会创建一条空答题记录（状态 8 未查看
  → 6 已保存）；读取本身不写答案，提交时才逐题 `tempSave=true` 并交卷。
- 已提交的作业不再有答题页，入口页会换成「查看详情」（`look()` →
  `phone/selectWorkQuestionYiPiYue?...&status=4`）。此时走报告页：
  `selectWorkQuestionYiPiYue?...&status=4` 给出得分和答题次数，
  `selectWorkQuestionYiPiYue?isReport=false&times=` 一次返回全部题目、正确答案、
  我的答案和每题得分。控制台按只读展示，显示「得分」和每题的「上次答案 ✓/✗」。

## 数据来源

| 数据 | 接口 |
| --- | --- |
| 登录 | `POST passport2.chaoxing.com/fanyalogin`（AES-128-CBC，key/iv `u2oh6Vu^HWe4_AES`） |
| 验证码登录 | `POST passport2.chaoxing.com/fanyaloginbycode`（`uname` 手机号，`verCode` 为 AES 加密后的验证码） |
| 用户 | `GET sso.chaoxing.com/apis/login/userLogin4Uname.do` |
| 课程 | `GET mooc1-api.chaoxing.com/mycourse/backclazzdata` |
| 学习页上下文 | `GET stat2-ans.chaoxing.com/study-data/index` |
| 视频任务点 | `GET stat2-ans.chaoxing.com/stat2/task/s/progress/detail` |
| 章节卡片 / `mArg` | `GET mooc1.chaoxing.com/mooc-ans/knowledge/cards` |
| 课程任务点完成率（批量） | `GET mooc2-ans.chaoxing.com/mooc2-ans/mycourse/stu-job-info` |
| 课程任务 / 资源总数 | `GET stat2-ans.chaoxing.com/stat2/task/s/index` |
| 视频 / 文档元信息 | `GET mooc1.chaoxing.com/ananas/status/{objectId}` |
| 文档任务点完成 | `GET mooc1.chaoxing.com/mooc-ans/job/document` |
| 视频心跳 | `GET mooc1.chaoxing.com/mooc-ans/multimedia/log/a/{cpi}/{dtoken}` |
| 测验题面 / 提交参数 | `GET mooc1.chaoxing.com/mooc-ans/work/doHomeWorkNew` |
| 测验明文题目 / 历史答案 | `GET mooc1.chaoxing.com/mooc-ans/work/selectWorkQuestionYiPiYue` |
| 测验提交前校验 | `GET mooc1.chaoxing.com/mooc-ans/work/validate` |
| 测验提交 | `POST mooc1.chaoxing.com/mooc-ans/work/addStudentWorkNewWeb` |
| 图片 | `photo.chaoxing.com`、`p.ananas.chaoxing.com`、`*.cldisk.com` |

## 开发 / 构建

```bash
go build -o chaoxing .    # 编译（前端已 embed 进二进制）
go test ./...            # 测试：字体解码、答案规范化、接口重试等
```

依赖：Go 1.22+，第三方依赖只有 `golang.org/x/image` 和 `golang.org/x/text`。
可选：本机安装思源黑体 / Noto Sans CJK 后，才能解码章节测验的反爬字体。
可选：`./tools/setup_ocr.sh` 创建 `.venv` 并安装 ddddocr，用于验证码自动识别（需要 uv）。

## 当前范围

已实现：**视频任务点 + 文档任务点**（多账号）；章节测验 / 作业的**在线作答与提交**（手动选择答案）；
**预制答案题库**（打开测验自动预填）；风控验证码的**自动识别与提交**（可选 ddddocr）。

尚未实现：自动猜答案（题库需自己准备或从已批阅页面保存）、讨论、签到等写操作。

接口字段备忘见 [`docs/chaoxing-api.md`](docs/chaoxing-api.md)（不含 Cookie / token）。

## 目录

```
chaoxing/
├── main.go              HTTP 服务 + 多账号 API + 静态资源
├── accounts.go          账号中心 / 持久化 / 全局任务汇总
├── answers.go           预制答案题库：加载 / 匹配 / 保存 / HTTP API
├── ocr.go               验证码自动识别：后台巡检 + 手动接口 + 状态
├── cx/
│   ├── client.go        登录、课程、任务点、章节卡片、文档提交、视频心跳
│   ├── captcha.go       风控验证码抓取 / 提交 / 自动重试
│   ├── ocr.go           调用 .venv 里的 Python 识别脚本
│   ├── watch.go         单账号后台任务（视频 / 文档）/ 日志 / 停止
│   └── work.go          章节测验读取、明文合并、答案规范化、提交
├── tools/
│   ├── captcha_ocr.py   ddddocr 识别脚本（stdin 图片 → stdout JSON）
│   └── setup_ocr.sh     uv venv + uv pip install ddddocr
├── docs/
│   └── chaoxing-api.md  任务点接口字段备忘（已脱敏）
├── web/                 控制台前端（embed 进二进制）
├── run.sh
├── .env.example
├── answers.json         预制答案题库（可直接编辑 / 提交）
└── accounts.json        账号密码（运行时生成，已 gitignore）
```

## 免责声明

本项目用于学习 Go 与抓包分析，请只操作自己的账号。使用本项目产生的任何后果
（包括但不限于账号被风控 / 封禁、违反学校或平台规定）由使用者自行承担。
请勿用于商业用途或批量代刷。

## License

[MIT](LICENSE)
