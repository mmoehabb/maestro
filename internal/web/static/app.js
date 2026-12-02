"use strict";

const state = {
  authRequired: false,
  authed: false,
  projects: [],
  project: null,     // projectDetailView
  tasks: [],
  task: null,        // store.Task
  output: null,      // last outputView
  lastRevision: -1,
  timers: { tasks: 0, output: 0 },
  agents: [],
  defaultAgent: "",
  sending: false,
};

const $ = (id) => document.getElementById(id);

function el(tag, attrs, ...children) {
  const node = document.createElement(tag);
  if (attrs) {
    for (const [k, v] of Object.entries(attrs)) {
      if (k === "class") node.className = v;
      else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
      else if (v !== null && v !== undefined) node.setAttribute(k, v);
    }
  }
  for (const child of children) {
    if (child === null || child === undefined) continue;
    node.append(child);
  }
  return node;
}

function toast(message, kind) {
  const node = el("div", { class: "toast" + (kind ? " " + kind : "") }, message);
  $("toasts").append(node);
  setTimeout(() => node.remove(), 4200);
}

async function api(path, options) {
  const res = await fetch(path, Object.assign({ headers: { "Content-Type": "application/json" } }, options));
  if (res.status === 401 && state.authRequired) {
    showLogin();
    throw new Error("sign in required");
  }
  let body = null;
  const text = await res.text();
  if (text) {
    try { body = JSON.parse(text); } catch { body = null; }
  }
  if (!res.ok) {
    throw new Error((body && body.error) || ("request failed (" + res.status + ")"));
  }
  return body;
}

function post(path, payload) {
  return api(path, { method: "POST", body: payload === undefined ? "{}" : JSON.stringify(payload) });
}

// ---------- views ----------

function show(id) {
  for (const view of ["loginView", "projectsView", "projectView"]) {
    $(view).classList.toggle("hidden", view !== id);
  }
  closeDrawer();
}

function showLogin() {
  state.authed = false;
  $("logoutBtn").classList.add("hidden");
  show("loginView");
  setTimeout(() => $("password").focus(), 50);
}

function showProjects() {
  state.project = null;
  state.task = null;
  $("crumb").textContent = "Maestro";
  $("logoutBtn").classList.toggle("hidden", !state.authed);
  show(state.projects.length ? "projectView" : "projectsView");
  if (state.projects.length) renderProjects();
}

// ---------- projects ----------

function renderProjects() {
  const list = $("projectList");
  list.textContent = "";
  for (const project of state.projects) {
    const active = state.project && state.project.id === project.id;
    const item = el("li", {
      class: active ? "active" : "",
      onclick: () => { closeDrawer(); selectProject(project.id); },
      role: "button", tabindex: "0",
    },
      el("span", { class: "dot" + (project.open ? " on" : "") }),
      el("span", { class: "name" }, project.root),
    );
    list.append(item);
  }
}

async function loadProjects() {
  state.projects = await api("/api/projects");
  renderProjects();
}

async function selectProject(id) {
  try {
    state.project = await api("/api/projects/" + id);
  } catch (err) {
    toast(err.message, "bad");
    return;
  }
  state.task = null;
  state.output = null;
  $("crumb").textContent = baseName(state.project.root);
  $("projectTitle").textContent = baseName(state.project.root);
  const notice = $("projectNotice");
  if (state.project.notice) {
    notice.textContent = state.project.notice;
    notice.classList.remove("hidden");
  } else {
    notice.classList.add("hidden");
  }
  state.agents = state.project.agents || [];
  state.defaultAgent = state.project.default_agent || "";
  show("projectView");
  renderProjects();
  renderNewSessionForm();
  await loadTasks();
  openDetail(null);
  scheduleTaskPolling();
}

function baseName(path) {
  const parts = path.split("/");
  return parts[parts.length - 1] || path;
}

function renderNewSessionForm() {
  const select = $("sessionAgent");
  select.textContent = "";
  const names = state.agents.length ? state.agents : ["default"];
  for (const name of names) {
    select.append(el("option", { value: name }, name));
  }
  if (state.defaultAgent && names.includes(state.defaultAgent)) {
    select.value = state.defaultAgent;
  }
}

// ---------- drawer ----------

function closeDrawer() {
  $("sidebar").classList.remove("open");
  $("scrim").hidden = true;
  $("menuBtn").setAttribute("aria-expanded", "false");
}

function toggleDrawer() {
  const open = !$("sidebar").classList.contains("open");
  $("sidebar").classList.toggle("open", open);
  $("scrim").hidden = !open;
  $("menuBtn").setAttribute("aria-expanded", String(open));
}

// ---------- tasks ----------

function lifecycleBadge(task) {
  const map = {
    new: "accent", active: "accent", pushed: "warn", pr_open: "accent",
    merged: "ok", closed: "bad", archived: "", "": "",
  };
  const label = task.lifecycle || "new";
  const cls = map[label] !== undefined ? map[label] : "";
  return el("span", { class: "badge " + cls }, label.replace("_", " "));
}

function prBadges(task) {
  const badges = [];
  if (task.pr_number) {
    badges.push(el("a", {
      class: "badge accent", href: task.pr_url, target: "_blank", rel: "noreferrer",
    }, "PR #" + task.pr_number));
    if (task.pr_state) badges.push(el("span", { class: "badge " + (task.pr_state === "open" ? "accent" : task.pr_state === "merged" ? "ok" : "bad") }, task.pr_state));
  }
  if (task.ci_state) badges.push(el("span", { class: "badge " + (task.ci_state === "success" ? "ok" : task.ci_state === "failure" ? "bad" : "") }, "CI " + task.ci_state));
  if (task.review_state) badges.push(el("span", { class: "badge" }, "review " + task.review_state));
  return badges;
}

function renderTasks() {
  const list = $("taskList");
  list.textContent = "";
  if (!state.tasks.length) {
    list.append(el("li", { class: "muted", style: "cursor:default" }, "No sessions yet. Create one to start."));
  }
  for (const task of state.tasks) {
    const badges = el("span", { class: "badges", style: "margin:0" }, lifecycleBadge(task), ...prBadges(task));
    const item = el("li", {
      class: state.task && state.task.id === task.id ? "active" : "",
      onclick: () => openDetail(task),
      role: "button", tabindex: "0",
    },
      el("span", { class: "name" }, task.title),
      badges,
    );
    list.append(item);
  }
}

async function loadTasks() {
  if (!state.project) return;
  try {
    state.tasks = await api("/api/projects/" + state.project.id + "/tasks");
  } catch (err) {
    toast(err.message, "bad");
    return;
  }
  renderTasks();
  if (state.task) {
    const fresh = state.tasks.find((t) => t.id === state.task.id);
    if (fresh) {
      state.task = fresh;
      renderDetailHead();
    } else {
      openDetail(null);
    }
  }
}

function scheduleTaskPolling() {
  clearInterval(state.timers.tasks);
  state.timers.tasks = setInterval(() => {
    if (document.hidden || !state.project) return;
    loadTasks();
  }, 2000);
}

// ---------- task detail ----------

async function openDetail(task) {
  state.task = task;
  state.output = null;
  state.lastRevision = -1;
  const detail = $("taskDetailPane");
  detail.classList.toggle("hidden", !task);
  renderTasks();
  if (!task) return;
  renderDetailHead();
  renderActions();
  $("historyView").textContent = "";
  try {
    const lines = await api("/api/projects/" + state.project.id + "/tasks/" + task.id + "/scrollback");
    state.scrollback = lines && lines.lines ? lines.lines : [];
  } catch {
    state.scrollback = [];
  }
  await pollOutput(true);
  scheduleOutputPolling();
  requestAnimationFrame(resizeTerminal);
}

function renderDetailHead() {
  const task = state.task;
  if (!task) return;
  $("taskTitle").textContent = task.title;
  const badges = $("taskBadges");
  badges.textContent = "";
  badges.append(lifecycleBadge(task), el("span", { class: "badge" }, task.agent), ...prBadges(task));
  if (state.output && state.output.attached && state.output.state) {
    const kind = state.output.state === "done" ? "ok" : state.output.state === "needs_input" ? "warn" : "accent";
    badges.append(el("span", { class: "badge " + kind }, state.output.state.replace("_", " ")));
  }
  const warning = $("taskWarning");
  if (state.output && state.output.error) {
    warning.textContent = state.output.error;
    warning.classList.remove("hidden");
  } else {
    warning.classList.add("hidden");
  }
}

function renderActions() {
  const task = state.task;
  const actions = $("taskActions");
  actions.textContent = "";
  if (!task) return;
  const canWork = task.lifecycle !== "archived" && task.lifecycle !== "merged" && task.lifecycle !== "closed";
  const button = (label, action, extra, confirmMsg) => el("button", {
    type: "button",
    onclick: async () => {
      if (confirmMsg && !window.confirm(confirmMsg)) return;
      try {
        const updated = await post("/api/projects/" + state.project.id + "/tasks/" + task.id + "/workflow", Object.assign({ action }, extra || {}));
        if (updated && updated.id) state.task = updated;
        toast(label + " complete", "ok");
        await loadTasks();
        renderDetailHead();
        renderActions();
      } catch (err) {
        toast(label + " failed: " + err.message, "bad");
      }
    },
  }, label);
  if (canWork) actions.append(button("Push", "push"));
  if (canWork) actions.append(button("Create PR", "pr"));
  if (task.pr_state === "open") {
    actions.append(button("Merge PR", "merge", { expected_head: task.pr_head_sha || "" },
      "Merge PR #" + task.pr_number + " into " + (task.pr_base || task.base_branch) + "?"));
  }
  if (task.lifecycle !== "archived") {
    actions.append(button("Archive", "archive", { stop_agent: true },
      "Archive '" + task.title + "'? The agent is stopped and its history is saved."));
  } else {
    actions.append(button("Reopen", "reopen"));
  }
}

function scheduleOutputPolling() {
  clearInterval(state.timers.output);
  state.timers.output = setInterval(() => {
    if (document.hidden || !state.task) return;
    pollOutput(false);
  }, 800);
}

async function pollOutput(force) {
  const task = state.task;
  if (!task || !state.project) return;
  let out;
  try {
    out = await api("/api/projects/" + state.project.id + "/tasks/" + task.id + "/output");
  } catch (err) {
    out = { attached: false, error: err.message };
  }
  if (state.task !== task) return;
  state.output = out;
  if (out.revision !== state.lastRevision || force) {
    state.lastRevision = out.revision;
    renderTerminal(out);
  }
  renderDetailHead();
}


// ---------- terminal rendering ----------

const ANSI_RE = /\x1b\[([0-9;]*)m/g;

// ansiToNodes converts SGR color sequences into styled spans; everything else
// is plain text. All text is inserted via textContent, so it stays inert.
function ansiToNodes(text) {
  const frag = document.createDocumentFragment();
  let span = document.createElement("span");
  const classes = new Set();
  const flush = () => {
    if (span.textContent) {
      span.className = [...classes].join(" ");
      frag.append(span);
    }
    span = document.createElement("span");
  };
  let last = 0;
  text.replace(ANSI_RE, (match, codes, offset) => {
    span.append(document.createTextNode(text.slice(last, offset)));
    last = offset + match.length;
    const parts = codes === "" ? ["0"] : codes.split(";");
    for (const code of parts) {
      const n = parseInt(code, 10) || 0;
      if (n === 0) classes.clear();
      else if (n === 1) classes.add("b");
      else if (n === 4) classes.add("u");
      else if ((n >= 30 && n <= 37) || (n >= 90 && n <= 97)) classes.add("fg-" + n);
      else if (n === 39) {
        for (let i = 30; i <= 37; i++) classes.delete("fg-" + i);
        for (let i = 90; i <= 97; i++) classes.delete("fg-" + i);
      }
      // background and other sequences are ignored
    }
    flush();
    return match;
  });
  span.append(document.createTextNode(text.slice(last)));
  flush();
  return frag;
}

function renderTerminal(out) {
  const pre = $("terminal");
  const atBottom = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 40;
  pre.textContent = "";
  if (!out.attached) {
    pre.append(el("span", { class: "muted" }, out.error || "agent is not running"));
    return;
  }
  if (state.scrollback && state.scrollback.length) {
    for (const line of state.scrollback) {
      pre.append(ansiToNodes(line), document.createTextNode("\n"));
    }
    pre.append(ansiToNodes("[2m~ current screen ~[0m"), document.createTextNode("\n"));
  }
  pre.append(ansiToNodes(out.screen || ""));
  if (out.cursor) {
    // A block cursor marker keeps the prompt feel without a full emulator.
    pre.append(document.createTextNode("\u2588"));
  }
  if (atBottom) pre.scrollTop = pre.scrollHeight;
}

// ---------- resize ----------

function charMetrics() {
  const probe = el("span", {
    style: "position:absolute;visibility:hidden;white-space:pre;font:12.5px/1.35 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;",
  }, "0".repeat(40));
  document.body.append(probe);
  const width = probe.getBoundingClientRect().width / 40 || 7.5;
  probe.remove();
  return width;
}

let resizeTimer = 0;
function resizeTerminal() {
  const pre = $("terminal");
  const detail = $("taskDetailPane");
  if (!state.task || detail.classList.contains("hidden")) return;
  const charW = charMetrics();
  const lineH = 12.5 * 1.35;
  const cols = Math.max(20, Math.floor(pre.clientWidth / charW) - 1);
  const rows = Math.max(8, Math.floor(pre.clientHeight / lineH) - 1);
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(() => {
    post("/api/projects/" + state.project.id + "/tasks/" + state.task.id + "/resize", { cols, rows })
      .catch(() => {});
  }, 250);
}

window.addEventListener("resize", resizeTerminal);


// ---------- composer ----------

async function sendInput(text, submit) {
  if (!state.task || state.sending) return;
  state.sending = true;
  try {
    await post("/api/projects/" + state.project.id + "/tasks/" + state.task.id + "/input", { text, submit });
  } catch (err) {
    toast(err.message, "bad");
  } finally {
    state.sending = false;
  }
}

// ---------- history ----------

async function loadHistory() {
  if (!state.task || !state.project) return;
  const view = $("historyView");
  view.textContent = "Loading history…";
  let history;
  try {
    history = await api("/api/projects/" + state.project.id + "/tasks/" + state.task.id + "/history");
  } catch (err) {
    view.textContent = "";
    toast(err.message, "bad");
    return;
  }
  view.textContent = "";
  for (const event of history.events || []) {
    view.append(el("div", { class: "event" }, new Date(event.ts).toLocaleString() + " · " + event.kind));
  }
  const turnsBySession = new Map();
  for (const turn of history.turns || []) {
    if (!turnsBySession.has(turn.session_id)) turnsBySession.set(turn.session_id, []);
    turnsBySession.get(turn.session_id).push(turn);
  }
  for (const session of history.sessions || []) {
    view.append(el("div", { class: "session-head" },
      session.agent + " · session " + session.id + " · " + new Date(session.started_at).toLocaleString()));
    for (const turn of turnsBySession.get(session.id) || []) {
      view.append(el("div", { class: "turn " + (turn.role === "user" ? "user" : "") },
        el("div", { class: "role" }, turn.role),
        el("pre", null, turn.content)));
    }
  }
  for (const handoff of history.handoffs || []) {
    view.append(el("div", { class: "event" }, "Handoff to " + handoff.agent + (handoff.delivered_at ? " (delivered)" : " (pending)")));
  }
  if (!view.childNodes.length) view.append(el("div", { class: "muted" }, "No history yet."));
}

// ---------- boot ----------

async function boot() {
  let session;
  try {
    session = await api("/api/session");
  } catch {
    showLogin();
    return;
  }
  state.authRequired = !!session.auth_required;
  state.authed = !!session.authenticated;
  if (state.authRequired && !state.authed) {
    showLogin();
    return;
  }
  await loadProjects();
  if (!state.projects.length) {
    show("projectsView");
  } else {
    await selectProject(state.projects[0].id);
  }
}

$("loginForm").addEventListener("submit", async (event) => {
  event.preventDefault();
  const error = $("loginError");
  error.classList.add("hidden");
  try {
    await post("/api/login", { password: $("password").value });
    state.authed = true;
    $("password").value = "";
    await boot();
  } catch (err) {
    error.textContent = err.message;
    error.classList.remove("hidden");
  }
});

$("logoutBtn").addEventListener("click", async () => {
  try { await post("/api/logout"); } catch { /* ignore */ }
  showLogin();
});

$("menuBtn").addEventListener("click", toggleDrawer);
$("scrim").addEventListener("click", closeDrawer);

$("addProjectBtn").addEventListener("click", () => {
  const form = $("addProjectForm");
  form.classList.toggle("hidden");
  if (!form.classList.contains("hidden")) $("projectPath").focus();
});

$("addProjectForm").addEventListener("submit", async (event) => {
  event.preventDefault();
  const path = $("projectPath").value.trim();
  if (!path) return;
  try {
    const project = await post("/api/projects", { path });
    $("projectPath").value = "";
    $("addProjectForm").classList.add("hidden");
    await loadProjects();
    await selectProject(project.id);
  } catch (err) {
    toast(err.message, "bad");
  }
});

$("newSessionBtn").addEventListener("click", () => {
  $("newSessionForm").classList.toggle("hidden");
  if (!$("newSessionForm").classList.contains("hidden")) $("sessionTitle").focus();
});

$("cancelSessionBtn").addEventListener("click", () => $("newSessionForm").classList.add("hidden"));

$("newSessionForm").addEventListener("submit", async (event) => {
  event.preventDefault();
  const button = event.target.querySelector("button.primary");
  button.disabled = true;
  try {
    const result = await post("/api/projects/" + state.project.id + "/tasks", {
      title: $("sessionTitle").value,
      agent: $("sessionAgent").value,
      base: $("sessionBase").value,
      prompt: $("sessionPrompt").value,
    });
    $("newSessionForm").classList.add("hidden");
    $("sessionTitle").value = "";
    $("sessionPrompt").value = "";
    $("sessionBase").value = "";
    if (result && result.warning) toast(result.warning, "bad");
    await loadTasks();
    await openDetail(result);
  } catch (err) {
    toast(err.message, "bad");
  } finally {
    button.disabled = false;
  }
});

$("backBtn").addEventListener("click", () => openDetail(null));
$("historyBtn").addEventListener("click", loadHistory);

$("composer").addEventListener("submit", (event) => {
  event.preventDefault();
  const input = $("composerInput");
  const text = input.value;
  if (!text.trim()) return;
  input.value = "";
  input.style.height = "auto";
  sendInput(text, true);
});

$("composerInput").addEventListener("keydown", (event) => {
  if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
    event.preventDefault();
    $("composer").requestSubmit();
  }
});

$("composerInput").addEventListener("input", (event) => {
  const input = event.target;
  input.style.height = "auto";
  input.style.height = Math.min(input.scrollHeight, window.innerHeight * 0.4) + "px";
});

boot();

