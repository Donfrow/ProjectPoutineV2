// DPL-3. This form can ask about the current user's plan only. No number
// is kept in navigation history, browser storage or a reusable grant.
window.agentDial = (() => {
  const tr = globalThis.PoutineUI?.translator("work") || (source => source);
  const panel = document.getElementById("agent-dial");
  const form = document.getElementById("agent-dial-form");
  const input = document.getElementById("agent-dial-digits");
  const button = document.getElementById("agent-dial-check");
  const status = document.getElementById("agent-dial-result");
  let version = 0;
  const valid = () => input.value.length <= 32 && /^\+?[0-9]+$/.test(input.value);

  function update() {
    ++version;
    button.disabled = !valid();
    status.textContent = input.value && button.disabled ? tr("Use digits only, with an optional + at the start.") : "";
  }

  function clear() {
    panel.open = false;
    input.value = "";
    update();
  }

  input.addEventListener("input", update);
  panel.addEventListener("toggle", () => { if (!panel.open) clear(); });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (session?.role !== "agent" || !valid() || button.disabled) return;
    const account = session;
    const check = ++version;
    button.disabled = true;
    status.textContent = tr("Checking permission…");
    const result = await request("/api/agent/dial/check", { digits: input.value }).catch(() => null);
    if (version !== check || session !== account) return;
    button.disabled = !valid();
    if (result?.allowed === true) status.textContent = tr("Your current plan allows this number.");
    else if (result?.allowed === false) status.textContent = tr("Dialing this number is blocked. Check with your administrator.");
    else status.textContent = tr("Could not verify your dialing permission. Try again or contact your administrator.");
  });
  return { clear };
})();
