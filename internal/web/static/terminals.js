// Each shell owns its terminal, socket, and flow-control callbacks.
function createShellManager() {
  const tabs = $("shellTabs"), screens = $("shellScreens");
  const sessionRename = new WeakMap();
  const sessions = new Map();
  let current, sequence = 0, dragging;

  function focus() {
    if (!current) return $("startShell").focus();
    if (!mobileTerminal.matches) current.focus();
  }

  function select(tab) {
    current = sessions.get(tab);
    for (const [key, session] of sessions) {
      session.container.hidden = key !== tab;
      key.firstChild.setAttribute("aria-selected", String(key === tab));
    }
    $("startShell").hidden = !!current;
    tab?.scrollIntoView({block: "nearest", inline: "nearest"});
    current?.fit();
  }

  function close(tab) {
    const session = sessions.get(tab);
    if (!session) return;
    const next = tab.nextElementSibling || tab.previousElementSibling;
    sessions.delete(tab);
    session.dispose();
    tab.remove();
    if (current === session) select(next);
    const dialog = $("confirmDialog");
    if (dialog.open) dialog.addEventListener("close", focus, {once: true});
    else focus();
  }

  function add(target) {
    sequence++;
    let name = target?.title || "Shell " + sequence;
    const tab = document.createElement("div");
    const title = document.createElement("button");
    title.textContent = name;
    title.setAttribute("role", "tab");
    title.onclick = () => { select(tab); focus(); };
    function rename() {
      const input = document.createElement("input");
      input.value = name;
      input.setAttribute("aria-label", "Rename terminal");
      title.hidden = true;
      tab.prepend(input);
      input.onblur = () => {
        name = input.value.trim() || name;
        title.textContent = name;
        title.hidden = false;
        input.remove();
      };
      input.onkeydown = e => {
        if (e.key === "Escape") input.value = name;
        if (e.key === "Escape" || e.key === "Enter") {
          e.preventDefault();
          input.blur();
          focus();
        }
      };
      input.select();
    }
    sessionRename.set(tab, rename);
    title.ondblclick = rename;
    title.onkeydown = e => { if (e.key === "F2") rename(); };
    title.draggable = true;
    title.ondragstart = e => {
      dragging = tab;
      e.dataTransfer.setData("application/x-maestro-shell", name);
    };
    title.ondragend = () => { dragging = null; };
    tab.ondragover = e => { if (dragging) e.preventDefault(); };
    tab.ondrop = e => {
      if (!dragging || dragging === tab) return;
      e.preventDefault();
      const rect = tab.getBoundingClientRect();
      tabs.insertBefore(dragging, e.clientX < rect.left + rect.width / 2 ? tab : tab.nextSibling);
    };
    const remove = document.createElement("button");
    remove.textContent = "×";
    remove.setAttribute("aria-label", "Close terminal");
    remove.onclick = () => {
      if (!session.live()) return close(tab);
      openConfirmDialog("Close terminal?", "This will end " + name + " and its running shell.", {
        okLabel: "Close terminal", onConfirm: () => close(tab),
      });
    };
    tab.append(title, remove);
    tabs.append(tab);
    const session = createShell(tab, target?.path);
    sessions.set(tab, session);
    screens.append(session.container);
    select(tab);
    session.start();
    focus();
  }

  $("addShell").onclick = $("startShell").onclick = () => add();
  new ResizeObserver(() => current?.fit()).observe(screens);
  screens.addEventListener("focusin", syncTerminalViewport);
  screens.addEventListener("focusout", () => requestAnimationFrame(syncTerminalViewport));
  window.addEventListener("pagehide", () => {
    for (const session of sessions.values()) session.disconnect();
  });
  return {
    rename: tab => sessionRename.get(tab)?.(),
    move(tab, delta) {
      const neighbor = delta < 0 ? tab.previousElementSibling : tab.nextElementSibling;
      if (neighbor) tabs.insertBefore(tab, delta < 0 ? neighbor : neighbor.nextSibling);
      tab.firstChild.focus();
    },
    show(target) { if (target || !sequence) add(target); },
    focus,
    textarea: () => current?.textarea(),
    reset() {
      for (const session of sessions.values()) session.dispose();
      sessions.clear();
      tabs.replaceChildren();
      sequence = 0;
      current = null;
    },
  };
}

function createShell(tab, path = "/api/terminal/stream") {
  const container = document.createElement("div");
  const screen = document.createElement("div");
  const status = document.createElement("div");
  const message = document.createElement("span");
  const restart = document.createElement("button");
  restart.textContent = "Restart shell";
  restart.onclick = () => { start(); focus(); };
  message.setAttribute("role", "status");
  status.append(message, restart);
  container.append(screen, status);
  let terminal, fitAddon, socket, ready = false, size;
  const encoder = new TextEncoder();

  function setStatus(text, live) {
    tab.title = message.textContent = text;
    tab.dataset.state = ready ? "ready" : live ? "connecting" : "ended";
    status.hidden = ready;
    restart.hidden = live;
  }

  function focus() {
    if (!socket) restart.focus();
    else terminal.focus();
  }

  function fit() {
    if (!fitAddon || !screen.clientWidth || screen.clientHeight < 40) return;
    fitAddon.fit();
    const { cols, rows } = terminal;
    const dimensions = cols + "x" + rows;
    if (ready && socket?.readyState === WebSocket.OPEN && size !== dimensions) {
      size = dimensions;
      socket.send(JSON.stringify({ type: "resize", cols, rows }));
    }
  }

  function sendInput(data) {
    const ws = socket;
    if (!ready || ws?.readyState !== WebSocket.OPEN) return;
    for (let offset = 0; offset < data.length; offset += 16384) {
      if (ws.bufferedAmount > 1048576) {
        end("Terminal input overwhelmed the connection");
        return;
      }
      ws.send(data.subarray(offset, offset + 16384));
    }
  }

  function end(message) {
    const ws = socket;
    socket = null;
    ready = false;
    if (terminal) terminal.options.disableStdin = true;
    ws?.close();
    setStatus(message, false);
  }

  function start() {
    if (socket) return;
    if (!window.Terminal || !window.FitAddon) {
      setStatus("Terminal assets failed to load", false);
      return;
    }
    terminal?.dispose();
    terminal = new Terminal({
      cursorBlink: true,
      disableStdin: true,
      fontSize: 13,
      lineHeight: 1.25,
      fontFamily: 'ui-monospace, SFMono-Regular, Menlo, Consolas, monospace',
      theme: { background: "#0c0c0d", foreground: "#dedede", cursor: "#ff8865" },
    });
    fitAddon = new FitAddon.FitAddon();
    terminal.loadAddon(fitAddon);
    terminal.open(screen);
    fit();
    terminal.onData(data => sendInput(encoder.encode(data)));
    terminal.onBinary(data => sendInput(Uint8Array.from(data, char => char.charCodeAt(0))));
    const { cols, rows } = terminal;
    const url = new URL(path, location.href);
    url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
    url.search = new URLSearchParams({ cols, rows }).toString();
    const ws = new WebSocket(url);
    socket = ws;
    size = cols + "x" + rows;
    ws.binaryType = "arraybuffer";
    setStatus("Connecting…", true);
    ws.onmessage = event => {
      if (socket !== ws) return;
      if (event.data instanceof ArrayBuffer) {
        terminal.write(new Uint8Array(event.data), () => {
          if (socket === ws && ws.readyState === WebSocket.OPEN) {
            ws.send(JSON.stringify({ type: "ack" }));
          }
        });
        return;
      }
      const message = JSON.parse(event.data);
      if (message.type === "ready") {
        ready = true;
        terminal.options.disableStdin = false;
        setStatus("Connected", true);
        fit();
      } else if (message.type === "exit") {
        end("Shell exited (" + message.exit_code + ")");
      } else if (message.type === "error") {
        end(message.error);
      }
    };
    ws.onclose = () => {
      if (socket === ws) end(ready ? "Disconnected" : "Could not connect to the host terminal");
    };
  }

  return {
    container, start, focus, fit,
    live: () => !!socket,
    textarea: () => terminal?.textarea,
    disconnect() { if (socket) end("Disconnected"); },
    dispose() {
      end("");
      terminal?.dispose();
      container.remove();
    },
  };
}
