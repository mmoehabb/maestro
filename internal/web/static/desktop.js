const hostDesktopUI = (() => {
  const el = id => document.getElementById(id);
  const video = el("desktopScreen"), box = el("desktopViewport"), status = el("desktopStatus");
  const monitor = el("monitorChoice"), quality = el("desktopQuality"), rate = el("desktopRate");
  const zoom = el("desktopZoom"), keys = el("desktopKeys"), typing = el("desktopTyping");
  let ws, peer, visible = false, level = 2, interval, last, good = 0, longPress;
  const touches = new Map();
  const shown = () => visible && !document.hidden;
  let remoteTrack, capture = null, answered = false, mouseButtons = 0;
  function signal(message) {
    if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify(message));
  }
  function send(message) {
    if (!video.inert && shown() && peer?.connectionState === "connected") signal(message);
  }
  function blockInput() {
    release();
    clearTimeout(commitTimer);
    composing = false;
    typing.value = "";
    video.inert = typing.disabled = keys.disabled = true;
    video.tabIndex = -1;
    video.srcObject = null;
    last = null;
  }
  function settings() {
    if (!answered || peer?.connectionState !== "connected") return;
    if (capture !== null && (!shown() || capture !== monitor.selectedIndex)) {
      blockInput();
      if (!shown()) {
        capture = -1;
        signal({type:"settings",hidden:true});
        return;
      }
      // The old peer may still have frames in flight. Retire it before
      // requesting a fresh track, even when resuming the same monitor.
      answered = false;
      peer.onconnectionstatechange = null;
      clearInterval(interval);
      status.textContent = "Switching display…";
      signal({type:"restart"});
      return;
    }
    if (!shown()) return;
    if (capture === null) {
      capture = monitor.selectedIndex;
      if (remoteTrack) showTrack(peer,remoteTrack);
    }
    signal({type:"settings", monitor:capture, fps:parseInt(rate.value),
      level:[level,3,0][quality.selectedIndex]});
  }
  function showTrack(pc,track) {
    if (pc !== peer || capture === null || capture < 0 || !answered) return;
    const stream = new MediaStream([track]);
    video.srcObject = stream;
    const enable = () => {
      if (pc !== peer || video.srcObject !== stream || !shown() || capture !== monitor.selectedIndex) return;
      resize();
      video.inert = typing.disabled = keys.disabled = false;
      video.tabIndex = 0;
      status.textContent = "Connected";
    };
    video.addEventListener("playing",() => {
      if (video.srcObject !== stream || video.readyState < 2) return;
      if (video.requestVideoFrameCallback) video.requestVideoFrameCallback(enable);
      else enable();
    },{once:true});
  }
  function resize() {
    if (!video.videoWidth) return;
    const scale = zoom.selectedIndex ? parseInt(zoom.value)/100 :
      Math.min(box.clientWidth/video.videoWidth, box.clientHeight/video.videoHeight);
    video.style.width = video.videoWidth*scale+"px";
    video.style.height = video.videoHeight*scale+"px";
  }
  new ResizeObserver(resize).observe(box);
  video.onresize = zoom.onchange = resize;
  monitor.onchange = quality.onchange = rate.onchange = settings;
  el("desktopFull").onclick = () => document.fullscreenElement ?
    document.exitFullscreen() : el("hostDesktop").requestFullscreen();
  function release() {
    clearTimeout(longPress);
    touches.clear();
    mouseButtons = 0;
    if (!video.inert) signal({type:"release"});
  }
  function end(message = "Disconnected") {
    blockInput();
    answered = false;
    capture = remoteTrack = null;
    clearInterval(interval);
    ws?.close();
    peer?.close();
    peer = ws = last = null;
    el("desktopStart").hidden = false;
    el("desktopEnd").hidden = true;
    status.textContent = message;
    monitor.options.length = 1;
  }
  async function stats(pc) {
    if (video.inert || pc !== peer) return;
    const report = await pc.getStats();
    if (video.inert || pc !== peer) return;
    let rtt = "";
    for (const item of report.values()) {
      if (item.type === "candidate-pair" && item.nominated && item.currentRoundTripTime != null)
        rtt = " · "+Math.round(item.currentRoundTripTime*1000)+" ms RTT";
    }
    for (const item of report.values()) {
      if (item.type !== "inbound-rtp" || !item.frameWidth) continue;
      status.textContent = item.frameWidth+"×"+item.frameHeight+" · "+(item.framesPerSecond||0)+" fps"+rtt;
      if (last && !quality.selectedIndex) {
        const loss = item.packetsLost-last.packetsLost, received = item.packetsReceived-last.packetsReceived;
        const congested = loss > Math.max(2,received*.03) || item.jitter > .08;
        good = congested ? 0 : good+1;
        if (congested && level) { level--; settings(); }
        if (good >= 6 && level < 2) { good=0; level++; settings(); }
      }
      last = item;
    }
  }
  const networkError = "Connection failed. Check Tailscale and allow UDP on the Maestro port.";
  el("desktopStart").onclick = () => {
    if (!window.RTCPeerConnection) return end("WebRTC unavailable. Try a modern browser over HTTPS.");
    const url = new URL("/api/desktop/stream",location.href);
    url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
    const owner = ws = new WebSocket(url);
    el("desktopStart").hidden = true;
    el("desktopEnd").hidden = false;
    status.textContent = "Connecting…";
    owner.onclose = () => { if (owner === ws) end(peer?.connectionState === "connected" ? "Disconnected" : networkError); };
    owner.onmessage = async event => {
      if (owner !== ws) return;
      try {
        const msg = JSON.parse(event.data);
        if (msg.error) return end(msg.error);
        const selected = monitor.selectedIndex;
        monitor.options.length = 1;
        msg.areas.slice(1).forEach((a,i) => monitor.add(new Option("Monitor "+(i+1)+" · "+a.W+"×"+a.H)));
        monitor.selectedIndex = selected;
        capture = remoteTrack = null;
        peer?.close();
        const pc = peer = new RTCPeerConnection();
        pc.ontrack = e => {
          if (pc !== peer) return;
          remoteTrack = e.track;
          showTrack(pc,remoteTrack);
        };
        pc.onconnectionstatechange = () => {
          if (pc !== peer) return;
          if (["failed","disconnected"].includes(pc.connectionState)) return end(networkError);
          if (pc.connectionState !== "connected") return;
          status.textContent = "Waiting for desktop…";
          settings();
          interval = setInterval(() => stats(pc),2000);
        };
        await pc.setRemoteDescription(msg.offer);
        await pc.setLocalDescription(await pc.createAnswer());
        if (pc.iceGatheringState !== "complete") await new Promise(resolve => {
          pc.onicegatheringstatechange = () => { if (pc.iceGatheringState === "complete") resolve(); };
          setTimeout(resolve,2500);
        });
        if (owner === ws) { owner.send(JSON.stringify(pc.localDescription)); answered = true; settings(); }
      } catch { if (owner === ws) end(networkError); }
    };
  };
  el("desktopEnd").onclick = () => end();
  window.addEventListener("blur",release);
  video.onblur = release;
  document.addEventListener("visibilitychange",() => { release(); settings(); });
  const button = (code,down) => send({type:"button",code,down});
  const click = code => { button(code,true); button(code,false); };
  function move(e) {
    const r = video.getBoundingClientRect();
    const clamp = v => Math.max(0,Math.min(1,v));
    send({type:"move",x:clamp((e.clientX-r.left)/r.width),y:clamp((e.clientY-r.top)/r.height)});
  }
  function mouse(e) {
    if (mouseButtons !== e.buttons || ws?.bufferedAmount < 4096) move(e);
    // Pointer Events report additional button transitions as pointermove.
    for (const [mask,code] of [[1,1],[2,3],[4,2],[8,8],[16,9]]) {
      if ((mouseButtons ^ e.buttons) & mask) button(code,!!(e.buttons & mask));
    }
    mouseButtons = e.buttons;
  }
  video.oncontextmenu = e => e.preventDefault();
  video.onpointerdown = e => {
    e.preventDefault();
    video.focus({preventScroll:true});
    video.setPointerCapture(e.pointerId);
    if (e.pointerType !== "touch") { mouse(e); return; }
    clearTimeout(longPress);
    touches.set(e.pointerId,e);
    if (touches.size === 1) {
      move(e);
      longPress = setTimeout(() => { click(3); touches.clear(); },550);
    } else touches.forEach(t => t.moved=true);
  };
  video.onpointermove = e => {
    if (e.pointerType !== "touch") { mouse(e); return; }
    const prev = touches.get(e.pointerId);
    if (!prev) return;
    const dy = e.clientY-prev.clientY;
    if (touches.size > 1) {
      if (Math.abs(dy)<12) return;
      click(dy>0?4:5);
    } else {
      if (!prev.moved && Math.hypot(e.clientX-prev.clientX,dy)<6) return;
      clearTimeout(longPress);
      if (zoom.selectedIndex) box.scrollBy(prev.clientX-e.clientX,-dy);
      else { if (!prev.moved) button(1,true); move(e); }
    }
    e.moved=true;
    touches.set(e.pointerId,e);
  };
  video.onpointerup = e => {
    if (e.pointerType !== "touch") { mouse(e); return; }
    clearTimeout(longPress);
    const prev = touches.get(e.pointerId);
    touches.delete(e.pointerId);
    if (prev && !prev.moved) click(1);
    else button(1,false);
  };
  video.onpointercancel = release;
  video.onwheel = e => {
    e.preventDefault();
    if (e.shiftKey && zoom.selectedIndex) return box.scrollBy(e.deltaX,e.deltaY);
    move(e);
    if (e.deltaY) click(e.deltaY<0?4:5);
    if (e.deltaX) click(e.deltaX<0?6:7);
  };

  // Standard Xorg evdev physical key positions.
  const codes = {};
  function row(start,names) { names.split(" ").forEach((name,i) => codes[name]=start+i); }
  row(9,"Escape Digit1 Digit2 Digit3 Digit4 Digit5 Digit6 Digit7 Digit8 Digit9 Digit0 Minus Equal Backspace Tab");
  row(24,"KeyQ KeyW KeyE KeyR KeyT KeyY KeyU KeyI KeyO KeyP BracketLeft BracketRight Enter ControlLeft");
  row(38,"KeyA KeyS KeyD KeyF KeyG KeyH KeyJ KeyK KeyL Semicolon Quote Backquote ShiftLeft Backslash");
  row(52,"KeyZ KeyX KeyC KeyV KeyB KeyN KeyM Comma Period Slash ShiftRight NumpadMultiply AltLeft Space CapsLock");
  row(67,"F1 F2 F3 F4 F5 F6 F7 F8 F9 F10 NumLock ScrollLock Numpad7 Numpad8 Numpad9 NumpadSubtract Numpad4 Numpad5 Numpad6 NumpadAdd Numpad1 Numpad2 Numpad3 Numpad0 NumpadDecimal");
  row(94,"IntlBackslash F11 F12");
  row(104,"NumpadEnter ControlRight NumpadDivide PrintScreen AltRight");
  row(110,"Home ArrowUp PageUp ArrowLeft ArrowRight End ArrowDown PageDown Insert Delete");
  row(133,"MetaLeft MetaRight ContextMenu");
  const key = (code,down) => send({type:"key",code,down});
  function chord(list) {
    list.forEach(code => key(code,true));
    list.slice().reverse().forEach(code => key(code,false));
  }
  for (const name of ["keydown","keyup"]) video.addEventListener(name,e => {
    if (e.defaultPrevented || !codes[e.code]) return;
    e.preventDefault();
    if (!e.repeat) key(codes[e.code],name==="keydown");
  });
  const combos = {"Alt+Tab":[64,23],"Super+Enter":[133,36],"Super+D":[133,40],"Super+Shift+Q":[133,50,24]};
  for (let i=0;i<10;i++) combos["Super+"+i]=[133,codes["Digit"+i]];
  Object.keys(combos).forEach(label => keys.add(new Option(label)));
  keys.onchange = () => { if (keys.selectedIndex) chord(combos[keys.value]); keys.selectedIndex=0; video.focus(); };
  // Map committed US keyboard text, including shifted punctuation.
  const characters = new Map([[" ",[65]],["\n",[36]],["\t",[23]]]);
  function textRow(start,plain,shifted) {
    [...plain].forEach((char,i) => {
      characters.set(char,[start+i]);
      characters.set(shifted[i],[50,start+i]);
    });
  }
  textRow(10,"1234567890-=","!@#$%^&*()_+");
  textRow(24,"qwertyuiop[]","QWERTYUIOP{}");
  textRow(38,"asdfghjkl;'\x60",'ASDFGHJKL:"~');
  textRow(51,"\\zxcvbnm,./","|ZXCVBNM<>?");
  let composing = false, commitTimer;
  function commitText() {
    clearTimeout(commitTimer);
    const text = typing.value;
    typing.value = "";
    if (composing || video.inert) return;
    const sequence = Array.from(text,c => characters.get(c));
    if (sequence.includes(undefined)) {
      status.textContent = "Text not sent. Remote keyboard supports US ASCII only.";
      return;
    }
    sequence.forEach(chord);
  }
  typing.oncompositionstart = () => { composing = true; };
  typing.oncompositionend = () => {
    composing = false;
    // Some IMEs follow compositionend with a final input event.
    commitTimer = setTimeout(commitText,0);
  };
  typing.oninput = e => {
    if (!composing && !e.isComposing) commitText();
  };
  typing.onbeforeinput = e => {
    if (composing || e.isComposing) return;
    if (e.inputType === "deleteContentBackward" || e.inputType === "insertLineBreak") {
      e.preventDefault();
      chord([e.inputType === "deleteContentBackward" ? 22 : 36]);
    }
  };
  typing.onkeydown = e => {
    if (!composing && !e.isComposing && e.key === "Enter") { e.preventDefault(); chord([36]); }
  };
  end("Connect to control the entire host desktop");
  return {end,visible(value) { visible=value; if (!value) release(); settings(); }};
})();
