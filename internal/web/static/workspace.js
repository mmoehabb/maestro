// Panes stay mounted. CSS order changes without reparenting live xterm instances.
function createWorkspace() {
  const root = $("workspace"), menu = $("viewMenu");
  const names = {shell: "Maestro", hostPanel: "Terminal", hostBrowser: "Browser"};
  const paths = {
    shell: panelPath,
    hostPanel: terminalPath,
    hostBrowser: "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M2 12h20M12 2q-9 10 0 20 9-10 0-20",
  };
  const tabs = {}, dividers = [];
  const min = 320, gap = 8;
  let layout = ["shell"], active = "shell", widths = [1];
  let enabled = false, maximized = false, browserStarted = false, dragged, preview;
  const compact = () => root.clientWidth <= 880 || !fits(layout.length);
  const fits = n => root.clientWidth >= min * n + gap * (n - 1);

  function focus(id) {
    active = id;
    for (const [key, tab] of Object.entries(tabs)) {
      tab.classList.toggle("selected", key === id);
      tab.firstChild.setAttribute("aria-pressed", String(key === id));
    }
    syncTouchKeyboard();
  }

  function render(terminalTarget) {
    const full = isFullscreen();
    $("viewBar").hidden = full || !enabled;
    const single = compact();
    const visible = full ? ["shell"] : maximized || single ? [active] : layout;
    for (const [id, tab] of Object.entries(tabs)) {
      const index = visible.indexOf(id);
      $(id).hidden = index < 0;
      $(id).style.order = 2 * index;
      $(id).style.flexGrow = visible.length === 1 ? 1 : widths[index] || 0;
      tab.classList.toggle("visible", index >= 0);
      tab.lastChild.hidden = single || (layout.length === 1 && id === active);
    }
    dividers.forEach((bar, i) => {
      bar.hidden = i >= visible.length - 1;
      if (!bar.hidden) {
        bar.setAttribute("aria-label", "Resize " + names[visible[i]] + " and " + names[visible[i + 1]]);
        bar.setAttribute("aria-valuenow", Math.round(100 * $(visible[i]).offsetWidth / root.clientWidth));
      }
    });
    focus(active);
    if (visible.includes("hostPanel")) shells.show(terminalTarget);
    if (visible.includes("hostBrowser") && !browserStarted) {
      browserStarted = true;
      hostBrowserUI.open();
    }
  }

  function activate(id, terminalTarget) {
    if (layout.length === 1) layout = [id];
    else if (!compact() && !maximized && !layout.includes(id)) {
      layout[Math.max(0, layout.indexOf(active))] = id;
    }
    active = id;
    render(terminalTarget);
    if (id === "hostPanel") shells.focus();
    else if (id === "hostBrowser") ($("browserStart").hidden ? $("browserAddress") : $("browserStart")).focus();
    else if (termState.inst && !mobileTerminal.matches) termState.inst.focus();
    else tabs[id].firstChild.focus();
  }

  function arrange(next, id) {
    layout = next;
    widths = layout.map(() => 1);
    maximized = false;
    activate(id);
  }

  function canPlace(id) {
    return !compact() && fits(layout.length + Number(!layout.includes(id)));
  }

  function place(id, target, right) {
    if (!canPlace(id) || id === target) return;
    const next = layout.filter(key => key !== id);
    const index = next.indexOf(target);
    if (index < 0) return;
    next.splice(index + Number(right), 0, id);
    arrange(next, id);
  }

  const nativePopover = typeof menu.showPopover === "function" && typeof menu.hidePopover === "function";
  let menuTrigger;
  function closeMenu() {
    if (nativePopover) menu.hidePopover();
    else menu.hidden = true;
  }

  if (!nativePopover) {
    menu.removeAttribute("popover");
    menu.hidden = true;
    document.addEventListener("pointerdown", event => {
      if (!menu.contains(event.target)) closeMenu();
    });
    document.addEventListener("focusin", event => {
      if (!menu.contains(event.target)) closeMenu();
    });
    menu.addEventListener("keydown", event => {
      if (event.key !== "Escape") return;
      closeMenu();
      menuTrigger.focus();
    });
  }

  function options(id, trigger) {
    closeMenu();
    menu.replaceChildren();
    function action(label, enabled, run) {
      const button = document.createElement("button");
      button.textContent = label;
      button.disabled = !enabled;
      button.onclick = () => {
        closeMenu();
        run();
      };
      menu.append(button);
    }
    const target = layout.includes(active) ? active : layout[0];
    for (const right of [false, true]) {
      const anchor = id === target ? layout[right ? layout.length - 1 : 0] : target;
      action(right ? "Open Right" : "Open Left", canPlace(id) && id !== anchor, () => place(id, anchor, right));
    }
    action(maximized ? "Restore" : "Maximize", maximized || layout.length > 1, () => {
      maximized = !maximized;
      activate(maximized ? id : target);
    });
    action("Hide", layout.includes(id) && layout.length > 1 && !compact(), () => {
      const next = layout.filter(key => key !== id);
      arrange(next, next.includes(active) ? active : next[0]);
    });
    if (nativePopover) menu.showPopover({source: trigger});
    else {
      menuTrigger = trigger;
      menu.hidden = false;
    }
    const rect = trigger.getBoundingClientRect();
    menu.style.left = Math.max(0, Math.min(rect.left, innerWidth - menu.offsetWidth)) + "px";
    menu.style.top = rect.bottom + "px";
    menu.querySelector("button:enabled")?.focus();
  }

  function clearPreview() {
    preview?.removeAttribute("data-drop");
    preview = null;
  }

  for (const [id, name] of Object.entries(names)) {
    const pane = $(id);
    const tab = tabs[id] = document.createElement("div");
    const button = document.createElement("button");
    button.append(svgIcon(paths[id]), name);
    button.setAttribute("aria-controls", id);
    button.onclick = () => activate(id);
    button.draggable = true;
    button.title = "Select " + name + " or drag to split";
    button.ondragstart = e => {
      dragged = id;
      e.dataTransfer.setData("application/x-maestro-view", id);
      e.dataTransfer.effectAllowed = "move";
    };
    button.ondragend = () => { dragged = null; clearPreview(); };
    const more = document.createElement("button");
    more.setAttribute("aria-label", name + " layout");
    more.title = name + " layout";
    more.setAttribute("aria-controls", "viewMenu");
    more.append(svgIcon("M6 9l6 6 6-6"));
    more.onclick = () => options(id, more);
    tab.append(button, more);
    $("viewTabs").append(tab);
    for (const type of ["pointerdown", "focusin"]) {
      pane.addEventListener(type, () => { if (active !== id) focus(id); }, true);
    }
    pane.ondragover = e => {
      if (!dragged || dragged === id || !canPlace(dragged)) return;
      e.preventDefault();
      if (preview !== pane) clearPreview();
      preview = pane;
      pane.dataset.drop = e.clientX < pane.getBoundingClientRect().left + pane.clientWidth / 2 ? "left" : "right";
    };
    pane.ondragleave = e => { if (!pane.contains(e.relatedTarget)) clearPreview(); };
    pane.ondrop = e => {
      if (!dragged || preview !== pane) return;
      e.preventDefault();
      place(dragged, id, pane.dataset.drop === "right");
      clearPreview();
    };
  }

  function resize(i, delta) {
    widths = layout.map(key => $(key).getBoundingClientRect().width);
    const shift = Math.max(min - widths[i], Math.min(delta, widths[i + 1] - min));
    widths[i] += shift;
    widths[i + 1] -= shift;
    render();
  }

  for (let i = 0; i < 2; i++) {
    const bar = document.createElement("div");
    bar.className = "viewDivider";
    bar.tabIndex = 0;
    bar.setAttribute("role", "separator");
    bar.setAttribute("aria-orientation", "vertical");
    bar.style.order = 2 * i + 1;
    let offset;
    bar.onpointerdown = e => {
      offset = e.clientX - bar.getBoundingClientRect().left;
      bar.setPointerCapture(e.pointerId);
    };
    bar.onpointermove = e => {
      if (bar.hasPointerCapture(e.pointerId)) resize(i, e.clientX - bar.getBoundingClientRect().left - offset);
    };
    bar.ondblclick = () => resize(i, ($(layout[i + 1]).offsetWidth - $(layout[i]).offsetWidth) / 2);
    bar.onkeydown = e => {
      if (e.key !== "ArrowRight" && e.key !== "ArrowLeft") return;
      e.preventDefault();
      resize(i, e.key === "ArrowRight" ? 24 : -24);
    };
    dividers.push(bar);
    root.append(bar);
  }

  let narrow;
  new ResizeObserver(() => {
    if (!$("shell").hidden && narrow !== isNarrow()) {
      narrow = isNarrow();
      closeDrawer();
      renderActions();
    }
  }).observe($("shell"));
  new ResizeObserver(() => {
    if (!compact() && !maximized && !layout.includes(active)) active = layout[0];
    render();
  }).observe(root);
  return {
    active: () => active,
    enabledViews: () => enabled ? Object.keys(tabs).filter(id => !tabs[id].hidden) : [],
    activate,
    render, focused: id => active === id,
    openTerminal(target) {
      if (enabled && !tabs.hostPanel.hidden) activate("hostPanel", target);
    },
    enable(session) {
      $("taskTerminal").hidden = !session.terminal_enabled;
      enabled = true;
      tabs.hostPanel.hidden = !session.terminal_enabled;
      tabs.hostBrowser.hidden = !session.browser_enabled;
      render();
    },
    reset() {
      closeMenu();
      shells.reset();
      hostBrowserUI.end();
      enabled = browserStarted = maximized = false;
      active = "shell";
      layout = [active];
      widths = [1];
      render();
    },
  };
}
