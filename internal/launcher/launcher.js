const form = document.querySelector("form");
const fields = form.elements;
const submit = form.querySelector("button");
const error = form.querySelector(".error");
const get = id => document.getElementById(id);

function update() {
  const hosting = fields.mode.value === "host";
  fields.url.disabled = hosting;
  get("host").hidden = !hosting;
  get("connect").hidden = hosting;
  fields.port.disabled = !hosting;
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
    const response = await fetch("/launch", {method: "POST", body: data});
    if (!response.ok) throw new Error(await response.text());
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
