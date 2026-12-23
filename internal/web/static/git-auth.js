"use strict";

const gitAuth = (() => {
  const byID = id => document.getElementById(id);
  const settings = byID("gitSettings");
  const prompt = byID("gitPrompt");
  const secret = byID("gitSecret");
  const key = byID("gitKey");
  const status = byID("gitStatus");
  const secure = location.protocol === "https:" || ["localhost", "127.0.0.1", "[::1]"].includes(location.hostname);
  let active, projectPath, testing;

  function run(path, payload, signal) {
    if (!secure) return post(path + "/workflow", payload, signal);
    if (active) return Promise.reject(new Error("Finish the current Git operation first."));
    return new Promise((resolve, reject) => {
      const url = new URL(path + "/git-auth", location.href);
      url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
      const socket = new WebSocket(url);
      const abort = () => finish(new Error("Git operation canceled."));
      const timeout = setTimeout(() => finish(new Error("Git timed out. Check the branch before retrying.")), 120000);
      active = abort;
      signal?.addEventListener("abort", abort);
      function finish(error, result) {
        if (active !== abort) return;
        active = null;
        clearTimeout(timeout);
        signal?.removeEventListener("abort", abort);
        secret.value = "";
        prompt.close();
        socket.close();
        if (error) reject(error);
        else resolve(result);
      }
      socket.onopen = () => socket.send(JSON.stringify(payload));
      socket.onclose = () => finish(new Error("Git connection closed. Check your sign-in and the branch before retrying."));
      socket.onmessage = event => {
        if (active !== abort) return;
        const message = JSON.parse(event.data);
        if (message.error) return finish(new Error(message.error));
        if (message.prompt === undefined) return finish(null, message.result);
        byID("gitChallenge").textContent = message.prompt;
        secret.value = "";
        prompt.showModal();
        secret.focus();
        byID("gitAnswer").onsubmit = e => {
          e.preventDefault();
          if (socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify({value: secret.value}));
          secret.value = "";
          prompt.close();
        };
      };
    });
  }

  byID("gitReject").onclick = () => active?.();
  prompt.oncancel = e => { e.preventDefault(); active?.(); };
  settings.onclose = () => testing?.abort();
  byID("gitClose").onclick = () => settings.close();
  key.onchange = () => status.textContent = "Connection not tested.";
  function busy(value) {
    key.disabled = byID("gitSave").disabled = byID("gitTest").disabled = value;
  }
  async function open(project) {
    if (!secure) return toast("Open Maestro over HTTPS or localhost to manage Git authentication.", "bad");
    const path = "/api/projects/" + project.id;
    try {
      const data = await post(path + "/git-settings", {});
      if (settings.open) return;
      projectPath = path;
      byID("gitRemote").textContent = baseName(project.root) + " · " + data.method + " · " + data.remote;
      byID("gitIdentity").hidden = data.method !== "SSH";
      byID("gitSave").hidden = data.method !== "SSH";
      key.replaceChildren(new Option("Default SSH configuration / agent", ""));
      for (const name of data.keys || []) key.add(new Option(name, name));
      key.value = data.key;
      status.textContent = key.selectedIndex < 0 ? "Saved key unavailable. Choose another key." : "Connection not tested.";
      busy(false);
      settings.showModal();
    } catch (err) { toast(err.message, "bad"); }
  }
  byID("gitSave").onclick = async () => {
    busy(true);
    try {
      await post(projectPath + "/git-settings", {save:true, key:key.value});
      status.textContent = "Saved for this project.";
    } catch (err) { status.textContent = err.message; }
    finally { busy(false); }
  };
  byID("gitTest").onclick = async () => {
    busy(true);
    testing = new AbortController();
    status.textContent = "Checking access…";
    try {
      await run(projectPath, {action:"test", key:key.value}, testing.signal);
      status.textContent = "Connected. Git can read this repository.";
    } catch (err) { status.textContent = err.message; }
    finally { testing = null; busy(false); }
  };
  return {open, run, cancel: () => { active?.(); settings.close(); }};
})();
