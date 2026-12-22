const form = document.querySelector("form");
const fields = form.elements;
const submit = form.querySelector("button");
const error = form.querySelector(".error");
const get = id => document.getElementById(id);

let manualHost = fields.host.value;
let saved = fields.auto.checked;

async function post(path, data) {
  const response = await fetch(path, {method: "POST", body: data});
  if (!response.ok) throw new Error(await response.text());
  return response;
}

fields.auto.addEventListener("change", async () => {
  if (fields.auto.checked || !saved) return;
  form.inert = submit.disabled = true;
  try {
    await post("/disable", new URLSearchParams({token: fields.token.value}));
    saved = fields.terminal.checked = fields.desktop.checked = false;
    update();
  } catch (err) {
    fields.auto.checked = true;
    update();
    error.textContent = err.message;
  } finally {
    form.inert = submit.disabled = false;
  }
});

function update() {
  const hosting = fields.mode.value === "host";
  fields.url.disabled = hosting;
  get("host").hidden = !hosting;
  get("connect").hidden = hosting;
  fields.port.disabled = !hosting;
  if (!fields.host.disabled) manualHost = fields.host.value;
  fields.host.disabled = fields.auto.checked;
  fields.host.value = fields.auto.checked ? "auto" : manualHost;
  const remote = fields.host.value !== "127.0.0.1";
  get("network").hidden = !remote;
  get("auth").textContent = remote || fields.terminal.checked || fields.desktop.checked
    ? "Sign-in required for all clients, including this computer."
    : "Local access only. No sign-in required.";
  submit.textContent = hosting ? "Start server" : "Connect";
  error.textContent = "";
}

form.addEventListener("change", update);
update();

form.addEventListener("submit", async event => {
  event.preventDefault();
  if (submit.disabled) return;
  const data = new URLSearchParams(new FormData(form));
  const hosting = fields.mode.value === "host";
  form.inert = submit.disabled = true;
  submit.textContent = hosting ? "Starting…" : "Connecting…";
  error.textContent = "";
  try {
    if (hosting && fields.auto.checked) {
      submit.textContent = "Connecting to Tailscale…";
      await post("/tailscale", data);
      submit.textContent = "Starting Maestro…";
    }
    const response = await post("/launch", data);
    const result = await response.json();
    const open = () => location.replace(result.URL);
    if (!result.Warning && !result.AuthRequired) {
      open();
      return;
    }
    form.hidden = true;
    get("ready").hidden = false;
    if (!hosting) get("ready").querySelector("h2").textContent = "Connected";
    for (const url of result.Addresses || []) {
      const label = document.createElement("label");
      label.textContent = "Remote address";
      const input = document.createElement("input");
      input.readOnly = true;
      input.value = url;
      label.append(input);
      get("addresses").append(label);
    }
    const password = get("credentials").querySelector("input");
    if (result.Password) {
      get("credentials").hidden = false;
      password.value = result.Password;
      password.focus();
      password.select();
    } else if (result.AuthRequired) {
      get("inherited").hidden = false;
    }
    get("warning").textContent = result.Warning;
    get("ready").querySelector("button").onclick = () => {
      password.value = "";
      open();
    };
  } catch (err) {
    form.inert = submit.disabled = false;
    update();
    error.textContent = err.message;
  }
});

if (form.dataset.startup === "true") form.requestSubmit();
