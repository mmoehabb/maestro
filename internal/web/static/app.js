"use strict";

const state = {
  authRequired: false,
  authed: false,
  projects: [],
  project: null,
  tasks: [],
  task: null,
  sessionView: readSessionView(),
  timers: { tasks: 0 },
  agents: [],
};

function readSessionView() {
  try {
    if (localStorage.getItem("maestro.sessionView") === "board") return "board";
  } catch { /* Storage can be unavailable. */ }
  return "list";
}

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
const mobileTerminal = matchMedia("(pointer: coarse) and (max-width: 880px), (pointer: coarse) and (max-height: 540px)");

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
    const error = new Error((body && body.error) || ("request failed (" + res.status + ")"));
    // Preserve the server's retry classification (fresh/busy/handoff).
    if (body && body.code) error.code = body.code;
    throw error;
  }
  return body;
}

function post(path, payload, signal) {
  return api(path, { method: "POST", signal, body: payload === undefined ? "{}" : JSON.stringify(payload) });
}

function show(id) {
  for (const view of ["loginView", "projectsView", "projectView", "unavailableProjectView"]) {
    $(view).classList.toggle("hidden", view !== id);
  }
  syncSessionView();
  closeDrawer();
}

function showLogin() {
  $("commands").close();
  workspace.reset();
  $("removeDialog").close();
  $("newSessionDialog").close();
  gitAuth.cancel();
  prSubmission?.abort();
  $("prDialog").close();
  $("prForm").onsubmit = null;
  $("prForm").reset();
  $("prBranches").textContent = "";
  showError("prError", "");
  state.authed = false;
  selection++;
  taskRequest++;
  clearInterval(state.timers.tasks);
  state.project = state.task = null;
  state.projects = [];
  openDetail(null);
  $("app").classList.add("locked");
  $("logoutBtn").classList.add("hidden");
  destroyTerminal();
  show("loginView");
  setTimeout(() => $("password").focus(), 50);
}

function baseName(path) {
  const parts = path.split(/[\\/]/);
  const name = parts[parts.length - 1];
  return name || path;
}

function isFullscreen() {
  return $("app").classList.contains("fullscreen");
}

function toggleFullscreen() {
  if (!state.task) return;
  const entering = !isFullscreen();
  $("app").classList.toggle("fullscreen", entering);
  $("exitFullscreen").classList.toggle("hidden", !entering);
  if (entering) {
    closeDrawer();
  }
  workspace.render();
  if (entering) termState.inst?.focus();
  requestAnimationFrame(() => fitTerminal());
}

function exitFullscreen() {
  if (!isFullscreen()) return;
  $("app").classList.remove("fullscreen");
  $("exitFullscreen").classList.add("hidden");
  workspace.render();
  requestAnimationFrame(() => fitTerminal());
}

// ---------- sidebar levels ----------

function renderProjects() {
  const select = $("projectList");
  const filter = select.value;
  select.replaceChildren(el("option", {value: ""}, "All projects"));
  for (const project of state.projects) {
    select.append(el("option", {value: project.id, title: project.root}, project.root));
  }
  select.value = filter;
  const terminalEnabled = workspace.enabledViews().includes("hostPanel");
  $("projectLinks").replaceChildren(...[{id: "", root: "All projects"}, ...state.projects].map(project => {
    const name = baseName(project.root);
    const link = el("button", { class: "project-link", title: project.root, "data-project": project.id, onclick: () => {
      select.value = project.id;
      closeDrawer();
      select.dispatchEvent(new Event("change"));
    } }, name);
    const label = "Open " + name + " in terminal";
    const terminal = project.id && terminalEnabled ? el("button", {
      class: "icon-btn", type: "button", title: label, "aria-label": label,
      onclick: () => {
        closeDrawer();
        workspace.openTerminal({path: "/api/projects/" + project.id + "/terminal/stream", title: name});
      },
    }, svgIcon(terminalPath)) : null;
    const authLabel = "Git authentication for " + name;
    const authButton = project.id && !project.no_worktree ? el("button", {
      class:"icon-btn", type:"button", title:authLabel, "aria-label":authLabel,
      onclick: () => gitAuth.open(project),
    }, svgIcon("M14 4a5 5 0 1 1-1 8L5 20H2v-3l8-8a5 5 0 0 1 4-5M16 8h.01")) : null;
    return el("div", {class: "project-row"}, link, authButton, terminal);
  }));
  $("newSessionBtn").disabled = !state.projects.length;
  $("sessionsLevel").classList.toggle("hidden", !state.projects.length);
  $("projectHeading").hidden = !state.project;
}

let selection = 0;
async function loadProjects() {
  const projects = await api("/api/projects");
  const cached = new Map(state.projects.map(p => [p.id, p.tasks]));
  for (const project of projects) project.tasks ??= cached.get(project.id);
  state.projects = projects;
  renderProjects();
}

async function selectProject(id, taskID) {
  const request = ++selection;
  try {
    const project = await api("/api/projects/" + id);
    if (request !== selection) return;
    state.project = project;
  } catch (err) {
    if (request !== selection) return;
    const project = state.projects.find(p => p.id === id);
    if (!project) {
      toast(err.message, "bad");
      return;
    }
    clearInterval(state.timers.tasks);
    taskRequest++;
    state.project = null;
    $("projectList").value = id;
    $("unavailableProjectPath").textContent = project.root;
    $("unavailableProjectError").textContent = err.message;
    $("removeUnavailableProjectBtn").onclick = () => openRemoveDialog(project);
    show("unavailableProjectView");
    renderProjects();
    openDetail(null);
    $("crumb").textContent = baseName(project.root);
    return;
  }
  clearInterval(state.timers.tasks);
  if ($("projectList").value) $("projectList").value = id;
  state.tasks = state.project.tasks || [];
  state.task = null;
  $("crumb").textContent = baseName(state.project.root);
  $("sidebarProject").textContent = baseName(state.project.root);
  $("sidebarProject").title = state.project.root;
  state.agents = state.project.agents || [];
  const keepDrawer = $("sidebar").classList.contains("open") && !taskID;
  show("projectView");
  if (keepDrawer) toggleDrawer();
  openDetail(null);
  renderProjects();
  await loadTasks(true);
  if (request !== selection) return;
  if (taskID) openDetail(state.tasks.find(t => t.id === taskID) || null);
  scheduleTaskPolling();
}

function closeDrawer() {
  $("sidebar").classList.remove("open");
  $("scrim").hidden = true;
  $("menuBtn").setAttribute("aria-expanded", "false");
}

function toggleDrawer() {
  if (!isNarrow()) {
    $("app").classList.toggle("collapsed");
    return;
  }
  const open = !$("sidebar").classList.contains("open");
  $("sidebar").classList.toggle("open", open);
  $("scrim").hidden = !open;
  $("menuBtn").setAttribute("aria-expanded", String(open));
}

// ---------- tasks (sidebar sessions) ----------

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

function sessionPRStatus(project, task, shownLifecycle) {
  if (project.no_worktree || !task.pr_number) return null;
  const prState = task.pr_state || ({ pr_open: "open", closed: "closed", merged: "merged" })[task.lifecycle];
  const status = {
    closed: ["Closed", "bad"],
    merged: ["Merged", "ok"],
  };
  const checks = {
    pending: ["CI pending", "warn"],
    success: ["CI passed", "ok"],
    failure: ["CI failed", "bad"],
    none: ["No checks", ""],
  };
  if (prState === shownLifecycle) return null;
  const result = prState === "open" ? checks[task.ci_state] : status[prState];
  return Array.isArray(result) ? el("span", { class: "badge session-pr-status " + result[1] }, result[0]) : null;
}

function age(timestamp) {
  const minutes = Math.max(0, Math.floor((Date.now() - timestamp) / 60000));
  if (minutes < 1) return "now";
  if (minutes < 60) return minutes + "m";
  if (minutes < 1440) return Math.floor(minutes / 60) + "h";
  return Math.floor(minutes / 1440) + "d";
}

function sessionKey(project, task) {
  return project.id + ":" + task.id;
}

function openSession(project, task) {
  if (project.id === state.project?.id) openDetail(task);
  else selectProject(project.id, task.id);
}

let activity = {};
function activityLabel(project, task) {
  const states = activity[project.id];
  const value = states?.[task.id] || (states ? "stopped" : "unavailable");
  const label = value === "exited" ? "Stopped" : value[0].toUpperCase() + value.slice(1).replaceAll("_", " ");
  return el("span", { class: "activity", "data-state": value }, label);
}

function renderOverview(matches, filtered) {
  const container = $("overview");
  const focused = document.activeElement.dataset?.overview;
  const active = [], completed = [];
  for (const { project, task } of matches) {
    const finished = ["merged", "closed", "archived"].includes(task.lifecycle);
    const row = el("button", {
      class: "overview-row", "data-overview": sessionKey(project, task),
      onclick: () => openSession(project, task),
    },
      el("span", {}, el("strong", {}, task.title), el("small", {}, baseName(project.root), task.branch ? " / " + task.branch : "")),
      el("span", {}, task.agent),
      finished ? lifecycleBadge(task) : activityLabel(project, task),
      el("span", { class: "overview-git" },
        project.no_worktree ? "—" : task.pr_number ? "PR #" + task.pr_number : (task.lifecycle || "new").replaceAll("_", " "),
        sessionPRStatus(project, task, finished ? task.lifecycle : null)),
      el("time", { title: new Date(task.updated_at).toLocaleString() }, age(task.updated_at)));
    (finished ? completed : active).push(row);
  }
  const done = el("details", {}, el("summary", {}, "Completed (" + completed.length + ")"), ...completed);
  done.open = !!container.querySelector("details[open]");
  const summaryFocused = document.activeElement === container.querySelector("summary");
  container.replaceChildren(
    el("div", { class: "overview-row headings" }, ...["Session", "Agent", "Activity", "Git", "Updated"].map(t => el("span", {}, t))),
    ...active,
    ...(!active.length ? [el("p", { class: "muted" }, filtered ? "No matching active sessions" : "No active sessions. Choose New session to get started.")] : []),
    ...(completed.length ? [done] : []));
  if (focused) container.querySelector('[data-overview="' + focused + '"]')?.focus({ preventScroll: true });
  if (summaryFocused) done.firstChild.focus({ preventScroll: true });
}

function renderTasks() {
  const query = $("search").value.toLowerCase().trim();
  const filter = $("projectList").value;
  for (const link of $("projectLinks").querySelectorAll(".project-link")) link.setAttribute("aria-current", String(link.dataset.project === filter));
  let matches = [];
  for (const project of state.projects) {
    if (filter && String(project.id) !== filter) continue;
    const tasks = project.id === state.project?.id ? state.tasks : project.tasks;
    for (const task of tasks || []) {
      if ([project.root, task.title, task.branch, task.agent].join(" ").toLowerCase().includes(query)) {
        matches.push({ project, task });
      }
    }
  }
  if (!$("boardView").hidden) {
    const waiting = matches.filter(({project, task}) => activity[project.id]?.[task.id] === "needs_input");
    const attention = $("attention").getAttribute("aria-pressed") === "true";
    $("attentionCount").textContent = waiting.length;
    if (attention) matches = waiting;
    const selected = state.projects.find(p => String(p.id) === filter);
    $("crumb").textContent = selected ? baseName(selected.root) : "Maestro";
    $("boardScope").textContent = matches.length + (matches.length === 1 ? " session" : " sessions");
    $("boardScope").title = selected?.root || "";
    if (state.sessionView === "board") renderBoard(matches, filter, query || attention);
    else renderOverview(matches, query || attention);
    return;
  }
  const active = $("taskList");
  const done = $("completed").lastElementChild;
  const focused = document.activeElement.dataset?.session;
  active.replaceChildren();
  done.replaceChildren();
  for (const { project, task } of matches) {
    const current = project.id === state.project?.id;
    const selected = current && state.task?.id === task.id;
    const key = sessionKey(project, task);
    const completed = ["merged", "closed", "archived"].includes(task.lifecycle);
    const row = el("button", {
      class: "session", "aria-current": String(selected), "data-session": key,
      onclick: () => openSession(project, task),
    },
      el("small", {title: project.root}, el("b", {title: task.agent}, task.agent?.[0]?.toUpperCase()),
        el("span", {}, baseName(project.root)), sessionPRStatus(project, task, completed ? task.lifecycle : null), age(task.updated_at)),
      el("span", {title: task.title}, task.title),
      el("small", {}, el("span", {title: task.branch}, task.branch), completed ? lifecycleBadge(task) : activityLabel(project, task)));
    (completed ? done : active).append(row);
    if (focused === key) row.focus({preventScroll:true});
  }
  $("completed").hidden = !done.childElementCount;
  $("completed").firstElementChild.textContent = "Completed (" + done.childElementCount + ")";
  if (!active.childElementCount) active.append(el("p", {class:"muted"}, query ? "No matching active sessions" : "No active sessions"));
}

const boardLanes = [
  { id: "new", title: "New", states: ["new"], empty: "No new sessions" },
  { id: "progress", title: "In progress", states: ["active", "pushed"], empty: "No sessions in progress" },
  { id: "pr", title: "Open PRs", states: ["pr_open"], empty: "No open pull requests" },
  { id: "completed", title: "Completed", states: ["merged", "closed"], empty: "No completed sessions" },
  { id: "archived", title: "Archived", states: ["archived"], empty: "No archived sessions" },
];
const collapsedBoardLanes = new Set();

function syncSessionView() {
  const available = !!state.project && !$("projectView").classList.contains("hidden");
  const boardMode = state.sessionView === "board";
  $("sessionViewModes").hidden = !available;
  $("listModeBtn").setAttribute("aria-pressed", String(!boardMode));
  $("boardModeBtn").setAttribute("aria-pressed", String(boardMode));

  const overview = available && !state.task;
  $("app").classList.toggle("overview-open", overview);
  $("boardView").hidden = !overview;
  $("overview").hidden = boardMode;
  $("boardLanes").hidden = !boardMode;
  $("jumpLane").hidden = !boardMode;
  $("boardTitle").textContent = boardMode ? "Session board" : "Sessions";
  $("returnBoardBtn").title = boardMode ? "Return to board" : "Return to sessions";
  $("returnBoardBtn").setAttribute("aria-label", $("returnBoardBtn").title);
  if (overview && $("search").parentNode !== $("filters")) {
    $("filters").prepend($("search"), $("projectList"));
  } else if (!overview) {
    $("sideSearch").prepend($("search"));
    $("sideProject").prepend($("projectList"));
  }
}

function setSessionView(view) {
  const previous = state.task ? sessionKey(state.project, state.task) : null;
  state.sessionView = view;
  try { localStorage.setItem("maestro.sessionView", view); } catch { /* Keep the in-memory preference. */ }
  if (state.task) openDetail(null);
  else {
    syncSessionView();
    renderTasks();
  }
  if (previous && view === "board") focusBoardCard(previous);
  if (previous && view === "list") {
    const row = $("overview").querySelector('[data-overview="' + previous + '"]');
    (row || $("listModeBtn")).focus();
  }
}

function updateOpenTask(projectID, task) {
  if (task && state.project?.id === projectID && state.task?.id === task.id) {
    state.task = task;
  }
}

function focusBoardCard(key, preventScroll = false) {
  const card = $("boardLanes").querySelector('[data-board-session="' + key + '"]');
  const target = card?.closest("[hidden]") ? card.closest(".board-lane").querySelector(".board-lane-toggle") : card;
  (target || $("boardModeBtn")).focus({ preventScroll });
}

function renderBoard(matches, filter, query) {
  const board = $("boardLanes");
  const focused = document.activeElement.dataset?.boardSession;
  const focusedToggle = document.activeElement.classList.contains("board-lane-toggle") ? document.activeElement.id : null;
  const previousLane = document.activeElement.closest(".board-lane")?.dataset.lane;
  const groups = new Map(boardLanes.map(lane => [lane.id, []]));
  for (const { project, task } of matches) {
    const lane = boardLanes.find(lane => lane.states.includes(task.lifecycle || "new")) || boardLanes[1];
    groups.get(lane.id).push(renderBoardCard(project, task, !filter, lane.states.length > 1));
  }
  const options = boardLanes.map(lane => lane.title + " (" + groups.get(lane.id).length + ")");
  const jump = $("jumpLane");
  if (jump.dataset.counts !== options.join()) {
    jump.dataset.counts = options.join();
    jump.replaceChildren(el("option", { value: "" }, "Jump to…"), ...options.map((label, i) => el("option", { value: boardLanes[i].id }, label)));
  }
  board.replaceChildren(...boardLanes.map(lane => {
    const cards = groups.get(lane.id);
    const heading = "board-lane-" + lane.id;
    const content = el("div", { id: heading + "-content", class: "board-lane-content" },
      cards.length
        ? el("ul", { class: "board-cards" }, ...cards)
        : el("p", { class: "board-empty" }, query ? "No matching sessions" : lane.empty));
    content.hidden = collapsedBoardLanes.has(lane.id);
    const toggle = el("button", {
      id: heading, class: "board-lane-toggle", type: "button",
      "aria-expanded": String(!content.hidden), "aria-controls": content.id,
      onclick: () => {
        content.hidden = !content.hidden;
        if (content.hidden) collapsedBoardLanes.add(lane.id);
        else collapsedBoardLanes.delete(lane.id);
        toggle.setAttribute("aria-expanded", String(!content.hidden));
      },
    },
      el("span", { class: "board-lane-title" }, lane.title),
      el("span", { class: "board-count" }, String(cards.length)),
      svgIcon("m6 9 6 6 6-6"));
    return el("section", { class: "board-lane", "data-lane": lane.id, "aria-labelledby": heading },
      el("h2", { class: "board-lane-header" }, toggle), content);
  }));
  if (focused) {
    focusBoardCard(focused, true);
    if (document.activeElement.closest(".board-lane")?.dataset.lane !== previousLane) {
      document.activeElement.scrollIntoView({ block: "nearest", inline: "nearest" });
    }
  } else if (focusedToggle) {
    $(focusedToggle).focus({ preventScroll: true });
  }
}

function renderBoardCard(project, task, showProject, showLifecycle) {
  return el("li", {}, el("button", {
    class: "board-card", type: "button", "data-board-session": sessionKey(project, task),
    onclick: () => openSession(project, task),
  },
    el("span", { class: "board-card-title" }, task.title),
    showProject ? el("span", { class: "board-card-context", title: project.root }, baseName(project.root)) : null,
    task.branch ? el("span", { class: "board-card-context board-branch", title: task.branch }, task.branch) : null,
    task.pr_number || showLifecycle
      ? el("span", { class: "board-card-badges" },
        showLifecycle ? lifecycleBadge(task) : null,
        task.pr_number ? el("span", { class: "badge" }, "PR #" + task.pr_number) : null,
        sessionPRStatus(project, task, showLifecycle ? task.lifecycle : null))
      : null,
    !["merged", "closed", "archived"].includes(task.lifecycle) ? activityLabel(project, task) : null,
    el("span", { class: "board-card-footer" },
      el("span", { title: task.agent }, task.agent),
      task.updated_at ? el("time", { datetime: new Date(task.updated_at).toISOString(),
        title: new Date(task.updated_at).toLocaleString() }, age(task.updated_at)) : null)));
}

let taskRequest = 0;
async function loadTasks(all = false) {
  const project = state.project;
  if (!project) return;
  const request = ++taskRequest;
  // The switcher, command palette and needs-input navigation span all projects.
  const targets = state.projects.filter(p => all || p.id === project.id);
  const summary = api("/api/activity").catch(() => ({}));
  await Promise.all(targets.map(async p => {
    try {
      const tasks = await api("/api/projects/" + p.id + "/tasks?archived=1");
      if (request !== taskRequest) return;
      const current = state.projects.find(item => item.id === p.id);
      if (!current) return;
      current.tasks = tasks || [];
      if (p.id === project.id) state.tasks = current.tasks;
    } catch (err) {
      if (p.id === project.id || !$("projectList").value) toast(err.message, "bad");
    }
  }));
  const latest = await summary;
  if (request !== taskRequest || project !== state.project) return;
  activity = latest || {};
  renderTasks();
  if (state.task) {
    const fresh = state.tasks.find((t) => t.id === state.task.id);
    if (fresh) {
      state.task = fresh;
      renderStatusRow();
    } else {
      openDetail(null);
    }
  }
}

function scheduleTaskPolling() {
  clearInterval(state.timers.tasks);
  let ticks = 0;
  state.timers.tasks = setInterval(() => {
    if (document.hidden || !state.project) return;
    loadTasks(++ticks % 6 === 0);
  }, 2500);
}

// ---------- detail (status row + terminal) ----------

function openDetail(task) {
  closeDiff();
  closeActionsMenu();
  $("liveStatus").replaceChildren();
  termState.agentState = "";
  termState.notice = "";
  state.task = task;
  $("topbar").hidden = !!task;
  $("detailView").classList.toggle("hidden", !task);
  syncSessionView();
  renderTasks();
  if (!task) {
    destroyTerminal();
    $("crumb").textContent = state.project ? baseName(state.project.root) : "Maestro";
    return;
  }
  $("crumb").textContent = baseName(state.project.root) + " / " + task.title;
  renderStatusRow();
  closeDrawer();
  openTerminal(task);
  requestAnimationFrame(() => fitTerminal());
}

function setAgentState(agentState) {
  termState.agentState = agentState || "";
  paintAgentBadge();
}

function paintAgentBadge() {
  const badges = $("liveStatus");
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

function setDetailNotice(notice) {
  termState.notice = notice || "";
  const badges = $("liveStatus");
  let badge = document.getElementById("noticeBadge");
  if (!termState.notice) {
    if (badge) badge.remove();
    return;
  }
  if (!badge) {
    badge = el("span", { id: "noticeBadge", class: "badge warn" });
    badges.append(badge);
  }
  badge.textContent = termState.notice;
}

function renderStatusRow() {
  const task = state.task;
  if (!task) return;
  $("taskTitle").textContent = baseName(state.project.root) + " / " + task.title;
  $("taskTitle").title = task.title + " · Enter to focus terminal";
  $("worktree").replaceChildren(el("span", {title: task.worktree}, state.project.no_worktree ? task.worktree : "Worktree  ·  " + task.branch), ...prBadges(task));
  const badges = $("taskBadges");
  badges.textContent = "";
  badges.append(lifecycleBadge(task), el("span", { class: "badge plain" }, task.agent));
  paintAgentBadge();
  if (termState.notice) setDetailNotice(termState.notice);
  renderActions();
}

// Minimal icons for the compact workflow buttons. The accessible name stays on
// the button, so the glyphs are decorative.
const workflowIcons = {
  "Push": "M12 17V3m-6 6 6-6 6 6M4 16v5h16v-5",
  "Create PR": "M6 8v8M6 4a2 2 0 1 0 .01 0M6 16a2 2 0 1 0 .01 0M18 16a2 2 0 1 0 .01 0M18 16V9q0-3-3-3h-3m3-3-3 3 3 3",
  "Merge PR": "M6 8v8M6 4a2 2 0 1 0 .01 0M6 16a2 2 0 1 0 .01 0M18 16a2 2 0 1 0 .01 0M6 8q0 7 10 9",
};

function workflowButton(label, action, extra, confirmMsg) {
  const icon = workflowIcons[label] || "";
  return el("button", {
    type: "button",
    "aria-label": label,
    title: label,
    onclick: async () => {
      if (action === "pr") return openPRDialog();
      if (confirmMsg && !window.confirm(confirmMsg)) return;
      try {
        const projectID = state.project.id;
        const updated = action === "push" ? await gitAuth.run(taskPath(), {action})
          : await post(taskPath() + "/workflow", Object.assign({ action }, extra || {}));
        updateOpenTask(projectID, updated);
        toast(label + " complete", "ok");
        await loadTasks();
        renderStatusRow();
      } catch (err) {
        toast(label + " failed: " + err.message, "bad");
      }
    },
  },
    svgIcon(icon),
    el("span", {class:"workflow-label"}, " " + label),
  );
}

// ---------- actions menu ----------

// The actions dropdown is shared by desktop and mobile. Every entry points at
// the same dialogs and endpoints, so behaviour never depends on the viewport.
function menuItem(label, hint, onclick, danger) {
  return el("button", {
    type: "button",
    role: "menuitem",
    class: "menu-item" + (danger ? " danger" : ""),
    onclick: () => { closeActionsMenu(); onclick(); },
  },
    el("span", { class: "menu-label" }, label),
    hint ? el("span", { class: "menu-hint" }, hint) : null,
  );
}

// isNarrow reports whether the layout hides the inline workflow buttons.
function isNarrow() {
  return $("shell").clientWidth <= 880;
}

function renderActions() {
  const task = state.task;
  const actions = $("taskActions");
  const menu = $("actionsMenu");
  // Keep the focused menu item mounted while polling updates the session.
  if (!menu.hidden) return;
  const focusedAction = actions.contains(document.activeElement) && document.activeElement.getAttribute("aria-label");
  actions.textContent = "";
  menu.textContent = "";
  $("actionsWrap").hidden = !task;
  $("fullscreenBtn").hidden = !task;
  if (!task) return;
  const canWork = task.lifecycle !== "archived" && task.lifecycle !== "merged" && task.lifecycle !== "closed";
  const gitEnabled = !state.project.no_worktree;
  $("showDiff").hidden = !gitEnabled;
  const workflow = [];
  if (gitEnabled && canWork) workflow.push(() => workflowButton("Push", "push"));
  if (gitEnabled && canWork && !task.pr_number) workflow.push(() => workflowButton("Create PR", "pr"));
  if (gitEnabled && task.pr_state === "open") {
    workflow.push(() => workflowButton("Merge PR", "merge", { expected_head: task.pr_head_sha || "" },
      "Merge PR #" + task.pr_number + " into " + (task.pr_base || task.base_branch) + "?"));
  }
  for (const factory of workflow) actions.append(factory());

  if (focusedAction) {
    const target = Array.from(actions.children).find(button => button.getAttribute("aria-label") === focusedAction);
    (target || $("actionsBtn")).focus({preventScroll:true});
  }

  // Actions that do not belong to the push/PR flow live in the dropdown. On
  // narrow layouts the inline workflow buttons are hidden, so the dropdown
  // carries them too and stays the single entry point.
  if (isNarrow()) {
    for (const factory of workflow) {
      const button = factory();
      const label = button.getAttribute("aria-label");
      menu.append(menuItem(label, "", () => button.click()));
    }
  }
  const startGroup = () => menu.lastElementChild.classList.add("group-start");
  if (gitEnabled) menu.append(menuItem("Git authentication…", "", () => gitAuth.open(state.project)));
  menu.append(menuItem("Switch agent…", task.agent, openSwitchDialog));
  if (menu.children.length > 1) startGroup();
  menu.append(menuItem("Restart fresh", "new session", () => restartFresh()));
  if (gitEnabled) menu.append(menuItem("Diff against base", task.base_branch, openDiffDialog));
  menu.append(menuItem("Timeline", "sessions & turns", openTimelineDialog));
  startGroup();
  menu.append(menuItem("Notes…", "", openNotesDialog));
  menu.append(menuItem("Rename…", "", openRenameDialog));
  if (gitEnabled) menu.append(menuItem("Save checkpoint", "", () => saveCheckpoint()));
  menu.append(menuItem("Stop agent", "save history", () => stopAgent(), true));
  startGroup();
  if (task.lifecycle === "archived") {
    menu.append(menuItem("Reopen", gitEnabled ? "restore the worktree" : "", () => reopenTask()));
  } else {
    menu.append(menuItem("Archive", gitEnabled ? "keep the worktree" : "", () => archiveTask()));
    if (gitEnabled) menu.append(menuItem("Cleanup", "archive & remove worktree", () => cleanupTask(), true));
  }
}

function openActionsMenu() {
  const menu = $("actionsMenu");
  if (menu.hidden) {
    menu.hidden = false;
    $("actionsBtn").setAttribute("aria-expanded", "true");
    menu.firstElementChild?.focus();
  } else {
    closeActionsMenu();
  }
}

function closeActionsMenu() {
  const menu = $("actionsMenu");
  if (!menu || menu.hidden) return;
  if (menu.contains(document.activeElement)) $("actionsBtn").focus();
  menu.hidden = true;
  renderActions();
  $("actionsBtn").setAttribute("aria-expanded", "false");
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
    // The browser terminal mirrors the live screen only; Maestro keeps the
    // real scrollback server-side, and a scrolling viewport here only
    // stacks stale frames and confuses users.
    scrollback: 0,
    convertEol: false,
    theme: {
      background: "#0c0c0d",
      foreground: "#dedede",
      cursor: "#8c9cc0",
      cursorAccent: "#0c0c0d",
      selectionBackground: "rgba(127, 143, 176, .28)",
      black: "#333a44", red: "#b57572", green: "#7c9f83", yellow: "#b3975c",
      blue: "#7186a6", magenta: "#93809e", cyan: "#6f939c", white: "#c4cbd4",
      brightBlack: "#5d6672", brightRed: "#c58b88", brightGreen: "#8fae95", brightYellow: "#c2a973",
      brightBlue: "#8297b6", brightMagenta: "#a595b0", brightCyan: "#85a6ae", brightWhite: "#d5dbe3",
    },
  });
  const fit = new FitAddon.FitAddon();
  inst.loadAddon(fit);
  inst.open(container);
  termState.inst = inst;
  termState.fit = fit;
  syncTouchKeyboard();
  inst.onData((data) => {
    if (deviceKeyboard && mobileTerminal.matches && touchModifiers.size && data) {
      if (data.length === 1) data = touchKeyData(data);
      resetTouchModifiers();
    }
    sendRawInput(data);
  });
  termState.observer = new ResizeObserver(() => {
    if (termState.interactive) fitTerminal();
  });
  termState.observer.observe(container);
  container.onclick = () => {
    if (!inst.textarea.readOnly) inst.focus();
  };
  connectTerminal(task.id);
  requestAnimationFrame(() => {
    fitTerminal();
    if (termState.inst === inst && !mobileTerminal.matches && workspace.focused("shell") && !document.querySelector("dialog[open]")) inst.focus();
  });
}

function destroyTerminal() {
  $("terminal").onclick = null;
  termState.stopped = true;
  termState.interactive = false;
  syncTouchKeyboard();
  exitFullscreen();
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
    if (termState.ws !== ws) return;
    termState.ws = null;
    termState.interactive = false;
    syncTouchKeyboard();
    if (termState.taskId !== taskId || termState.stopped) return;
    setDetailNotice("Reconnecting…");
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
    syncTouchKeyboard();
    setDetailNotice(msg.notice);
    renderStatusRow();
    fitTerminal(true);
    return;
  }
  if (msg.type === "error") {
    termState.stopped = true;
    termState.interactive = false;
    syncTouchKeyboard();
    setDetailNotice(msg.error);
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

function fitTerminal(force = false) {
  const { inst, fit, interactive } = termState;
  if (!$("terminal").clientWidth || !inst || !fit || !interactive || !wsOpen()) return;
  const { cols, rows } = inst;
  try { fit.fit(); } catch { return; }
  if (force || cols !== inst.cols || rows !== inst.rows) {
    termState.ws.send(JSON.stringify({ type: "resize", cols: inst.cols, rows: inst.rows }));
  }
}

function sendRawInput(data) {
  if (data && termState.interactive && wsOpen()) {
    termState.ws.send(JSON.stringify({ type: "input", data }));
  }
}

const terminalKeys = { Esc: "\x1b", Tab: "\t", Enter: "\r", Backspace: "\x7f", Space: " " };
const cursorKeys = { Left: "D", Up: "A", Down: "B", Right: "C" };
const touchModifiers = new Set();
const modifierButtons = new Map();
let deviceKeyboard = false;
let repeatPointer = null;
let touchRepeatTimer = 0;

function resetTouchModifiers() {
  touchModifiers.clear();
  for (const button of modifierButtons.values()) button.setAttribute("aria-pressed", "false");
}

function touchKeyData(key) {
  const shift = touchModifiers.has("Shift");
  const ctrl = touchModifiers.has("Ctrl");
  const alt = touchModifiers.has("Alt");
  if (cursorKeys[key]) {
    const modifier = 1 + Number(shift) + 2 * Number(alt) + 4 * Number(ctrl);
    return "\x1b[" + (modifier === 1 ? "" : "1;" + modifier) + cursorKeys[key];
  }

  let data = terminalKeys[key] ?? (shift ? key.toUpperCase() : key);
  if (shift && key === "Tab") data = "\x1b[Z";
  if (ctrl && key === "Backspace") data = "\b";
  if (ctrl && data.length === 1) {
    const code = data.toUpperCase().charCodeAt(0);
    if (code >= 64 && code <= 95) data = String.fromCharCode(code - 64);
    if (data === " ") data = "\x00";
    if (code >= 51 && code <= 55) data = String.fromCharCode(code - 51 + 27);
    if (data === "8") data = "\x7f";
    if (data === "?") data = "\x7f";
  }
  return (alt ? "\x1b" : "") + data;
}

function stopTouchRepeat() {
  clearTimeout(touchRepeatTimer);
  repeatPointer = null;
}

function syncTerminalViewport() {
  const viewport = window.visualViewport;
  const app = $("app");
  const textarea = [termState.inst?.textarea, shells.textarea()].find(node => node === document.activeElement);
  if (viewport && textarea && !textarea.readOnly && document.activeElement === textarea &&
      matchMedia("(any-pointer: coarse)").matches && viewport.scale === 1 &&
      viewport.height < document.documentElement.clientHeight) {
    app.style.setProperty("--keyboard-viewport-height", viewport.height + "px");
    app.style.setProperty("--keyboard-viewport-top", viewport.offsetTop + "px");
  } else {
    app.style.removeProperty("--keyboard-viewport-height");
    app.style.removeProperty("--keyboard-viewport-top");
  }
}

function syncTouchKeyboard() {
  const textarea = termState.inst?.textarea;
  if (textarea) {
    // xterm can focus its textarea internally on a tap. Read-only keeps
    // the native keyboard closed even on browsers that ignore inputmode.
    textarea.readOnly = mobileTerminal.matches && !deviceKeyboard;
    if (textarea.readOnly) textarea.inputMode = "none";
    else textarea.removeAttribute("inputmode");
  }
  syncTerminalViewport();
  const keyboard = $("touchKeyboard");
  keyboard.hidden = !workspace.focused("shell") || !mobileTerminal.matches || !termState.interactive || !wsOpen();
  if (keyboard.hidden) {
    stopTouchRepeat();
    resetTouchModifiers();
  }
}

function initTouchKeyboard() {
  const keys = $("touchKeys");
  const toggle = $("toggleTouchKeyboard");
  const labels = {
    Left: "←", Up: "↑", Down: "↓", Right: "→",
    Shift: "⇧", Backspace: "⌫", Enter: "↵",
  };
  const letterRows = ["qwertyuiop", "asdfghjkl", "zxcvbnm"];
  const symbolRows = ["!@#$%^&*()", "-_=+[]{}\\|", ";:'\",.<>/?", "\x60~"];
  let symbols = false;

  function makeKey(key) {
    const button = el("button", { type: "button" }, labels[key] ?? key);
    if (labels[key]) button.setAttribute("aria-label", key);
    const modifier = ["Shift", "Ctrl", "Alt"].includes(key);
    if (modifier) {
      button.setAttribute("aria-pressed", String(touchModifiers.has(key)));
      modifierButtons.set(key, button);
    }

    function activate() {
      stopTouchRepeat();
      if (modifier) {
        if (touchModifiers.has(key)) touchModifiers.delete(key);
        else touchModifiers.add(key);
        button.setAttribute("aria-pressed", String(touchModifiers.has(key)));
      } else if (key === "Symbols" || key === "ABC") {
        const restoreFocus = document.activeElement === button;
        resetTouchModifiers();
        symbols = !symbols;
        renderTypingKeys();
        if (restoreFocus) typingKeys.querySelector("[data-layer]").focus({ preventScroll: true });
      } else {
        const data = touchKeyData(key);
        sendRawInput(data);
        resetTouchModifiers();
        return data;
      }
    }

    const repeatable = key.length === 1 || key === "Backspace" || key === "Space" || key in cursorKeys;
    button.addEventListener("pointerdown", (event) => {
      if (event.button !== 0) return;
      event.preventDefault();
      // Send in press order even when two fingers release in reverse order.
      const data = activate();
      if (!repeatable) return;
      button.setPointerCapture(event.pointerId);
      repeatPointer = event.pointerId;
      function repeat() {
        sendRawInput(data);
        touchRepeatTimer = setTimeout(repeat, 75);
      }
      touchRepeatTimer = setTimeout(repeat, 400);
    });
    for (const event of ["pointerup", "pointercancel", "lostpointercapture"]) {
      button.addEventListener(event, (event) => {
        if (event.pointerId === repeatPointer) stopTouchRepeat();
      });
    }
    button.addEventListener("contextmenu", (event) => event.preventDefault());
    button.addEventListener("click", (event) => {
      // Keyboard and assistive activation have no preceding pointer press.
      if (event.detail === 0) activate();
    });
    return button;
  }

  function row(items) {
    return el("div", { class: "touch-key-row" }, ...items.map(makeKey));
  }

  const typingKeys = el("div");
  keys.append(row(["Esc", "Tab", "Ctrl", "Alt", "Left", "Up", "Down", "Right"]), typingKeys);

  function renderTypingKeys() {
    const rows = symbols
      ? symbolRows.slice(0, 3).map((line) => row([...line]))
      : [row([..."1234567890"]), ...letterRows.slice(0, 2).map((line) => row([...line]))];
    rows.push(row(symbols
      ? [...symbolRows[3], "Backspace"]
      : ["Shift", ...letterRows[2], "Backspace"]));
    const bottom = row([symbols ? "ABC" : "Symbols", "Space", "Enter"]);
    bottom.firstElementChild.dataset.layer = "";
    bottom.children[1].classList.add("touch-space");
    bottom.lastElementChild.classList.add("primary");
    typingKeys.replaceChildren(...rows, bottom);
  }

  const mode = $("keyboardMode");
  mode.addEventListener("click", () => {
    stopTouchRepeat();
    resetTouchModifiers();
    termState.inst.blur();
    deviceKeyboard = !deviceKeyboard;
    typingKeys.hidden = deviceKeyboard;
    mode.textContent = deviceKeyboard ? "Use Maestro keyboard" : "Use device keyboard";
    syncTouchKeyboard();
    if (deviceKeyboard) termState.inst.focus();
  });

  toggle.addEventListener("click", () => {
    keys.hidden = !keys.hidden;
    toggle.setAttribute("aria-expanded", String(!keys.hidden));
    toggle.textContent = keys.hidden ? "Show keyboard" : "Hide keyboard";
    stopTouchRepeat();
    resetTouchModifiers();
  });

  window.visualViewport?.addEventListener("resize", syncTerminalViewport);
  window.visualViewport?.addEventListener("scroll", syncTerminalViewport);
  $("terminal").addEventListener("focusin", syncTerminalViewport);
  $("terminal").addEventListener("focusout", () => requestAnimationFrame(syncTerminalViewport));
  window.addEventListener("blur", stopTouchRepeat);
  mobileTerminal.addEventListener("change", syncTouchKeyboard);
  renderTypingKeys();
}

let fitTimer = 0;
function fitTerminalSoon() {
  clearTimeout(fitTimer);
  fitTimer = setTimeout(fitTerminal, 120);
}

// ---------- sidebar splitter ----------

function initSplitter(panel = "sidebar", direction = 1) {
  const splitter = $(panel === "sidebar" ? "sidebarSplitter" : "diffSplitter");
  const sidebar = $(panel);
  const saved = localStorage.getItem("maestro." + panel + "Width");
  if (saved) sidebar.style.width = parseInt(saved, 10) + "px";
  let dragging = false;
  let startX = 0;
  let startW = 0;
  splitter.removeAttribute("aria-hidden");
  splitter.tabIndex = 0;
  splitter.setAttribute("role", "separator");
  splitter.setAttribute("aria-orientation", "vertical");
  splitter.setAttribute("aria-label", "Resize " + panel);
  function resize(width) {
    sidebar.style.width = Math.min(Math.max(width, direction === 1 ? 220 : 310), $("shell").clientWidth - 420) + "px";
    splitter.setAttribute("aria-valuenow", Math.round(100 * sidebar.offsetWidth / $("shell").clientWidth));
    fitTerminalSoon();
  }
  splitter.onkeydown = e => {
    if (!["ArrowLeft", "ArrowRight"].includes(e.key)) return;
    e.preventDefault();
    resize(sidebar.offsetWidth + direction * (e.key === "ArrowLeft" ? -24 : 24));
    localStorage.setItem("maestro." + panel + "Width", String(sidebar.offsetWidth));
  };
  splitter.addEventListener("pointerdown", (e) => {
    dragging = true;
    startX = e.clientX;
    startW = sidebar.offsetWidth;
    splitter.classList.add("dragging");
    splitter.setPointerCapture(e.pointerId);
  });
  splitter.addEventListener("pointermove", (e) => {
    if (!dragging) return;
    resize(startW + direction * (e.clientX - startX));
  });
  const stop = () => {
    if (!dragging) return;
    dragging = false;
    splitter.classList.remove("dragging");
    localStorage.setItem("maestro." + panel + "Width", String(sidebar.offsetWidth));
    fitTerminalSoon();
  };
  splitter.addEventListener("pointerup", stop);
  splitter.addEventListener("pointercancel", stop);
}

// ---------- directory picker ----------

let pickerPath = "";

function openPicker() {
  $("pickerManual").value = "";
  $("pickerNoWorktree").checked = false;
  $("pickerDialog").showModal();
  browseTo("");
}

async function browseTo(path) {
  try {
    const data = await api("/api/fs/dirs?path=" + encodeURIComponent(path));
    pickerPath = data.path;
    $("pickerPath").textContent = data.path;
    $("pickerPath").title = data.path;
    const list = $("pickerList");
    list.textContent = "";
    if (!data.dirs.length) {
      list.append(el("li", { class: "muted", style: "cursor:default" }, "No subdirectories"));
    }
    for (const name of data.dirs) {
      list.append(el("li", {
        class: "picker-item",
        onclick: () => browseTo(data.path.replace(/\\$/, "") + "/" + name),
        role: "button", tabindex: "0",
        onkeydown: e => {
          if (["Enter", " "].includes(e.key)) {
            e.preventDefault();
            e.currentTarget.click();
          }
        },
      },
        el("span", { class: "name" }, name + "/"),
      ));
    }
    if ($("pickerDialog").open) (list.firstElementChild?.matches("[role=button]") ? list.firstElementChild : $("pickerUp")).focus();
    $("pickerUp").onclick = () => browseTo(data.parent);
  } catch (err) {
    toast(err.message, "bad");
  }
}

async function addProjectAt(path) {
  if (!path) return;
  try {
    const project = await post("/api/projects", { path, no_worktree: $("pickerNoWorktree").checked });
    $("pickerDialog").close();
    await loadProjects();
    await selectProject(project.id);
  } catch (err) {
    toast(err.message, "bad");
  }
}

// ---------- remove project ----------

let removalTarget = null;
let removingProject = false;

function openRemoveDialog(project) {
  if (!project || removingProject) return;
  removalTarget = project;
  $("removeName").textContent = baseName(project.root);
  $("removeConfirmInput").value = "";
  $("removeConfirmBtn").disabled = true;
  showError("removeError", "");
  $("removeDialog").showModal();
}

async function confirmRemove() {
  const project = removalTarget;
  if (!project || removingProject || $("removeConfirmInput").value !== baseName(project.root)) return;
  removingProject = true;
  for (const id of ["removeConfirmBtn", "removeConfirmInput", "removeCancel", "removeClose"]) $(id).disabled = true;
  showError("removeError", "");
  try {
    await api("/api/projects/" + project.id, { method: "DELETE" });
  } catch (err) {
    showError("removeError", err.message);
    return;
  } finally {
    removingProject = false;
    for (const id of ["removeConfirmBtn", "removeConfirmInput", "removeCancel", "removeClose"]) $(id).disabled = false;
  }
  $("removeDialog").close();
  selection++;
  taskRequest++;
  clearInterval(state.timers.tasks);
  state.project = null;
  $("projectHeading").hidden = true;
  openDetail(null);
  try {
    await loadProjects();
    if (!state.projects.length) show("projectsView");
    else await selectProject(state.projects[0].id);
    toast("Project hidden. Sessions and history are kept.", "ok");
  } catch (err) {
    toast(err.message, "bad");
  }
}

// ---------- action dialogs ----------

function taskPath() {
  if (!state.project || !state.task) return "";
  return "/api/projects/" + state.project.id + "/tasks/" + state.task.id;
}

function showError(id, message) {
  const node = $(id);
  node.textContent = message || "";
  node.classList.toggle("hidden", !message);
}

function setDialogBusy(id, busy, label) {
  const button = $(id);
  if (!button) return;
  button.disabled = busy;
  if (label) button.textContent = label;
}

let prSubmission = null;

async function openPRDialog() {
  const path = taskPath();
  const dialog = $("prDialog");
  const draftSelection = selection;
  try {
    const draft = await api(path + "/pr-draft");
    if (draftSelection !== selection || path !== taskPath() || dialog.open) return;
    if (draft.existing) {
      state.task = draft.existing;
      renderStatusRow();
      renderActions();
      toast("PR #" + draft.existing.pr_number + " already exists", "ok");
      return;
    }
    $("prBranches").textContent = draft.head + " → " + draft.base;
    $("prTitle").value = draft.title;
    $("prBody").value = draft.body;
    showError("prError", "");
    $("prForm").onsubmit = async (event) => {
      event.preventDefault();
      if ($("prSubmit").disabled) return;
      showError("prError", "");
      const controller = new AbortController();
      prSubmission = controller;
      const slow = setTimeout(() => {
        $("prStatus").textContent = "Still waiting for Git or the repository host. You can cancel and keep your draft.";
      }, 10000);
      const timeout = setTimeout(() => controller.abort("timeout"), 120000);
      setDialogBusy("prSubmit", true, "Creating…");
      $("prTitle").readOnly = $("prBody").readOnly = true;
      try {
        const updated = await gitAuth.run(path, {
          action: "pr", base: draft.base, title: $("prTitle").value.trim(),
          body: $("prBody").value, body_set: true, expected_head: draft.head_sha,
        }, controller.signal);
        if (draftSelection !== selection || path !== taskPath()) return;
        dialog.close();
        state.task = updated;
        toast("PR #" + updated.pr_number + " ready", "ok");
        renderStatusRow();
        void loadTasks();
      } catch (err) {
        if (draftSelection !== selection) return;
        const reason = controller.signal.reason === "timeout" ? "timed out" : "canceled";
        showError("prError", controller.signal.aborted
          ? "Submission " + reason + ". A push or PR may have completed. Check the branch before retrying."
          : err.message);
      } finally {
        clearTimeout(slow);
        clearTimeout(timeout);
        prSubmission = null;
        $("prStatus").textContent = "";
        $("prTitle").readOnly = $("prBody").readOnly = false;
        setDialogBusy("prSubmit", false, "Push and create PR");
      }
    };
    dialog.showModal();
  } catch (err) {
    toast("Could not load PR draft: " + err.message, "bad");
  }
}

// ---------- switch agent ----------

const switchModes = {
  handoff: { fresh: false, force: false, label: "Switch" },
  fresh: { fresh: true, force: false, label: "Start fresh" },
  force: { fresh: false, force: true, label: "Force switch" },
  forceFresh: { fresh: true, force: true, label: "Force fresh switch" },
};

function openSwitchDialog() {
  const task = state.task;
  if (!task) return;
  const select = $("switchAgent");
  select.textContent = "";
  const names = state.agents.length ? state.agents : [task.agent];
  for (const name of names) {
    select.append(el("option", { value: name }, name === task.agent ? name + " · current" : name));
  }
  if (names.includes(task.agent)) select.value = task.agent;
  $("switchMode").value = "handoff";
  showError("switchError", "");
  updateSwitchHint();
  $("switchDialog").showModal();
}

function updateSwitchHint() {
  const task = state.task;
  const mode = $("switchMode").value;
  const target = $("switchAgent").value;
  const hint = $("switchHint");
  if (mode === "force" || mode === "forceFresh") {
    hint.textContent = "The current agent is stopped immediately and Maestro hands off using saved history (goal, notes, conversation, Git state).";
  } else if (mode === "fresh") {
    hint.textContent = "Starts a new session for " + target + " and delivers the saved handoff.";
  } else if (task && target === task.agent) {
    hint.textContent = "Already using " + target + ". Choose \"Fresh start\" to begin a new session.";
  } else {
    hint.textContent = "The current agent finishes its turn and writes the context for " + target + ".";
  }
  $("switchConfirm").textContent = switchModes[mode].label;
}

// switchRequest sends one switch attempt and returns the updated task.
function switchRequest(target, fresh, force) {
  return post(taskPath() + "/switch", { target, fresh, force, confirmed: true });
}

async function confirmSwitch() {
  const task = state.task;
  if (!task) return;
  const mode = $("switchMode").value;
  const options = switchModes[mode];
  const target = $("switchAgent").value;
  if (!target) return;
  if (mode === "handoff" && target === task.agent) {
    showError("switchError", "Already using " + target + ". Choose \"Fresh start\" to begin a new session.");
    return;
  }
  setDialogBusy("switchConfirm", true, "Switching…");
  try {
    const projectID = state.project.id;
    const updated = await switchRequest(target, options.fresh, options.force);
    $("switchDialog").close();
    updateOpenTask(projectID, updated);
    toast("Switched to " + target, "ok");
    await loadTasks();
    renderStatusRow();
  } catch (err) {
    // The core refuses a switch until the user confirms a fresh session or a
    // forced switch. Surface the reason and preselect the matching mode rather
    // than escalating silently.
    if (err.code === "fresh" || err.code === "handoff") {
      // A fresh-session refusal only needs force when the user already asked
      // for it; a handoff refusal offers force as the explicit alternative.
      $("switchMode").value = err.code === "fresh" ? (options.force ? "forceFresh" : "fresh") : "force";
      updateSwitchHint();
      showError("switchError", err.message + " Choose the suggested mode and confirm again.");
    } else {
      showError("switchError", err.message);
    }
  } finally {
    setDialogBusy("switchConfirm", false, switchModes[$("switchMode").value].label);
  }
}

// ---------- restart fresh ----------

async function restartFresh() {
  const task = state.task;
  if (!task) return;
  try {
    const projectID = state.project.id;
    const updated = await post(taskPath() + "/restart", {});
    updateOpenTask(projectID, updated);
    toast("Started a fresh session", "ok");
    await loadTasks();
    renderStatusRow();
  } catch (err) {
    toast("Restart failed: " + err.message, "bad");
  }
}

// ---------- notes ----------

function openNotesDialog() {
  const task = state.task;
  if (!task) return;
  $("notesText").value = task.notes || "";
  showError("notesError", "");
  $("notesDialog").showModal();
}

async function saveNotes() {
  const task = state.task;
  if (!task) return;
  setDialogBusy("notesSave", true, "Saving…");
  try {
    await post(taskPath() + "/notes", { notes: $("notesText").value });
    $("notesDialog").close();
    task.notes = $("notesText").value;
    toast("Notes saved", "ok");
    await loadTasks();
  } catch (err) {
    showError("notesError", err.message);
  } finally {
    setDialogBusy("notesSave", false, "Save");
  }
}

// ---------- rename ----------

function openRenameDialog() {
  const task = state.task;
  if (!task) return;
  $("renameInput").value = task.title || "";
  showError("renameError", "");
  $("renameDialog").showModal();
  $("renameInput").select();
}

async function saveRename() {
  const task = state.task;
  if (!task) return;
  const title = $("renameInput").value.trim();
  if (!title) {
    showError("renameError", "The title cannot be empty.");
    return;
  }
  setDialogBusy("renameSave", true, "Saving…");
  try {
    await post(taskPath() + "/rename", { title: title });
    $("renameDialog").close();
    task.title = title;
    $("taskTitle").textContent = title;
    toast("Session renamed", "ok");
    await loadTasks();
  } catch (err) {
    showError("renameError", err.message);
  } finally {
    setDialogBusy("renameSave", false, "Rename");
  }
}

// ---------- diff ----------

let diffRequest = 0;

function closeDiff() {
  diffRequest++;
  $("diffPanel").hidden = true;
  $("expand").setAttribute("aria-pressed", "false");
  $("diffText").replaceChildren();
}

function openDiffDialog() {
  $("diffPanel").hidden = false;
  $("diffClose").focus();
  refreshDiff();
}

function highlight(node, code) {
  const tokens = /\/\/.*|"(?:[^"\\]|\\.)*"|'[^']*'|\b(?:const|let|var|func|function|return|if|else|for|range|type|struct|class|import|from|export|async|await|new|def|true|false|null|nil|\d+)\b/g;
  let offset = 0;
  for (const match of code.matchAll(tokens)) {
    const token = match[0];
    node.append(code.slice(offset, match.index), el("span", {
      class: token.startsWith("//") ? "muted" : /^['"]/.test(token) ? "literal" : "keyword",
    }, token));
    offset = match.index + token.length;
  }
  node.append(code.slice(offset));
}

function renderPatch(data) {
  const output = document.createDocumentFragment();
  let added = 0, removed = 0;
  for (const patch of (data.patch || "").trimEnd().split(/^(?=diff --git )/m)) {
    if (!patch) continue;
    const lines = patch.split("\n");
    const title = lines[0].replace(/^diff --git .*? b\//, "");
    const file = el("details", {open:""}, el("summary", {}, title));
    output.append(file);
    let before, after;
    for (const line of lines.slice(title === lines[0] ? 0 : 1)) {
      const hunk = line.match(/^@@ -(\d+)(?:,\d+)? \+(\d+)/);
      if (hunk) {
        before = Number(hunk[1]);
        after = Number(hunk[2]);
      }
      if (hunk || before === undefined || !/^[ +\-]/.test(line)) {
        if (!/^(index |--- |\+\+\+ )/.test(line)) file.append(el("div", {class:"meta"}, line));
        continue;
      }
      const add = line[0] === "+", del = line[0] === "-";
      if (add) added++;
      if (del) removed++;
      const number = del ? before : after;
      if (!add) before++;
      if (!del) after++;
      const code = el("code");
      highlight(code, line);
      file.append(el("div", {class:"line " + (add ? "add" : del ? "del" : "")},
        el("i", {}, number), code));
    }
  }
  $("counts").replaceChildren(el("span", {class:"plus"}, "+" + added), el("span", {class:"minus"}, " −" + removed));
  if (data.untracked) output.append(el("pre", {}, "Untracked files\n" + data.untracked));
  if (data.truncated) output.append(el("p", {}, "Diff truncated because it is too large."));
  if (!output.childNodes.length) output.append(el("p", {}, "No changes against base."));
  $("diffText").replaceChildren(output);
}

async function refreshDiff() {
  if (!state.task) return;
  const request = ++diffRequest;
  $("diffText").textContent = "Loading diff…";
  $("counts").textContent = $("diffMeta").textContent = "";
  try {
    const data = await api(taskPath() + "/diff");
    if (request !== diffRequest) return;
    renderPatch(data);
    $("diffMeta").textContent = "Worktree vs " + (data.base || state.task.base_branch);
  } catch (err) {
    if (request === diffRequest) $("diffText").textContent = err.message;
  }
}

// ---------- timeline ----------

async function openTimelineDialog() {
  const task = state.task;
  if (!task) return;
  $("timelineBody").textContent = "Loading timeline…";
  $("timelineMeta").textContent = "";
  $("timelineDialog").showModal();
  await refreshTimeline();
}

function timelineLine(ts) {
  const date = new Date(ts);
  if (Number.isNaN(date.getTime())) return "";
  return date.toLocaleString();
}

async function refreshTimeline() {
  const task = state.task;
  if (!task) return;
  const body = $("timelineBody");
  try {
    const data = await api(taskPath() + "/history");
    body.textContent = "";
    $("timelineMeta").textContent = data.task ? data.task.title : task.title;

    const sessions = el("div", { class: "timeline-section" }, el("h4", {}, "Sessions"));
    if (!data.sessions || !data.sessions.length) {
      sessions.append(el("p", { class: "muted" }, "No agent sessions yet."));
    }
    for (const session of data.sessions || []) {
      const ended = session.ended_at ? " → " + timelineLine(session.ended_at) : " · running";
      sessions.append(el("p", { class: "timeline-entry" },
        el("strong", {}, session.agent), " · session " + session.id,
        el("span", { class: "muted" }, " · " + timelineLine(session.started_at) + ended)));
    }
    body.append(sessions);

    const turns = el("div", { class: "timeline-section" }, el("h4", {}, "Conversation"));
    const visible = (data.turns || []).filter((turn) => !String(turn.role || "").startsWith("tool_"));
    if (!visible.length) {
      turns.append(el("p", { class: "muted" }, "No conversation turns recorded yet."));
    }
    for (const turn of visible.slice(-100)) {
      turns.append(el("div", { class: "timeline-turn" },
        el("div", { class: "timeline-turn-head" },
          el("strong", {}, turn.role), el("span", { class: "muted" }, " · " + timelineLine(turn.ts))),
        el("pre", { class: "timeline-content" }, turn.content || "")));
    }
    body.append(turns);

    const handoffs = el("div", { class: "timeline-section" }, el("h4", {}, "Handoffs"));
    if (!data.handoffs || !data.handoffs.length) {
      handoffs.append(el("p", { class: "muted" }, "No handoffs recorded yet."));
    }
    for (const handoff of data.handoffs || []) {
      const state = handoff.delivered_at ? "delivered" : "pending launch";
      handoffs.append(el("p", { class: "timeline-entry" },
        el("strong", {}, handoff.agent), el("span", { class: "muted" }, " · " + timelineLine(handoff.created_at) + " · " + state)));
    }
    body.append(handoffs);

    if (data.events && data.events.length) {
      const events = el("div", { class: "timeline-section" }, el("h4", {}, "Events"));
      for (const event of data.events.slice(-100)) {
        events.append(el("p", { class: "timeline-entry muted" },
          timelineLine(event.ts) + " · " + event.kind));
      }
      body.append(events);
    }
  } catch (err) {
    body.textContent = err.message;
    $("timelineMeta").textContent = "";
  }
}

// ---------- checkpoint ----------

async function saveCheckpoint() {
  const task = state.task;
  if (!task) return;
  try {
    const result = await post(taskPath() + "/workflow", { action: "checkpoint" });
    toast("Checkpoint saved at " + (result.checkpoint_path || "the task worktree"), "ok");
    await loadTasks();
  } catch (err) {
    toast("Checkpoint failed: " + err.message, "bad");
  }
}

// ---------- confirm dialog ----------

let confirmAction = null;
let confirmOkLabel = "Confirm";

function openConfirmDialog(title, message, options) {
  const settings = options || {};
  $("confirmTitle").textContent = title;
  $("confirmMessage").textContent = message;
  $("confirmForceRow").classList.toggle("hidden", !settings.force);
  $("confirmForce").checked = false;
  showError("confirmError", "");
  confirmOkLabel = settings.okLabel || "Confirm";
  $("confirmOk").textContent = confirmOkLabel;
  confirmAction = settings.onConfirm || null;
  $("confirmDialog").showModal();
}

async function confirmDialogOk() {
  const action = confirmAction;
  confirmAction = null;
  if (!action) {
    $("confirmDialog").close();
    return;
  }
  setDialogBusy("confirmOk", true, "Working…");
  try {
    await action($("confirmForce").checked);
    $("confirmDialog").close();
  } catch (err) {
    showError("confirmError", err.message);
  } finally {
    setDialogBusy("confirmOk", false, confirmOkLabel);
  }
}

// ---------- stop agent ----------

function stopAgent() {
  const task = state.task;
  if (!task) return;
  openConfirmDialog(
    "Stop agent",
    "Stop the agent for '" + task.title + "'? Its final output is saved to the session history.",
    { okLabel: "Stop", onConfirm: async () => {
      try {
        await post(taskPath() + "/stop", {});
        toast("Agent stopped", "ok");
        await loadTasks();
        renderStatusRow();
      } catch (err) {
        toast("Stop failed: " + err.message, "bad");
        throw err;
      }
    } },
  );
}

// ---------- archive / reopen / cleanup ----------

// archiveTask stops the agent and archives the session, keeping the worktree.
async function archiveTask() {
  const task = state.task;
  if (!task) return;
  openConfirmDialog(
    "Archive session",
    "Archive '" + task.title + "'? The agent is stopped and its history is saved; the worktree is kept.",
    { okLabel: "Archive", onConfirm: async () => {
      try {
        const projectID = state.project.id;
        const updated = await post(taskPath() + "/workflow", { action: "archive", stop_agent: true });
        updateOpenTask(projectID, updated);
        toast("Session archived", "ok");
        if (state.project?.id === projectID && state.task?.id === task.id) {
          exitFullscreen();
          setSessionView(state.sessionView);
          if ($("confirmDialog").open)
            $("confirmDialog").addEventListener("close", () => $("boardNewSession").focus(), {once:true});
        }
        await loadTasks();
      } catch (err) {
        toast("Archive failed: " + err.message, "bad");
        throw err;
      }
    } },
  );
}

// reopenTask restores an archived session and its worktree.
async function reopenTask() {
  const task = state.task;
  if (!task) return;
  try {
    const projectID = state.project.id;
    const updated = await post(taskPath() + "/workflow", { action: "reopen" });
    updateOpenTask(projectID, updated);
    toast("Session reopened", "ok");
    await loadTasks();
    renderStatusRow();
  } catch (err) {
    toast("Reopen failed: " + err.message, "bad");
  }
}

function cleanupTask() {
  const task = state.task;
  if (!task) return;
  openConfirmDialog(
    "Clean up session",
    "Archive '" + task.title + "' and remove its worktree? The session is archived and can be reopened later.",
    { okLabel: "Clean up", force: true, onConfirm: async (force) => {
      try {
        const projectID = state.project.id;
        const updated = await post(taskPath() + "/workflow", { action: "cleanup", force: force, stop_agent: true });
        updateOpenTask(projectID, updated);
        toast("Session cleaned up", "ok");
        await loadTasks();
        renderStatusRow();
      } catch (err) {
        toast("Cleanup failed: " + err.message, "bad");
        throw err;
      }
    } },
  );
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
  $("app").classList.remove("locked");
  workspace.enable(session);
  $("logoutBtn").classList.toggle("hidden", !state.authRequired);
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
$("listModeBtn").addEventListener("click", () => setSessionView("list"));
$("boardModeBtn").addEventListener("click", () => setSessionView("board"));
$("returnBoardBtn").addEventListener("click", () => setSessionView(state.sessionView));
$("firstProject").onclick = openPicker;
$("attention").onclick = event => {
  const button = event.currentTarget;
  button.setAttribute("aria-pressed", String(button.getAttribute("aria-pressed") !== "true"));
  renderTasks();
};
$("jumpLane").onchange = event => {
  if (!event.target.value) return;
  const toggle = $("board-lane-" + event.target.value);
  toggle.focus();
  toggle.closest(".board-lane").scrollIntoView({ block: "nearest", inline: "start" });
  event.target.value = "";
};
$("actionsMenu").onkeydown = event => {
  const items = [...event.currentTarget.children];
  const i = items.indexOf(document.activeElement);
  const next = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: items.length - 1 }[event.key];
  if (next === undefined) return;
  event.preventDefault();
  items[(next + items.length) % items.length].focus();
};
$("scrim").addEventListener("click", closeDrawer);
$("search").addEventListener("input", renderTasks);
$("projectList").addEventListener("change", event => {
  const id = Number(event.target.value);
  if (id && id !== state.project?.id) selectProject(id);
  else {
    selection++;
    renderTasks();
    loadTasks(true);
    scheduleTaskPolling();
  }
});

$("addProjectBtn").addEventListener("click", openPicker);
$("pickerClose").addEventListener("click", () => $("pickerDialog").close());
$("pickerChoose").addEventListener("click", () => addProjectAt(pickerPath));
$("pickerAddManual").addEventListener("click", () => addProjectAt($("pickerManual").value.trim()));
$("pickerManual").addEventListener("keydown", (event) => {
  if (event.key === "Enter") {
    event.preventDefault();
    addProjectAt($("pickerManual").value.trim());
  }
});

$("removeProjectBtn").addEventListener("click", () => openRemoveDialog(state.project));
$("removeClose").addEventListener("click", () => $("removeDialog").close());
$("removeCancel").addEventListener("click", () => $("removeDialog").close());
$("removeConfirmInput").addEventListener("input", (event) => {
  const name = removalTarget ? baseName(removalTarget.root) : "";
  $("removeConfirmBtn").disabled = event.target.value !== name;
});
$("removeConfirmBtn").addEventListener("click", confirmRemove);
$("removeDialog").addEventListener("cancel", event => {
  if (removingProject) event.preventDefault();
});

$("backBtn").addEventListener("click", toggleDrawer);
$("fullscreenBtn").addEventListener("click", toggleFullscreen);
$("actionsBtn").addEventListener("click", (event) => {
  event.stopPropagation();
  openActionsMenu();
});
document.addEventListener("click", (event) => {
  if (!$("actionsWrap").contains(event.target)) closeActionsMenu();
});
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape") {
    closeActionsMenu();
    if (!$("diffPanel").hidden && $("diffPanel").contains(event.target)) {
      closeDiff();
      $("showDiff").focus();
    }
  }
});

let sessionOptionsRequest = 0;
let sessionOptions = null;
let creatingSession = false;

function syncCustomBase() {
  const custom = !sessionOptions?.no_worktree && $("sessionBase").value === "custom";
  $("sessionCustomField").classList.toggle("hidden", !custom);
  $("sessionCustomBase").disabled = !custom;
  $("sessionCustomBase").required = custom;
}

async function loadSessionOptions() {
  const request = ++sessionOptionsRequest;
  const id = $("sessionProject").value;
  sessionOptions = null;
  $("sessionFields").disabled = $("sessionCreate").disabled = true;
  $("sessionRetry").classList.add("hidden");
  $("sessionStatus").textContent = id ? "Loading project options…" : "";
  $("sessionError").textContent = "";
  $("sessionCustomBase").value = "";
  $("sessionCustomField").classList.add("hidden");
  $("sessionBase").replaceChildren();
  $("sessionAgent").replaceChildren();
  if (!id) return;
  try {
    const options = await api("/api/projects/" + id + "/branches");
    if (request !== sessionOptionsRequest || !$("newSessionDialog").open) return;
    sessionOptions = options;
    const agent = $("sessionAgent");
    agent.replaceChildren(...options.agents.map(name => el("option", {value: name}, name)));
    if (options.agents.includes(options.default_agent)) agent.value = options.default_agent;

    $("sessionBaseField").classList.toggle("hidden", Boolean(options.no_worktree));
    const base = $("sessionBase");
    base.replaceChildren(el("option", {value: ""},
      options.default_branch ? "Default (" + options.default_branch + ")" : "Default"));
    if (!options.no_worktree) {
      for (const [names, label, prefix] of [
        [options.branches.local, "Local branches", "refs/heads/"],
        [options.branches.remote, "Remote branches", "refs/remotes/"],
      ]) {
        if (!names.length) continue;
        base.append(el("optgroup", {label}, ...names.map(name => el("option", {value: prefix + name}, name))));
      }
      base.append(el("option", {value: "custom"}, "Custom ref…"));
    }
    syncCustomBase();
    $("sessionFields").disabled = $("sessionCreate").disabled = false;
    if (options.branch_error) {
      $("sessionError").textContent = "Could not list branches. Retry or enter a custom ref.";
      $("sessionRetry").classList.remove("hidden");
    }
  } catch (err) {
    if (request !== sessionOptionsRequest || !$("newSessionDialog").open) return;
    $("sessionError").textContent = err.message;
    $("sessionRetry").classList.remove("hidden");
  } finally {
    if (request === sessionOptionsRequest) $("sessionStatus").textContent = "";
  }
}

function openNewSession() {
  if (creatingSession) return;
  $("newSessionForm").reset();
  const project = $("sessionProject");
  project.replaceChildren(el("option", {value: ""}, "Select a project"),
    ...state.projects.map(p => el("option", {value: p.id}, p.root)));
  project.value = $("projectList").value || "";
  $("newSessionDialog").showModal();
  loadSessionOptions();
}
$("newSessionBtn").addEventListener("click", openNewSession);
$("boardNewSession").addEventListener("click", openNewSession);
$("sessionProject").addEventListener("change", loadSessionOptions);
$("sessionRetry").addEventListener("click", loadSessionOptions);
$("sessionBase").addEventListener("change", () => {
  syncCustomBase();
  if (!$("sessionCustomBase").disabled) $("sessionCustomBase").focus();
});

for (const id of ["cancelSessionBtn", "sessionClose"]) {
  $(id).addEventListener("click", () => $("newSessionDialog").close());
}
$("newSessionDialog").addEventListener("cancel", event => {
  if (creatingSession) event.preventDefault();
});

$("newSessionForm").addEventListener("submit", async (event) => {
  event.preventDefault();
  if (creatingSession || !sessionOptions) return;
  const customRef = $("sessionCustomBase");
  const selectedBase = $("sessionBase").value;
  const useCustomRef = !sessionOptions.no_worktree && selectedBase === "custom";
  const base = useCustomRef ? customRef.value.trim() : selectedBase;
  if (useCustomRef && !base) {
    $("sessionError").textContent = "Enter a custom Git ref.";
    customRef.focus();
    return;
  }
  const id = Number($("sessionProject").value);
  const controls = ["sessionProject", "sessionFields", "sessionCreate", "sessionRetry", "cancelSessionBtn", "sessionClose"];
  creatingSession = true;
  for (const control of controls) $(control).disabled = true;
  $("sessionError").textContent = "";
  $("sessionStatus").textContent = "Creating session…";
  try {
    const result = await post("/api/projects/" + id + "/tasks", {
      title: $("sessionTitle").value,
      agent: $("sessionAgent").value,
      base: sessionOptions.no_worktree ? "" : base,
      prompt: $("sessionPrompt").value,
    });
    if (!$("newSessionDialog").open) return;
    $("newSessionDialog").close();
    if (result.warning) toast(result.warning, "bad");
    $("search").value = "";
    if (state.project?.id === id) {
      await loadTasks();
      if (state.project?.id === id) openDetail(result);
    } else {
      await selectProject(id, result.id);
    }
  } catch (err) {
    if ($("newSessionDialog").open) $("sessionError").textContent = err.message;
  } finally {
    creatingSession = false;
    for (const control of controls) $(control).disabled = false;
    $("sessionStatus").textContent = "";
  }
});

$("exitFullscreen").addEventListener("click", exitFullscreen);
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape" && !event.target.closest("#terminal, #shellScreens, #desktopScreen") && !$("newSessionDialog").open && isFullscreen()) exitFullscreen();
});

// ---------- action dialogs ----------

$("switchClose").addEventListener("click", () => $("switchDialog").close());
$("switchCancel").addEventListener("click", () => $("switchDialog").close());
$("switchConfirm").addEventListener("click", confirmSwitch);
$("switchAgent").addEventListener("change", updateSwitchHint);
$("switchMode").addEventListener("change", updateSwitchHint);

$("prCancel").addEventListener("click", () => {
  if (prSubmission) prSubmission.abort();
  else $("prDialog").close();
});
$("prDialog").addEventListener("cancel", (event) => {
  if (prSubmission) {
    event.preventDefault();
    prSubmission.abort();
  }
});
$("notesClose").addEventListener("click", () => $("notesDialog").close());
$("notesCancel").addEventListener("click", () => $("notesDialog").close());
$("notesSave").addEventListener("click", saveNotes);

$("renameClose").addEventListener("click", () => $("renameDialog").close());
$("renameCancel").addEventListener("click", () => $("renameDialog").close());
$("renameSave").addEventListener("click", saveRename);
$("renameInput").addEventListener("keydown", (event) => {
  if (event.key === "Enter") {
    event.preventDefault();
    saveRename();
  }
});

const expandPath = "M4 10V4h6m4 16h6v-6M4 4l6 6m10 10-6-6";
const panelPath = "M3 4h18v16H3zM9 4v16";
const terminalPath = "M4 4h16a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2ZM6 9l3 3-3 3m6 0h5";
const icons = {
  logoutBtn: "M10 4H5a2 2 0 0 0-2 2v12a2 2 0 0 0 2 2h5M9 12h12m-5-5 5 5-5 5",
  taskTerminal: terminalPath,
  showDiff: "M6 3h12a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2ZM9 8h6m-3-3v6m-3 5h6",
  actionsBtn: "M5 12h.01M12 12h.01M19 12h.01",
  menuBtn: panelPath, backBtn: panelPath, fullscreenBtn: expandPath, expand: expandPath,
  returnBoardBtn: "M20 12H4m7-7-7 7 7 7",
  newSessionBtn: "M12 5H4v15h15v-8M11 13l1-4 7-7 3 3-7 7z",
  addProjectBtn: "M2 5h7l2 3h11v12H2zM9 14h6m-3-3v6",
  diffClose: "M6 6l12 12M18 6L6 18",
  diffRefresh: "M20 10a8 8 0 1 0 0 5M20 4v6h-6",
  wrap: "M3 5h18M3 11h14a4 4 0 0 1 0 8h-5m3-3-3 3 3 3M3 17h4",
};
for (const [id, path] of Object.entries(icons)) {
  const button = $(id);
  button.title = button.getAttribute("aria-label");
  button.replaceChildren(svgIcon(path));
}

for (const close of document.querySelectorAll('dialog .icon-btn[aria-label="Close"]')) {
  close.replaceChildren(svgIcon(icons.diffClose));
}

const labeledIcons = {
  boardNewSession: "M12 5v14M5 12h14",
  firstProject: icons.addProjectBtn,
  listModeBtn: "M4 6h.5M4 12h.5M4 18h.5M9 6h11M9 12h11M9 18h11",
  boardModeBtn: "M3 4h18v16H3zM9 4v16m6-16v16",
  attention: "M3 4h18v13H9l-5 4v-4H3zM12 7v3m0 3h.01",
};
for (const [id, path] of Object.entries(labeledIcons)) {
  const button = $(id);
  button.classList.add("icon-label");
  button.prepend(svgIcon(path));
}

function svgIcon(path) {
  const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  svg.setAttribute("aria-hidden", "true");
  svg.setAttribute("viewBox", "0 0 24 24");
  const shape = document.createElementNS(svg.namespaceURI, "path");
  shape.setAttribute("d", path);
  svg.append(shape);
  return svg;
}
$("taskTerminal").onclick = () => {
  if (state.task) workspace.openTerminal({path: taskPath() + "/terminal/stream", title: state.task.title});
};
$("showDiff").onclick = () => $("diffPanel").hidden ? openDiffDialog() : closeDiff();
$("diffClose").onclick = closeDiff;
for (const id of ["wrap", "expand"]) {
  $(id).onclick = () => $(id).setAttribute("aria-pressed", String($(id).getAttribute("aria-pressed") !== "true"));
}
initSplitter("diffPanel", -1);
$("diffRefresh").addEventListener("click", refreshDiff);

$("timelineClose").addEventListener("click", () => $("timelineDialog").close());
$("timelineDone").addEventListener("click", () => $("timelineDialog").close());
$("timelineRefresh").addEventListener("click", refreshTimeline);

$("confirmClose").addEventListener("click", () => { confirmAction = null; $("confirmDialog").close(); });
$("confirmCancel").addEventListener("click", () => { confirmAction = null; $("confirmDialog").close(); });
$("confirmOk").addEventListener("click", confirmDialogOk);

const shells = createShellManager();
const workspace = createWorkspace();

initSplitter();
initTouchKeyboard();
boot();
