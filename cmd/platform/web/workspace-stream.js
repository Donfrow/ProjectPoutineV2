// GWY-2. A change signal never carries work or grants. Always retrieve the
// authoritative, current snapshot through the same role and session checks.
window.workspaceStream = (() => {
  const tr = globalThis.PoutineUI?.translator("work") || (source => source);
  let owner;
  let retry;
  let backoff = 1000;
  const status = () => document.getElementById("stream-status");
  const retryButton = () => document.getElementById("stream-retry");

  function stop() {
    clearTimeout(retry);
    const old = owner;
    owner = null;
    if (old) {
      clearTimeout(old.deadline);
      old.socket?.close();
    }
    retryButton().hidden = true;
    status().textContent = "";
  }

  async function connect() {
    stop();
    const account = session;
    if (!account?.workspaceStream || !account.workspaceUpdates || document.hidden ||
        !["agent", "supervisor"].includes(account.role)) return;
    const attempt = { revision: 0 };
    owner = attempt;
    const current = () => owner === attempt && session === account && !document.hidden;
    const refresh = () => account.role === "agent" ? pollAgent(true) : pollSupervisor();
    function failed() {
      if (!current()) return;
      stop();
      status().textContent = tr("Live updates interrupted. Checking every five seconds and reconnecting.");
      retryButton().hidden = false;
      retry = setTimeout(connect, backoff + Math.floor(Math.random() * 750));
      backoff = Math.min(30000, 2 * backoff);
      void refresh();
    }
    status().textContent = tr("Connecting live updates…");
    try {
      if (location.protocol !== "https:" || typeof WebSocket !== "function") throw Error();
      const path = "/api/" + account.role + "/updates/";
      const ticket = await request(path + "ticket", { stream: true }, undefined, 3000);
      if (!current()) return;
      if (ticket?.tenantId !== account.tenantId || ticket.userId !== account.userId) {
        welcome(true);
        notice(tr("The signed-in account changed. Sign in again."), true);
        return;
      }
      if (!/^[A-Za-z0-9_-]{95}$/.test(ticket.ticket)) throw Error();
      const protocol = "ppv2.workspace.v1";
      const socket = new WebSocket("wss://" + location.host + path + "stream", [protocol, "ticket." + ticket.ticket]);
      attempt.socket = socket;
      attempt.deadline = setTimeout(failed, 5000);
      socket.onerror = socket.onclose = failed;
      socket.onmessage = ({ data }) => {
        if (!current()) return;
        let signal;
        try { signal = JSON.parse(data); } catch { return failed(); }
        if (socket.protocol !== protocol || !["heartbeat", "refresh"].includes(signal?.type) ||
            signal.revision !== attempt.revision + 1 || (!attempt.revision && signal.type !== "refresh")) return failed();
        clearTimeout(attempt.deadline);
        attempt.deadline = setTimeout(failed, 12000);
        if (!attempt.revision) status().textContent = tr("Live updates connected.");
        attempt.revision = signal.revision;
        backoff = 1000;
        if (signal.type === "refresh") void refresh();
      };
    } catch (error) {
      if (!current()) return;
      if (error.status === 401 || error.status === 403) {
        welcome(true);
        notice(tr("Workspace access ended. Sign in again."), true);
      } else failed();
    }
  }
  retryButton().addEventListener("click", connect);
  window.addEventListener("pagehide", stop);
  window.addEventListener("pageshow", e => { if (e.persisted) void connect(); });
  window.addEventListener("online", connect);
  document.addEventListener("visibilitychange", () => document.hidden ? stop() : void connect());
  return { stop, connect };
})();
