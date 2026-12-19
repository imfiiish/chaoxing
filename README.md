# chaoxing

Local Go web console for multiple Chaoxing / Xuexitong accounts. Each account
logs in independently, keeps its own session and task queue, and courses can run
in parallel. It automates task points (video, audio, document, hyperlink,
reading, live replay), reads and submits chapter quizzes and course-level
assignments, and handles risk-control captchas.

All requests go directly to `*.chaoxing.com`; there is no third-party server.

## Quick start

Requires Go 1.22+. Dependencies: `golang.org/x/image`, `golang.org/x/text`.

```bash
./tools/setup_ocr.sh   # optional: captcha OCR (uv venv + ddddocr)
./run.sh               # build and serve on http://localhost:8090
```

Or manually: `go build -o chaoxing . && ./chaoxing`.

Open the console, add an account (password, SMS code or browser cookie), then
open a course and start its task points.

## Features

- **Accounts**: password / SMS-code / cookie login, multiple accounts, isolated
  cookie jars; credentials persist to `accounts.json`.
- **Task points**: video, audio, document, hyperlink, reading and live replay;
  single task point, one chapter, or the whole course. Live replay runs in real
  time because the live service credits elapsed watch time.
- **Queue and concurrency**: one queue per account, per-course concurrency
  1–64, forced start, ETA, nightly pause 23:00–08:00, resume after restart.
- **Reading minutes**: background `readlog` heartbeats top up the reading time a
  course requires.
- **Quizzes and assignments**: chapter quizzes and course-level assignments can
  be read, answered and submitted; graded work is shown read-only.
- **App-only exams**: starts the mobile H5 exam flow (app UA, slide captcha,
  client signature), then walks questions one page at a time with temp-save
  and signed final submit.
- **Anti-scrape font**: quiz text is drawn with a subset font; the server
  rasterises the glyphs and decodes them to plain text.
- **Preset answers**: `answers.json` pre-fills quiz questions matched by title.
- **Captcha**: challenge images are solved with ddddocr when installed, and can
  always be entered manually.

## Files and configuration

| File | Contents |
| --- | --- |
| `accounts.json` | accounts incl. credentials (`0600`, gitignored) |
| `jobs.json` | unfinished tasks (`0600`, gitignored) |
| `answers.json` | preset answer bank, plain JSON (`0600`) |
| `exam_key.pem` | local exam client-signing key (`0600`, gitignored) |

| Variable | Default | Description |
| --- | --- | --- |
| `CX_ACCOUNTS` | – | initial import, `phone:password,phone:password` |
| `CX_PHONE` / `CX_PASSWORD` | – | legacy single account |
| `PORT` | `8090` | HTTP port (binds `0.0.0.0`) |
| `CX_CXSECRET_FONT` | auto | reference CJK font used to decode quiz text |
| `CX_OCR` | `1` | `0` disables automatic captcha OCR |
| `CX_OCR_TRIES` | `3` | OCR attempts per captcha (1–5) |
| `CX_OCR_PYTHON` | `.venv/bin/python` | Python interpreter |
| `CX_OCR_SCRIPT` | `tools/captcha_ocr.py` | OCR script |
| `CX_OCR_TIMEOUT` | `45` | OCR timeout in seconds |
| `CX_EXAM_KEY` | `exam_key.pem` | RSA private key used to sign exam requests |

`.env` is loaded on startup; existing environment variables win.

## Preset answer bank

Quizzes rotate questions and shuffle options, so answers are stored by question
title and use the labels shown on the page (`A` / `AB` / `对` / `错`). The server
maps them to the current page's submission values.

```json
{
  "version": 1,
  "entries": [
    {
      "courseId": 268046854,
      "course": "Course name",
      "quiz": "2.1",
      "jobId": "work-...",
      "workId": 56820591,
      "questions": [
        { "title": "Question text", "type": 0, "answer": "C", "options": [{ "label": "A", "text": "Option text" }] }
      ]
    }
  ]
}
```

- Matching order: `jobId` → `workId` → `courseId` → course name. Titles are
  compared after removing whitespace and punctuation.
- Matched questions are pre-filled; the answer is still editable before
  submission, and the bank never submits on its own.
- Edit the file or use `POST /api/answers`; restart the service after editing by
  hand.

## Task queue behavior

- Tasks of one account run one after another; different accounts run in
  parallel. A queued course can be started immediately.
- No requests are sent between 23:00 and 08:00; running tasks wait and resume.
- Unfinished tasks are saved to `jobs.json` every 3 seconds and restored after a
  restart; already completed task points are not repeated.
- Completed videos below 85% watch time are re-watched (at most 3 passes) and
  verified through the progress API.

## HTTP API

| Method | Path | Description |
| --- | --- | --- |
| GET | `/api/status` | global counters |
| GET | `/api/accounts` | accounts with statistics |
| POST | `/api/accounts` | `{"phone","password"}` add account and log in |
| POST | `/api/accounts/sms` | `{"phone","code"}` SMS-code login |
| DELETE | `/api/accounts/{id}` | delete account, stop its tasks |
| POST | `/api/accounts/{id}/login` | log in again |
| POST | `/api/accounts/{id}/logout` | log out |
| GET | `/api/accounts/{id}/captcha` | pending captcha challenge |
| GET | `/api/accounts/{id}/captcha/image?host=` | captcha PNG (proxied) |
| POST | `/api/accounts/{id}/captcha` | `{"host","code"}` submit a captcha |
| POST | `/api/accounts/{id}/captcha/auto` | `{"host","tries"}` solve with OCR |
| GET | `/api/ocr` | OCR solver status |
| GET | `/api/accounts/{id}/courses?all=1` | course list |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/overview?cpi=` | course overview |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/videos?cpi=&page=` | task points |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/works?cpi=` | assignments |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/course-works?cpi=` | course-level assignments |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/chapter-exams?cpi=` | chapter quizzes |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/exams?cpi=` | exams |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/signs?cpi=` | sign-in records |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/activities?cpi=` | class activities |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/works/{jobId}?cpi=&chapterId=&workId=` | quiz questions |
| POST | `/api/accounts/{id}/courses/{courseId}/{clazzId}/works/{jobId}/submit?cpi=&chapterId=&workId=` | `{"answers":{"qid":"A"}}` |
| POST | `/api/accounts/{id}/courses/{courseId}/{clazzId}/exams/{examId}/start?cpi=` | start app-only exam and return current question |
| POST | `/api/accounts/{id}/courses/{courseId}/{clazzId}/exams/{examId}/next?cpi=` | `{"qid":"...","values":["B"]}` save current and load next |
| POST | `/api/accounts/{id}/courses/{courseId}/{clazzId}/exams/{examId}/submit?cpi=` | `{"qid":"...","values":["B"]}` finalize exam |
| GET | `/api/accounts/{id}/courses/{courseId}/{clazzId}/course-works/{wrId}?cpi=` | course-level assignment questions |
| POST | `/api/accounts/{id}/courses/{courseId}/{clazzId}/course-works/{wrId}/submit?cpi=` | `{"answers":{"qid":"A"}}` |
| GET | `/api/answers` | preset answer bank |
| POST | `/api/answers` | merge answers into the bank (by question title) |
| DELETE | `/api/answers` | remove bank entries |
| PUT | `/api/answers` | replace the whole bank |
| POST | `/api/accounts/{id}/jobs` | start a course task |
| GET | `/api/jobs` | all tasks |
| GET | `/api/jobs/{id}` | one task |
| POST | `/api/jobs/{id}/stop` | stop a task |
| POST | `/api/jobs/{id}/start` | start a queued task now |
| POST | `/api/jobs/{id}/concurrency` | `{"concurrency":4}` (1–64) |
| GET | `/api/img?u=` | image proxy (domain allowlist) |

Task start body: `courseId`, `clazzId`, `cpi`, optional `courseName`,
`chapterId`, `jobIds`, `interval`, `concurrency`, `autoResolve`.

## Limitations

- A required captcha (`validate status=2`) is reported as an error and the
  answer is not submitted.
- Images and formulas in questions are reduced to text.
- Higher concurrency increases the chance of triggering Chaoxing risk control
  (default 1).
- Server-side progress and watch time are updated with a delay.

## Docs

Endpoint parameters and fields: [`docs/chaoxing-api.md`](docs/chaoxing-api.md)
(no cookies or tokens).

## Disclaimer

For learning Go and HTTP API analysis. Use it only on your own accounts; any
consequences (including risk control, bans or platform rule violations) are the
user's responsibility.

## License

[MIT](LICENSE)
