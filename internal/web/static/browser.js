const hostBrowserUI = (() => {
  const byId = id => document.getElementById(id);
  const panel = byId("hostBrowser"), screen = byId("browserScreen");
  const address = byId("browserAddress"), status = byId("browserStatus");
  let socket, latestFrame, painting = false, touch;
  const pressed = new Map();
  const send = message => {
    if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify(message));
  };
  function resize() {
    if (screen.clientWidth && screen.clientHeight) send({type:"resize", width:Math.min(4096,screen.clientWidth), height:Math.min(4096,screen.clientHeight)});
  }
  new ResizeObserver(resize).observe(screen);
  async function paint() {
    if (painting) return;
    painting = true;
    try {
      while (latestFrame) {
        const {blob, owner} = latestFrame;
        latestFrame = null;
        const bitmap = await createImageBitmap(blob);
        if (owner === socket) {
          screen.width = bitmap.width;
          screen.height = bitmap.height;
          screen.getContext("2d").drawImage(bitmap, 0, 0);
          status.textContent = "";
        }
        bitmap.close();
      }
    } finally { painting = false; }
  }
  function end() {
    status.textContent = "";
    socket?.close();
    clearPage();
  }
  function setRunning(running) {
    byId("browserStart").hidden = running;
    byId("browserEnd").hidden = !running;
    for (const control of byId("browserNav").elements) {
      if (control.id !== "browserStart") control.disabled = !running;
    }
    typing.disabled = !running;
    screen.inert = !running;
    screen.tabIndex = running ? 0 : -1;
    if (!running && document.activeElement === screen) screen.blur();
  }
  function clearPage() {
    setRunning(false);
    pressed.clear();
    socket = null;
    touch = null;
    byId("browserTyping").value = "";
    latestFrame = null;
    address.value = "";
    screen.getContext("2d").clearRect(0,0,screen.width,screen.height);
  }
  function open() {
    setRunning(true);
    if (socket) { resize(); return; }
    const url = new URL("/api/browser/stream", location.href);
    url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
    const owner = new WebSocket(url);
    socket = owner;
    status.textContent = "Starting Chromium…";
    owner.onopen = resize;
    owner.onmessage = event => {
      if (owner !== socket) return;
      if (typeof event.data === "string") {
        const message = JSON.parse(event.data);
        if (message.ready) status.textContent = "";
        if (message.url) address.value = message.url;
        if (message.error) status.textContent = message.error;
      } else {
        latestFrame = {blob:event.data, owner};
        void paint();
      }
    };
    owner.onclose = () => {
      if (owner !== socket) return;
      clearPage();
      if (!status.textContent || status.textContent === "Starting Chromium…") status.textContent = "Disconnected. Select Start to reconnect.";
    };
  }
  byId("browserStart").onclick = open;
  byId("browserEnd").onclick = end;
  window.addEventListener("pagehide", end);
  byId("browserNav").onsubmit = event => {
    event.preventDefault();
    let url = address.value.trim();
    if (!url.includes("://")) url = "http://" + url;
    send({type:"navigate",url});
    screen.focus();
  };
  for (const button of panel.querySelectorAll("[data-browser]")) button.onclick = () => send({type:button.dataset.browser});
  function point(event) {
    const box = screen.getBoundingClientRect();
    return {x:(event.clientX-box.left)*screen.width/box.width,y:(event.clientY-box.top)*screen.height/box.height};
  }
  for (const [name,type] of [["pointerdown","mousePressed"],["pointerup","mouseReleased"],["pointermove","mouseMoved"]]) {
    screen.addEventListener(name,event => {
      const pos = point(event);
      if (name === "pointerdown") {screen.focus();screen.setPointerCapture(event.pointerId);}
      if (event.pointerType === "touch") {
        if (name === "pointerdown") touch = {...pos, moved:false};
        if (!touch) return;
        if (name === "pointermove") {
          const dx=touch.x-pos.x, dy=touch.y-pos.y;
          if (touch.moved || Math.hypot(dx,dy)>4) {send({type:"mouseWheel",button:"none",...pos,dx,dy});touch={...pos,moved:true};}
        }
        if (name === "pointerup") {
          if (!touch.moved) for (const action of ["mousePressed","mouseReleased"]) send({type:action,button:"left",...pos});
          touch=null;
        }
        return;
      }
      send({type,...pos,buttons:event.buttons,button:["left","middle","right"][event.button] || "none"});
    });
  }
  screen.onwheel = e => {e.preventDefault();send({type:"mouseWheel",button:"none",...point(e),dx:e.deltaX,dy:e.deltaY});};
  screen.oncontextmenu = e => e.preventDefault();
  for (const name of ["keydown","keyup"]) screen.addEventListener(name,e => {
    if (!socket) return;
    e.preventDefault();e.stopPropagation();
    const key = {key:e.key, code:e.code, keyCode:e.keyCode};
    const down = name === "keydown";
    if (down) pressed.set(e.code, key);
    else pressed.delete(e.code);
    send({...key, type:down ? "keyDown" : "keyUp",
      modifiers:+e.altKey + 2*e.ctrlKey + 4*e.metaKey + 8*e.shiftKey,
      text:down && !e.ctrlKey && !e.metaKey && e.key.length === 1 ? e.key : ""});
  });
  // Focus can move to Maestro before the physical keyup reaches the canvas.
  screen.addEventListener("blur", () => {
    for (const key of pressed.values()) send({...key, type:"keyUp", modifiers:0});
    pressed.clear();
  });
  const typing = byId("browserTyping");
  function editKey(event, key) {
    if (event.isComposing) return;
    event.preventDefault();
    const keyCode = key === "Enter" ? 13 : 8;
    send({type:"keyDown", key, code:key, keyCode, text:key === "Enter" ? "\r" : ""});
    send({type:"keyUp", key, code:key, keyCode});
  }
  typing.onkeydown = event => {
    if (event.key === "Backspace" || event.key === "Enter") editKey(event, event.key);
  };
  // Some virtual keyboards report only an input type and an unidentified key.
  typing.onbeforeinput = event => {
    if (event.inputType === "deleteContentBackward") editKey(event, "Backspace");
    if (["insertLineBreak", "insertParagraph"].includes(event.inputType)) editKey(event, "Enter");
  };
  typing.oninput = e => {
    if (!e.isComposing && e.target.value) {send({type:"text",text:e.target.value});e.target.value="";}
  };
  return {open, end};
})();
