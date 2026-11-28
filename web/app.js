const $ = (sel) => document.querySelector(sel);
const state = {
  status: null,
  courses: [],
  course: null,
  chapters: [],
  jobs: [],
  pollTimer: null,
  lastRunning: false,
};

const STATUS_TEXT = {
  pending: "待处理",
  running: "观看中",
  done: "已完成",
  skipped: "已跳过",
  failed: "失败",
  stopped: "已停止",
};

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

function img(url) {
  if (!url) return "";
  return "/api/img?u=" + encodeURIComponent(url);
}

// ---------------------------------------------------------------- boot

async function boot() {
  try {
    state.status = await api("/api/status");
  } catch (e) {
    state.status = { loggedIn: false, error: e.message };
  }
  renderStatus();
  if (state.status.loggedIn) {
    await loadCourses();
    await pollJobs(true);
  }
}

function renderStatus() {
  const st = state.status || {};
  const loginCard = $("#loginCard");
  const courses = $("#coursesSection");
  const userBox = $("#userBox");

  if (!st.loggedIn) {
    loginCard.classList.remove("hidden");
    courses.classList.add("hidden");
    $("#detailSection").classList.add("hidden");
    $("#phone").value = st.phone || "";
    if (st.error && st.hasCredentials) {
      $("#loginMsg").textContent = st.error;
      $("#loginMsg").className = "msg bad";
    }
    userBox.innerHTML = "";
    return;
  }
  loginCard.classList.add("hidden");
  courses.classList.remove("hidden");
  const me = st.me || {};
  userBox.innerHTML =
    `<img src="${esc(img(me.avatar))}" alt="" onerror="this.style.display='none'"/>` +
    `<div><b>${esc(me.name || "已登录")}</b><div class="muted" style="font-size:12px">${esc(me.school || "")}</div></div>` +
    `<button class="ghost small" id="logoutBtn">退出</button>`;
  const btn = $("#logoutBtn");
  if (btn) btn.onclick = logout;
}

async function logout() {
  await api("/api/logout", { method: "POST" });
  state.status = { loggedIn: false, hasCredentials: false };
  state.course = null;
  state.chapters = [];
  renderStatus();
  $("#detailSection").classList.add("hidden");
}

// -------------------------------------------------------------- courses

async function loadCourses() {
  const grid = $("#courseGrid");
  grid.innerHTML = `<div class="muted">正在加载课程…</div>`;
  try {
    const all = $("#showEnded").checked ? "1" : "0";
    const data = await api("/api/courses?all=" + all);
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
    return `<div class="course-card" data-idx="${idx}">
      ${cover}
      <div class="body">
        <div class="name">${name}</div>
        <div class="teacher">${teacher}</div>
        <div class="foot">
          ${ended ? '<span class="pill warn">已结束</span>' : '<span class="pill good">进行中</span>'}
          <button class="tiny" data-open="${idx}">查看视频</button>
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

// -------------------------------------------------------------- detail

async function openCourse(course) {
  state.course = course;
  $("#detailTitle").textContent = course.courseName || course.name || "课程";
  $("#detailSub").textContent = `${course.name || ""} ${course.teacher ? "· " + course.teacher : ""}`;
  $("#detailSection").classList.remove("hidden");
  $("#watchAll").disabled = course.state !== 0;
  $("#detailSection").scrollIntoView({ behavior: "smooth", block: "start" });
  await refreshDetail();
}

async function refreshDetail() {
  const c = state.course;
  if (!c) return;
  const box = $("#chapterList");
  box.innerHTML = `<div class="muted">正在读取任务点…</div>`;
  $("#detailSummary").innerHTML = "";
  try {
    const data = await api(`/api/courses/${c.courseId}/${c.clazzId}/videos?cpi=${c.cpi}`);
    state.chapters = data.chapters || [];
    renderDetail(data.summary || {});
  } catch (e) {
    box.innerHTML = `<div class="msg bad">读取失败：${esc(e.message)}</div>`;
  }
}

function renderDetail(summary) {
  const ended = state.course && state.course.state !== 0;
  const finished = summary.finished || 0;
  const total = summary.total || 0;
  const pct = total ? Math.round((finished / total) * 100) : 0;
  $("#detailSummary").innerHTML = `
    <div class="box"><b>${finished}/${total}</b><span>视频任务点</span></div>
    <div class="box"><b>${pct}%</b><span>完成率</span></div>
    <div class="box"><b>${state.chapters.length}</b><span>含视频章节</span></div>
    <div class="box"><b>${esc(state.course.state === 0 ? "进行中" : "已结束")}</b><span>课程状态</span></div>`;

  const list = $("#chapterList");
  const endedNotice = ended
    ? `<div class="msg">该课程已结束，超星通常会拒绝继续学习；下面的按钮已禁用。</div>`
    : "";
  if (!state.chapters.length) {
    list.innerHTML = `<div class="muted">这个课程还没有视频任务点，或需要先登录/刷新。</div>`;
    return;
  }
  list.innerHTML = endedNotice + state.chapters.map((ch) => {
    const videos = (ch.videos || []).map((v) => {
      const prog = Math.max(0, Math.min(100, Number(v.progress) || 0));
      const badge = v.finished
        ? '<span class="badge done">已完成</span>'
        : '<span class="badge pending">未完成</span>';
      const watch = v.watchTimeText ? `已观看 ${esc(v.watchTimeText)}` : "未观看";
      const action = v.finished
        ? `<button class="tiny ghost" disabled>已完成</button>`
        : ended
          ? `<button class="tiny ghost" disabled>课程已结束</button>`
          : `<button class="tiny primary" data-watch-one="${esc(v.jobId)}" data-chapter="${ch.id}">刷这个</button>`;
      return `<div class="video">
        <div class="vname">
          <div class="t" title="${esc(v.name)}">${esc(v.name)}</div>
          <div class="m">${esc(v.intro || "")} · ${watch}</div>
        </div>
        <div class="barline">
          <div class="bar ${v.finished ? "good" : ""}"><i style="width:${prog}%"></i></div>
          <span>覆盖 ${prog.toFixed(1)}%</span>
        </div>
        <div class="actions">${badge} ${action}</div>
      </div>`;
    }).join("");
    const allDone = ch.finished >= ch.total;
    return `<div class="chapter">
      <div class="chapter-head">
        <div>
          <div class="title">${esc(ch.combineName || ch.name)}</div>
          <div class="sub">${ch.finished}/${ch.total} 个视频已完成</div>
        </div>
        <div class="row">
          <button class="tiny ghost" data-watch-chapter="${ch.id}" ${allDone || ended ? "disabled" : ""}>刷本章视频</button>
        </div>
      </div>
      ${videos}
    </div>`;
  }).join("");

  list.querySelectorAll("[data-watch-one]").forEach((el) => {
    el.onclick = () => startJob({ jobIds: [el.dataset.watchOne], chapterId: 0 });
  });
  list.querySelectorAll("[data-watch-chapter]").forEach((el) => {
    el.onclick = () => startJob({ chapterId: Number(el.dataset.watchChapter), jobIds: [] });
  });
}

// ---------------------------------------------------------------- jobs

async function startJob(extra) {
  const c = state.course;
  if (!c) return;
  const interval = Number($("#interval").value) || 60;
  const concurrency = Number($("#concurrency").value) || 3;
  const body = {
    courseId: c.courseId,
    clazzId: c.clazzId,
    cpi: c.cpi,
    courseName: c.courseName || c.name || "",
    interval,
    concurrency,
    ...extra,
  };
  try {
    const snap = await api("/api/jobs", { method: "POST", body: JSON.stringify(body) });
    await pollJobs(true);
    scrollJobs();
    if (snap && snap.id) console.log("job started", snap.id);
  } catch (e) {
    alert("启动失败：" + e.message);
  }
}

function scrollJobs() {
  const el = $("#jobsSection");
  el.classList.remove("hidden");
  el.scrollIntoView({ behavior: "smooth", block: "start" });
}

async function pollJobs(initial = false) {
  if (state.pollTimer) {
    clearTimeout(state.pollTimer);
    state.pollTimer = null;
  }
  let data;
  try {
    data = await api("/api/jobs");
  } catch (_) {
    return;
  }
  state.jobs = data.items || [];
  renderJobs();
  const running = state.jobs.some((j) => j.running || j.queued);
  if (!running && state.lastRunning) {
    // a job just finished: refresh the current course's progress
    if (state.course) refreshDetail();
  }
  state.lastRunning = running;
  if (running || initial) {
    state.pollTimer = setTimeout(() => pollJobs(false), 1500);
  }
}

function renderJobs() {
  const section = $("#jobsSection");
  if (!state.jobs.length) {
    section.classList.add("hidden");
    return;
  }
  section.classList.remove("hidden");
  const running = state.jobs.filter((j) => j.running).length;
  const queued = state.jobs.filter((j) => j.queued).length;
  $("#jobHint").textContent = running
    ? `${running} 个任务进行中${queued ? `，${queued} 个排队` : ""}`
    : queued ? `${queued} 个任务排队中` : "空闲";

  // pollJobs re-renders this list every 1.5s; remember each panel's scroll
  // position so the periodic refresh does not yank it around.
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

  $("#jobList").innerHTML = state.jobs.map((j) => {
    const badge = j.running
      ? '<span class="badge running">进行中</span>'
      : j.queued
        ? '<span class="badge pending">排队中</span>'
        : j.error
          ? '<span class="badge failed">已停止</span>'
          : '<span class="badge done">已完成</span>';
    const meta = `${fmtTime(j.created)} · ${j.done}/${j.total} 个视频`;
    const stop = (j.running || j.queued)
      ? `<button class="tiny danger" data-stop="${esc(j.id)}">停止</button>`
      : "";
    const videos = (j.videos || []).map((v) => {
      // Show timeline coverage, not the resume point: watchTime accumulates
      // across sessions, so a video can already be 78% covered while this
      // job resumes playback at 51%. Show both when they differ.
      const watched = Math.max(Number(v.playingTime) || 0, (Number(v.watchTime) || 0) / 1000);
      const pct = v.duration ? Math.min(100, Math.round((watched / v.duration) * 100)) : 0;
      const posPct = v.duration ? Math.min(100, Math.round((Number(v.playingTime) || 0) / v.duration * 100)) : 0;
      const progText = posPct === pct ? `覆盖 ${pct}%` : `播放 ${posPct}% · 覆盖 ${pct}%`;
      const cls = v.status === "done" ? "done" : v.status === "failed" ? "failed" : v.status === "skipped" ? "skipped" : v.status === "running" ? "running" : "pending";
      return `<div class="job-video">
        <div class="t" title="${esc(v.name)}">${esc(v.name)}</div>
        <div class="s"><span class="badge ${cls}">${esc(STATUS_TEXT[v.status] || v.status)}</span>
          ${v.status === "running" ? `<div class="muted" style="font-size:11px">${progText}</div>` : ""}
        </div>
      </div>`;
    }).join("");
    const logs = (j.logs || []).slice(-120).map((l) =>
      `<div><span class="t">${esc(l.at)}</span>${esc(l.text)}</div>`).join("");
    return `<div class="job" data-job-id="${esc(j.id)}">
      <div class="job-head">
        <div><div class="title">${esc(j.title)}</div><div class="meta">${meta}</div></div>
        <div class="row">${badge} ${stop}</div>
      </div>
      <div class="job-body">
        <div class="job-videos">${videos || '<div class="muted" style="padding:12px 14px">暂无视频</div>'}</div>
        <div class="job-logs" id="logs-${esc(j.id)}">${logs || '<div class="muted">等待日志…</div>'}</div>
      </div>
    </div>`;
  }).join("");

  document.querySelectorAll("[data-stop]").forEach((el) => {
    el.onclick = async () => {
      el.disabled = true;
      try { await api(`/api/jobs/${el.dataset.stop}/stop`, { method: "POST" }); } catch (_) {}
      pollJobs(true);
    };
  });
  // Restore scroll positions. The log panel only follows new lines when the
  // user was already at the bottom, otherwise their scroll position is kept.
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

// --------------------------------------------------------------- events

$("#loginForm").addEventListener("submit", async (ev) => {
  ev.preventDefault();
  const msg = $("#loginMsg");
  msg.className = "msg";
  msg.textContent = "正在登录…";
  try {
    await api("/api/login", {
      method: "POST",
      body: JSON.stringify({ phone: $("#phone").value.trim(), password: $("#password").value }),
    });
    msg.className = "msg good";
    msg.textContent = "登录成功";
    state.status = await api("/api/status");
    renderStatus();
    await loadCourses();
    await pollJobs(true);
  } catch (e) {
    msg.className = "msg bad";
    msg.textContent = e.message;
  }
});

$("#refreshCourses").onclick = loadCourses;
$("#showEnded").onchange = loadCourses;
$("#backBtn").onclick = () => $("#detailSection").classList.add("hidden");
$("#refreshDetail").onclick = refreshDetail;
$("#watchAll").onclick = () => {
  const c = state.course;
  if (!c) return;
  const n = Number($("#concurrency").value) || 3;
  if (!confirm(`开始刷《${c.courseName || c.name}》所有未完成视频？\n\n并发 ${n} 个视频。\n注意：超星按真实观看时长累计，长视频会跑较久；并发越高越容易被风控。`)) return;
  startJob({ chapterId: 0, jobIds: [] });
};

boot();
