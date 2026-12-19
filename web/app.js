const $ = (sel) => document.querySelector(sel);
const state = {
  accounts: [],
  summary: {},
  accountId: null,
  courses: [],
  course: null,
  chapters: [],
  courseSummary: null,
  jobs: [],
  jobFilter: "",
  starting: false,
  work: null,
  workByJob: new Map(),
  cookieAccount: null,
  captchaAccount: null,
  captchaItems: [],
  captchaPrompted: new Set(),
  captchaAutoBusy: new Set(),
  ocr: null,
  pollTimer: null,
  lastRunning: false,
  drawerCache: {},
  drawer: { key: null, tab: "overview", taskPage: 1 },
  taskPageInfo: null,
  accountsKey: "",
  accountIdsKey: "",
};

const STATUS_TEXT = {
  pending: "待处理",
  running: "处理中",
  done: "已完成",
  skipped: "已跳过",
  failed: "失败",
  stopped: "已停止",
};

// A finished video/audio whose watch time is still clearly short. Chaoxing
// completes task points at roughly 85% watch time, so anything above that is
// treated as done. durationSeconds is parsed by the backend from the intro.
const TOP_UP_BELOW_PERCENT = 85;

function needsTopUp(v) {
  if (!v || !v.finished) return false;
  if (v.type !== "视频" && v.type !== "音频") return false;
  const duration = Number(v.durationSeconds) || 0;
  if (duration <= 0) return false;
  const watched = Math.floor((Number(v.watchTime) || 0) / 1000);
  return watched * 100 < duration * TOP_UP_BELOW_PERCENT;
}

function esc(s) {
  return String(s ?? "").replace(/[&<>"']/g, (c) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[c]));
}

async function api(path, opts = {}) {
  const res = await fetch(path, {
    headers: { "Content-Type": "application/json" },
    ...opts,
  });
  let data = null;
  try { data = await res.json(); } catch (_) { data = null; }
  if (!res.ok) {
    throw new Error((data && data.error) || ("HTTP " + res.status));
  }
  return data;
}

function fmtTime(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  if (isNaN(d)) return "";
  return d.toLocaleTimeString("zh-CN", { hour12: false });
}

// fmtClock shows a nearby date + time, dropping the year for the current one.
function fmtClock(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  if (isNaN(d) || d.getFullYear() < 2000) return "";
  const sameYear = d.getFullYear() === new Date().getFullYear();
  return d.toLocaleString("zh-CN", {
    year: sameYear ? undefined : "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  });
}

function fmtDuration(sec) {
  sec = Math.max(0, Math.round(Number(sec) || 0));
  if (sec < 60) return "不到 1 分钟";
  const mins = Math.round(sec / 60);
  if (mins < 60) return `${mins} 分钟`;
  const h = Math.floor(mins / 60);
  const m = mins % 60;
  return m ? `${h} 小时 ${m} 分钟` : `${h} 小时`;
}

// jobOrder puts the running job first, then queued jobs in queue order, and
// finished jobs last (newest first).
function jobOrder(a, b) {
  const rank = (j) => (j.running ? 0 : j.queued ? 1 : 2);
  const ra = rank(a), rb = rank(b);
  if (ra !== rb) return ra - rb;
  if (ra === 2) return new Date(b.created) - new Date(a.created);
  return new Date(a.created) - new Date(b.created);
}

function img(url) {
  if (!url) return "";
  return "/api/img?u=" + encodeURIComponent(url);
}

const acctPath = (id, suffix = "") =>
  `/api/accounts/${encodeURIComponent(id)}${suffix}`;

function accountById(id) {
  return state.accounts.find((a) => a.id === id);
}

function accountLabel(id) {
  const a = accountById(id);
  return a ? (a.name || a.phone) : (id || "未知账号");
}

// ------------------------------------------------------------- utilities

const num = (v, d = 0) => (v === undefined || v === null || v === "" || v === "-" ? d : v);
const pctNum = (v) => {
  const n = parseFloat(String(v === undefined || v === null ? "" : v).replace("%", ""));
  return Number.isFinite(n) ? n : 0;
};
const clamp = (v, lo = 0, hi = 100) => Math.max(lo, Math.min(hi, Number(v) || 0));
const emptyBox = (t = "暂无数据") => `<div class="muted drawer-empty">${esc(t)}</div>`;
const statBlock = (label, value, suffix = "") =>
  `<div class="stat"><div class="label">${esc(label)}</div>
   <div class="value">${value}${suffix ? `<small>${esc(suffix)}</small>` : ""}</div></div>`;
const TYPE_NAME = { work: "作业", exam: "考试", test: "测验" };
const WEIGHT_NAME = {
  video: "音视频", audio: "音频", ceyan: "章节测验", work: "作业", test: "考试",
  pbl: "PBL", attend: "签到", active: "课堂活动", bbs: "讨论",
  visitTime: "访问次数", readTime: "阅读时长", liveTime: "直播",
  cxClass: "在线课堂", offline: "线下成绩", videoTest: "视频测验",
  aiEvaluate: "AI评价", topic: "专题", bonus: "加分", taskEngine: "任务引擎",
};

function fmtDateTime(ms) {
  if (!ms) return "—";
  const n = typeof ms === "string" && /^\d+$/.test(ms) ? Number(ms) : ms;
  const d = new Date(n);
  if (Number.isNaN(d.getTime())) return String(ms);
  const pad = (x) => String(x).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function countdown(ms) {
  if (!ms) return "";
  const diff = Number(ms) - Date.now();
  const abs = Math.abs(diff);
  const day = Math.floor(abs / 86400000);
  const hour = Math.floor((abs % 86400000) / 3600000);
  const min = Math.floor((abs % 3600000) / 60000);
  let text;
  if (day > 0) text = `${day} 天 ${hour} 小时`;
  else if (hour > 0) text = `${hour} 小时 ${min} 分`;
  else text = `${min} 分钟`;
  return diff >= 0 ? `剩 ${text}` : `已逾期 ${text}`;
}

// ---------------------------------------------------------------- boot

async function boot() {
  bindEvents();
  await loadOCRStatus();
  try {
    await refreshAccounts();
  } catch (e) {
    $("#accountGrid").innerHTML = `<div class="msg bad">加载账号失败：${esc(e.message)}</div>`;
  }
  const first = state.accounts.find((a) => a.loggedIn) || state.accounts[0];
  if (first) await openAccount(first.id, { scroll: false });
  await poll();
}

// -------------------------------------------------------------- accounts

async function refreshAccounts() {
  const data = await api("/api/accounts");
  state.accounts = data.items || [];
  state.summary = data.summary || {};
  state.accountsKey = JSON.stringify(state.accounts);
  state.accountIdsKey = state.accounts.map((a) => a.id).join("|");
  renderOverview();
  renderAccounts();
  renderJobFilter();
}

function renderOverview() {
  const s = state.summary || {};
  $("#overview").innerHTML =
    `<span class="ov"><b>${s.accounts || 0}</b> 账号</span>` +
    `<span class="ov"><b>${s.loggedIn || 0}</b> 已登录</span>` +
    `<span class="ov"><b>${s.activeJobs || 0}</b> 运行中</span>` +
    `<span class="ov" title="本进程启动以来所有账号发往超星的 HTTP 请求数"><b>${s.requests || 0}</b> 上游请求</span>` +
    (s.captchas
      ? `<span class="ov warn" title="有账号被超星风控拦截，需要输入一次图片验证码"><b>${s.captchas}</b> 待验证码</span>`
      : "");
}

function renderAccounts() {
  const grid = $("#accountGrid");
  if (!state.accounts.length) {
    grid.innerHTML = `<div class="muted">还没有账号，先在上方添加一个。</div>`;
    return;
  }
  grid.innerHTML = state.accounts.map((a) => {
    const active = a.id === state.accountId;
    const avatar = a.avatar
      ? `<img src="${esc(img(a.avatar))}" alt="" onerror="this.outerHTML='<div class=&quot;ava&quot;>${esc((a.name || a.phone || "?").slice(0, 1))}</div>'"/>`
      : `<div class="ava">${esc((a.name || a.phone || "?").slice(0, 1))}</div>`;
    const status = a.loggedIn
      ? '<span class="pill good">已登录</span>'
      : '<span class="pill warn">未登录</span>';
    const err = a.error ? `<div class="msg bad small">${esc(a.error)}</div>` : "";
    const caps = a.captchas || [];
    const capBadge = caps.length
      ? `<span class="pill warn" title="${esc(caps.map((c) => c.host).join("、"))}">需输入验证码</span>`
      : "";
    return `<div class="account-card ${active ? "active" : ""}" data-select="${esc(a.id)}">
      ${avatar}
      <div class="acc-info">
        <div class="name">${esc(a.name || a.phone)}</div>
        <div class="meta">${esc(a.phone)}${a.school ? " · " + esc(a.school) : ""}</div>
        <div class="badges">
          ${status}
          ${a.auth === "cookie" ? '<span class="pill">Cookie 登录</span>' : ""}
          ${a.activeJobs ? `<span class="pill">${a.activeJobs} 个任务运行中</span>` : ""}
          ${a.totalJobs ? `<span class="pill">${a.totalJobs} 个历史任务</span>` : ""}
          ${capBadge}
        </div>
        ${err}
      </div>
      <div class="acc-actions">
        <button class="tiny primary" data-open="${esc(a.id)}">查看课程</button>
        ${caps.length ? `<button class="tiny warn" data-captcha="${esc(a.id)}">输入验证码</button>` : ""}
        <button class="tiny ghost" data-relogin="${esc(a.id)}">重登</button>
        <button class="tiny ghost" data-cookie="${esc(a.id)}" title="粘贴 / 更新浏览器 Cookie">Cookie</button>
        <button class="tiny ghost" data-logout="${esc(a.id)}" ${a.loggedIn ? "" : "disabled"}>退出</button>
        <button class="tiny danger" data-delete="${esc(a.id)}">删除</button>
      </div>
    </div>`;
  }).join("");

  grid.querySelectorAll("[data-select]").forEach((el) => {
    el.onclick = () => openAccount(el.dataset.select);
  });
  grid.querySelectorAll("[data-open]").forEach((el) => {
    el.onclick = (ev) => { ev.stopPropagation(); openAccount(el.dataset.open); };
  });
  grid.querySelectorAll("[data-relogin]").forEach((el) => {
    el.onclick = async (ev) => {
      ev.stopPropagation();
      el.disabled = true;
      try {
        await api(acctPath(el.dataset.relogin, "/relogin"), { method: "POST" });
      } catch (e) {
        alert(accountLabel(el.dataset.relogin) + " 重新登录失败：" + e.message);
      }
      await refreshAccounts();
      if (el.dataset.relogin === state.accountId) await loadCourses();
    };
  });
  grid.querySelectorAll("[data-captcha]").forEach((el) => {
    el.onclick = (ev) => {
      ev.stopPropagation();
      openCaptchaDialog(el.dataset.captcha);
    };
  });
  grid.querySelectorAll("[data-cookie]").forEach((el) => {
    el.onclick = (ev) => {
      ev.stopPropagation();
      openCookieDialog(el.dataset.cookie);
    };
  });
  grid.querySelectorAll("[data-logout]").forEach((el) => {
    el.onclick = async (ev) => {
      ev.stopPropagation();
      await api(acctPath(el.dataset.logout, "/logout"), { method: "POST" });
      await refreshAccounts();
      if (el.dataset.logout === state.accountId) await openAccount(state.accountId);
    };
  });
  grid.querySelectorAll("[data-delete]").forEach((el) => {
    el.onclick = async (ev) => {
      ev.stopPropagation();
      const id = el.dataset.delete;
      if (!confirm(`删除账号 ${accountLabel(id)}？\n该账号正在运行的任务会被停止。`)) return;
      await api(acctPath(id), { method: "DELETE" });
      if (state.accountId === id) {
        state.accountId = null;
        state.course = null;
        state.chapters = [];
        $("#coursesSection").classList.add("hidden");
        closeDrawer();
      }
      await refreshAccounts();
    };
  });
  maybePromptCaptcha();
}

// --------------------------------------------------------------- captcha

const captchaImageUrl = (id, host) =>
  `${acctPath(id, "/captcha/image")}?host=${encodeURIComponent(host)}&t=${Date.now()}`;

async function openCaptchaDialog(id) {
  state.captchaAccount = id;
  const a = accountById(id);
  $("#captchaAccountName").textContent = a
    ? `${a.name || a.phone}（${a.phone}）` : id;
  const msg = $("#captchaDialogMsg");
  msg.className = "msg";
  msg.textContent = "";
  const dlg = $("#captchaDialog");
  if (!dlg.open) dlg.showModal();
  await loadOCRStatus();
  await renderCaptchaList();
  // Opened manually (or before the status was known): still recognise all
  // hosts that have not been attempted yet. Failures stay visible for typing.
  if (ocrReady()) {
    const pending = state.captchaItems
      .map((c) => c.host)
      .filter((host) => !state.captchaPrompted.has(`${id}|${host}`));
    if (pending.length) {
      for (const host of pending) state.captchaPrompted.add(`${id}|${host}`);
      autoSolveAll(pending);
    }
  }
}

async function loadOCRStatus() {
  try {
    state.ocr = await api("/api/ocr");
  } catch (e) {
    state.ocr = { enabled: false, available: false, error: e.message };
  }
  renderOCRStatus();
}

const ocrReady = () =>
  !!(state.ocr && state.ocr.enabled && state.ocr.available);

function renderOCRStatus() {
  const el = $("#captchaOcrStatus");
  if (!el) return;
  const ocr = state.ocr;
  const autoAll = $("#captchaAutoAll");
  if (autoAll) autoAll.disabled = !ocrReady();
  if (!ocr || !ocr.enabled) {
    el.textContent = "自动识别已关闭（CX_OCR=0），请手动输入验证码。";
    return;
  }
  if (!ocr.available) {
    el.textContent = `自动识别不可用：${ocr.error || "未安装 ddddocr"}。` +
      "运行 tools/setup_ocr.sh 后重启服务。";
    return;
  }
  el.textContent = `自动识别已就绪（ddddocr，每次最多尝试 ${ocr.tries || 3} 次），被拦下时服务端也会自动处理。`;
}

async function renderCaptchaList() {
  const id = state.captchaAccount;
  if (!id) return;
  const list = $("#captchaList");
  let data;
  try {
    data = await api(acctPath(id, "/captcha"));
  } catch (e) {
    list.innerHTML = `<div class="msg bad">读取验证码失败：${esc(e.message)}</div>`;
    return;
  }
  state.captchaItems = data.items || [];
  renderOCRStatus();
  if (!state.captchaItems.length) {
    list.innerHTML = `<div class="muted">这个账号当前没有待输入的验证码了。</div>`;
    return;
  }
  const canAuto = ocrReady();
  list.innerHTML = state.captchaItems.map((c, i) => `
    <div class="captcha-row" data-host="${esc(c.host)}">
      <div class="captcha-meta">
        <div>${esc(c.message || "超星风控验证")}</div>
        <code>${esc(c.host)}</code>
        ${c.attempts
          ? `<div class="captcha-warn">已尝试 ${c.attempts} 次${c.lastError ? "：" + esc(c.lastError) : ""}</div>`
          : ""}
        <div class="captcha-entry">
          <input data-code="${i}" maxlength="4" autocomplete="off" spellcheck="false"
            placeholder="输入 4 位字符" />
          <button class="tiny ghost" type="button" data-auto="${i}"
            ${canAuto ? "" : "disabled"}>自动识别</button>
        </div>
      </div>
      <img alt="验证码" title="点击换一张" data-refresh="${i}"
        src="${esc(captchaImageUrl(id, c.host))}" />
    </div>`).join("");
  list.querySelectorAll("[data-refresh]").forEach((el) => {
    el.onerror = () => { el.title = "图片加载失败，点一下重试"; };
    el.onclick = () => {
      const item = state.captchaItems[Number(el.dataset.refresh)];
      if (item) el.src = captchaImageUrl(id, item.host);
    };
  });
  list.querySelectorAll("input[data-code]").forEach((el) => {
    el.onkeydown = (ev) => { if (ev.key === "Enter") solveCaptcha(); };
  });
  list.querySelectorAll("[data-auto]").forEach((el) => {
    el.onclick = () => {
      const item = state.captchaItems[Number(el.dataset.auto)];
      if (item) autoSolveCaptcha(item.host, el);
    };
  });
  const first = list.querySelector("input[data-code]");
  if (first) setTimeout(() => first.focus(), 30);
}

function closeCaptchaDialog() {
  state.captchaAccount = null;
  const dlg = $("#captchaDialog");
  if (dlg.open) dlg.close();
}

async function solveCaptcha() {
  const id = state.captchaAccount;
  if (!id) return;
  const rows = [...$("#captchaList").querySelectorAll(".captcha-row")];
  const answers = rows.map((row, i) => ({
    host: row.dataset.host,
    code: (row.querySelector(`input[data-code="${i}"]`)?.value || "").trim(),
  })).filter((a) => a.code);
  const msg = $("#captchaDialogMsg");
  if (!answers.length) {
    msg.className = "msg bad";
    msg.textContent = "先填入图片里的验证码";
    return;
  }
  const btn = $("#captchaSolve");
  btn.disabled = true;
  msg.className = "msg";
  msg.textContent = "正在提交…";
  const errors = [];
  for (const a of answers) {
    try {
      await api(acctPath(id, "/captcha"), {
        method: "POST", body: JSON.stringify(a),
      });
    } catch (e) {
      errors.push(`${a.host}：${e.message}`);
    }
  }
  btn.disabled = false;
  await refreshAccounts();
  await renderCaptchaList();
  if (errors.length) {
    msg.className = "msg bad";
    msg.textContent = errors.join("；");
    return;
  }
  if ((accountById(id)?.captchas || []).length) {
    msg.className = "msg bad";
    msg.textContent = "还有域名需要验证码，继续输入即可。";
    return;
  }
  msg.className = "msg good";
  msg.textContent = "验证通过，被拦下的任务会自动继续。";
  await poll(true);
  setTimeout(closeCaptchaDialog, 1200);
}

async function autoSolveCaptcha(host, btn) {
  const id = state.captchaAccount;
  if (!id || !host) return;
  const msg = $("#captchaDialogMsg");
  if (btn) btn.disabled = true;
  msg.className = "msg";
  msg.textContent = `正在自动识别 ${host} 的验证码…`;
  try {
    const res = await api(acctPath(id, "/captcha/auto"), {
      method: "POST", body: JSON.stringify({ host }),
    });
    msg.className = "msg good";
    msg.textContent = `${host} 自动识别为 ${res.code}，验证通过。`;
  } catch (e) {
    msg.className = "msg bad";
    msg.textContent = `${host} 自动识别失败：${e.message}`;
    if (btn) btn.disabled = false;
  }
  await refreshAccounts();
  await renderCaptchaList();
  if (!(accountById(id)?.captchas || []).length) {
    await poll(true);
    setTimeout(closeCaptchaDialog, 1200);
  }
}

async function autoSolveAll(onlyHosts) {
  const id = state.captchaAccount;
  if (!id) return;
  const hosts = onlyHosts || state.captchaItems.map((c) => c.host);
  if (!hosts.length) return;
  const btn = $("#captchaAutoAll");
  const msg = $("#captchaDialogMsg");
  btn.disabled = true;
  const errors = [];
  const solved = [];
  for (const host of hosts) {
    msg.className = "msg";
    msg.textContent = `正在自动识别 ${host} 的验证码…`;
    try {
      const res = await api(acctPath(id, "/captcha/auto"), {
        method: "POST", body: JSON.stringify({ host }),
      });
      solved.push(`${host} → ${res.code}`);
    } catch (e) {
      errors.push(`${host}：${e.message}`);
    }
  }
  btn.disabled = false;
  await refreshAccounts();
  await renderCaptchaList();
  if (errors.length) {
    msg.className = "msg bad";
    msg.textContent = errors.join("；");
    return;
  }
  msg.className = "msg good";
  msg.textContent = `自动识别通过：${solved.join("，")}`;
  if (!(accountById(id)?.captchas || []).length) {
    await poll(true);
    setTimeout(closeCaptchaDialog, 1400);
  }
}

// maybePromptCaptcha handles a new (account, host) challenge exactly once.
// By default every challenge is recognised automatically; the dialog only
// appears when that fails, so the user can type the code by hand.
function maybePromptCaptcha() {
  const dlg = $("#captchaDialog");
  if (!dlg || dlg.open || !state.accounts.length) return;
  const alive = new Set();
  for (const a of state.accounts) {
    for (const c of a.captchas || []) {
      const key = `${a.id}|${c.host}`;
      alive.add(key);
      if (state.captchaPrompted.has(key)) continue;
      state.captchaPrompted.add(key);
      if (ocrReady()) {
        autoSolvePending(a.id, c.host, key);
        continue;
      }
      openCaptchaDialog(a.id);
      return;
    }
  }
  for (const key of [...state.captchaPrompted]) {
    if (!alive.has(key)) state.captchaPrompted.delete(key);
  }
}

// autoSolvePending is the default path for every new challenge: recognise and
// submit without opening the dialog. On failure (or when the server is
// already working on it) the dialog becomes the fallback.
async function autoSolvePending(id, host, key) {
  if (state.captchaAutoBusy.has(key)) return;
  state.captchaAutoBusy.add(key);
  let failed = null;
  try {
    await api(acctPath(id, "/captcha/auto"), {
      method: "POST", body: JSON.stringify({ host }),
    });
  } catch (e) {
    failed = e;
  } finally {
    state.captchaAutoBusy.delete(key);
  }
  if (failed) {
    if (String(failed.message || "").includes("正在自动识别")) {
      // The background solver got there first; check again shortly.
      state.captchaPrompted.delete(key);
      setTimeout(() => { refreshAccounts().catch(() => {}); }, 2500);
      return;
    }
    if (!state.captchaAccount && !$("#captchaDialog").open) {
      await openCaptchaDialog(id);
      const msg = $("#captchaDialogMsg");
      msg.className = "msg bad";
      msg.textContent = `${host} 自动识别失败：${failed.message}，请手动输入。`;
    }
  }
  await refreshAccounts().catch(() => {});
}

async function addAccount(ev) {
  ev.preventDefault();
  const phone = $("#newPhone").value.trim();
  const password = $("#newPassword").value;
  const msg = $("#addMsg");
  if (!phone || !password) {
    msg.className = "msg bad";
    msg.textContent = "请输入手机号和密码";
    return;
  }
  const btn = $("#addAccountBtn");
  btn.disabled = true;
  msg.className = "msg";
  msg.textContent = "正在登录并添加账号…";
  try {
    const data = await api("/api/accounts", {
      method: "POST",
      body: JSON.stringify({ phone, password }),
    });
    const acc = data.account || {};
    if (data.ok) {
      msg.className = "msg good";
      msg.textContent = `已添加并登录：${acc.name || acc.phone || phone}`;
      $("#newPassword").value = "";
      await refreshAccounts();
      await openAccount(acc.id || phone);
    } else {
      msg.className = "msg bad";
      msg.textContent = `账号已保存，但登录失败：${data.error || "未知错误"}`;
      await refreshAccounts();
    }
  } catch (e) {
    msg.className = "msg bad";
    msg.textContent = "添加失败：" + e.message;
  } finally {
    btn.disabled = false;
  }
}

async function addSMSAccount(ev) {
  ev.preventDefault();
  const phone = $("#smsPhone").value.trim();
  const code = $("#smsCode").value.trim();
  const msg = $("#smsMsg");
  if (!phone || !code) {
    msg.className = "msg bad";
    msg.textContent = "请输入手机号和短信验证码";
    return;
  }
  const btn = $("#smsLoginBtn");
  btn.disabled = true;
  msg.className = "msg";
  msg.textContent = "正在用验证码登录…";
  try {
    const data = await api("/api/accounts/sms", {
      method: "POST",
      body: JSON.stringify({ phone, code }),
    });
    const acc = data.account || {};
    msg.className = "msg good";
    msg.textContent = `已添加并登录：${acc.name || acc.phone || phone}`;
    $("#smsCode").value = "";
    await refreshAccounts();
    await openAccount(acc.id || phone);
  } catch (e) {
    msg.className = "msg bad";
    msg.textContent = "验证码登录失败：" + e.message;
  } finally {
    btn.disabled = false;
  }
}

async function addCookieAccount(ev) {
  ev.preventDefault();
  const cookies = $("#newCookies").value.trim();
  const phone = $("#newCookiePhone").value.trim();
  const msg = $("#addCookieMsg");
  if (!cookies) {
    msg.className = "msg bad";
    msg.textContent = "请粘贴浏览器 Cookie";
    return;
  }
  const btn = $("#addCookieBtn");
  btn.disabled = true;
  msg.className = "msg";
  msg.textContent = "正在校验 Cookie 并登录…";
  try {
    const data = await api("/api/accounts", {
      method: "POST",
      body: JSON.stringify(phone ? { phone, cookies } : { cookies }),
    });
    const acc = data.account || {};
    msg.className = "msg good";
    msg.textContent = `已添加并登录：${acc.name || acc.phone || phone || acc.id}`;
    $("#newCookies").value = "";
    $("#newCookiePhone").value = "";
    await refreshAccounts();
    await openAccount(acc.id || phone);
  } catch (e) {
    msg.className = "msg bad";
    msg.textContent = "Cookie 登录失败：" + e.message;
  } finally {
    btn.disabled = false;
  }
}

function openCookieDialog(id) {
  state.cookieAccount = id;
  const name = accountById(id);
  $("#cookieAccountName").textContent = name
    ? `${name.name || name.phone}（${name.phone}）` : id;
  $("#cookieInput").value = "";
  const msg = $("#cookieDialogMsg");
  msg.className = "msg";
  msg.textContent = "";
  const dlg = $("#cookieDialog");
  if (!dlg.open) dlg.showModal();
  setTimeout(() => $("#cookieInput").focus(), 30);
}

function closeCookieDialog() {
  state.cookieAccount = null;
  const dlg = $("#cookieDialog");
  if (dlg.open) dlg.close();
}

async function saveCookie() {
  const id = state.cookieAccount;
  if (!id) return;
  const cookies = $("#cookieInput").value.trim();
  const msg = $("#cookieDialogMsg");
  if (!cookies) {
    msg.className = "msg bad";
    msg.textContent = "请粘贴浏览器 Cookie";
    return;
  }
  const btn = $("#cookieSave");
  btn.disabled = true;
  msg.className = "msg";
  msg.textContent = "正在校验 Cookie…";
  try {
    const data = await api(acctPath(id, "/cookies"), {
      method: "POST",
      body: JSON.stringify({ cookies }),
    });
    const acc = data.account || {};
    msg.className = "msg good";
    msg.textContent = `校验成功：${acc.name || acc.phone || id}`;
    await refreshAccounts();
    if (state.accountId === id) await loadCourses();
    setTimeout(closeCookieDialog, 700);
  } catch (e) {
    msg.className = "msg bad";
    msg.textContent = "Cookie 登录失败：" + e.message;
  } finally {
    btn.disabled = false;
  }
}

async function loginAll() {
  const list = state.accounts.filter((a) => a.phone);
  if (!list.length) return;
  const btn = $("#loginAllBtn");
  btn.disabled = true;
  btn.textContent = "登录中…";
  const results = await Promise.allSettled(list.map((a) =>
    api(acctPath(a.id, "/relogin"), { method: "POST" })));
  const failed = results
    .map((r, i) => r.status === "rejected" ? `${accountLabel(list[i].id)}：${r.reason.message}` : "")
    .filter(Boolean);
  btn.disabled = false;
  btn.textContent = "全部重新登录";
  if (failed.length) alert("部分账号登录失败：\n" + failed.join("\n"));
  await refreshAccounts();
  if (state.accountId) await loadCourses();
}

// --------------------------------------------------------------- courses

async function openAccount(id, opts = {}) {
  const acct = accountById(id);
  if (!acct) return;
  if (state.accountId !== id) closeDrawer();
  state.accountId = id;
  state.course = null;
  state.chapters = [];
  $("#coursesSection").classList.remove("hidden");
  $("#coursesTitle").textContent = `账号：${acct.name || acct.phone}`;
  $("#coursesSub").textContent = acct.loggedIn
    ? `${acct.phone}${acct.school ? " · " + acct.school : ""}`
    : "该账号未登录，请点击“重登”后再查看课程。";
  renderAccounts();
  if (opts.scroll !== false) {
    $("#coursesSection").scrollIntoView({ behavior: "smooth", block: "start" });
  }
  if (acct.loggedIn) {
    await loadCourses();
  } else {
    $("#courseGrid").innerHTML = `<div class="msg">账号未登录，请先重新登录。</div>`;
  }
}

async function loadCourses(force = false) {
  if (!state.accountId) return;
  const grid = $("#courseGrid");
  grid.innerHTML = `<div class="muted">正在加载课程…</div>`;
  try {
    const all = $("#showEnded").checked ? "1" : "0";
    const data = await api(acctPath(state.accountId, `/courses?all=${all}${force ? "&refresh=1" : ""}`));
    state.courses = data.items || [];
    renderCourses();
  } catch (e) {
    grid.innerHTML = `<div class="msg bad">加载失败：${esc(e.message)}</div>`;
  }
}

function renderCourses() {
  const grid = $("#courseGrid");
  if (!state.courses.length) {
    grid.innerHTML = `<div class="muted">没有课程。</div>`;
    return;
  }
  grid.innerHTML = state.courses.map((c, idx) => {
    const name = esc(c.courseName || c.name || "未命名课程");
    const teacher = esc(c.teacher || "");
    const ended = c.state !== 0;
    const cover = c.image
      ? `<img src="${esc(img(c.image))}" alt="" loading="lazy" onerror="this.outerHTML='<div class=&quot;ph&quot;></div>'"/>`
      : `<div class="ph"></div>`;
    const jobCount = Number(c.jobCount) || 0;
    const jobDone = Number(c.jobFinishCount) || 0;
    const jobRate = jobCount ? Math.max(0, Math.min(100, Number(c.jobRate) || 0)) : 0;
    const progress = jobCount
      ? `<div class="course-prog">
          <div class="bar"><i style="width:${jobRate}%"></i></div>
          <div class="sub">任务点 ${jobDone}/${jobCount} · ${Math.round(jobRate)}%</div>
        </div>`
      : "";
    return `<div class="course-card" data-idx="${idx}">
      ${cover}
      <div class="body">
        <div class="name">${name}</div>
        <div class="teacher">${teacher}</div>
        ${progress}
        <div class="foot">
          ${ended ? '<span class="pill warn">已结束</span>' : '<span class="pill good">进行中</span>'}
          <button class="tiny" data-open="${idx}">查看详情</button>
        </div>
      </div>
    </div>`;
  }).join("");
  grid.querySelectorAll("[data-open]").forEach((el) => {
    el.onclick = (ev) => {
      ev.stopPropagation();
      openCourse(state.courses[Number(el.dataset.open)]);
    };
  });
  grid.querySelectorAll(".course-card").forEach((el) => {
    el.onclick = () => openCourse(state.courses[Number(el.dataset.idx)]);
  });
}

// ---------------------------------------------------------------- drawer

const DRAWER_TABS = [
  ["overview", "概览"],
  ["tasks", "任务点"],
  ["works", "作业"],
  ["exams", "考试"],
  ["chapterExams", "章节测验"],
  ["signs", "签到"],
  ["activities", "互动"],
];

// Each account+course caches every tab independently. Opening the drawer only
// loads 概览; other tabs are fetched on first click, so a course open is one
// request instead of seven.
function drawerKey() {
  const c = state.course;
  return `${state.accountId}|${c ? c.courseId : 0}|${c ? c.clazzId : 0}`;
}

function drawerCacheFor(key) {
  return state.drawerCache[key] || (state.drawerCache[key] = {});
}

function drawerTabURL(tab, c, force = false) {
  const base = acctPath(state.accountId, `/courses/${c.courseId}/${c.clazzId}`);
  const q = `cpi=${c.cpi}${force ? "&refresh=1" : ""}`;
  switch (tab) {
    case "overview": return `${base}/overview?${q}`;
    case "tasks": return `${base}/videos?${q}&page=${state.drawer.taskPage || 1}`;
    case "works": return `${base}/course-works?${q}`;
    case "exams": return `${base}/exams?${q}`;
    case "chapterExams": return `${base}/chapter-exams?${q}`;
    case "signs": return `${base}/signs?${q}`;
    case "activities": return `${base}/activities?${q}`;
  }
  return base;
}

async function openCourse(course) {
  state.course = course;
  state.chapters = [];
  state.courseSummary = null;
  state.taskWarning = "";
  state.taskPageInfo = null;
  state.workByJob = new Map();

  const acct = accountById(state.accountId);
  const title = course.courseName || course.name || "课程详情";
  $("#drawerTitle").textContent = title;
  $("#drawerSub").textContent = [
    acct ? (acct.name || acct.phone) : "",
    course.name || "",
    course.teacher || "",
    course.studentCount ? `${course.studentCount} 人` : "",
  ].filter(Boolean).join(" · ");
  const cover = $("#drawerCover");
  if (course.image) {
    cover.src = img(course.image);
    cover.hidden = false;
    cover.onerror = () => { cover.hidden = true; };
  } else {
    cover.hidden = true;
    cover.removeAttribute("src");
  }

  $("#drawerBody").innerHTML = "";
  $("#drawerTabs").innerHTML = DRAWER_TABS.map(
    ([id, label]) => `<button type="button" data-dtab="${id}">${label}</button>`
  ).join("");
  state.drawer = { key: drawerKey(), tab: "overview", taskPage: 1 };
  openDrawer();
  await showDrawerTab("overview");
}

function openDrawer() {
  $("#courseDrawer").classList.add("show");
  $("#drawerMask").classList.add("show");
}

function closeDrawer() {
  $("#courseDrawer").classList.remove("show");
  $("#drawerMask").classList.remove("show");
}

function setActiveDrawerTab(tab) {
  document.querySelectorAll("#drawerTabs button").forEach((b) =>
    b.classList.toggle("active", b.dataset.dtab === tab));
}

async function showDrawerTab(tab, force = false) {
  const c = state.course;
  if (!c) return;
  state.drawer.tab = tab;
  setActiveDrawerTab(tab);
  const body = $("#drawerBody");
  if (tab === "tasks") {
    body.innerHTML = tasksShell();
    bindTasksShell();
    const box = $("#chapterList");
    if (box) box.innerHTML = `<div class="muted">正在读取任务点…</div>`;
  }
  const taskPage = tab === "tasks" ? (state.drawer.taskPage || 1) : 0;
  const cacheKey = tab === "tasks" ? `tasks:${taskPage}` : tab;
  const cache = drawerCacheFor(state.drawer.key);
  if (!force && cache[cacheKey]) {
    paintDrawerTab(tab, cache[cacheKey]);
    return;
  }
  if (tab !== "tasks") {
    body.innerHTML = `<div class="loading"><span class="spinner"></span> 加载中…</div>`;
  }
  try {
    const data = await api(drawerTabURL(tab, c, force));
    cache[cacheKey] = data;
    if (state.drawer.key === drawerKey() && state.drawer.tab === tab) {
      paintDrawerTab(tab, data);
    }
  } catch (e) {
    if (state.drawer.key === drawerKey() && state.drawer.tab === tab) {
      body.innerHTML = `<div class="msg bad">加载失败：${esc(e.message)}</div>`;
    }
  }
}

function tasksShell() {
  const ended = state.course && state.course.state !== 0;
  return `
    <div class="drawer-tools">
      <button id="watchNoQuiz" class="primary" ${ended ? "disabled" : ""}>仅视频</button>
      <button id="watchQuiz" class="ghost" ${ended ? "disabled" : ""}>仅测验</button>
      <button id="watchAll" class="primary" ${ended ? "disabled" : ""}>全部</button>
      <button id="refreshDetail" class="ghost">刷新进度</button>
    </div>
    <div id="detailSummary" class="summary"></div>
    <div id="taskPager" class="task-pager"></div>
    <div id="chapterList" class="chapters"></div>`;
}

function bindTasksShell() {
  const start = (mode) => {
    const c = state.course;
    if (!c) return;
    const who = accountLabel(state.accountId);
    const name = c.courseName || c.name;
    const intro = depth => `每账号同时只处理 1 个任务点；同一账号的多门课程会排队依次执行。${depth}`;
    const msgs = {
      watch: `在 ${who} 上开始刷《${name}》测验以外的任务点，以及已完成但观看时长不足的视频？\n\n${intro("视频按真实观看时长累计，补时长会从 00:00 重看，可能跑较久。")}`,
      quiz: `在 ${who} 上按课程顺序提交《${name}》中未完成的章节测验？\n\n${intro("只会提交题库中已有完整答案的测验，没有预制答案或答案不全的会自动跳过；每份测验会按题目数量模拟真人作答时间（约 1–30 分钟），再间隔几十秒提交下一份。")}`,
      all: `在 ${who} 上按课程顺序从头到尾依次处理《${name}》？\n\n${intro("先刷测验以外的任务点，遇到章节测验时用题库答案提交；没有完整预制答案的测验会跳过，每份测验会模拟真人作答时间后提交，再间隔几十秒继续下一项。")}`,
    };
    if (!confirm(msgs[mode])) return;
    startJob({ chapterId: 0, jobIds: [], batch: false, mode });
  };
  [
    ["#watchNoQuiz", "watch"],
    ["#watchQuiz", "quiz"],
    ["#watchAll", "all"],
  ].forEach(([sel, mode]) => {
    const btn = $(sel);
    if (btn) btn.onclick = () => start(mode);
  });
  const refresh = $("#refreshDetail");
  if (refresh) refresh.onclick = () => reloadDrawerTab("tasks", true);
}

async function reloadDrawerTab(tab, force = true) {
  if (!state.drawer.key) return;
  const cache = drawerCacheFor(state.drawer.key);
  if (tab === "tasks") {
    for (const key of Object.keys(cache)) {
      if (key === "tasks" || key.startsWith("tasks:")) delete cache[key];
    }
  } else {
    delete cache[tab];
  }
  await showDrawerTab(tab, force);
}

function paintDrawerTab(tab, data) {
  if (tab === "overview") return paintOverviewTab(data);
  if (tab === "tasks") return paintTasksTab(data);
  if (tab === "works") return paintWorks(data);
  if (tab === "exams") return paintExams(data);
  if (tab === "chapterExams") return paintChapterExams(data);
  if (tab === "signs") return paintSigns(data);
  if (tab === "activities") return paintActivities(data);
}

function paintTasksTab(data) {
  state.chapters = data.chapters || [];
  state.courseSummary = data.courseSummary || null;
  state.taskWarning = data.warning || "";
  state.taskPageInfo = {
    page: Number(data.page) || 1,
    totalPages: Number(data.totalPages) || 1,
    totalUpstreamPages: Number(data.totalUpstreamPages) || 0,
  };
  state.drawer.taskPage = state.taskPageInfo.page;
  if (!$("#chapterList")) return; // the user switched tabs while loading
  renderDetail(data.summary || {});
}

function renderTaskPager() {
  const box = $("#taskPager");
  if (!box) return;
  const info = state.taskPageInfo || {};
  const page = Number(info.page) || 1;
  const total = Number(info.totalPages) || 1;
  const upstream = Number(info.totalUpstreamPages) || 0;
  if (total <= 1) {
    box.innerHTML = upstream
      ? `<span class="muted">共 ${upstream} 页</span>`
      : "";
    return;
  }
  box.innerHTML = `
    <button class="tiny ghost" id="taskPrev" ${page <= 1 ? "disabled" : ""}>上一页</button>
    <span>第 <b>${page}</b> / ${total} 页</span>
    <button class="tiny ghost" id="taskNext" ${page >= total ? "disabled" : ""}>下一页</button>`;
  const prev = $("#taskPrev");
  const next = $("#taskNext");
  if (prev) prev.onclick = () => goTaskPage(page - 1);
  if (next) next.onclick = () => goTaskPage(page + 1);
}

async function goTaskPage(page) {
  const info = state.taskPageInfo || {};
  const total = Number(info.totalPages) || 1;
  if (page < 1 || page > total || page === (state.drawer.taskPage || 1)) return;
  const c = state.course;
  if (!c) return;
  state.drawer.taskPage = page;
  const cache = drawerCacheFor(state.drawer.key);
  const cacheKey = `tasks:${page}`;
  if (cache[cacheKey]) {
    paintDrawerTab("tasks", cache[cacheKey]);
    return;
  }
  const box = $("#chapterList");
  if (box) box.innerHTML = `<div class="muted">正在读取任务点（第 ${page} 页）…</div>`;
  try {
    const data = await api(drawerTabURL("tasks", c, false));
    cache[cacheKey] = data;
    if (state.drawer.key === drawerKey() && state.drawer.tab === "tasks" &&
        (state.drawer.taskPage || 1) === page) {
      paintDrawerTab("tasks", data);
    }
  } catch (e) {
    if (box) box.innerHTML = `<div class="msg bad">加载失败：${esc(e.message)}</div>`;
  }
}

function paintOverviewTab(data) {
  const stats = data.stats || {};
  const course = data.course || state.course || {};
  const job = (stats.job && stats.job.data) || {};
  const work = (stats.work && stats.work.data) || {};
  const test = (stats.test && stats.test.data) || {};
  const sign = stats.sign || {};
  const point = stats.point || {};
  const live = stats.live || {};
  const group = (stats.groupTask && stats.groupTask.data) || {};
  const videoTest = (stats.videoTest && stats.videoTest.data) || {};
  const aiEval = (stats.aiEvaluateStat && stats.aiEvaluateStat.data) || {};
  const selfExam = (stats.selfExam && stats.selfExam.data) || {};
  const cxclass = stats.cxclass || {};
  const weekTask = (stats.weekTask && stats.weekTask.data) || {};
  const importWeek = (stats.importWeekTask && stats.importWeekTask.data) || {};
  const scoreBox = (stats.score && stats.score.data) || {};
  const myScore = scoreBox.score || {};
  const weight = scoreBox.weight || {};
  const weightList = Array.isArray(scoreBox.weightList) ? scoreBox.weightList : [];
  const weightChips = Object.entries(weight)
    .filter(([k, v]) => WEIGHT_NAME[k] && pctNum(v) > 0)
    .map(([k, v]) => `<span class="pill">${esc(WEIGHT_NAME[k])} ${num(v)}%</span>`)
    .join("");
  const sectionChips = weightList
    .filter((x) => pctNum(x.value) > 0)
    .map((x) => `<span class="pill">${esc(x.name)} ${num(x.value)}</span>`)
    .join("");
  const overall = stats.overallScore && !stats.overallScore.error ? stats.overallScore : null;
  const overallWeights = (overall && overall.weights) || {};
  const overallMy = (overall && overall.myPoints) || {};
  const overallAvg = (overall && overall.averagePoints) || {};
  const overallKeys = Array.from(new Set([
    ...Object.keys(overallWeights), ...Object.keys(overallMy), ...Object.keys(overallAvg),
  ])).filter((k) => k === "score" || (WEIGHT_NAME[k] && pctNum(overallWeights[k]) > 0));
  const overallRows = overallKeys.map((k) => `<tr>
      <td>${esc(k === "score" ? "总分" : (WEIGHT_NAME[k] || k))}</td>
      <td class="num">${num(overallWeights[k])}%</td>
      <td class="num">${num(overallMy[k])}</td>
      <td class="num">${num(overallAvg[k])}</td>
    </tr>`).join("");
  const rankText = overall && overall.showRank
    ? `${num(overall.rank)} / ${num(overall.studentCount)}` : "";
  const workDetail = (overall && overall.workDetail) || {};
  const workDetails = Array.isArray(workDetail.details) ? workDetail.details : [];
  const weightDetail = (overall && Array.isArray(overall.weightDetail))
    ? overall.weightDetail.filter((d) => pctNum(d.weightValue) > 0) : [];
  const scoreText = num(myScore.score, "-");
  const hasScore = scoreText !== "-";
  const hasScoreDetail = !!(overallRows || weightChips || sectionChips || rankText ||
    workDetails.length || weightDetail.length || hasScore);
  const coursesState = course.state === 0 || course.state === undefined;
  const todos = [
    ...((stats.behindTask && stats.behindTask.data) || []),
    ...((stats.nearTask && stats.nearTask.data) || []),
  ];
  const weekTasks = Array.isArray(weekTask.resultList) ? weekTask.resultList : [];
  const importTasks = Array.isArray(importWeek.resultList) ? importWeek.resultList : [];
  const taskListHTML = (list, emptyText) => list.length
    ? `<div class="drawer-list">${list.map((t) => {
        const done = !!(t.isFinish || t.finish);
        const meta = [
          t.chapterName || "",
          t.questionNum ? `${t.questionNum} 题` : "",
          t.score !== undefined && t.score !== null ? `得分 ${num(t.score)}${t.totalScore ? `/${num(t.totalScore)}` : ""}` : "",
        ].filter(Boolean).join(" · ");
        const stateText = done ? "已完成" : (t.overdue ? "已逾期" : "未完成");
        return `<div class="drawer-row">
          <span class="pill ${done ? "good" : "warn"}">${esc(TYPE_NAME[t.eventType] || t.eventType || "任务")}</span>
          <div class="grow"><div class="title">${esc(t.name || "任务")}</div>
            <div class="meta">${esc(meta || "—")}</div></div>
          <span class="pill ${done ? "good" : (t.overdue ? "warn" : "")}">${stateText}</span>
        </div>`;
      }).join("")}</div>`
    : emptyBox(emptyText);
  const todoHTML = todos.length
    ? `<div class="drawer-list">${todos.map((t) => {
        const overdue = t.endTime && Number(t.endTime) < Date.now();
        return `<div class="drawer-row">
          <span class="pill ${overdue ? "warn" : ""}">${esc(TYPE_NAME[t.eventType] || "任务")}</span>
          <div class="grow"><div class="title">${esc(t.name || "任务")}</div>
            <div class="meta">${t.chapterName ? esc(t.chapterName) + " · " : ""}截止 ${esc(fmtDateTime(t.endTime))}</div></div>
          <span class="pill ${overdue ? "warn" : ""}">${esc(countdown(t.endTime))}</span>
        </div>`;
      }).join("")}</div>`
    : emptyBox("没有待办");

  $("#drawerBody").innerHTML = `
    <div class="stat-grid">
      ${statBlock("章节任务点", `${num(job.job)}<small>/ ${num(job.publishJobNum)}</small>`)}
      ${statBlock("任务点完成率", num(job.jobPer), "%")}
      ${statBlock("任务点排名", num(job.jobRank), "名")}
      ${statBlock("课程作业", `${num(work.finishCount)}<small>/ ${num(work.receivedNum)}</small>`)}
      ${statBlock("作业完成率", num(work.finishPer), "%")}
      ${statBlock("章节测验", `${num(test.testNum)}<small>/ ${num(test.receivedNum)}</small>`)}
      ${statBlock("测验完成率", num(test.finishPer), "%")}
      ${test.testAvgScore && test.testAvgScore !== "*" ? statBlock("测验平均分", test.testAvgScore) : ""}
      ${videoTest.count ? statBlock("视频测验", `${num(videoTest.finishCount)}<small>/ ${num(videoTest.count)}</small>`) : ""}
      ${aiEval.aiEvaluatePer !== undefined ? statBlock("AI评价", num(aiEval.aiEvaluatePer), "%") : ""}
      ${selfExam.examCount !== undefined ? statBlock("自测", `${num(selfExam.examCount)}<small>/ ${num(selfExam.quesCount)}</small>`) : ""}
      ${statBlock("签到出勤率", num(sign.signPer), "%")}
      ${statBlock("签到 (出勤/总数)", `${num(sign.attendanceCount)}<small>/ ${num(sign.allCount)}</small>`)}
      ${statBlock("课程积分", num(point.ponits, num(point.totalActivityScore)))}
      ${point.activityParticipationRate !== undefined ? statBlock("活动参与率", num(point.activityParticipationRate), "%") : ""}
      ${stats.live && !stats.live.error ? statBlock("直播观看", num(live.livingTime), "分钟") + statBlock("直播回放", num(live.playbackTime), "分钟") : ""}
      ${stats.cxclass && !stats.cxclass.error ? statBlock("在线课堂", num(cxclass.liveTime), "分钟") + statBlock("课堂回看", num(cxclass.lookBackTime), "分钟") + statBlock("课堂学习", num(cxclass.watchTimeMinutes), "分钟") : ""}
      ${statBlock("分组任务", `${num(group.taskNum)}<small>/ ${num(group.publishTaskNum)}</small>`)}
      ${group.taskPer !== undefined ? statBlock("分组完成率", num(group.taskPer), "%") : ""}
      ${group.taskScore !== undefined ? statBlock("分组得分", num(group.taskScore)) : ""}
      ${statBlock("作业得分", num(work.workScore, "-"))}
      ${statBlock("综合成绩", num(myScore.score, "-"), "分")}
    </div>
    ${stats.weekTask && !stats.weekTask.error ? `<div class="section-title">本周任务</div>${taskListHTML(weekTasks, "没有本周任务")}` : ""}
    ${stats.importWeekTask && !stats.importWeekTask.error ? `<div class="section-title">重要任务</div>${taskListHTML(importTasks, "没有重要任务")}` : ""}
    ${hasScoreDetail ? `
    <div class="section-title">成绩详情</div>
    ${overallRows
      ? `<div class="data-table"><table>
          <thead><tr><th>板块</th><th>权重</th><th>我的得分</th><th>班级平均</th></tr></thead>
          <tbody>${overallRows}</tbody></table></div>`
      : (hasScore || weightChips || sectionChips) ? `<div class="drawer-list"><div class="drawer-row"><div class="grow">
          ${hasScore ? `<div class="title">综合成绩 ${scoreText} 分</div>` : ""}
          ${weightChips ? `<div class="meta">考核标准 / 各板块权重</div>
          <div class="drawer-chips">${weightChips}</div>` : ""}
          ${sectionChips ? `<div class="meta" style="margin-top:8px">各板块得分</div>
          <div class="drawer-chips">${sectionChips}</div>` : ""}
        </div></div></div>` : ""}
    ${rankText ? `<div class="drawer-chips"><span class="pill">综合成绩排名 ${esc(rankText)}</span></div>` : ""}
    ${workDetails.length ? `<div class="section-title">作业加权明细</div>
      <div class="data-table"><table>
        <thead><tr><th>作业</th><th>得分</th><th>权重</th></tr></thead>
        <tbody>${workDetails.map((d) => `<tr>
          <td>${esc(d.title || "")}</td>
          <td class="num">${esc(d.score || "-")}</td>
          <td>${esc(d.weightText || "-")}</td>
        </tr>`).join("")}</tbody></table></div>` : ""}
    ${weightDetail.length ? `<div class="section-title">考核标准说明</div>
      <div class="drawer-list">${weightDetail.map((d) => `<div class="drawer-row">
        <div class="grow"><div class="title">${esc(d.weightName || "")} ${d.weightValue !== undefined ? `${num(d.weightValue)}%` : ""}</div>
          <div class="meta">${esc(d.weightScoreDesc || "")}</div></div>
        <span class="pill">${esc(num(d.weightScore, "-"))}</span>
      </div>`).join("")}</div>` : ""}
    ` : ""}
    <div class="section-title">课程信息</div>
    <div class="drawer-list">
      <div class="drawer-row"><div class="grow">
        <div class="title">${esc(course.courseName || course.name || "")}</div>
        <div class="meta">${esc(course.name || "")} · ${esc(course.teacher || "")}</div>
      </div><span class="pill ${coursesState ? "good" : "warn"}">${coursesState ? "进行中" : "已结束"}</span></div>
      <div class="drawer-row"><div class="grow"><div class="meta">
        班级人数 ${esc(num(course.studentCount, "-"))} · 开始 ${esc(course.beginDate || "?")} · 结束 ${esc(course.endDate || "?")}
      </div></div></div>
    </div>
    <div class="section-title">待办</div>
    ${todoHTML}`;
}

function paintWorks(data) {
  const items = data.items || [];
  if (!items.length) {
    $("#drawerBody").innerHTML = emptyBox("暂无作业");
    return;
  }
  $("#drawerBody").innerHTML = `<div class="data-table"><table>
    <thead><tr><th>作业名称</th><th>开始</th><th>截止</th><th>总分</th><th>题数</th><th>批阅人</th><th>提交</th><th>状态</th><th></th></tr></thead>
    <tbody>${items.map((w, i) => {
      const end = w.endTime || fmtDateTime(w.endTimeLong);
      // Course-level assignments have no chapter/jobid, so they are opened
      // through the phone work module instead of the chapter quiz dialog.
      const action = w.openable
        ? `<button class="tiny primary" type="button" data-cwork="${i}">打开</button>`
        : `<span class="muted">—</span>`;
      return `<tr>
      <td>${esc(w.title || "")}</td>
      <td class="muted">${esc(w.startTime || "—")}</td>
      <td>${esc(end || "—")}</td>
      <td class="num">${esc(num(w.totalScore, "-"))}</td>
      <td class="num">${esc(num(w.questionNum, "-"))}</td>
      <td class="muted">${esc(w.markPerson || "—")}</td>
      <td class="muted">${esc(w.submitTime || "—")}</td>
      <td><span class="pill ${/已|完成/.test(w.statusStr || "") ? "good" : ""}">${esc(w.statusStr || "—")}</span></td>
      <td>${action}</td>
    </tr>`; }).join("")}</tbody></table></div>`;
  $("#drawerBody").querySelectorAll("[data-cwork]").forEach((el) => {
    el.onclick = () => {
      const w = items[Number(el.dataset.cwork)];
      openCourseWork(Number(w.wrId || w.id), w);
    };
  });
}

function paintExams(data) {
  const items = data.items || [];
  $("#drawerBody").innerHTML = items.length
    ? `<div class="data-table"><table>
      <thead><tr><th>考试名称</th><th>开始</th><th>截止</th><th>总分</th><th>题数</th><th>批阅人</th><th>成绩</th><th>状态</th><th></th></tr></thead>
      <tbody>${items.map((x, i) => {
        const end = x.endTime || fmtDateTime(x.endTimeLong);
        const done = /已|完成/.test(x.statusStr || "");
        const examId = x.wrId || x.id;
        const action = (!done && examId)
          ? `<button class="tiny primary" type="button" data-exam="${i}">开始考试</button>`
          : `<span class="muted">—</span>`;
        return `<tr>
        <td>${esc(x.title || "")}</td>
        <td class="muted">${esc(x.startTime || "—")}</td>
        <td class="muted">${esc(end || "—")}</td>
        <td class="num">${esc(num(x.totalScore, "-"))}</td>
        <td class="num">${esc(num(x.questionNum, "-"))}</td>
        <td class="muted">${esc(x.markPerson || "—")}</td>
        <td class="num">${esc(num(x.score, "-"))}</td>
        <td><span class="pill ${done ? "good" : ""}">${esc(x.statusStr || "—")}</span></td>
        <td>${action}</td>
      </tr>`; }).join("")}</tbody></table></div>`
    : emptyBox("暂无考试");
  $("#drawerBody").querySelectorAll("[data-exam]").forEach((el) => {
    el.onclick = () => {
      const x = items[Number(el.dataset.exam)];
      if (x) openExam(x);
    };
  });
}

function paintChapterExams(data) {
  const items = data.items || [];
  $("#drawerBody").innerHTML = `
    <div class="stat-grid">
      ${statBlock("章节测验数", data.total || items.length)}
      ${statBlock("已完成", items.filter((x) => x.scoreStr && x.scoreStr !== "未查看").length)}
    </div>` +
    (items.length
      ? `<div class="data-table"><table>
        <thead><tr><th>测验</th><th>所属章节</th><th>总分</th><th>题数</th><th>我的得分</th><th>重做最高</th><th>批阅人</th><th>状态</th></tr></thead>
        <tbody>${items.map((x) => `<tr>
          <td>${esc(x.title || "")}</td>
          <td class="muted">${esc(x.chapterName || "—")}</td>
          <td class="num">${esc(num(x.fullScore, "-"))}</td>
          <td class="num">${esc(num(x.questionNum, "-"))}</td>
          <td class="num">${esc(num(x.score, "-"))}</td>
          <td class="num">${esc(num(x.redoHighestScore, "-"))}</td>
          <td class="muted">${esc(x.reviewUserName || "—")}</td>
          <td><span class="pill ${/已|完成/.test(x.statusStr || "") ? "good" : ""}">${esc(x.scoreStr || x.statusStr || "—")}</span></td>
        </tr>`).join("")}</tbody></table></div>`
      : emptyBox("暂无章节测验"));
}

function paintSigns(data) {
  const s = data.summary || {};
  const acts = data.activities || [];
  const chips = [
    ["出勤", s.attendanceCount], ["有效出勤", s.effectiveAttendance],
    ["缺勤", s.absenceCount], ["真实缺勤", s.realAbsenceCount],
    ["逾期", s.overdueCount], ["迟到", s.lateCount], ["早退", s.earlyCount],
    ["病假", s.sickCount], ["事假", s.personnalCount], ["公假", s.publicCount],
  ].filter(([, v]) => v !== undefined);
  $("#drawerBody").innerHTML = `
    <div class="stat-grid">
      ${statBlock("签到出勤率", num(s.signPer), "%")}
      ${statBlock("出勤 / 总数", `${num(s.attendanceCount)}<small>/ ${num(s.allCount)}</small>`)}
      ${statBlock("有效出勤", num(s.effectiveAttendance))}
      ${statBlock("缺勤", num(s.absenceCount))}
      ${statBlock("真实缺勤", num(s.realAbsenceCount))}
      ${statBlock("逾期", num(s.overdueCount))}
    </div>
    <div class="drawer-chips">${chips.map(([k, v]) => `<span class="pill">${esc(k)} ${num(v)}</span>`).join("")}</div>
    <div class="section-title">签到记录</div>` +
    (acts.length
      ? `<div class="data-table"><table>
        <thead><tr><th>时间</th><th>类型</th><th>发起人</th><th>签到时间</th><th>状态</th></tr></thead>
        <tbody>${acts.map((a) => `<tr>
          <td class="num">${esc(String(a.startTime || "").slice(0, 16))}</td>
          <td>${esc(a.name || "—")}</td>
          <td class="muted">${esc(a.teacher || "—")}</td>
          <td class="num muted">${esc(String(a.submitTime || "—").slice(0, 16))}</td>
          <td><span class="pill ${[1, 2].includes(a.status) ? "good" : a.status === 11 ? "" : "warn"}">${esc(a.statusStr || "—")}</span></td>
        </tr>`).join("")}</tbody></table></div>`
      : emptyBox("暂无签到记录"));
}

function paintActivities(data) {
  const items = data.items || [];
  $("#drawerBody").innerHTML = items.length
    ? `<div class="drawer-list">${items.map((a) => {
        const extra = [];
        if (a.releaseNum !== undefined && a.releaseNum !== null) extra.push(`发布 ${num(a.releaseNum)}`);
        if (a.attendNum !== undefined && a.attendNum !== null) extra.push(`参与 ${num(a.attendNum)}`);
        if (a.planCount !== undefined && a.planCount !== null) extra.push(`计划 ${num(a.planFinishCount)}/${num(a.planCount)}`);
        if (a.taskStudyProgress !== undefined && a.taskStudyProgress !== null) extra.push(`进度 ${num(a.taskStudyProgress)}%`);
        if (a.userTaskQualifyStatus) extra.push(String(a.userTaskQualifyStatus));
        const meta = [
          a.typeName || "",
          `${fmtDateTime(a.startTime)}${a.endTime ? ` ~ ${fmtDateTime(a.endTime)}` : ""}`,
          extra.join(" · "),
        ].filter(Boolean).join(" · ");
        return `<div class="drawer-row">
        ${a.logo ? `<img class="row-icon" src="${esc(img(a.logo))}" alt="" onerror="this.remove()">` : ""}
        <div class="grow"><div class="title">${esc(a.name || "活动")}</div>
          <div class="meta">${esc(meta)}</div></div>
        <span class="pill ${a.status === 2 ? "" : "good"}">${esc(a.statusStr || "")}</span>
        ${Number(a.userStatus) === 1 ? '<span class="pill good">已参与</span>' : ""}
      </div>`;
      }).join("")}</div>`
    : emptyBox("暂无互动活动");
}

async function refreshDetail() {
  return reloadDrawerTab("tasks", true);
}

function renderDetail(summary) {
  const ended = state.course && state.course.state !== 0;
  const cs = state.courseSummary || {};
  const videoWatched = Number(cs.videoWatchedMinutes) || 0;
  const videoTotal = Number(cs.videoTotalMinutes) || 0;
  const videoOver = Number(cs.videoOverPercent) || 0;
  const readWatched = Number(cs.readWatchedMinutes) || 0;
  const readRequired = Number(cs.readRequiredMinutes) || 0;
  const readOver = Number(cs.readOverPercent) || 0;
  const readTask = (state.chapters || []).flatMap((ch) =>
    (ch.videos || []).filter((v) => v.type === "阅读").map((v) => ({chapterId: ch.id, jobId: v.jobId}))
  )[0];
  const mediaBoxes = (videoTotal || readRequired)
    ? `<div class="box"><b>${videoWatched}/${videoTotal}</b><span>音视频累计观看（分钟）· 超过全班 ${videoOver}%</span></div>
       <div class="box"><b>${readWatched}/${readRequired}</b><span>阅读累计（分钟）· 超过全班 ${readOver}%</span></div>`
    : "";
  const totalTasks = Number(cs.totalTasks) || 0;
  const doneTasks = Number(cs.completedTasks) || 0;
  const resources = Number(cs.totalResources) || 0;
  const resourceBoxes = totalTasks
    ? `<div class="box"><b>${doneTasks}/${totalTasks}</b><span>课程任务点（含测验等）</span></div>
       <div class="box"><b>${resources}</b><span>学习资源</span></div>`
    : "";
  $("#detailSummary").innerHTML = `
    ${resourceBoxes}
    ${mediaBoxes}
    <div class="box"><b>${esc(state.course.state === 0 ? "进行中" : "已结束")}</b><span>课程状态</span></div>`;
  renderTaskPager();

  const list = $("#chapterList");
  const warningNotice = state.taskWarning
    ? `<div class="msg">${esc(state.taskWarning)}</div>`
    : "";
  const endedNotice = ended
    ? `<div class="msg">该课程已结束，超星通常会拒绝继续学习；下面的按钮已禁用。</div>`
    : "";
  const readTimeNotice = readTask && readRequired > readWatched && !ended
    ? `<div class="msg" style="display:flex;align-items:center;gap:10px;flex-wrap:wrap">
        阅读累计还差 ${Math.ceil(readRequired - readWatched)} 分钟。任务点完成不会自动累计阅读时长，
        <button class="tiny primary" data-readtime="${esc(readTask.jobId)}" data-chapter="${readTask.chapterId}">补阅读时长</button>
        <span class="muted">（由阅读页上报，超星次日更新）</span>
      </div>`
    : "";
  if (!state.chapters.length) {
    list.innerHTML = `<div class="muted">这个课程还没有任务点（视频 / 文档 / 超链接 / 阅读 / 直播 / 章节测验），或需要先登录/刷新。</div>`;
    return;
  }
  const workByJob = new Map();
  state.workByJob = workByJob;
  list.innerHTML = warningNotice + endedNotice + readTimeNotice + state.chapters.map((ch) => {
    const videos = (ch.videos || []).map((v) => {
      const isDoc = v.type === "文档";
      const isLink = v.type === "超链接";
      const isRead = v.type === "阅读";
      const isLive = v.type === "直播";
      const oneShot = isDoc || isLink || isRead;
      const kind = isLink ? "超链接" : isRead ? "阅读" : "文档";
      const prog = Math.max(0, Math.min(100, Number(v.progress) || 0));
      const short = needsTopUp(v);
      const badge = v.finished
        ? (short ? '<span class="badge pending">时长不足</span>' : '<span class="badge done">已完成</span>')
        : '<span class="badge pending">未完成</span>';
      const complete = v.completeTime && v.completeTime !== "-"
        ? ` · 完成于 ${v.completeTime}` : "";
      const meta = (oneShot
        ? (v.finished ? `${kind}任务点已完成` : `${kind}任务点待完成`)
        : isLive
          ? (v.finished ? "直播任务点已完成" : "直播回放待观看")
          : (v.watchTimeText ? `已观看 ${esc(v.watchTimeText)}` : "未观看")) + complete;
      const action = v.finished
        ? (short && !ended
          ? `<button class="tiny primary" data-watch-one="${esc(v.jobId)}" data-chapter="${ch.id}">补时长</button>`
          : `<button class="tiny ghost" disabled>已完成</button>`)
        : ended
          ? `<button class="tiny ghost" disabled>已结束</button>`
          : `<button class="tiny primary" data-watch-one="${esc(v.jobId)}" data-chapter="${ch.id}">刷这个</button>`;
      const barline = oneShot
        ? `<div class="barline"><span>${v.finished ? "已完成" : "待完成"}</span></div>`
        : `<div class="barline">
          <div class="bar ${v.finished ? "good" : ""}"><i style="width:${prog}%"></i></div>
          <span>覆盖 ${prog.toFixed(1)}%</span>
        </div>`;
      return `<div class="video">
        <div class="vname">
          <div class="t" title="${esc(v.name)}"><span class="pill">${esc(v.type || "视频")}</span> ${esc(v.name)}</div>
          <div class="m">${esc(v.intro || "")} · ${meta}</div>
        </div>
        ${barline}
        <div class="actions">${badge} ${action}</div>
      </div>`;
    }).join("");
    const works = (ch.works || []).map((w) => {
      workByJob.set(w.jobId, { chapterId: ch.id, task: w });
      const badge = w.finished
        ? '<span class="badge done">已完成</span>'
        : '<span class="badge pending">未完成</span>';
      const score = w.workScore
        ? ` · 得分 ${(Number(w.workScore.score) || 0).toFixed(1)}`
        : "";
      const meta = `${w.intro ? esc(w.intro) + " · " : ""}${w.finished ? "已完成" : "需要手动完成"}${score}`;
      const label = w.finished ? "重做" : "作答";
      return `<div class="video">
        <div class="vname">
          <div class="t" title="${esc(w.name)}"><span class="pill">${esc(w.type || "章节测验")}</span> ${esc(w.name)}</div>
          <div class="m">${meta}</div>
        </div>
        <div class="barline"><span>${w.finished ? "已完成" : "需要手动完成"}</span></div>
        <div class="actions">${badge} <button class="tiny primary" data-work="${esc(w.jobId)}" data-chapter="${ch.id}" data-work-id="${esc(w.workRelationId || "")}">${label}</button></div>
      </div>`;
    }).join("");
    const others = (ch.others || []).map((v) => {
      const prog = Math.max(0, Math.min(100, Number(v.progress) || 0));
      const isBook = v.type === "图书";
      const short = needsTopUp(v);
      const badge = v.finished
        ? (short ? '<span class="badge pending">时长不足</span>' : '<span class="badge done">已完成</span>')
        : '<span class="badge pending">未完成</span>';
      const meta = [
        v.intro || "",
        isBook ? (v.finished ? "阅读任务点已完成" : "阅读任务点待完成")
               : (v.watchTimeText ? `已观看 ${v.watchTimeText}` : "未观看"),
        v.completeTime && v.completeTime !== "-" ? `完成于 ${v.completeTime}` : "",
      ].filter(Boolean).join(" · ");
      return `<div class="video">
        <div class="vname">
          <div class="t" title="${esc(v.name)}"><span class="pill">${esc(v.type || "其他")}</span> ${esc(v.name)}</div>
          <div class="m">${esc(meta)}</div>
        </div>
        <div class="barline">
          <div class="bar ${v.finished ? "good" : ""}"><i style="width:${prog}%"></i></div>
          <span>覆盖 ${prog.toFixed(1)}%</span>
        </div>
        <div class="actions">${badge} ${
          v.finished
            ? (short && v.type === "音频" && !ended
              ? `<button class="tiny primary" data-watch-one="${esc(v.jobId)}" data-chapter="${ch.id}">补时长</button>`
              : '<button class="tiny ghost" disabled>已完成</button>')
            : (v.type === "音频" && !ended
              ? `<button class="tiny primary" data-watch-one="${esc(v.jobId)}" data-chapter="${ch.id}">刷这个</button>`
              : '<button class="tiny ghost" disabled>暂不支持自动刷</button>')
        }</div>
      </div>`;
    }).join("");
    const shortCount = [...(ch.videos || []), ...(ch.others || [])].filter(needsTopUp).length;
    const allDone = (ch.finished >= ch.total || !ch.total) && !shortCount;
    const workSub = ch.workTotal ? ` · 测验 ${ch.workFinished}/${ch.workTotal}` : "";
    const otherSub = ch.otherTotal ? ` · 其他 ${ch.otherFinished}/${ch.otherTotal}` : "";
    const shortSub = shortCount ? ` · 时长不足 ${shortCount}` : "";
    return `<div class="chapter">
      <div class="chapter-head">
        <div>
          <div class="title">${esc(ch.combineName || ch.name)}</div>
          <div class="sub">${ch.finished}/${ch.total} 个刷课任务点已完成${workSub}${otherSub}${shortSub}</div>
        </div>
        <div class="row">
          <button class="tiny ghost" data-watch-chapter="${ch.id}" ${allDone || ended ? "disabled" : ""}>刷本章</button>
        </div>
      </div>
      ${videos}
      ${works}
      ${others}
    </div>`;
  }).join("");

  list.querySelectorAll("[data-watch-one]").forEach((el) => {
    el.onclick = () => startJob({
      jobIds: [el.dataset.watchOne],
      chapterId: 0,
      batch: false,
    });
  });
  list.querySelectorAll("[data-watch-chapter]").forEach((el) => {
    el.onclick = () => startJob({
      jobIds: [],
      chapterId: Number(el.dataset.watchChapter),
      batch: false,
    });
  });
  const readTimeBtn = list.querySelector("[data-readtime]");
  if (readTimeBtn) {
    readTimeBtn.onclick = () => startJob({
      jobIds: [readTimeBtn.dataset.readtime],
      chapterId: Number(readTimeBtn.dataset.chapter),
      batch: false,
      readMinutes: Math.ceil(Math.max(1, readRequired - readWatched)),
    });
  }
  list.querySelectorAll("[data-work]").forEach((el) => {
    el.onclick = () => {
      const entry = state.workByJob.get(el.dataset.work);
      if (entry) openWork(entry.chapterId, entry.task);
    };
  });
}

// ------------------------------------------------------------ chapter quiz

async function openWork(chapterId, w) {
  const c = state.course;
  if (!c) return;
  state.work = { kind: "chapter", chapterId, task: w };
  const dlg = $("#workDialog");
  $("#workSubmit").textContent = "提交测验";
  $("#workTitle").textContent = w.name || "章节测验";
  $("#workMeta").textContent = "正在读取题目…";
  $("#workBody").innerHTML = `<div class="muted">正在读取题目…</div>`;
  $("#workMsg").textContent = "";
  $("#workMsg").className = "msg";
  $("#workSubmit").disabled = true;
  $("#workHint").textContent = "";
  if (!dlg.open) dlg.showModal();
  try {
    const params = new URLSearchParams({
      cpi: String(c.cpi),
      chapterId: String(chapterId),
      workId: String(w.workRelationId || ""),
    });
    const page = await api(acctPath(state.accountId,
      `/courses/${c.courseId}/${c.clazzId}/works/${encodeURIComponent(w.jobId)}?${params}`));
    if (!state.work || state.work.task.jobId !== w.jobId) return;
    state.work.page = page;
    renderWork(page);
  } catch (e) {
    $("#workMeta").textContent = "";
    $("#workBody").innerHTML = `<div class="msg bad">读取题目失败：${esc(e.message)}</div>`;
  }
}

// openCourseWork opens a course-level assignment (作业 tab). Those have no
// chapter or jobid: the server reads them through the phone work module, one
// question per page, and saves each answer with tempSave=true.
async function openCourseWork(wrId, w) {
  const c = state.course;
  if (!c) return;
  state.work = { kind: "course", wrId, task: w };
  const dlg = $("#workDialog");
  $("#workSubmit").textContent = "提交作业";
  $("#workTitle").textContent = w.title || "作业";
  $("#workMeta").textContent = "正在读取题目…";
  $("#workBody").innerHTML = `<div class="muted">正在读取题目…（每页一题，题多时需要几秒）</div>`;
  $("#workMsg").textContent = "";
  $("#workMsg").className = "msg";
  $("#workSubmit").disabled = true;
  $("#workHint").textContent = "";
  if (!dlg.open) dlg.showModal();
  try {
    const page = await api(acctPath(state.accountId,
      `/courses/${c.courseId}/${c.clazzId}/course-works/${wrId}?cpi=${c.cpi}`));
    if (!state.work || state.work.wrId !== wrId) return;
    state.work.page = page;
    renderWork(page);
  } catch (e) {
    $("#workMeta").textContent = "";
    $("#workBody").innerHTML = `<div class="msg bad">读取题目失败：${esc(e.message)}</div>`;
  }
}

// openExam starts an app-only exam through the mobile H5 flow. The exam is
// one question per page: next saves the current answer with tempSave=true,
// and the last question is finalized with a signed submit.
async function openExam(x) {
  const c = state.course;
  if (!c) return;
  const examId = x.wrId || x.id;
  if (!examId) {
    alert("缺少考试 ID，无法打开。");
    return;
  }
  const ok = confirm(`开始考试会立即进入计时（${x.title || "考试"}）。\n\n确认现在进入考试？`);
  if (!ok) return;
  state.work = { kind: "exam", examId, task: x };
  const dlg = $("#workDialog");
  $("#workSubmit").textContent = "下一题";
  $("#workTitle").textContent = x.title || "考试";
  $("#workMeta").textContent = "正在进入考试（自动识别验证码）…";
  $("#workBody").innerHTML = `<div class="muted">正在进入考试，可能需要几秒钟完成验证码识别…</div>`;
  $("#workMsg").textContent = "";
  $("#workMsg").className = "msg";
  $("#workSubmit").disabled = true;
  $("#workHint").textContent = "";
  if (!dlg.open) dlg.showModal();
  try {
    const page = await api(acctPath(state.accountId,
      `/courses/${c.courseId}/${c.clazzId}/exams/${examId}/start?cpi=${c.cpi}`), { method: "POST" });
    if (!state.work || state.work.kind !== "exam" || state.work.examId !== examId) return;
    state.work.page = page;
    renderWork(page);
    $("#workSubmit").textContent = (page.number >= page.total) ? "提交考试" : "下一题";
  } catch (e) {
    $("#workMeta").textContent = "";
    $("#workBody").innerHTML = `<div class="msg bad">进入考试失败：${esc(e.message)}</div>`;
  }
}

function renderWork(page) {
  $("#workTitle").textContent = page.title || (state.work?.kind === "course" ? "作业" : "章节测验");
  const questions = page.questions || [];
  const readOnly = !!page.readOnly;
  const presetCount = Number(page.presetCount) || questions.filter((q) => q.preset).length;
  const meta = [];
  if (page.status) meta.push(page.status);
  if (page.questionCount) meta.push(`${page.questionCount} 题`);
  if (page.fullScore) meta.push(`满分 ${page.fullScore}`);
  if (page.score) meta.push(`得分 ${page.score}`);
  if (page.fontDecoded) meta.push("已解码反爬字体");
  if (state.work?.kind === "exam") {
    meta.length = 0;
    meta.push(`第 ${page.number || 1}/${page.total || page.questionCount || 1} 题`);
    const remainMin = Math.ceil((Number(page.remaining) || 0) / 60);
    if (remainMin > 0) meta.push(`剩余约 ${remainMin} 分钟`);
    if (presetCount) meta.push(`题库预填 ${presetCount}`);
  } else if (presetCount) meta.push(`题库预填 ${presetCount}/${questions.length}`);
  $("#workMeta").textContent = meta.join(" · ");

  if (page.needsFont && page.fontUrl) {
    let style = document.getElementById("cxSecretFont");
    if (!style) {
      style = document.createElement("style");
      style.id = "cxSecretFont";
      document.head.appendChild(style);
    }
    style.textContent = `@font-face{font-family:'cxsecret';src:url(${JSON.stringify(page.fontUrl)});}`;
  }

  if (!questions.length) {
    $("#workBody").innerHTML = `<div class="msg bad">没有解析到题目，可能是页面结构变化或该测验已被删除。</div>`;
    $("#workSubmit").disabled = true;
        return;
  }
  $("#workBody").innerHTML = questions.map((q, idx) => {
    const font = q.obfuscated ? "cxsecret" : "";
    const isChoice = (q.type === 0 || q.type === 1 || q.type === 3) && (q.options || []).length > 0;
    let opts = "";
    if (isChoice) {
      opts = (q.options || []).map((o) => {
        const checked = optionSelected(q, o) ? " checked" : "";
        const label = q.type === 3 ? "" : `<b>${esc(o.label || o.value)}.</b> `;
        return `<label class="work-opt"><input type="${q.type === 1 ? "checkbox" : "radio"}" name="q${esc(q.id)}" value="${esc(o.value)}"${checked}${readOnly ? " disabled" : ""}>` +
          `<span>${label}<span class="${font}">${esc(o.text)}</span></span></label>`;
      }).join("");
    } else {
      opts = `<input class="work-text" type="text" name="q${esc(q.id)}" value="${esc(q.answer || q.presetValue || "")}" placeholder="请输入答案"${readOnly ? " disabled" : ""}>`;
    }
    const preset = q.preset
      ? `<div class="work-preset">题库预制答案：${esc(q.presetAnswer || q.presetValue)}</div>`
      : "";
    const prev = q.answer
      ? `<div class="work-prev">上次答案：${esc(q.answer)}${q.correct === true ? " ✓" : q.correct === false ? " ✗" : ""}${q.score ? ` · ${q.score} 分` : ""}</div>`
      : "";
    const label = q.typeName || (q.type === 1 ? "多选题" : q.type === 0 ? "单选题" : q.type === 3 ? "判断题" : "题目");
    return `<div class="work-q" data-qid="${esc(q.id)}" data-type="${Number(q.type) || 0}">
      <div class="work-q-head"><span class="pill">${esc(label)}</span><span class="${font}">${idx + 1}. ${esc(q.title)}</span></div>
      <div class="work-opts">${opts}</div>
      ${preset}
      ${prev}
    </div>`;
  }).join("");
  $("#workSubmit").disabled = readOnly;
  const hint = [];
  if (page.fontMissing) {
    hint.push(`有 ${page.fontMissing} 个字符未能识别，题目里可能还有个别乱码。`);
  }
  if (page.fontError) {
    hint.push(`反爬字体无法自动解码（${page.fontError}），已改用原字体显示。`);
  }
  if (readOnly) {
    hint.push("当前为只读（已完成或不可作答），仅显示题目和历史答案。");
  } else if (state.work?.kind === "exam") {
    hint.push("每答完一题点“下一题”会自动保存；最后一题点“提交考试”才会最终交卷。考试计时中，离开页面不会暂停。");
  } else if (state.work?.kind === "course") {
    hint.push("读取题目会在服务端创建（或复用）答题记录；提交时才写入答案并立即判分。");
  } else {
    hint.push("提交后服务端会立即判分；未通过可在允许次数内重做。");
  }
  if (presetCount) {
    hint.push(`题库已按题干匹配并预填 ${presetCount} 题，提交前请核对。`);
  }
  $("#workHint").textContent = hint.join(" ");
}

function closeWork() {
  const dlg = $("#workDialog");
  if (dlg.open) dlg.close();
  state.work = null;
  $("#workBody").innerHTML = "";
  $("#workMsg").textContent = "";
}

// presetLabelSet returns the visible option labels stored in the bank. Using
// labels (not a concatenated submit-value string) keeps every option of a
// multi-choice answer checked, even when the page shuffles data values.
function presetLabelSet(q) {
  if (!q?.preset || q.type === 3) return new Set();
  return new Set(String(q.presetAnswer || "").toUpperCase().match(/[A-Z]/g) || []);
}

// The review page shows the visible label (A/B/C/D) for choice questions and
// 对/错 for judge questions, while the form submits the option's data value.
function optionSelected(q, o) {
  const answer = String(q.answer || "").trim();
  if (answer) {
    if (q.type === 3) {
      return (o.text && answer.includes(o.text)) || answer === o.value;
    }
    if (q.type === 0 || q.type === 1) {
      const label = o.label || "";
      return label ? answer.includes(label) : answer.includes(o.value);
    }
    return answer.includes(o.value);
  }
  const preset = String(q.presetValue || "").trim();
  if (q.type === 3) return !!preset && preset === o.value;
  const labels = presetLabelSet(q);
  if (labels.size) {
    const label = String(o.label || o.value || "").toUpperCase();
    return labels.has(label);
  }
  if (!preset) return false;
  if (q.type === 1) return preset.includes(o.value);
  return preset === o.value;
}

function collectExamValues() {
  const box = document.querySelector("#workBody .work-q");
  if (!box) return [];
  const type = Number(box.dataset.type) || 0;
  if (type === 0 || type === 1 || type === 3) {
    return [...box.querySelectorAll("input:checked")].map((el) => el.value);
  }
  const v = (box.querySelector("input.work-text")?.value || "").trim();
  return v ? [v] : [];
}

function collectWorkAnswers() {
  const answers = {};
  document.querySelectorAll("#workBody .work-q").forEach((box) => {
    const qid = box.dataset.qid;
    const type = Number(box.dataset.type) || 0;
    if (type === 0 || type === 1 || type === 3) {
      answers[qid] = [...box.querySelectorAll("input:checked")].map((el) => el.value).join("");
    } else {
      answers[qid] = (box.querySelector("input.work-text")?.value || "").trim();
    }
  });
  return answers;
}

async function submitWork() {
  const w = state.work;
  const c = state.course;
  if (!w || !c) return;
  if (w.page?.readOnly) {
    $("#workMsg").textContent = "该测验当前为只读，不能提交。";
    $("#workMsg").className = "msg bad";
    return;
  }
  if (w.kind === "exam") {
    const page = w.page || {};
    const q = (page.questions || [])[0];
    const qid = q?.id || "";
    const values = collectExamValues();
    if (!values.length) {
      $("#workMsg").textContent = "请先作答当前题目。";
      $("#workMsg").className = "msg bad";
      return;
    }
    const last = Number(page.number) >= Number(page.total);
    const btn = $("#workSubmit");
    btn.disabled = true;
    $("#workMsg").textContent = last ? "正在交卷…" : "正在保存并进入下一题…";
    $("#workMsg").className = "msg";
    try {
      const base = acctPath(state.accountId, `/courses/${c.courseId}/${c.clazzId}/exams/${w.examId}`);
      const res = await api(`${base}/${last ? "submit" : "next"}?cpi=${c.cpi}`, {
        method: "POST",
        body: JSON.stringify({ qid, values }),
      });
      if (last) {
        const ok = !!res.ok;
        $("#workMsg").textContent = ok
          ? `交卷成功。${res.msg || ""}${res.consumeMinutes ? `（用时 ${res.consumeMinutes} 分钟）` : ""}`
          : (res.msg || "交卷失败");
        $("#workMsg").className = "msg " + (ok ? "good" : "bad");
        btn.textContent = "已交卷";
        const key = state.drawer.key;
        if (key && state.drawerCache[key]) delete state.drawerCache[key].exams;
        if (state.drawer.tab === "exams") await reloadDrawerTab("exams", true);
      } else {
        state.work.page = res;
        renderWork(res);
        btn.disabled = false;
        btn.textContent = (Number(res.number) >= Number(res.total)) ? "提交考试" : "下一题";
        $("#workMsg").textContent = "已保存，进入下一题。";
        $("#workMsg").className = "msg good";
        $("#workBody").scrollTop = 0;
      }
    } catch (e) {
      $("#workMsg").textContent = `操作失败：${e.message}`;
      $("#workMsg").className = "msg bad";
    } finally {
      btn.disabled = false;
    }
    return;
  }
  const answers = collectWorkAnswers();
  if (!Object.values(answers).some((v) => v)) {
    $("#workMsg").textContent = "请至少作答一道题。";
    $("#workMsg").className = "msg bad";
    return;
  }
  const btn = $("#workSubmit");
  btn.disabled = true;
  $("#workMsg").textContent = "正在提交…";
  $("#workMsg").className = "msg";
  try {
    const url = w.kind === "course"
      ? acctPath(state.accountId, `/courses/${c.courseId}/${c.clazzId}/course-works/${w.wrId}/submit?cpi=${c.cpi}`)
      : acctPath(state.accountId, `/courses/${c.courseId}/${c.clazzId}/works/${encodeURIComponent(w.task.jobId)}/submit?` +
          new URLSearchParams({
            cpi: String(c.cpi),
            chapterId: String(w.chapterId),
            workId: String(w.task.workRelationId || ""),
          }));
    const res = await api(url, {
      method: "POST",
      body: JSON.stringify({ answers }),
    });
    let text = res.msg || "";
    if (res.ok && res.passed) text = `提交成功，已通过。${text}`;
    else if (res.ok) text = `已提交，但未达到及格线，可重做。${text}`;
    else text = text || "提交失败";
    if (res.stuStatus) text += `（stuStatus=${res.stuStatus}）`;
    $("#workMsg").textContent = text;
    $("#workMsg").className = "msg " + (res.ok && res.passed ? "good" : res.ok ? "" : "bad");
    if (res.ok) {
      const key = state.drawer.key;
      if (key && state.drawerCache[key]) {
        delete state.drawerCache[key].tasks;
        delete state.drawerCache[key].chapterExams;
        delete state.drawerCache[key].overview;
        delete state.drawerCache[key].works;
      }
      if (state.drawer.tab === "tasks") await reloadDrawerTab("tasks", true);
      if (state.drawer.tab === "works") await reloadDrawerTab("works", true);
    }
  } catch (e) {
    $("#workMsg").textContent = `提交失败：${e.message}`;
    $("#workMsg").className = "msg bad";
  } finally {
    btn.disabled = false;
  }
}

// ------------------------------------------------------------------ jobs

function targetAccounts(batch) {
  const current = accountById(state.accountId);
  const ids = [];
  if (current) ids.push(current.id);
  if (batch) {
    for (const a of state.accounts) {
      if (a.loggedIn && !ids.includes(a.id)) ids.push(a.id);
    }
  }
  return ids;
}

async function startJob({ jobIds = [], chapterId = 0, batch = false, readMinutes = 0, mode = "watch" } = {}) {
  const c = state.course;
  if (!c || state.starting) return;
  if (readMinutes > 0) {
    const ok = confirm(`将在${accountLabel(state.accountId)}后台补阅读时长 ${readMinutes} 分钟。\n\n超星阅读累计次日更新，期间请保持服务运行。继续？`);
    if (!ok) return;
  }
  const ids = targetAccounts(batch);
  if (!ids.length) {
    alert("没有可用的账号，请先登录。");
    return;
  }
  if (batch && ids.length > 1) {
    const ok = confirm(`将在 ${ids.length} 个账号上同时开始：\n${accountLabel(state.accountId)} 的《${c.courseName || c.name}》\n\n每个账号同时只刷 1 个任务点，同账号的多门课程会排队依次执行。继续？`);
    if (!ok) return;
  }
  state.starting = true;
  try {
    const interval = 60;
    const body = {
      courseId: c.courseId,
      clazzId: c.clazzId,
      cpi: c.cpi,
      courseName: c.courseName || c.name || "",
      interval,
      chapterId,
      jobIds,
      autoResolve: batch,
      readMinutes,
      mode,
    };
    const results = await Promise.allSettled(ids.map((id) =>
      api(acctPath(id, "/jobs"), { method: "POST", body: JSON.stringify(body) })));
    const failed = results
      .map((r, i) => r.status === "rejected" ? `${accountLabel(ids[i])}：${r.reason.message}` : "")
      .filter(Boolean);
    if (failed.length) alert("部分账号启动失败：\n" + failed.join("\n"));
    await refreshAccounts();
    await poll(true);
    scrollJobs();
  } finally {
    state.starting = false;
  }
}

function scrollJobs() {
  const el = $("#jobsSection");
  el.scrollIntoView({ behavior: "smooth", block: "start" });
}

async function poll(initial = false) {
  if (state.pollTimer) {
    clearTimeout(state.pollTimer);
    state.pollTimer = null;
  }
  // Do not burn CPU/network while the tab is in the background.
  if (document.hidden) {
    state.pollTimer = setTimeout(() => poll(false), 15000);
    return;
  }
  let accData;
  let jobData;
  try {
    [accData, jobData] = await Promise.all([api("/api/accounts"), api("/api/jobs")]);
  } catch (_) {
    state.pollTimer = setTimeout(() => poll(false), 3000);
    return;
  }
  state.accounts = accData.items || [];
  state.summary = accData.summary || {};
  state.jobs = jobData.items || [];

  // Rebuilding the account grid/select on every poll resets the open dropdown
  // and re-creates avatars; only do it when the payload actually changed.
  const accKey = JSON.stringify(state.accounts);
  if (accKey !== state.accountsKey) {
    state.accountsKey = accKey;
    renderOverview();
    renderAccounts();
  }
  const idsKey = state.accounts.map((a) => a.id).join("|");
  if (idsKey !== state.accountIdsKey) {
    state.accountIdsKey = idsKey;
    renderJobFilter();
  }
  renderJobs();

  const running = state.jobs.some((j) => j.running || j.queued);
  if (!running && state.lastRunning && state.course && state.drawer.tab === "tasks") {
    reloadDrawerTab("tasks", true);
  }
  state.lastRunning = running;
  const delay = running || initial ? 1500 : 6000;
  state.pollTimer = setTimeout(() => poll(false), delay);
}

function renderJobFilter() {
  const sel = $("#jobFilter");
  const cur = state.jobFilter;
  sel.innerHTML = `<option value="">全部账号</option>` + state.accounts.map((a) =>
    `<option value="${esc(a.id)}">${esc(a.name || a.phone)}</option>`).join("");
  if (cur && state.accounts.some((a) => a.id === cur)) {
    sel.value = cur;
  } else {
    state.jobFilter = "";
    sel.value = "";
  }
}

function jobCardHTML(j) {
  const badge = j.running
    ? '<span class="badge running">进行中</span>'
    : j.queued
      ? '<span class="badge pending">排队中</span>'
      : j.error
        ? '<span class="badge failed">已停止</span>'
        : '<span class="badge done">已结束</span>';
  const eta = j.running && Number(j.remaining) > 0
    ? `预计还需 ${fmtDuration(j.remaining)}${j.etaAt ? ` · ${fmtClock(j.etaAt)} 完成` : ""}`
    : j.queued
      ? (j.etaAt ? `排队中 · 预计 ${fmtClock(j.etaAt)} 完成` : "排队中")
      : "";
  const meta = `${fmtTime(j.created)} · ${j.done}/${j.total} 个任务点`;
  const stop = (j.running || j.queued)
    ? `<button class="tiny danger" data-stop="${esc(j.id)}">停止</button>`
    : "";
  const forceStart = j.queued
    ? `<button class="tiny primary" data-start="${esc(j.id)}" title="不等队列，立即与当前任务同时开始">立即开始</button>`
    : "";
  const forceActive = (j.running || j.queued) && j.paused
    ? `<button class="tiny primary" data-force-active="${esc(j.id)}" title="忽略夜间暂停，立即继续刷课">强行开始</button>`
    : "";
  const concurrency = Number(j.concurrency) || 1;
  const concurrencyPick = (j.running || j.queued)
    ? `<span class="concurrency-pick" title="该课程同时上报的任务点数，默认 1">并发
        <select class="tiny-select" data-concurrency="${esc(j.id)}">
          ${[1, 2, 4, 8, 16, 32, 64].map((n) =>
            `<option value="${n}"${n === concurrency ? " selected" : ""}>${n}</option>`).join("")}
        </select>
      </span>`
    : "";
  const videos = (j.videos || []).map((v) => {
    // Timeline coverage is based on accumulated watch time, while the job
    // resumes from the last playback position. Show both when they differ.
    const isDoc = v.type === "文档";
    const watched = Math.max(Number(v.playingTime) || 0, (Number(v.watchTime) || 0) / 1000);
    const pct = v.duration ? Math.min(100, Math.round((watched / v.duration) * 100)) : 0;
    const posPct = v.duration ? Math.min(100, Math.round((Number(v.playingTime) || 0) / v.duration * 100)) : 0;
    const progText = isDoc ? "提交中" : (posPct === pct ? `覆盖 ${pct}%` : `播放 ${posPct}% · 覆盖 ${pct}%`);
    const cls = v.status === "done" ? "done" : v.status === "failed" ? "failed" : v.status === "skipped" ? "skipped" : v.status === "running" ? "running" : "pending";
    return `<div class="job-video">
      <div class="t" title="${esc(v.name)}"><span class="pill">${esc(v.type || "视频")}</span> ${esc(v.name)}</div>
      <div class="s"><span class="badge ${cls}">${esc(STATUS_TEXT[v.status] || v.status)}</span>
        ${v.status === "running" ? `<div class="muted" style="font-size:11px">${progText}</div>` : ""}
      </div>
    </div>`;
  }).join("");
  const logs = (j.logs || []).slice(-120).map((l) =>
    `<div><span class="t">${esc(l.at)}</span>${esc(l.text)}</div>`).join("");
  return `<div class="job" data-job-id="${esc(j.id)}">
    <div class="job-head">
      <div><div class="title">${esc(j.title)}</div><div class="meta">${meta}${eta ? ` · <span class="eta">${esc(eta)}</span>` : ""}</div></div>
      <div class="row">${badge} ${concurrencyPick} ${forceActive} ${forceStart} ${stop}</div>
    </div>
    <div class="job-body">
      <div class="job-videos">${videos || '<div class="muted" style="padding:12px 14px">暂无任务点</div>'}</div>
      <div class="job-logs" id="logs-${esc(j.id)}">${logs || '<div class="muted">等待日志…</div>'}</div>
    </div>
  </div>`;
}

function renderJobs() {
  const hint = $("#jobHint");
  const running = state.jobs.filter((j) => j.running).length;
  const queued = state.jobs.filter((j) => j.queued).length;
  const base = running
    ? `${running} 个任务进行中${queued ? `，${queued} 个排队` : ""}`
    : queued ? `${queued} 个任务排队中` : "空闲";
  const hour = new Date().getHours();
  const paused = hour >= 23 || hour < 8;
  hint.textContent = base + (paused ? " · 23:00–08:00 暂停刷课（任务上可点“强行开始”）" : "");

  // Rebuilding the list would close an open concurrency dropdown, so wait
  // until the select loses focus (the change handler blurs it).
  const focused = document.activeElement;
  if (focused && focused.matches && focused.matches("[data-concurrency]")) {
    return;
  }

  const list = state.jobs.filter((j) =>
    !state.jobFilter || j.accountId === state.jobFilter);
  if (!list.length) {
    $("#jobList").innerHTML = `<div class="muted">暂无任务。</div>`;
    return;
  }

  // poll() re-renders this list periodically; remember scroll positions so the
  // refresh does not yank the panels around.
  const scrollState = {};
  document.querySelectorAll(".job").forEach((el) => {
    const id = el.dataset.jobId;
    if (!id) return;
    const videos = el.querySelector(".job-videos");
    const logs = el.querySelector(".job-logs");
    scrollState[id] = {
      videos: videos ? videos.scrollTop : 0,
      logs: logs ? logs.scrollTop : 0,
      hasLogs: !!logs,
      logsAtBottom: logs
        ? logs.scrollHeight - logs.scrollTop - logs.clientHeight <= 4
        : true,
    };
  });

  const groups = new Map();
  for (const j of list) {
    if (!groups.has(j.accountId)) groups.set(j.accountId, []);
    groups.get(j.accountId).push(j);
  }
  const accountOrder = [];
  for (const a of state.accounts) {
    if (groups.has(a.id)) accountOrder.push(a.id);
  }
  for (const id of groups.keys()) {
    if (!accountOrder.includes(id)) accountOrder.push(id);
  }

  $("#jobList").innerHTML = accountOrder.map((id) => {
    const jobs = groups.get(id).sort(jobOrder);
    const active = jobs.filter((j) => j.running || j.queued);
    const runningCount = active.filter((j) => j.running).length;
    const queuedCount = active.filter((j) => j.queued).length;
    const etas = active.map((j) => j.etaAt).filter(Boolean).sort();
    const etaAt = etas.length ? etas[etas.length - 1] : "";
    const stateText = runningCount
      ? `${runningCount} 个任务进行中${queuedCount ? `，${queuedCount} 个排队` : ""}`
      : queuedCount ? `${queuedCount} 个任务排队中` : "暂无进行中的任务";
    const summary = `${stateText}${etaAt ? ` · 预计 ${fmtClock(etaAt)} 完成` : ""}`;
    return `<section class="job-group">
      <div class="job-group-head">
        <div class="who">${esc(accountLabel(id))}</div>
        <div class="muted">${esc(summary)}</div>
      </div>
      ${jobs.map((j) => jobCardHTML(j)).join("")}
    </section>`;
  }).join("");

  document.querySelectorAll("[data-stop]").forEach((el) => {
    el.onclick = async () => {
      el.disabled = true;
      try { await api(`/api/jobs/${encodeURIComponent(el.dataset.stop)}/stop`, { method: "POST" }); } catch (_) {}
      await poll(true);
    };
  });
  document.querySelectorAll("[data-start]").forEach((el) => {
    el.onclick = async () => {
      el.disabled = true;
      try {
        await api(`/api/jobs/${encodeURIComponent(el.dataset.start)}/start`, { method: "POST" });
      } catch (e) {
        alert(`立即开始失败：${e.message}`);
      }
      await poll(true);
    };
  });
  document.querySelectorAll("[data-force-active]").forEach((el) => {
    el.onclick = async () => {
      el.disabled = true;
      try {
        await api(`/api/jobs/${encodeURIComponent(el.dataset.forceActive)}/force-active`, { method: "POST" });
      } catch (e) {
        alert(`强行开始失败：${e.message}`);
      }
      await poll(true);
    };
  });
  document.querySelectorAll("[data-concurrency]").forEach((el) => {
    el.onchange = async () => {
      const n = Number(el.value) || 1;
      try {
        await api(`/api/jobs/${encodeURIComponent(el.dataset.concurrency)}/concurrency`, {
          method: "POST",
          body: JSON.stringify({ concurrency: n }),
        });
      } catch (e) {
        alert(`设置并发失败：${e.message}`);
      }
      el.blur();
      await poll(true);
    };
  });
  document.querySelectorAll(".job").forEach((el) => {
    const st = scrollState[el.dataset.jobId];
    const videos = el.querySelector(".job-videos");
    const logs = el.querySelector(".job-logs");
    if (!st) return;
    if (videos) videos.scrollTop = st.videos;
    if (logs) {
      const follow = !st.hasLogs || st.logsAtBottom;
      logs.scrollTop = follow ? logs.scrollHeight : st.logs;
    }
  });
}

// ---------------------------------------------------------------- events

function bindEvents() {
  $("#addAccountForm").addEventListener("submit", addAccount);
  $("#smsAccountForm").addEventListener("submit", addSMSAccount);
  $("#smsAdd").addEventListener("toggle", (ev) => {
    if (ev.target.open && !$("#smsPhone").value) {
      $("#smsPhone").value = $("#newPhone").value.trim();
    }
  });
  $("#cookieAccountForm").addEventListener("submit", addCookieAccount);
  $("#cookieClose").onclick = closeCookieDialog;
  $("#cookieSave").onclick = saveCookie;
  $("#cookieDialog").addEventListener("cancel", () => { state.cookieAccount = null; });
  $("#cookieDialog").addEventListener("click", (ev) => {
    if (ev.target === $("#cookieDialog")) closeCookieDialog();
  });
  $("#captchaClose").onclick = closeCaptchaDialog;
  $("#captchaSolve").onclick = solveCaptcha;
  $("#captchaAutoAll").onclick = autoSolveAll;
  $("#captchaDialog").addEventListener("cancel", () => { state.captchaAccount = null; });
  $("#captchaDialog").addEventListener("click", (ev) => {
    if (ev.target === $("#captchaDialog")) closeCaptchaDialog();
  });
  $("#loginAllBtn").onclick = loginAll;
  $("#refreshAccounts").onclick = () => refreshAccounts();
  $("#refreshCourses").onclick = () => loadCourses(true);
  $("#showEnded").onchange = () => loadCourses(true);
  $("#backAccounts").onclick = () => {
    $("#coursesSection").classList.add("hidden");
    closeDrawer();
    state.accountId = null;
    state.course = null;
    state.chapters = [];
    renderAccounts();
  };
  $("#drawerClose").onclick = closeDrawer;
  $("#drawerMask").onclick = closeDrawer;
  $("#drawerRefresh").onclick = () => {
    if (!state.drawer.key) return;
    state.drawerCache[state.drawer.key] = {};
    reloadDrawerTab(state.drawer.tab || "overview");
  };
  $("#drawerTabs").addEventListener("click", (ev) => {
    const btn = ev.target.closest("button[data-dtab]");
    if (btn) showDrawerTab(btn.dataset.dtab);
  });
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape") closeDrawer();
  });
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden && state.pollTimer) {
      clearTimeout(state.pollTimer);
      poll(false);
    }
  });
  $("#workClose").onclick = closeWork;
  $("#workSubmit").onclick = submitWork;
  $("#workDialog").addEventListener("cancel", () => { state.work = null; });
  $("#workDialog").addEventListener("click", (ev) => {
    if (ev.target === $("#workDialog")) closeWork();
  });
  $("#jobFilter").onchange = () => {
    state.jobFilter = $("#jobFilter").value;
    renderJobs();
  };
}

boot();
