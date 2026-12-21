// Run with node --test internal/web/testdata/desktop.test.cjs
const {test} = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

async function desktop() {
  const elements = new Map(), sent = [];
  let socket, peer, focused, keydown;
  function $(id) {
    if (!elements.has(id)) elements.set(id,{
      options:[], selectedIndex:0, value:"30 fps", readyState:2,
      add(option) { this.options.push(option); },
      addEventListener(name,fn) { this["on"+name] = fn; },
      requestVideoFrameCallback(fn) { this.frame = fn; },
      getBoundingClientRect: () => ({left:0,top:0,width:800,height:600}),
      focus() { focused = id; },
      closest: selector => selector.includes("#desktopScreen"),
      setPointerCapture() {}, getAttribute() {},
    });
    return elements.get(id);
  }
  class WebSocket {
    static OPEN = 1;
    constructor() { socket=this; this.readyState=1; this.bufferedAmount=0; }
    send(data) { sent.push(JSON.parse(data)); }
  }
  class RTCPeerConnection {
    constructor() { peer=this; this.iceGatheringState="complete"; }
    setRemoteDescription() { this.ontrack({track:{}}); }
    createAnswer() { return {type:"answer"}; }
    setLocalDescription(answer) { this.localDescription=answer; }
    close() {}
  }
  const document = {
    getElementById:$, querySelector:s => s.startsWith("#viewTabs") ? $("tab") : null,
    addEventListener(name,fn) { if (name==="keydown") keydown=fn; },
    async exitFullscreen() { await Promise.resolve(); this.fullscreenElement=null; },
  };
  class Observer { observe() {} }
  const scope = vm.createContext({
    $,document,window:{RTCPeerConnection,addEventListener(){}},RTCPeerConnection,WebSocket,
    ResizeObserver:Observer,MutationObserver:Observer,Option:class {},MediaStream:class {},
    setInterval(){},clearInterval(){},setTimeout,clearTimeout,URL,location:{href:"http://localhost/"},
    navigator:{platform:"Linux"},localStorage:{getItem(){}},exitFullscreen(){},
    workspace:{active:()=>"hostDesktop",enabledViews:()=>["hostDesktop"]},
  });
  for (const name of ["desktop","shortcuts"])
    vm.runInContext(fs.readFileSync(__dirname+"/../static/"+name+".js","utf8"),scope);
  const ui = vm.runInContext("hostDesktopUI",scope);
  const video = $("desktopScreen");
  ui.visible(true);
  $("desktopStart").onclick();
  $("terminal").focus();
  async function connect() {
    await socket.onmessage({data:JSON.stringify({offer:{},areas:[{},{W:800,H:600}]})});
    peer.connectionState="connected";
    peer.onconnectionstatechange();
    video.onplaying();
    return video.frame;
  }
  const frame = await connect();
  return {$,ui,video,frame,connect,sent,document,keydown,focus:()=>focused};
}

test("wait for the new track after switch and resume without taking focus",async () => {
  const {$,ui,video,frame,connect,focus,sent} = await desktop();
  assert.ok(video.inert);
  const monitor = $("monitorChoice");
  monitor.selectedIndex=1;
  monitor.onchange();
  assert.equal(sent.at(-1).type,"restart");
  const second = await connect();
  frame();
  assert.ok(video.inert);
  second();
  assert.equal(video.inert,false);
  assert.equal(focus(),"terminal");
  ui.visible(false);
  ui.visible(true);
  assert.ok(video.inert);
  assert.equal(sent.at(-1).type,"restart");
  (await connect())();
  assert.equal(video.inert,false);
});

test("overlapping buttons remain held across quality adjustments",async () => {
  const {$,video,frame,sent} = await desktop();
  frame();
  const mouse = {pointerType:"mouse",clientX:5,clientY:5,preventDefault(){}};
  video.onpointerdown({...mouse,buttons:1});
  video.onpointermove({...mouse,buttons:3});
  $("desktopQuality").onchange();
  video.onpointermove({...mouse,buttons:2});
  video.onpointerup({...mouse,buttons:0});
  assert.deepEqual(sent.filter(e=>e.type==="button" || e.type==="release").map(e=>[e.code,e.down]),
    [[1,true],[3,true],[1,false],[3,false]]);
});

test("committed mobile punctuation and composition are sent once",async () => {
  const {$,frame,sent} = await desktop();
  frame();
  const typing = $("desktopTyping");
  typing.oncompositionstart();
  typing.value="a";
  typing.oninput({isComposing:true});
  typing.value=":@_";
  typing.oncompositionend();
  typing.oninput({});
  await new Promise(resolve=>setTimeout(resolve,5));
  assert.deepEqual(sent.filter(e=>e.type==="key" && e.down).map(e=>e.code),[50,47,50,11,50,20]);
});

test("Ctrl+Esc waits for native fullscreen exit",async () => {
  const {$,video,document,keydown,focus} = await desktop();
  document.fullscreenElement=$("hostDesktop");
  keydown({target:video,key:"Escape",ctrlKey:true,preventDefault(){},stopImmediatePropagation(){}});
  assert.notEqual(focus(),"tab");
  await new Promise(resolve=>setImmediate(resolve));
  assert.equal(document.fullscreenElement,null);
  assert.equal(focus(),"tab");
});
