"use strict";

(() => {
  const dialog = $("commands"), query = $("commandQuery"), results = $("commandResults");
  const back = $("returnKey"), letters = $("letters");
  back.value = localStorage.getItem("maestro.returnKey") || (/Win/.test(navigator.platform) ? "Ctrl+Backtick" : "Ctrl+Esc");
  letters.checked = localStorage.getItem("maestro.letters") !== "false";
  back.onchange = () => localStorage.setItem("maestro.returnKey", back.value);
  letters.onchange = () => localStorage.setItem("maestro.letters", letters.checked);
  const all = selector => Array.from(document.querySelectorAll(selector));
  const visible = node => node.getClientRects().length && getComputedStyle(node).visibility !== "hidden";
  const embedded = node => node.closest?.("#terminal, #shellScreens .xterm, #browserScreen, #browserTyping");
  const rows = "[data-session], [data-overview], [data-board-session]";
  const views = {shell:"Maestro", hostPanel:"Terminal", hostBrowser:"Browser"};
  const taskKeys = {
    "Switch agent…":"a", "Restart fresh":"R", "Timeline":"h", "Notes…":"n",
    "Rename…":",", "Save checkpoint":"C", "Stop agent":"x", Archive:"d",
    Reopen:"u", Push:"p", "Create PR":"P", "Merge PR":"m",
  };
  const display = key => /^[A-Z]$/.test(key) ? "Shift+" + key : key;
  for (const [id,key] of Object.entries({
    newSessionBtn:"c", boardNewSession:"c", listModeBtn:"l", boardModeBtn:"b",
    actionsBtn:"o", fullscreenBtn:"f", showDiff:"D", taskTerminal:"t", addShell:"c",
  })) {
    const button = $(id);
    button.title = (button.title || button.getAttribute("aria-label") || button.textContent) + " (" + display(key) + ")";
  }
  function annotate() {
    for (const item of all("#actionsMenu button, #taskActions button")) {
      const key = taskKeys[item.getAttribute("aria-label") || item.firstChild.textContent];
      if (!key) continue;
      if (item.matches(".menu-item")) item.append(el("kbd", {}, display(key)));
      else item.title += " (" + display(key) + ")";
    }
  }
  new MutationObserver(annotate).observe($("actionsMenu"), {childList:true});
  function cycle(items, current, delta) {
    const i = items.indexOf(current);
    return items[((i < 0 && delta < 0 ? 0 : i) + delta + items.length) % items.length];
  }
  function revealSessions() {
    if (!state.task) return;
    if (isNarrow() ? !$("sidebar").classList.contains("open") : $("app").classList.contains("collapsed")) toggleDrawer();
  }
  function navigate(delta, horizontal = false) {
    revealSessions();
    let items = all(rows).filter(visible);
    const current = document.activeElement.closest(rows) || $("taskList").querySelector('[aria-current="true"]');
    const lane = current?.closest(".board-lane");
    if (lane) {
      const column = items.filter(item => lane.contains(item));
      if (horizontal) {
        const next = cycle([...new Set(items.map(item => item.closest(".board-lane")))], lane, delta);
        const cards = items.filter(item => next.contains(item));
        return cards[Math.min(column.indexOf(current), cards.length - 1)]?.focus();
      }
      items = column;
    }
    cycle(items, current, delta)?.focus();
  }
  function returnFocus() {
    exitFullscreen();
    const pane = workspace.active();
    if (pane === "hostPanel") ($("shellTabs").querySelector('[aria-selected=true]') || $("addShell")).focus();
    else if (pane === "hostBrowser") document.querySelector('#viewTabs [aria-controls="hostBrowser"]').focus();
    else $("taskTitle").focus();
  }
  let hintTimer;
  function hideHint() {
    clearTimeout(hintTimer);
    $("returnHint").hidden = true;
  }
  document.addEventListener("focusin", e => {
    hideHint();
    if (!embedded(e.target)) return;
    $("returnHint").textContent = back.value + " · Return to Maestro";
    $("returnHint").hidden = false;
    hintTimer = setTimeout(hideHint, 1800);
  });
  document.addEventListener("focusout", hideHint);
  document.addEventListener("keydown", hideHint, true);

  // Resolve commands against the current controls, including feature and lifecycle gates.
  function commands(origin, includeTargets) {
    const list = [];
    const pane = workspace.active();
    function add(key, label, run, group = views[pane]) {
      list.push({key, label, run, group});
    }
    const click = (key, label, id) => add(key, label, () => $(id).click());
    add("?", "Keyboard shortcuts", () => open("help"), "General");
    add(":", "Command palette", () => open("all"), "General");
    add("w", "Switch session", () => open("sessions"), "General");
    const enabled = workspace.enabledViews();
    Object.keys(views).forEach((id, index) => {
      if (!enabled.includes(id)) return;
      add(String(index + 1), "Open " + views[id], () => workspace.activate(id), "Workspace");
      const menu = document.querySelector('#viewTabs [aria-controls="' + id + '"]').nextSibling;
      if (visible(menu)) add("", views[id] + " layout", () => menu.click(), "Workspace");
    });
    if (pane === "hostPanel") {
      const tabs = Array.from($("shellTabs").children);
      const tab = origin.closest("#shellTabs > div") || $("shellTabs").querySelector('[aria-selected=true]')?.parentNode;
      click("c", "New terminal", "addShell");
      if (tab) {
        add("d", "Close terminal · " + tab.firstChild.textContent, () => tab.lastChild.click());
        add("F2", "Rename terminal", () => shells.rename(tab));
        for (const delta of [-1,1]) {
          add(delta < 0 ? "[" : "]", delta < 0 ? "Previous terminal" : "Next terminal",
            () => cycle(tabs, tab, delta).firstChild.click());
          add(delta < 0 ? "Shift+ArrowLeft" : "Shift+ArrowRight", "Move terminal " + (delta < 0 ? "left" : "right"), () => shells.move(tab, delta));
        }
      }
    } else {
      for (const delta of [-1,1]) if (enabled.length > 1)
        add(delta < 0 ? "[" : "]", delta < 0 ? "Previous workspace" : "Next workspace",
          () => workspace.activate(cycle(enabled, pane, delta)));
    }
    if (pane === "hostBrowser") {
      if (!$("browserAddress").disabled) add("/", "Focus address", () => { $("browserAddress").focus(); $("browserAddress").select(); });
      for (const btn of all("[data-browser], #browserStart, #browserEnd").filter(visible))
        if (!btn.disabled) add(btn.dataset.browser === "reload" ? "r" : "", btn.getAttribute("aria-label") || btn.textContent, () => btn.click());
      if ($("browserScreen").tabIndex === 0) add("", "Focus remote page", () => $("browserScreen").focus());
    }
    if (pane === "shell") {
      add("", "Add project", openPicker);
      for (const id of ["removeProjectBtn","removeUnavailableProjectBtn"]) if (visible($(id))) click("", "Remove project", id);
      if (state.projects.length) add("c", "Create session", openNewSession);
      if (state.project) {
        add("s", "Toggle sidebar", toggleDrawer);
        add("/", "Search sessions", () => {
          revealSessions();
          $("search").focus();
          $("search").select();
        });
        add("b", "Board view", () => setSessionView("board"));
        add("l", "List view", () => setSessionView("list"));
        add("j", "Next session", () => navigate(1));
        add("k", "Previous session", () => navigate(-1));
        add("i", "Next session needing input", () => {
          const waiting = sessions().filter(([p,t]) => activity[p.id]?.[t.id] === "needs_input");
          const next = cycle(waiting, waiting.find(([p,t]) => p.id === state.project.id && t.id === state.task?.id), 1);
          if (next) openSession(...next);
          else toast("No sessions need input");
        });
      }
      if (state.task && !origin.closest(rows)) {
        click("o", "Session actions", "actionsBtn");
        click("f", "Toggle fullscreen", "fullscreenBtn");
        if (!$("taskTerminal").hidden) click("t", "Open worktree terminal", "taskTerminal");
        if (!$("showDiff").hidden) click("D", "Toggle diff", "showDiff");
        for (const btn of all("#taskActions button, #actionsMenu button")) {
          const label = btn.getAttribute("aria-label") || btn.firstChild.textContent;
          if (label.startsWith("Diff against") || list.some(c => c.label === label)) continue;
          const taskID = state.task.id, projectID = state.project.id;
          add(taskKeys[label] || "", label, () => {
            // Polling may have replaced the buttons while the palette was open.
            const current = all("#taskActions button, #actionsMenu button").find(item =>
              (item.getAttribute("aria-label") || item.firstChild.textContent) === label);
            if (state.project?.id === projectID && state.task?.id === taskID && current) current.click();
            else toast("Action no longer available");
          }, state.task.title);
        }
      }
    }
    if (includeTargets) {
      if (state.authRequired) click("", "Sign out", "logoutBtn");
      for (const p of state.projects) add("", p.root, () => {
        workspace.activate("shell");
        $("projectList").value = p.id;
        selectProject(p.id);
      }, "Project");
      list.push(...sessionCommands());
      for (const btn of all("#shellTabs [role=tab]")) add("", btn.textContent, () => {
        workspace.activate("hostPanel");
        btn.click();
      }, "Shell");
    }
    return list;
  }
  function sessionCommands() {
    return sessions().map(([project, task]) => ({
      key:"", label:task.title + " · " + baseName(project.root), group:"Session",
      run() {
        workspace.activate("shell");
        openSession(project, task);
      },
    }));
  }
  function sessions() {
    return state.projects.flatMap(p => (p.id === state.project?.id ? state.tasks : p.tasks || []).map(t => [p,t]));
  }
  function matches(text, pattern) {
    let i = -1;
    return [...pattern].every(ch => (i = text.indexOf(ch, i+1)) >= 0);
  }
  function open(mode) {
    const origin = document.activeElement;
    const options = mode === "sessions" ? sessionCommands() :
      commands(origin, mode !== "help").filter(c => mode !== "help" || c.key);
    $("commandTitle").textContent = {sessions:"Switch session", help:"Keyboard shortcuts · " + back.value + " returns to Maestro", all:"Commands"}[mode];
    query.value = "";
    const originalRow = origin.closest(rows);
    if (originalRow) {
      const id = originalRow.dataset.session || originalRow.dataset.overview || originalRow.dataset.boardSession;
      dialog.addEventListener("close", () => {
        if (document.activeElement === document.body)
          all(rows).find(row => visible(row) && Object.values(row.dataset).includes(id))?.focus();
      }, {once:true});
    }
    let index;
    function highlight(i) {
      const items = Array.from(results.children);
      if (!items.length) return;
      items[index]?.classList.remove("current");
      index = (i + items.length) % items.length;
      items[index].classList.add("current");
      items[index].scrollIntoView({block:"nearest"});
      query.setAttribute("aria-activedescendant", items[index].id);
    }
    query.oninput = () => {
      const pattern = query.value.toLowerCase().trim();
      query.removeAttribute("aria-activedescendant");
      results.replaceChildren();
      for (const c of options) {
        if (!matches((c.label + " " + c.group).toLowerCase(), pattern)) continue;
        results.append(el("button", {id:"cmd-" + results.childElementCount, tabindex:-1, onclick:event => {
          event.stopPropagation();
          dialog.close();
          c.run();
        }}, el("small", {}, c.group), el("span", {}, c.label), el("kbd", {}, display(c.key))));
      }
      if (!results.childElementCount) results.textContent = "No matches";
      highlight(0);
    };
    query.onkeydown = e => {
      if (e.isComposing || !["ArrowDown","ArrowUp","Enter"].includes(e.key)) return;
      e.preventDefault();
      if (e.key === "Enter") results.children[index]?.click();
      else highlight(index + (e.key === "ArrowDown" ? 1 : -1));
    };
    dialog.showModal();
    query.focus();
    query.oninput();
  }
  $("shortcutHelp").onclick = () => open("help");
  $("commandClose").onclick = () => dialog.close();
  function consume(e) {
    e.preventDefault();
    e.stopImmediatePropagation();
  }
  document.addEventListener("keydown", e => {
    if (e.isComposing || e.defaultPrevented || !workspace.enabledViews().length) return;
    const node = e.target;
    const modal = node.closest("dialog[open]") || document.querySelector("dialog[open]");
    if (modal) {
      if (e.key === "Escape" && modal.requestClose && !e.repeat) {
        consume(e);
        modal.requestClose();
      }
      if ((e.ctrlKey || e.metaKey) && e.key === "s") {
        for (const name of ["notes","rename"]) if ($(name+"Dialog").open) {
          consume(e);
          $(name+"Save").click();
        }
      }
      return;
    }
    if (embedded(node)) {
      const chord = (e.ctrlKey ? "Ctrl+" : "") + (e.shiftKey ? "Shift+" : "") +
        (e.key === "Escape" ? "Esc" : e.code === "Backquote" ? "Backtick" : e.key);
      if (!e.altKey && !e.metaKey && chord === back.value) {
        consume(e);
        returnFocus();
      }
      return;
    }
    if (node.closest("input,textarea,select,[contenteditable]")) {
      if (node === $("browserAddress") && e.key === "Escape") {
        consume(e);
        returnFocus();
      }
      if (node === $("search") && ["Enter","ArrowDown","Escape"].includes(e.key)) {
        consume(e);
        if (e.key === "Escape") (state.task ? $("taskTitle") : $("boardNewSession")).focus();
        else all(rows).find(visible)?.focus();
      }
      return;
    }
    if (node.closest("#actionsMenu,#viewMenu")) return;
    if ((e.ctrlKey || e.metaKey) && e.key === "k" && !e.altKey) {
      consume(e);
      open("all");
      return;
    }
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === "Escape") {
      if (e.repeat) return consume(e);
      if (isFullscreen() || !$("actionsMenu").hidden || node.closest("#diffPanel")) return;
      if ($("sidebar").classList.contains("open")) closeDrawer();
      else if (workspace.focused("shell") && state.task) setSessionView(state.sessionView);
      return;
    }
    if (node.closest(rows) && (["ArrowDown","ArrowUp","Home","End"].includes(e.key) ||
        (node.closest(".board-lane") && ["ArrowLeft","ArrowRight"].includes(e.key)))) {
      consume(e);
      if (["Home","End"].includes(e.key)) all(rows).filter(visible).at(e.key === "Home" ? 0 : -1)?.focus();
      else navigate(["ArrowDown","ArrowRight"].includes(e.key) ? 1 : -1, ["ArrowLeft","ArrowRight"].includes(e.key));
      return;
    }
    if (e.key === "Enter" && node.matches("#taskTitle, #viewTabs button:first-child")) {
      if (node.id === "taskTitle") {
        consume(e);
        termState.inst?.focus();
      } else if (node.closest(".selected") && workspace.focused("hostBrowser") && $("browserScreen").tabIndex === 0) {
        consume(e);
        $("browserScreen").focus();
      }
      return;
    }
    if (isFullscreen() || (!letters.checked && e.key.length === 1)) return;
    if (e.key.length !== 1 && e.key !== "F2" && !(e.shiftKey && ["ArrowLeft","ArrowRight"].includes(e.key))) return;
    // Caps Lock changes event.key, but must never enable Shift-only actions.
    let key = e.key;
    if (/^[a-zA-Z]$/.test(key)) key = e.shiftKey ? key.toUpperCase() : key.toLowerCase();
    else if (e.shiftKey && key.startsWith("Arrow")) key = "Shift+" + key;
    const cmd = commands(node, false).find(c => c.key === key);
    if (!cmd) return;
    consume(e);
    if (!e.repeat || ["j","k"].includes(key)) cmd.run();
  }, true);
})();
