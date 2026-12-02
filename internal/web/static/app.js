"use strict";

const state = {
  authRequired: false,
  authed: false,
  projects: [],
  project: null,
  tasks: [],
  task: null,
  timers: { tasks: 0 },
  agents: [],
  defaultAgent: "",
};

// Live terminal session state for the open task.
const termState = {
  inst: null,
  fit: null,
  ws: null,
  observer: null,
  interactive: false,
  taskId: 0,
  notice: "",
  agentState: "",
  retry: 0,
  stopped: true,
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

function show(id) {
  for (const view of ["loginView", "projectsView", "projectView"]) {
    $(view).classList.toggle("hidden", view !== id);
  }
  closeDrawer();
}

function showLogin() {
  state.authed = false;
  $("logoutBtn").classList.add("hidden");
  destroyTerminal();
  show("loginView");
  setTimeout(() => $("password").focus(), 50);
}

function baseName(path) {
  const parts = path.split("/");
  return parts[parts.length - 1] || path;
}

function renderProjects() {
  const list = $("projectList");
  list.textContent = "";
  for (const project of state.projects) {
    const active = state.project && state.project.id === project.id;
    list.append(el("li", {
      class: active ? "active" : "",
      onclick: () => { closeDrawer(); selectProject(project.id); },
      role: "button", tabindex: "0",
    },
      el("span", { class: "dot" + (project.open ? " on" : "") }),
      el("span", { class: "name" }, project.root),
    ));
  }
}

async function loadProjects() {
  state.projects = await api("/api/projects");
  renderProjects();
}

async function selectProject(id) {
  destroyTerminal();
  try {
    state.project = await api("/api/projects/" + id);
  } catch (err) {
    toast(err.message, "bad");
    return;
  }
  state.task = null;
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

function renderNewSessionForm() {
  const select = $("sessionAgent");
  select.textContent = "";
  const names = state.agents.length ? state.agents : ["default"];
  for (const name of names) select.append(el("option", { value: name }, name));
  if (state.defaultAgent && names.includes(state.defaultAgent)) select.value = state.defaultAgent;
}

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
  const map = { new: "accent", active: "accent", pushed: "warn", pr_open: "accent", merged: "ok", closed: "bad", archived: "" };
  const label = task.lifecycle || "new";
  return el("span", { class: "badge " + (map[label] !== undefined ? map[label] : "") }, label.replace("_", " "));
}

function prBadges(task) {
  const badges = [];
  if (task.pr_number) {
    badges.push(el("a", { class: "badge accent", href: task.pr_url, target: "_blank", rel: "noreferrer" }, "PR #" + task.pr_number));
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
    list.append(el("li", { class: "muted", style: "cursor:default;justify-content:center" }, "No sessions yet."));
  }
  for (const task of state.tasks) {
    const badges = el("span", { class: "badges", style: "margin:0" }, lifecycleBadge(task), ...prBadges(task));
    list.append(el("li", {
      class: state.task && state.task.id === task.id ? "active" : "",
      onclick: () => openDetail(task),
      role: "button", tabindex: "0",
    },
      el("span", { class: "name" }, task.title),
      badges,
    ));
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
  }, 2500);
}

// ---------- task detail ----------

function openDetail(task) {
  state.task = task;
  const detail = $("taskDetailPane");
  detail.classList.toggle("hidden", !task);
  renderTasks();
  if (!task) {
    destroyTerminal();
    return;
  }
  renderDetailHead();
  renderActions();
  $("historyView").textContent = "";
  openTerminal(task);
  requestAnimationFrame(() => fitTerminal());
}

function setAgentState(agentState) {
  termState.agentState = agentState || "";
  paintAgentBadge();
}

function paintAgentBadge() {
  const badges = $("taskBadges");
  let badge = document.getElementById("agentStateBadge");
  if (!termState.agentState) {
    if (badge) badge.remove();
    return;
  }
  if (!badge) {
    badge = el("span", { id: "agentStateBadge" });
    badges.append(badge);
  }
  const kind = termState.agentState === "done" ? "ok" : termState.agentState === "needs_input" ? "warn" : "accent";
  badge.className = "badge " + kind;
  badge.textContent = termState.agentState.replace("_", " ");
}

function renderDetailHead() {
  const task = state.task;
  if (!task) return;
  $("taskTitle").textContent = task.title;
  const badges = $("taskBadges");
  badges.textContent = "";
  badges.append(lifecycleBadge(task), el("span", { class: "badge plain" }, task.agent), ...prBadges(task));
  paintAgentBadge();
  const warning = $("taskWarning");
  if (termState.notice) {
    warning.textContent = termState.notice;
    warning.classList.remove("hidden");
  } else {
    warning.classList.add("hidden");
  }
}

function showTaskNotice(notice) {
  termState.notice = notice || "";
  renderDetailHead();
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

// ---------- live terminal (xterm.js over WebSocket) ----------

function openTerminal(task) {
  destroyTerminal();
  const container = $("terminal");
  if (!window.Terminal || !window.FitAddon) {
    container.textContent = "Terminal assets failed to load.";
    return;
  }
  termState.taskId = task.id;
  termState.stopped = false;
  termState.interactive = false;
  termState.notice = "";
  termState.agentState = "";
  container.textContent = "";
  const inst = new Terminal({
    cursorBlink: true,
    fontSize: 13,
    lineHeight: 1.25,
    fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, "Liberation Mono", monospace',
    scrollback: 5000,
    convertEol: false,
    theme: {
      background: "#0a0c10",
      foreground: "#d6dbe6",
      cursor: "#9d8bff",
      cursorAccent: "#0a0c10",
      selectionBackground: "rgba(124, 108, 255, .35)",
      black: "#3b4252", red: "#f87171", green: "#4ade80", yellow: "#fbbf24",
      blue: "#60a5fa", magenta: "#c084fc", cyan: "#22d3ee", white: "#e5e7eb",
      brightBlack: "#6b7280", brightRed: "#fca5a5", brightGreen: "#86efac", brightYellow: "#fde68a",
      brightBlue: "#93c5fd", brightMagenta: "#d8b4fe", brightCyan: "#67e8f9", brightWhite: "#f9fafb",
    },
  });
  const fit = new FitAddon.FitAddon();
  inst.loadAddon(fit);
  inst.open(container);
  termState.inst = inst;
  termState.fit = fit;
  inst.onData((data) => {
    if (termState.interactive && wsOpen()) termState.ws.send(JSON.stringify({ type: "input", data }));
  });
  inst.onResize(({ cols, rows }) => {
    if (termState.interactive && wsOpen()) termState.ws.send(JSON.stringify({ type: "resize", cols, rows }));
  });
  termState.observer = new ResizeObserver(() => {
    if (termState.interactive) fitTerminal();
  });
  termState.observer.observe(container);
  container.addEventListener("mousedown", () => inst.focus());
  connectTerminal(task.id);
  requestAnimationFrame(() => {
    fitTerminal();
    inst.focus();
  });
}

function destroyTerminal() {
  termState.stopped = true;
  termState.interactive = false;
  if (termState.ws) {
    termState.ws.onclose = null;
    try { termState.ws.close(); } catch { /* already closed */ }
    termState.ws = null;
  }
  if (termState.observer) {
    termState.observer.disconnect();
    termState.observer = null;
  }
  if (termState.inst) {
    try { termState.inst.dispose(); } catch { /* already disposed */ }
    termState.inst = null;
    termState.fit = null;
  }
  termState.taskId = 0;
  termState.notice = "";
  termState.agentState = "";
}

function wsOpen() {
  return termState.ws && termState.ws.readyState === WebSocket.OPEN;
}

function connectTerminal(taskId) {
  const proto = location.protocol === "https:" ? "wss://" : "ws://";
  const ws = new WebSocket(proto + location.host + "/api/projects/" + state.project.id + "/tasks/" + taskId + "/stream");
  termState.ws = ws;
  ws.onopen = () => { termState.retry = 0; };
  ws.onmessage = (ev) => {
    let msg;
    try { msg = JSON.parse(ev.data); } catch { return; }
    handleStreamMessage(taskId, msg);
  };
  ws.onclose = () => {
    termState.ws = null;
    if (termState.taskId !== taskId || termState.stopped) return;
    termState.retry++;
    const delay = Math.min(5000, 400 * Math.pow(2, termState.retry));
    setTimeout(() => {
      if (termState.taskId === taskId && !termState.stopped) connectTerminal(taskId);
    }, delay);
  };
  ws.onerror = () => { try { ws.close(); } catch { /* ignore */ } };
}

function toCRLF(text) {
  return text.replace(/\r\n/g, "\n").replace(/\n/g, "\r\n");
}

function handleStreamMessage(taskId, msg) {
  if (termState.taskId !== taskId) return;
  if (msg.type === "hello") {
    termState.interactive = !!msg.interactive;
    showTaskNotice(msg.notice);
    if (termState.interactive) fitTerminal();
    return;
  }
  if (msg.type === "error") {
    termState.stopped = true;
    showTaskNotice(msg.error);
    toast(msg.error, "bad");
    return;
  }
  if (msg.type !== "frame" || !msg.frame) return;
  applyFrame(msg.frame);
}

function applyFrame(f) {
  const term = termState.inst;
  if (!term) return;
  if (f.cols && f.rows && (term.cols !== f.cols || term.rows !== f.rows)) {
    term.resize(f.cols, f.rows);
  }
  if (f.mode === "append") {
    if (f.scroll > 0) {
      term.write("\x1b[" + f.rows + ";1H");
      term.write("\n".repeat(f.scroll));
      if (f.lines && f.lines.length) {
        term.write("\x1b[" + (f.rows - f.scroll + 1) + ";1H");
        for (const line of f.lines) term.write(toCRLF(line) + "\r\n");
      }
    }
    term.write("\x1b[" + f.rows + ";1H\x1b[2K" + toCRLF(f.bottom));
  } else {
    // "init" and "full" repaint the whole viewport.
    if (f.mode === "init" && f.scrollback && f.scrollback.length) {
      term.write(f.scrollback.join("\r\n") + "\r\n");
      term.write("\r\n".repeat(Math.max(1, term.rows)));
    }
    term.write("\x1b[H\x1b[2J");
    term.write(toCRLF(f.screen));
  }
  if (f.cursor) {
    term.write("\x1b[" + (f.y + 1) + ";" + (f.x + 1) + "H\x1b[?25h");
  } else {
    term.write("\x1b[?25l");
  }
  setAgentState(f.state);
}

function fitTerminal() {
  if (!termState.inst || !termState.fit || !termState.interactive) return;
  try { termState.fit.fit(); } catch { /* container may be hidden */ }
}

// ---------- splitter (desktop) ----------

let fitTimer = 0;
function fitTerminalSoon() {
  clearTimeout(fitTimer);
  fitTimer = setTimeout(fitTerminal, 120);
}

function initSplitter() {
  const splitter = $("splitter");
  const pane = $("taskListPane");
  const saved = localStorage.getItem("maestro.listWidth");
  if (saved) pane.style.width = parseInt(saved, 10) + "px";
  let dragging = false;
  let startX = 0;
  let startW = 0;
  splitter.addEventListener("pointerdown", (e) => {
    dragging = true;
    startX = e.clientX;
    startW = pane.offsetWidth;
    splitter.classList.add("dragging");
    splitter.setPointerCapture(e.pointerId);
  });
  splitter.addEventListener("pointermove", (e) => {
    if (!dragging) return;
    const width = Math.min(Math.max(startW + e.clientX - startX, 240), window.innerWidth - 460);
    pane.style.width = width + "px";
    fitTerminalSoon();
  });
  const stop = () => {
    if (!dragging) return;
    dragging = false;
    splitter.classList.remove("dragging");
    localStorage.setItem("maestro.listWidth", String(pane.offsetWidth));
    fitTerminalSoon();
  };
  splitter.addEventListener("pointerup", stop);
  splitter.addEventListener("pointercancel", stop);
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
    openDetail(result);
  } catch (err) {
    toast(err.message, "bad");
  } finally {
    button.disabled = false;
  }
});

$("backBtn").addEventListener("click", () => openDetail(null));
$("historyBtn").addEventListener("click", loadHistory);

initSplitter();
boot();
