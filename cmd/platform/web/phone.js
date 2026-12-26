// PHN-1. Keep the tab secret in memory. The session cookie alone cannot
// establish ownership, even when another tab has the same signed-in user.
window.agentPhone = (() => {
  const tr = globalThis.PoutineUI?.translator("work") || (source => source);
  const panel = document.getElementById("agent-phone");
  const label = document.getElementById("agent-phone-state");
  const use = document.getElementById("agent-phone-use");
  const release = document.getElementById("agent-phone-release");
  const refresh = document.getElementById("agent-phone-refresh");
  const endpoint = "/api/agent/phone/lease";
  const uuid = /^[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}$/;
  let holder, current, timer, expiry;
  let version = 0;
  let pending = false;

  function display(message) {
    use.disabled = pending || !current?.canRelease || current.state === "mine";
    release.disabled = pending || !current?.canRelease || current.state !== "mine";
    refresh.disabled = pending;
    if (message) {
      label.textContent = message;
      return;
    }
    const status = {
      mine: tr("This tab controls your phone."),
      busy: tr("Another tab controls your phone."),
      free: tr("Your phone is available.")
    };
    let detail = "";
    if (!current.canRelease) {
      detail = tr(" Finish assigned work or ask your administrator to verify outstanding calls before changing control.");
    } else if (current.state === "busy") {
      detail = tr(" Using it here will take control from that tab.");
    }
    label.textContent = status[current.state] + detail;
  }

  function clear(message) {
    ++version;
    clearTimeout(timer);
    clearTimeout(expiry);
    current = null;
    pending = false;
    display(message);
  }

  function stop() {
    if (current?.state === "mine") {
      // Best effort. The server also expires a lost tab after 45 seconds.
      void fetch(endpoint, {
        method: "POST", credentials: "same-origin", cache: "no-store", redirect: "error", keepalive: true,
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ action: "release", holder, generation: current.generation,
          tenantId: session?.tenantId, userId: session?.userId })
      }).catch(() => {});
    }
    clear(tr("Refresh to check phone control."));
    panel.open = false;
    holder = null;
  }

  async function check(action) {
    if (session?.role !== "agent" || pending) return;
    const account = session;
    const started = Date.now();
    const reading = ++version;
    const valid = () => reading === version && account === session;
    clearTimeout(timer);
    pending = true;
    display(action === "renew" ? "" : tr("Checking phone control…"));
    try {
      if (!holder) {
        holder = Array.from(crypto.getRandomValues(new Uint8Array(32)), n => n.toString(16).padStart(2, "0")).join("");
      }
      const body = { action, holder, tenantId: account.tenantId, userId: account.userId };
      if (action !== "status" && action !== "acquire") body.generation = current.generation;
      const next = await request(endpoint, body, undefined, 4000);
      if (!valid()) return;
      if (!["free", "mine", "busy"].includes(next?.state) || typeof next.canRelease !== "boolean" ||
          (action === "release" && next.state !== "free") ||
          (["renew", "acquire", "takeover"].includes(action) && next.state !== "mine") ||
          (action === "renew" && next.generation !== body.generation)) throw new Error();
      clearTimeout(expiry);
      if (next.state !== "free") {
        const remaining = Date.parse(next.expiresAt) - Date.now();
        if (!uuid.test(next.generation) || !(remaining > 0)) throw new Error();
        expiry = setTimeout(() => {
          if (current === next) clear(tr("Phone control expired. Refresh status before continuing."));
        }, Math.min(remaining, 45000));
      }
      current = next;
      pending = false;
      display();
      if (current.state === "mine") {
        timer = setTimeout(() => {
          if (valid() && current === next) void check("renew");
        }, Math.max(0, started + 5000 - Date.now()));
      }
    } catch (error) {
      if (!valid()) return;
      const reasons = {
        401: tr("Sign in again to use phone controls."),
        403: tr("Ask your administrator to verify your station and Voice access."),
        409: tr("Phone control changed or work is still active. Refresh status before continuing.")
      };
      clear(reasons[error.status] || tr("Could not verify phone control. Refresh status to try again."));
    }
  }

  panel.addEventListener("toggle", () => {
    if (panel.open) void check("status");
  });
  use.addEventListener("click", () => {
    if (!use.disabled) void check(current.state === "busy" ? "takeover" : "acquire");
  });
  release.addEventListener("click", () => {
    if (!release.disabled) void check("release");
  });
  refresh.addEventListener("click", () => void check("status"));
  window.addEventListener("pagehide", stop);
  return { stop };
})();
