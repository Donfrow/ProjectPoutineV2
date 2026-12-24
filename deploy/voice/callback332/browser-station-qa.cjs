const assert = require("node:assert/strict");
const { spawn } = require("node:child_process");
const { createHash, randomUUID, X509Certificate } = require("node:crypto");
const { existsSync, mkdtempSync, readFileSync, realpathSync, rmSync } = require("node:fs");
const { request: httpsRequest } = require("node:https");
const { tmpdir } = require("node:os");
const { dirname, isAbsolute, join } = require("node:path");
const { connect } = require("node:tls");
const { setTimeout: pause } = require("node:timers/promises");

const origin = "https://localhost:29343";
const chrome = "C:/Program Files/Google/Chrome/Application/chrome.exe";
const reservation = "/api/agent/voice/callback/reservation";
const status = "/qa/callback-station/status";
const endCallback = "/qa/callback-station/end";
const complete = "/qa/callback-station/complete";
const disposition = "callback-fixture-complete";
const browserIntentStart = "/api/agent/voice/callback/browser/start";
const browserIntentPoll = "/api/agent/voice/callback/browser/poll";
const physicalEnd = "/api/agent/voice/callback/end";

function joinedMode(mode) {
  return mode === "joined" || mode === "joined-proof-loss" || nativeEndMode(mode);
}

function nativeEndMode(mode) {
  return mode === "joined-native-end" || mode === "joined-native-end-proof-loss";
}

function ringingMode(mode) {
  return mode === "ringing-no-answer" || mode === "ringing-no-answer-apply";
}

function ringingCancelMode(mode) {
  return mode === "ringing-cancel" || mode === "ringing-cancel-loss";
}

function physicalBrowserMode(mode) {
  return mode === "browser-delivery" || mode === "browser-stale-ready" || physicalToneMode(mode);
}

function physicalToneMode(mode) {
  return mode === "browser-physical-bridge" || mode === "installed-physical" || physicalPickupMode(mode);
}

function physicalPickupMode(mode) {
  return mode === "browser-physical-pickup" || mode === "browser-physical-pickup-one-way" ||
    connectedMediaMode(mode) || connectedLossMode(mode) || physicalEndMode(mode);
}

function connectedMediaMode(mode) {
  return mode === "browser-physical-connected" || connectedTeardownMode(mode) || connectedAgentEndMode(mode);
}

function connectedAgentEndMode(mode) {
  return mode === "browser-physical-connected-agent-end" || mode === "browser-physical-connected-agent-end-claim-loss";
}

function connectedTeardownMode(mode) {
  return mode === "browser-physical-connected-adapter-loss" || mode === "browser-physical-connected-generation-retire" ||
    mode === "browser-physical-connected-end";
}

function connectedLossMode(mode) {
  return mode === "browser-physical-connected-claim-loss" || mode === "browser-physical-connected-native-ack-loss";
}

function physicalEndMode(mode) {
  return mode === "browser-physical-end" || mode === "browser-physical-end-claim-loss" ||
    (physicalCompleteMode(mode) && !connectedAgentEndMode(mode));
}

function physicalCompleteMode(mode) {
  return mode === "browser-physical-complete" || mode === "browser-physical-complete-loss" ||
    mode === "browser-physical-connected-agent-end";
}

async function until(check, stage, ms = 7500) {
  const deadline = Date.now() + ms;
  do {
    const value = await check();
    if (value) return value;
    await pause(100);
  } while (Date.now() < deadline);
  throw new Error(`${stage} timed out`);
}

async function tlsPin() {
  return new Promise((resolve, reject) => {
    const socket = connect({ host: "127.0.0.1", port: 29343, servername: "localhost", rejectUnauthorized: false });
    socket.setTimeout(3000, () => socket.destroy(new Error("Fixture TLS readiness timed out")));
    socket.once("error", reject);
    socket.once("secureConnect", () => {
      try {
        resolve(publicKeyPin(socket));
      } catch (error) {
        reject(error);
      } finally {
        socket.end();
      }
    });
  });
}

function publicKeyPin(socket) {
  const leaf = new X509Certificate(socket.getPeerCertificate().raw);
  return createHash("sha256").update(leaf.publicKey.export({ type: "spki", format: "der" })).digest("base64");
}

async function browser(pin, tenant, mode, options = {}) {
  const browserOrigin = options.origin ?? origin;
  const executable = options.chromePath ?? chrome;
  const parent = realpathSync(tmpdir());
  const prefix = join(parent, "poutine-v2-browser-station-");
  const directory = mkdtempSync(prefix);
  const process = spawn(executable, [
    "--headless=new", "--no-first-run", "--disable-background-networking", "--disable-component-update",
    "--disable-default-apps", "--disable-sync", "--no-proxy-server", "--disable-features=MediaRouter",
    "--host-resolver-rules=MAP localhost 127.0.0.1, MAP * ~NOTFOUND, EXCLUDE 127.0.0.1",
    "--use-fake-device-for-media-stream", "--use-fake-ui-for-media-stream",
    ...(joinedMode(mode) ? ["--autoplay-policy=no-user-gesture-required"] : []),
    "--remote-debugging-port=0", "--remote-debugging-address=127.0.0.1",
    `--ignore-certificate-errors-spki-list=${pin}`, `--user-data-dir=${directory}`, "about:blank"
  ], { stdio: ["ignore", "ignore", "pipe"], windowsHide: true });
  const pending = new Map();
  const network = [];
  const responses = [];
  let id = 0;
  let ws;
  let startupError;
  let startupLog = "";
  let pausedPost;
  process.once("error", error => { startupError = error; });
  process.stderr.on("data", chunk => {
    startupLog = (startupLog + chunk.toString("utf8")).slice(-1500);
  });
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const sequence = ++id;
    const timer = setTimeout(() => {
      pending.delete(sequence);
      reject(new Error(`Chrome ${method} timed out`));
    }, 7000);
    pending.set(sequence, { resolve, reject, timer, method });
    ws.send(JSON.stringify({ id: sequence, method, params }));
  });
  const close = async () => {
    if (ws?.readyState === WebSocket.OPEN) await send("Browser.close").catch(() => {});
    ws?.close();
    if (process.exitCode === null) process.kill();
    await pause(250);
    const path = realpathSync(directory);
    assert.ok(dirname(path) === parent && path.startsWith(prefix) && path.length > prefix.length);
    rmSync(path, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
  };
  try {
    const port = await until(() => {
      if (startupError) throw startupError;
      if (process.exitCode !== null || process.signalCode !== null) {
        const details = startupLog.trim().split(/\r?\n/).slice(-2).join(" ").replace(/\s+/g, " ").slice(0, 350);
        const status = process.signalCode ?? process.exitCode;
        throw new Error(`Dedicated Chrome exited before startup (status ${status})${details ? `: ${details}` : ""}`);
      }
      try { return Number(readFileSync(join(directory, "DevToolsActivePort"), "utf8").split("\n")[0]); }
      catch { return null; }
    }, "Chrome startup");
    const response = await fetch(`http://127.0.0.1:${port}/json/list`, { signal: AbortSignal.timeout(3000) });
    const pages = await response.json();
    const target = new URL(pages.find(page => page.type === "page").webSocketDebuggerUrl);
    assert.equal(target.host, `127.0.0.1:${port}`);
    ws = new WebSocket(target);
    await until(() => ws.readyState === WebSocket.OPEN, "Chrome debug socket");
    ws.addEventListener("message", ({ data }) => {
      const message = JSON.parse(data);
      if (message.method === "Network.requestWillBeSent") network.push(message.params.request.url);
      if (message.method === "Network.responseReceived") {
        const { url, status } = message.params.response;
        const target = new URL(url);
        if (target.origin === browserOrigin && /^\/(api|qa)\//.test(target.pathname)) responses.push([target.pathname, status]);
      }
      if (message.method === "Fetch.requestPaused" && pausedPost) pausedPost.capture(message.params);
      const request = pending.get(message.id);
      if (!request) return;
      clearTimeout(request.timer);
      pending.delete(message.id);
      if (message.error) request.reject(new Error(`Chrome ${request.method} failed`));
      else request.resolve(message.result);
    });
    const evaluate = async expression => {
      const response = await send("Runtime.evaluate", { expression, returnByValue: true, awaitPromise: true });
      if (response.exceptionDetails) throw new Error("Chrome fixture script failed");
      return response.result.value;
    };
    const visible = selector => evaluate(`Boolean(document.querySelector(${JSON.stringify(selector)})?.getClientRects().length)`);
    const press = async selector => {
      await send("Page.bringToFront");
      assert.ok(await evaluate(`(() => {
        const button = document.querySelector(${JSON.stringify(selector)});
        button?.focus();
        return button && !button.disabled && document.activeElement === button;
      })()`), `Keyboard focus for ${selector}`);
      const key = { key: " ", code: "Space", windowsVirtualKeyCode: 32 };
      await send("Input.dispatchKeyEvent", { ...key, type: "rawKeyDown" });
      await send("Input.dispatchKeyEvent", { ...key, type: "keyUp" });
    };
    const api = (path, payload) => evaluate(`(async () => {
      const payload = ${JSON.stringify(payload ?? null)};
      const options = payload === null ? {} : {
        method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(payload)
      };
      const response = await fetch(${JSON.stringify(path)}, { ...options, cache: "no-store" });
      return { code: response.status, body: await response.json().catch(() => null) };
    })()`);
    const pausePost = async (path, trigger) => {
      assert.ok(!pausedPost, "Only one exact Chrome request can be paused");
      assert.match(path, /^\/api\/[a-z/-]+$/);
      const target = browserOrigin + path;
      let intercept;
      let timer;
      const captured = new Promise((resolve, reject) => {
        timer = setTimeout(() => reject(new Error("Expected Chrome POST did not arrive")), 3500);
        pausedPost = {
          capture({ requestId, request }) {
            if (intercept || request.method !== "POST" || request.url !== target) {
              void send("Fetch.failRequest", { requestId, errorReason: "Aborted" }).catch(() => {});
              if (!intercept) reject(new Error("Unexpected paused Chrome request"));
              return;
            }
            intercept = requestId;
            try {
              assert.equal(typeof request.postData, "string");
              assert.ok(Buffer.byteLength(request.postData) <= 16384);
              resolve(JSON.parse(request.postData));
            } catch {
              reject(new Error("Expected a bounded Chrome POST body"));
            }
          }
        };
      });
      // Install a rejection sink before enabling Fetch so a slow CDP command
      // cannot make the capture timeout an unhandled rejection.
      void captured.catch(() => {});
      const disable = async () => {
        clearTimeout(timer);
        try { await send("Fetch.disable"); } finally { pausedPost = undefined; }
      };
      try {
        await send("Fetch.enable", { patterns: [{ urlPattern: target, requestStage: "Request" }] });
        const [payload] = await Promise.all([captured, trigger()]);
        clearTimeout(timer);
        return {
          payload,
          release: async () => {
            await send("Fetch.continueRequest", { requestId: intercept });
            await disable();
          },
          abort: async () => {
            await send("Fetch.failRequest", { requestId: intercept, errorReason: "Aborted" });
            await disable();
          },
        };
      } catch (error) {
        if (intercept) await send("Fetch.failRequest", { requestId: intercept, errorReason: "Aborted" }).catch(() => {});
        await disable().catch(() => {});
        throw error;
      }
    };
    const chooseNextOption = async selector => {
      assert.ok(await evaluate(`(() => {
        const picker = document.querySelector(${JSON.stringify(selector)});
        picker?.focus();
        return picker && !picker.disabled && document.activeElement === picker;
      })()`));
      const key = { key: "ArrowDown", code: "ArrowDown", windowsVirtualKeyCode: 40 };
      await send("Input.dispatchKeyEvent", { ...key, type: "rawKeyDown" });
      await send("Input.dispatchKeyEvent", { ...key, type: "keyUp" });
    };
    const chooseOption = async (selector, value) => {
      const index = await evaluate(`(() => {
        const picker = document.querySelector(${JSON.stringify(selector)});
        picker?.focus();
        if (!picker || picker.disabled || document.activeElement !== picker) return -1;
        return [...picker.options].filter(option => !option.disabled).findIndex(option => option.value === ${JSON.stringify(value)});
      })()`);
      assert.ok(Number.isSafeInteger(index) && index >= 0 && index < 100, "Keyboard disposition is available");
      const pressKey = async (key, windowsVirtualKeyCode) => {
        const input = { key, code: key, windowsVirtualKeyCode };
        await send("Input.dispatchKeyEvent", { ...input, type: "rawKeyDown" });
        await send("Input.dispatchKeyEvent", { ...input, type: "keyUp" });
      };
      await pressKey("Home", 36);
      for (let step = 0; step < index; step++) await pressKey("ArrowDown", 40);
      assert.ok(await evaluate(`document.querySelector(${JSON.stringify(selector)})?.value === ${JSON.stringify(value)}`),
        "The keyboard selected the exact disposition");
    };
    const rejectWrongOrigin = async (path, payload) => {
      const { cookies } = await send("Network.getCookies", { urls: [browserOrigin] });
      const cookie = cookies.find(item => item.name === "__Host-poutinev2" && item.httpOnly && item.secure);
      assert.ok(cookie, "The cross-origin check used the exact signed-in cookie");
      const body = JSON.stringify(payload);
      return new Promise((resolve, reject) => {
        const req = httpsRequest({
          hostname: "127.0.0.1", port: Number(new URL(browserOrigin).port), servername: "localhost", agent: false, signal: AbortSignal.timeout(3500),
          path, method: "POST", rejectUnauthorized: false,
          headers: {
            Host: new URL(browserOrigin).host, Origin: "https://wrong-origin.invalid",
            Cookie: `${cookie.name}=${cookie.value}`, "Content-Type": "application/json", "Content-Length": Buffer.byteLength(body)
          }
        }, response => {
          response.resume();
          response.once("end", () => resolve(response.statusCode));
          response.once("error", reject);
        });
        req.setTimeout(3000, () => req.destroy(new Error("Wrong-Origin check timed out")));
        req.once("error", reject);
        req.once("socket", socket => socket.once("secureConnect", () => {
          try {
            assert.equal(publicKeyPin(socket), pin, "Wrong-Origin request used the pinned fixture HTTPS listener");
            req.end(body);
          } catch (error) {
            req.destroy(error);
          }
        }));
      });
    };
    await send("Page.enable");
    await send("Network.enable");
    await send("Emulation.setDeviceMetricsOverride", { width: 390, height: 844, deviceScaleFactor: 1, mobile: false });
    if (mode === "browser-intent" || physicalBrowserMode(mode)) {
      await send("Page.addScriptToEvaluateOnNewDocument", { source: `(() => {
        const stats = window.callbackIntentProbe = { peers: 0, offers: 0, localDescriptions: 0, media: 0, starts: [], lost: 0, answers: 0 };
        const diagnostics = ${physicalPickupMode(mode) || (mode === "installed-physical" && options.observeICE === true)}
          ? (window.callbackPickupDiagnostics = []) : null;
        const record = entry => {
          diagnostics.push({ elapsed: Math.round(performance.now()), ...entry });
          if (diagnostics.length > 30) diagnostics.shift();
        };
        const NativePeer = window.RTCPeerConnection;
        window.RTCPeerConnection = new Proxy(NativePeer, {
          construct(target, args, newTarget) {
            const peer = Reflect.construct(target, args, newTarget);
            window.callbackIntentPeer = peer;
            if (diagnostics) {
              peer.addEventListener("connectionstatechange", () => record({ peer: peer.connectionState, ice: peer.iceConnectionState }));
              const close = peer.close.bind(peer);
              peer.close = () => {
                stats.closedAt ??= Date.now();
                const route = new Error().stack?.split("\\n").slice(2, 6).map(line => line.trim());
                if (${connectedTeardownMode(mode) || connectedAgentEndMode(mode)}) {
                  stats.closeEvidence ??= { wall: stats.closedAt, monotonic: performance.now(), state: peer.connectionState, route };
                }
                record({ closing: peer.connectionState, route });
                return close();
              };
            }
            if (${physicalToneMode(mode)}) {
              const qa = window.stationQA ??= {};
              qa.peer = peer;
              peer.addEventListener("track", ({ track }) => {
                if (track.kind !== "audio") return;
                const player = new Audio();
                player.autoplay = true;
                player.muted = true;
                player.srcObject = new MediaStream([track]);
                Object.assign(qa, { remoteTrack: track, player });
                player.play().catch(() => { qa.playbackError = true; });
              });
            }
            stats.peers++;
            const offer = peer.createOffer.bind(peer);
            peer.createOffer = (...values) => { stats.offers++; return offer(...values); };
            const setLocal = peer.setLocalDescription.bind(peer);
            peer.setLocalDescription = (...values) => { stats.localDescriptions++; return setLocal(...values); };
            const setRemote = peer.setRemoteDescription.bind(peer);
            peer.setRemoteDescription = (...values) => { stats.answers++; return setRemote(...values); };
            return peer;
          }
        });
        const getMedia = navigator.mediaDevices.getUserMedia.bind(navigator.mediaDevices);
        navigator.mediaDevices.getUserMedia = async (...values) => {
          stats.media++;
          if (!${physicalToneMode(mode)}) return getMedia(...values);
          const qa = window.stationQA ??= {};
          const audioContext = new AudioContext();
          const oscillator = audioContext.createOscillator();
          const gain = audioContext.createGain();
          const destination = audioContext.createMediaStreamDestination();
          oscillator.frequency.value = 440;
          gain.gain.value = 0.4;
          oscillator.connect(gain).connect(destination);
          oscillator.start();
          await audioContext.resume();
          Object.assign(qa, { audioContext, oscillator });
          return destination.stream;
        };
        const nativeFetch = window.fetch.bind(window);
        window.fetch = async (input, init) => {
          const address = new URL(typeof input === "string" ? input : input.url, location.href);
          if (${mode === "installed-physical"} && address.origin === location.origin && init?.method === "POST" &&
              ["/api/agent/next", "/api/agent/complete", "/api/agent/voice/callback/call-later", ${JSON.stringify(physicalEnd)}].includes(address.pathname) &&
              typeof init.body === "string") {
            const actions = stats.actions ??= [];
            const record = { path: address.pathname, payload: JSON.parse(init.body) };
            actions.push(record);
            if (actions.length > 20) actions.shift();
            const response = await nativeFetch(input, init);
            const recordResponse = response.clone().json().then(body => {
              record.code = response.status;
              record.outcome = body?.callbackCompletion?.outcome ?? body?.outcome;
              record.revision = body?.callbackCompletion?.revision ?? body?.revision;
              record.state = body?.state;
              record.work = body?.work ? { id: body.work.id, state: body.work.state, channel: body.work.channel } : null;
              record.callbackReserved = body?.callbackReserved === true;
              record.callbackOffered = !!body?.callbackOffer;
              if (address.pathname === "/api/agent/voice/callback/call-later") {
                record.interactionId = body?.interactionId;
                record.deferredAt = body?.deferredAt;
                record.dueAt = body?.dueAt;
              }
            }, () => { record.code = response.status; });
            if (address.pathname === "/api/agent/voice/callback/call-later" && stats.dropCallLaterReply === true) {
              stats.dropCallLaterReply = false;
              await recordResponse;
              if (response.ok && record.outcome === "stored") throw new TypeError("QA discarded the committed Call Later acknowledgment");
            }
            return response;
          }
          if (${physicalCompleteMode(mode)} && address.origin === location.origin && address.pathname === "/api/agent/complete" &&
              typeof init?.body === "string") {
            const receipt = { payload: JSON.parse(init.body) };
            (stats.completions ??= []).push(receipt);
            const response = await nativeFetch(input, init);
            void response.clone().json().then(body => { receipt.outcome = body?.callbackCompletion?.outcome; }, () => {});
            return response;
          }
          const start = address.origin === location.origin && address.pathname === ${JSON.stringify(browserIntentStart)};
          if (!start) {
            const poll = address.pathname === ${JSON.stringify(browserIntentPoll)};
            const reservation = address.pathname === ${JSON.stringify(reservation)};
            if (!diagnostics || address.origin !== location.origin || (!poll && !reservation)) return nativeFetch(input, init);
            const caller = poll && ${mode === "installed-physical" && options.observeICE === true} ? new Error().stack : "";
            const source = caller?.includes("pollCallbackBrowserMedia") ? "media" : caller?.includes("loadAgentSnapshot") ? "snapshot" : "other";
            try {
              const response = await nativeFetch(input, init);
              void response.clone().json().then(body => {
                if (poll && typeof body?.readyUntil === "string") stats.setupReadyUntil ??= body.readyUntil;
                if (poll && (body?.connectedLeaseId || body?.connectedUntil)) stats.connectedLeaseReplies = (stats.connectedLeaseReplies ?? 0) + 1;
                record(poll ? {
                  poll: response.status, source, state: body?.state ?? null, answer: typeof body?.answer === "string",
                  ready: typeof body?.readyUntil === "string"
                } : {
                  reservation: response.status, state: body?.reservation?.state ?? null,
                  browser: !!body?.reservation?.browser, active: body?.reservation?.browser?.active === true
                });
              }, () => record({ path: poll ? "poll" : "reservation", source, status: response.status }));
              return response;
            } catch (error) {
              record({ path: poll ? "poll" : "reservation", source, error: error.name });
              throw error;
            }
          }
          const payload = typeof init?.body === "string" ? init.body : await input.clone().text();
          stats.starts.push(JSON.parse(payload));
          try {
            const response = await nativeFetch(input, init);
            void response.clone().text().catch(() => { stats.lost++; });
            return response;
          }
          catch (error) { stats.lost++; throw error; }
        };
      })()` });
    }
    const navigation = await send("Page.navigate", { url: browserOrigin });
    if (navigation.errorText) {
      const code = /^net::ERR_[A-Z0-9_]{1,70}$/.test(navigation.errorText) ? navigation.errorText : "unclassified CDP navigation error";
      throw new Error(`Fixture navigation failed (${code})`);
    }
    await until(() => evaluate(`Boolean(typeof busy === "boolean" && !busy && document.querySelector("#tenant-login")?.getClientRects().length)`), "Tenant sign-in form");
    const credentials = { tenant, email: options.email ?? "agent@example.invalid", password: options.password ?? "Local HTTP callback QA 3473" };
    assert.ok(await evaluate(`(() => {
      const form = document.querySelector("#tenant-login");
      for (const [name, value] of Object.entries(${JSON.stringify(credentials)})) form.elements.namedItem(name).value = value;
      if (!form.checkValidity()) return false;
      form.requestSubmit();
      return true;
    })()`), "Fixture sign-in form submitted");
    await until(() => visible("#agent"), "Signed-in Agent workspace");
    assert.ok(await evaluate("innerWidth === 390 && document.documentElement.scrollWidth <= 390"));
    const reload = () => send("Page.reload", { ignoreCache: true });
    const exactCookie = async () => {
      const { cookies } = await send("Network.getCookies", { urls: [browserOrigin] });
      return cookies.find(item => item.name === "__Host-poutinev2" && item.httpOnly && item.secure)?.value;
    };
    return { close, evaluate, foreground: () => send("Page.bringToFront"), press, chooseNextOption, chooseOption,
      visible, api, pausePost, rejectWrongOrigin, reload, exactCookie, network, responses };
  } catch (error) {
    await close();
    throw error;
  }
}

async function establish(browser, sibling, attemptId, mode) {
  const offer = await browser.evaluate(`(async () => {
    const peer = new RTCPeerConnection({ iceServers: [], iceCandidatePoolSize: 0 });
    const qa = window.stationQA = { peer };
    let stream;
    if (${joinedMode(mode)}) {
      const audioContext = new AudioContext();
      await audioContext.resume();
      const destination = audioContext.createMediaStreamDestination();
      const oscillator = audioContext.createOscillator();
      const amplitude = audioContext.createGain();
      oscillator.frequency.value = 440;
      amplitude.gain.value = 0.4;
      oscillator.connect(amplitude).connect(destination);
      oscillator.start();
      stream = destination.stream;
      peer.addEventListener("track", ({ track }) => {
        if (track.kind !== "audio") return;
        const player = new Audio();
        player.autoplay = true;
        player.muted = true;
        player.srcObject = new MediaStream([track]);
        Object.assign(qa, { remoteTrack: track, player });
        player.play().catch(() => { qa.playbackError = true; });
      });
      Object.assign(qa, { audioContext, oscillator, amplitude, destination });
    } else {
      stream = await navigator.mediaDevices.getUserMedia({ audio: true });
    }
    qa.stream = stream;
    const audio = peer.addTransceiver(stream.getAudioTracks()[0], { direction: "sendrecv", streams: [stream] });
    const pcmu = RTCRtpSender.getCapabilities("audio").codecs.filter(codec =>
      codec.mimeType.toLowerCase() === "audio/pcmu" && codec.clockRate === 8000 && (codec.channels ?? 1) === 1);
    audio.setCodecPreferences(pcmu);
    await peer.setLocalDescription(await peer.createOffer());
    return peer.localDescription.sdp.split(/\\r?\\n/)
      .filter(line => !line.startsWith("a=candidate:") && !line.startsWith("a=end-of-candidates")).join("\\r\\n");
  })()`);
  const payload = { attemptId, offer };
  const denied = await sibling.api("/qa/callback-station/start", payload);
  assert.equal(denied.code, 404, "Sibling SDP rejected despite having the exact attempt ID");
  if (ringingMode(mode) || ringingCancelMode(mode)) {
    assert.equal(await browser.rejectWrongOrigin("/qa/callback-station/start", payload), 403,
      "Exact owner SDP with wrong Origin denied");
  }
  const answer = await browser.api("/qa/callback-station/start", payload);
  assert.equal(answer.code, 200, "Owned fixture SDP accepted");
  assert.deepEqual(Object.keys(answer.body), ["answer"], "Chrome received SDP without native authority");
  await browser.evaluate(`window.stationQA.peer.setRemoteDescription({ type: "answer", sdp: ${JSON.stringify(answer.body.answer)} })`);
  await until(() => browser.evaluate(`(async () => {
    const peer = window.stationQA.peer;
    if (peer.connectionState !== "connected") return false;
    const stats = await peer.getStats();
    for (const transport of stats.values()) {
      if (!transport.selectedCandidatePairId) continue;
      const pair = stats.get(transport.selectedCandidatePairId);
      const remote = stats.get(pair?.remoteCandidateId);
      if (pair?.state === "succeeded" && remote?.protocol === "tcp" && remote.address === "127.0.0.1" && remote.port === 28572) return true;
    }
    return false;
  })()`), "Selected loopback ICE-TCP");
}

function sampleJoinedAudio(owner, allowEmpty = false) {
  return owner.evaluate(`(async () => {
    const { peer, audioContext, remoteTrack, player, playbackError } = window.stationQA;
    const network = async () => {
      const stats = await peer.getStats();
      const audio = [...stats.values()].find(report => report.type === "inbound-rtp" &&
        (report.kind ?? report.mediaType) === "audio");
      return { packets: audio?.packetsReceived ?? 0, codec: stats.get(audio?.codecId)?.mimeType ?? null };
    };
    const initial = await network();
    const report = {
      ...initial, track: remoteTrack?.readyState ?? null, muted: remoteTrack?.muted ?? null,
      playing: !!player && !player.paused && !playbackError, context: audioContext.state
    };
    if (report.track !== "live" || !report.playing || (!${allowEmpty} && initial.codec?.toLowerCase() !== "audio/pcmu")) return report;
    const recorder = new MediaRecorder(new MediaStream([remoteTrack]), { mimeType: "audio/webm;codecs=opus" });
    const chunks = [];
    const stopped = new Promise(resolve => {
      recorder.ondataavailable = event => chunks.push(event.data);
      recorder.onstop = () => resolve(true);
      recorder.onerror = () => resolve(false);
    });
    recorder.start();
    await new Promise(resolve => setTimeout(resolve, 750));
    if (recorder.state !== "inactive") recorder.stop();
    if (!await Promise.race([stopped, new Promise(resolve => setTimeout(() => resolve(false), 500))])) return report;
    const after = await network();
    Object.assign(report, after, { delta: after.packets - initial.packets });
    try {
      const bytes = await new Blob(chunks, { type: recorder.mimeType }).arrayBuffer();
      const decoded = await audioContext.decodeAudioData(bytes);
      const frames = decoded.getChannelData(0).subarray(Math.floor(decoded.length * 0.2), Math.floor(decoded.length * 0.8));
      let energy = 0;
      let peak = 0;
      for (const frame of frames) {
        energy += frame * frame;
        peak = Math.max(peak, Math.abs(frame));
      }
      const band = hz => {
        if (!energy) return 0;
        let real = 0;
        let imaginary = 0;
        for (let i = 0; i < frames.length; i++) {
          const phase = 2 * Math.PI * hz * i / decoded.sampleRate;
          real += frames[i] * Math.cos(phase);
          imaginary += frames[i] * Math.sin(phase);
        }
        return (real * real + imaginary * imaginary) / (frames.length * energy);
      };
      const hz880 = band(880);
      const hz440 = band(440);
      const ratioDB = 10 * Math.log10(Math.max(hz880, 1e-12) / Math.max(hz440, 1e-12));
      const rounded = value => Math.round(value * 10000) / 10000;
      return { ...report, samples: frames.length, peak: rounded(peak), hz880: rounded(hz880), hz440: rounded(hz440),
        ratioDB: rounded(ratioDB), matched: frames.length > 1000 && peak > 0.01 && hz880 > 0.12 && ratioDB >= 18 };
    } catch {
      return { ...report, decoded: false };
    }
  })()`);
}

async function verifyJoinedAudio(owner) {
  const samples = [];
  try {
    const evidence = await until(async () => {
      const sample = await sampleJoinedAudio(owner);
      samples.push(sample);
      if (samples.length > 3) samples.shift();
      return sample?.matched && sample.delta >= 12 && sample.codec?.toLowerCase() === "audio/pcmu" && sample;
    }, "Chrome decoded the 880 Hz recipient tone over inbound PCMU RTP", 4500);
    console.log(`PASS Chrome decoded 880 Hz at ${evidence.ratioDB.toFixed(1)} dB above 440 Hz over ${evidence.delta} advancing inbound RTP packets.`);
    return evidence;
  } catch (error) {
    throw new Error(`${error.message}. Decoded media samples: ${JSON.stringify(samples)}`);
  }
}

async function joined(owner, sibling, reservationResult, mode) {
  const { attemptId, interactionId } = reservationResult;
  const readStatus = async (state, workState) => {
    const response = await owner.api(status);
    if (response.code !== 200 || response.body?.state !== state) return false;
    assert.equal(response.body?.work?.id, interactionId, "Exact callback interaction retained");
    assert.equal(response.body?.work?.state, workState);
    return response.body;
  };
  const active = await until(() => readStatus("active", "callback_active"), "Exact native bridge and recipient audio witness");
  const nativeEnd = nativeEndMode(mode);
  const endPayload = nativeEnd ? { attemptId, interactionId: active.work.id, revision: active.work.revision, requestId: randomUUID() } : { attemptId };
  assert.equal((await sibling.api(status)).code, 404, "Sibling callback pickup status denied");
  await Promise.all([
    verifyJoinedAudio(owner),
    (async () => {
      assert.equal((await sibling.api(endCallback, endPayload)).code, 404, "Sibling End denied");
      assert.equal(await owner.rejectWrongOrigin(endCallback, endPayload), 403, "Exact owner cookie with wrong Origin denied");
    })()
  ]);
  const end = await owner.api(endCallback, endPayload);
  assert.equal(end.code, 200, "Exact owner requested callback End");
  assert.equal(end.body?.state, "ending", "End acknowledged the pending native operation");
  if (nativeEnd) {
    assert.equal(end.body.requestId, endPayload.requestId, "End acknowledged the original owner request ID");
    const requestedAt = Date.parse(end.body.requestedAt);
    const stopDeadline = Date.parse(end.body.stopDeadline);
    assert.ok(Number.isFinite(requestedAt) && stopDeadline - requestedAt === 15000, "End used its independent original 15-second window");
    assert.deepEqual(await owner.api(endCallback, endPayload), end, "Exact pending End replay preserved its committed receipt");
    assert.equal((await owner.api(endCallback, { ...endPayload, requestId: randomUUID() })).code, 409, "Changed End request ID denied");
    assert.equal((await owner.api(endCallback, { ...endPayload, revision: endPayload.revision + 1 })).code, 409, "Changed End revision denied");
  }
  const proofLost = mode === "joined-proof-loss" || mode === "joined-native-end-proof-loss";
  const afterEnd = proofLost ? "proof_lost" : "held";
  const held = await until(() => readStatus(afterEnd, "callback_active"), proofLost ?
    "Native terminal witness unavailable after End" : "Recipient terminal receipt withheld");
  assert.equal(held.work.revision, active.work.revision, "Native End alone did not move the callback to wrap-up");
  const nextWhileHeld = await sibling.api("/api/agent/next", {});
  assert.equal(nextWhileHeld.code, 200);
  assert.equal(nextWhileHeld.body?.callbackReserved, true, "Both terminal receipts must commit before the slot can progress");
  assert.ok(!nextWhileHeld.body?.work && !nextWhileHeld.body?.callbackOffer, "Sibling saw occupied capacity only");
  if (proofLost) {
    const snapshot = await owner.api("/api/agent");
    assert.equal(snapshot.code, 200);
    assert.equal(snapshot.body?.callbackReserved, true, "The owner still occupied the Agent slot after loss of terminal proof");
    assert.ok(!snapshot.body?.work && !snapshot.body?.callbackOffer);
    assert.equal((await owner.api("/qa/callback-station/receipt", {})).code, 409, "Missing terminal proof blocked owner settlement");
    const payload = { attemptId, interactionId, revision: held.work.revision, requestId: randomUUID(), dispositionId: disposition };
    assert.equal((await owner.api(complete, payload)).code, 409, "Missing terminal proof blocked owner disposition");
    const retained = await readStatus("proof_lost", "callback_active");
    assert.ok(retained, "Refused requests preserved the lost-proof state");
    assert.equal(retained.work.revision, active.work.revision, "Refused requests did not change the active revision");
    if (nativeEnd) {
      assert.deepEqual(await owner.api(endCallback, endPayload), end, "Exact End replay preserved its original receipt after proof loss");
      assert.equal((await sibling.api(endCallback, endPayload)).code, 404, "Sibling exact End replay denied after proof loss");
    }
    return;
  }
  assert.equal((await sibling.api("/qa/callback-station/receipt", {})).code, 404, "Sibling terminal settlement denied");
  assert.equal((await owner.api("/qa/callback-station/receipt", {})).code, 200, "Exact owner allowed terminal settlement");
  const wrap = await until(() => readStatus("wrap_up", "callback_wrap_up"), "Exact callback wrap-up and disposition options");
  assert.ok(wrap.work.revision > active.work.revision);
  assert.ok(wrap.dispositions?.some(option => option.id === disposition), "Queue-constrained disposition offered");
  assert.equal((await owner.api("/api/agent")).body?.callbackReserved, true, "Wrap-up retained the same Agent slot");
  const payload = { attemptId, interactionId, revision: wrap.work.revision, requestId: randomUUID(), dispositionId: disposition };
  assert.equal((await sibling.api(complete, payload)).code, 404, "Sibling disposition denied");
  const completed = await owner.api(complete, payload);
  assert.equal(completed.code, 200);
  assert.equal(completed.body?.state, "settled");
  assert.equal(completed.body?.work?.id, interactionId);
  assert.equal(completed.body?.work?.state, "callback_completed");
  assert.ok(completed.body.work.revision > wrap.work.revision);
  assert.deepEqual(await owner.api(complete, payload), completed, "Exact disposition replay preserved the original completion");
  assert.equal((await owner.api(complete, { ...payload, dispositionId: "changed-callback-fixture-complete" })).code, 409,
    "Changed disposition replay denied");
  assert.equal((await sibling.api(complete, payload)).code, 404, "Sibling exact disposition replay denied");
  if (nativeEnd) {
    assert.deepEqual(await owner.api(endCallback, endPayload), end, "Exact End replay after disposition preserved its original receipt");
    assert.equal((await sibling.api(endCallback, endPayload)).code, 404, "Sibling exact End replay denied after disposition");
  }
  const snapshot = await owner.api("/api/agent");
  assert.equal(snapshot.code, 200);
  assert.notEqual(snapshot.body?.callbackReserved, true, "Exact disposition released the original Agent slot");
  assert.ok(!snapshot.body?.work);
}

async function closeJoinedPeer(owner) {
  await owner.evaluate(`(async () => {
    const { peer, audioContext, oscillator, stream, player } = window.stationQA;
    if (player) {
      player.pause();
      player.srcObject = null;
    }
    oscillator.stop();
    stream.getTracks().forEach(track => track.stop());
    peer.close();
    await audioContext.close();
  })()`);
}

async function ringingNoAnswer(owner, sibling, reservationResult, apply) {
  const { attemptId, interactionId } = reservationResult;
  const readState = async expected => {
    const response = await owner.api(status);
    if (response.code !== 200) return false;
    const state = response.body?.state;
    assert.ok(!["active", "ending", "wrap_up", "settled", "failed"].includes(state),
      "The exact ringing attempt did not publish pickup, wrap-up or failure");
    if (state !== expected) return false;
    assert.deepEqual(response.body, { state: expected }, "Owner received status without native authority or active work");
    return true;
  };
  await until(() => readState("ringing"), "Exact recipient ringing");
  assert.equal((await sibling.api(status)).code, 404, "Sibling ringing status denied");
  const live = await owner.api(reservation);
  assert.deepEqual(live.body?.reservation, reservationResult, "Ringing used the exact original reservation");
  await until(() => readState("no_answer_receipts_held"), "No-answer receipt recovery retained capacity", 42000);
  assert.equal((await sibling.api(status)).code, 404, "Sibling no-answer status denied");
  for (const session of [owner, sibling]) {
    assert.equal((await session.api("/qa/callback-station/receipt", {})).code, 404, "Settlement route absent");
    assert.equal((await session.api(endCallback, { attemptId })).code, 404, "End route absent");
    assert.equal((await session.api(complete, { attemptId, interactionId })).code, 404, "Disposition route absent");
  }
  assert.deepEqual(await sibling.api(reservation), { code: 200, body: { reservation: null } });
  const ownerSnapshot = await owner.api("/api/agent");
  const siblingNext = await sibling.api("/api/agent/next", {});
  for (const snapshot of [ownerSnapshot, siblingNext]) {
    assert.equal(snapshot.code, 200);
    assert.equal(snapshot.body?.callbackReserved, true, "Original callback kept the Agent slot");
    assert.ok(!snapshot.body?.work && !snapshot.body?.callbackOffer, "Held no-answer receipts created neither work nor another offer");
  }
  assert.ok(interactionId, "Original reservation identified the callback task");
  assert.equal(await readState("no_answer_receipts_held"), true, "Refused requests preserved the held outcome");
  if (apply) {
    const ownerNext = await owner.api("/api/agent/next", {});
    assert.equal(ownerNext.code, 200);
    assert.equal(ownerNext.body?.callbackReserved, true, "Owner Next observed the original held capacity");
    assert.ok(!ownerNext.body?.work && !ownerNext.body?.callbackOffer, "Owner Next received no offer while the callback held capacity");
    await until(() => readState("no_answer_deferred"), "Exact owner deferred no-answer outcome", 42000);
    assert.equal((await sibling.api(status)).code, 404, "Sibling deferred status denied");
    const next = '[data-action="next"]';
    await until(() => owner.visible(`${next}:enabled`), "Agent Next after no-answer deferral");
    await owner.press(next);
    const ordinarySubject = "Ordinary task after callback deferral";
    await until(() => owner.evaluate(`document.querySelector("#work-subject")?.textContent === ${JSON.stringify(ordinarySubject)}`),
      "Ordinary offer displayed after no-answer deferral");
    const ordinary = await owner.api("/api/agent");
    assert.equal(ordinary.code, 200);
    assert.notEqual(ordinary.body?.callbackReserved, true, "No-answer deferral released the original Agent slot");
    assert.ok(!ordinary.body?.callbackOffer, "Deferred callback remained outside matching");
    const { id, subject, state, revision } = ordinary.body?.work ?? {};
    assert.match(id ?? "", /^[0-9a-f-]{36}$/);
    assert.notEqual(id, interactionId, "The ordinary offer is a different task");
    assert.equal(subject, ordinarySubject);
    assert.equal(state, "offered");
    assert.equal(revision, 2, "The ordinary task advanced once from its original pending revision");
    const replay = await owner.api("/api/agent/next", {});
    assert.equal(replay.code, 200);
    assert.deepEqual(replay.body?.work, ordinary.body?.work, "Repeated Next preserved the single ordinary offer");
    assert.ok(!replay.body?.callbackOffer);
  }
  await owner.evaluate(`(() => {
    const { peer, stream } = window.stationQA;
    stream.getTracks().forEach(track => track.stop());
    peer.close();
  })()`);
}

async function ringingCancel(owner, sibling, original, originalOffer, proofLoss) {
  const cancel = "/api/agent/voice/callback/cancel";
  const next = "/api/agent/next";
  const payload = { attemptId: original.attemptId };
  const readState = async expected => {
    const response = await owner.api(status);
    if (response.code !== 200) return false;
    assert.ok(["waiting", "ringing", "ringing_cancel_pending", "ringing_cancelled", "ringing_cancel_held"].includes(response.body?.state),
      "Ringing Cancel did not publish pickup, wrap-up or failure");
    if (response.body.state !== expected) return false;
    assert.deepEqual(response.body, { state: expected }, "Status disclosed only the exact owner state");
    return true;
  };
  await until(() => readState("ringing"), "Exact recipient ringing before owner Cancel");
  assert.equal((await sibling.api(status)).code, 404, "Sibling ringing status denied");
  assert.equal(await owner.rejectWrongOrigin(cancel, payload), 403, "Exact owner Cancel with the wrong Origin denied");
  assert.equal((await sibling.api(cancel, payload)).code, 404, "Sibling exact Cancel denied");
  const accepted = await owner.api(cancel, payload);
  assert.deepEqual(accepted, { code: 200, body: original }, "Normal owner Cancel accepted while the exact reservation remained held");

  const outcome = proofLoss ? "ringing_cancel_held" : "ringing_cancelled";
  await until(() => readState(outcome), "Exact owner ringing Cancel outcome");
  assert.equal((await sibling.api(status)).code, 404, "Sibling terminal Cancel status denied");
  assert.deepEqual(await sibling.api(reservation), { code: 200, body: { reservation: null } });
  for (const [route, body] of [
    ["/qa/callback-station/receipt", {}],
    [endCallback, payload],
    [complete, { ...payload, interactionId: original.interactionId }]
  ]) {
    assert.equal((await owner.api(route, body)).code, 404, "Owner fixture mutation route absent");
  }
  const replay = await owner.api(cancel, payload);
  assert.deepEqual(replay, { code: 200, body: { ...original, state: proofLoss ? "reserved" : "cancelled" } },
    "Replaying the original Cancel returned its exact reservation");
  const current = await owner.api(reservation);
  assert.deepEqual(current, { code: 200, body: { reservation: null } },
    "Reservation lookup hides a stopped attempt while Next independently reports whether it holds capacity");
  for (const session of [owner, sibling]) {
    const snapshot = await session.api(next, {});
    assert.equal(snapshot.code, 200);
    assert.equal(Boolean(snapshot.body?.callbackReserved), proofLoss);
    assert.ok(!snapshot.body?.work && !snapshot.body?.callbackOffer, "Next returned no phantom work or callback offer");
    if (!proofLoss) assert.equal(snapshot.body?.available, false, "Released Agent stayed unavailable");
  }
  if (!proofLoss) {
    const available = await owner.api("/api/agent/availability", { available: true });
    assert.equal(available.code, 200);
    assert.equal(available.body?.available, true, "Agent used standard Available to resume matching");
    const offered = await owner.api(next, {});
    assert.equal(offered.code, 200);
    assert.ok(!offered.body?.work && !offered.body?.callbackReserved);
    const callback = offered.body?.callbackOffer;
    assert.equal(callback?.id, original.interactionId, "Available Agent received the original callback");
    assert.equal(callback?.revision, originalOffer.revision + 3, "Reserve, requeue and reoffer each advanced one revision");
    assert.deepEqual(await owner.api(cancel, payload), replay, "Historical Cancel did not affect the reoffered callback");
    const repeated = await owner.api(next, {});
    assert.equal(repeated.code, 200);
    assert.deepEqual(repeated.body?.callbackOffer, callback, "Next replay preserved the original reoffer");
  }
  await owner.evaluate(`(() => {
    const { peer, stream } = window.stationQA;
    stream.getTracks().forEach(track => track.stop());
    peer.close();
  })()`);
}

async function browserIntent(owner, sibling, original, readyFile) {
  const cancel = "/api/agent/voice/callback/cancel";
  const control = "#agent-callback-connect";
  const snapshot = async () => {
    const result = await owner.api(reservation);
    assert.equal(result.code, 200);
    return result.body.reservation;
  };
  const metadata = (id, revision, requestId = randomUUID()) => ({
    attemptId: id.attemptId, interactionId: id.interactionId, revision, requestId
  });
  const expected = (id, input) => ({ ...metadata(id, input.revision, input.requestId), state: "pending", deadline: id.deadline });
  const publicInput = ({ sdp, ...input }) => input;
  const requirePending = (reply, id, input) => {
    assert.deepEqual(reply, { code: 200, body: expected(id, input) }, "Normal API accepted only exact pending authority");
  };
  const probe = () => owner.evaluate("window.callbackIntentProbe");
  const newOffer = session => session.evaluate(`(async () => {
    const peer = new RTCPeerConnection({ iceServers: [] });
    try {
      const audio = peer.addTransceiver("audio", { direction: "sendrecv" });
      audio.setCodecPreferences(RTCRtpSender.getCapabilities("audio").codecs.filter(codec =>
        codec.mimeType.toLowerCase() === "audio/pcmu" && codec.clockRate === 8000 && (codec.channels ?? 1) === 1));
      return (await peer.createOffer()).sdp.split(/\\r?\\n/)
        .filter(line => !line.startsWith("a=candidate:") && !line.startsWith("a=end-of-candidates")).join("\\r\\n");
    } finally { peer.close(); }
  })()`);
  const reserveAgain = async () => {
    const availability = await owner.api("/api/agent/availability", { available: true });
    assert.equal(availability.code, 200);
    const offered = await owner.api("/api/agent/next", {});
    assert.equal(offered.code, 200);
    const offer = offered.body?.callbackOffer;
    assert.equal(offer?.id, original.interactionId, "Original-ranked callback was reoffered");
    const held = await owner.api("/api/agent/voice/callback/reserve", {
      interactionId: offer.id, revision: offer.revision, requestId: randomUUID()
    });
    assert.equal(held.code, 200);
    assert.equal(held.body?.state, "reserved");
    const active = await snapshot();
    assert.equal(active?.attemptId, held.body.attemptId);
    assert.deepEqual(active.browser, { revision: offer.revision + 1 });
    return active;
  };
  const createPending = async id => {
    const input = { ...metadata(id, id.browser.revision), sdp: await newOffer(owner) };
    requirePending(await owner.api(browserIntentStart, input), id, input);
    return input;
  };

  assert.ok(isAbsolute(readyFile), "Host restart acknowledgement is an absolute local file");
  assert.deepEqual(Object.keys(original.browser ?? {}), ["revision"], "An unclaimed reservation exposes only the exact browser revision");
  const cookie = await owner.exactCookie();
  assert.ok(cookie && cookie !== await sibling.exactCookie(), "Two real sessions share an Agent without sharing a cookie");
  await until(() => owner.visible(`${control}:enabled`), "Owner-only callback Connect");
  await owner.press(control);
  await until(async () => (await probe()).lost === 1, "First committed Connect response lost over HTTPS");
  const first = await probe();
  assert.equal(first.peers, 1, "Keyboard Connect created exactly one real Chrome peer");
  assert.equal(first.offers, 1, "Keyboard Connect generated exactly one offer");
  assert.equal(first.localDescriptions, 0, "Pending only creates an offer without gathering ICE");
  assert.equal(first.media, 0, "Pending Connect never asks for a microphone");
  const input = first.starts[0];
  assert.deepEqual(Object.keys(input ?? {}).sort(), ["attemptId", "interactionId", "requestId", "revision", "sdp"]);
  assert.equal(input.attemptId, original.attemptId);
  assert.equal(input.interactionId, original.interactionId);
  assert.equal(input.revision, original.browser.revision);
  assert.match(input.requestId, /^[0-9a-f-]{36}$/);
  assert.match(input.sdp, /(?:^|\r?\n)m=audio /);
  const poll = publicInput(input);
  const saved = await snapshot();
  assert.deepEqual(saved, { ...original, browser: { ...original.browser, requestId: input.requestId } },
    "Owned reservation already exposed the same committed request when its first response was lost");
  assert.deepEqual(await sibling.api(reservation), { code: 200, body: { reservation: null } });
  assert.equal((await sibling.api(browserIntentStart, input)).code, 404);
  assert.equal((await sibling.api(browserIntentPoll, poll)).code, 404);
  assert.equal(await owner.rejectWrongOrigin(browserIntentStart, input), 403);
  assert.equal(await owner.rejectWrongOrigin(browserIntentPoll, poll), 403);
  assert.equal((await owner.api(browserIntentPoll, { ...poll, requestId: randomUUID() })).code, 404);
  const changedOffer = await newOffer(sibling);
  assert.notEqual(changedOffer, input.sdp);
  assert.equal((await owner.api(browserIntentStart, { ...input, sdp: changedOffer })).code, 409);
  requirePending(await owner.api(browserIntentStart, input), original, input);
  assert.equal((await probe()).peers, 1, "Exact same-body replay did not create a replacement peer");
  for (const path of [status, "/qa/callback-station/start", "/qa/callback-station/receipt", endCallback, complete]) {
    assert.equal((await owner.api(path)).code, 404, "Normal agent mode exposes no QA authority");
  }

  const originalPage = await owner.evaluate("performance.timeOrigin");
  console.log(`CALLBACK_BROWSER_INTENT_RESTART ${original.attemptId}`);
  await until(() => {
    try { return readFileSync(readyFile, "utf8") === `${original.attemptId}\n`; }
    catch (error) { if (error.code !== "ENOENT") throw error; return false; }
  }, "Replacement Platform process on the original HTTPS origin", 16000);
  await owner.reload();
  await until(() => owner.evaluate(`performance.timeOrigin !== ${originalPage} && Boolean(window.callbackIntentProbe)`),
    "Fresh document from replacement Platform");
  await until(() => owner.visible("#agent"), "Original signed-in Chrome after backend replacement");
  assert.equal(await owner.exactCookie(), cookie, "Backend replacement preserved the original exact session cookie");
  await until(() => owner.evaluate('document.body.innerText.includes("Connection requested")'), "Recovered agent Connection requested state");
  requirePending(await owner.api(browserIntentPoll, poll), original, input);
  assert.deepEqual(await snapshot(), saved, "Replacement recovered the exact original pending reservation");
  const recovered = await probe();
  assert.equal(recovered.peers, 0);
  assert.equal(recovered.offers, 0);
  assert.equal(recovered.localDescriptions, 0);
  assert.equal(recovered.media, 0);
  assert.deepEqual(recovered.starts, [], "Reload resumed Poll without issuing a new Start");
  assert.equal((await owner.api(cancel, { attemptId: original.attemptId })).body?.state, "cancelled");
  assert.equal((await owner.api(browserIntentPoll, poll)).code, 404);
  assert.equal((await owner.api(browserIntentStart, input)).code, 404);
  assert.equal(await snapshot(), null);

  const racing = await reserveAgain();
  const racingInput = { ...metadata(racing, racing.browser.revision), sdp: await newOffer(owner) };
  const [start, stopped] = await Promise.all([
    owner.api(browserIntentStart, racingInput), owner.api(cancel, { attemptId: racing.attemptId })
  ]);
  assert.equal(stopped.code, 200);
  assert.equal(stopped.body?.state, "cancelled");
  if (start.code === 200) requirePending(start, racing, racingInput);
  else assert.equal(start.code, 404);
  assert.equal((await owner.api(browserIntentPoll, publicInput(racingInput))).code, 404);
  assert.equal((await owner.api(browserIntentStart, racingInput)).code, 404);

  const expiring = await reserveAgain();
  const expiringInput = await createPending(expiring);
  await until(async () => (await owner.api(browserIntentPoll, publicInput(expiringInput))).code === 404,
    "The original reservation cutoff denied pending authority", 34000);
  assert.ok(Date.now() >= Date.parse(expiring.deadline), "Cutoff test waited for the actual original offer deadline");
  assert.equal((await owner.api(browserIntentStart, expiringInput)).code, 404);
  assert.equal(await snapshot(), null);

  const loggedOut = await reserveAgain();
  const logoutInput = await createPending(loggedOut);
  assert.equal((await owner.api("/api/logout", {})).code, 200);
  assert.equal((await owner.api(browserIntentPoll, publicInput(logoutInput))).code, 401);
  assert.equal((await owner.api(browserIntentStart, logoutInput)).code, 401);
  assert.equal((await sibling.api(browserIntentPoll, publicInput(logoutInput))).code, 404);
  const actualProbe = await probe();
  assert.equal(actualProbe.localDescriptions, 0);
  assert.equal(actualProbe.media, 0);
}

async function browserPhysical(owner, sibling, held, mode, endReadyFile) {
  const control = "#agent-callback-connect";
  assert.equal(held.browser?.active, true, "Exact owned reservation enabled live browser audio");
  await until(() => owner.visible(`${control}:enabled`), "Active owner Connect");
  await owner.press(control);
  const observed = await until(async () => {
    const probe = await owner.evaluate("callbackIntentProbe");
    return probe.starts.length === 1 && probe;
  }, "One live callback browser offer");
  assert.equal(observed.peers, 1);
  assert.equal(observed.offers, 1);
  assert.equal(observed.localDescriptions, 1);
  assert.equal(observed.media, 1);
  const { sdp, ...scope } = observed.starts[0];
  assert.deepEqual({ attemptId: held.attemptId, interactionId: held.interactionId, revision: held.browser.revision },
    { attemptId: scope.attemptId, interactionId: scope.interactionId, revision: scope.revision });
  assert.match(sdp, /(?:^|\r\n)a=rtpmap:0 PCMU\/8000(?:\r\n|$)/i);
  assert.doesNotMatch(sdp, /(?:^|\r\n)a=candidate:/);
  assert.equal((await sibling.api(browserIntentPoll, scope)).code, 404);
  assert.equal(await owner.rejectWrongOrigin(browserIntentPoll, scope), 403);
  const connected = () => owner.evaluate(`(async () => {
    const peer = callbackIntentPeer;
    if (peer.connectionState !== "connected") return null;
    const stats = await peer.getStats();
    let transport;
    let outgoing;
    for (const report of stats.values()) {
      if (report.type === "transport" && report.selectedCandidatePairId) transport = report;
      if (report.type === "outbound-rtp" && (report.kind === "audio" || report.mediaType === "audio")) outgoing = report;
    }
    const pair = stats.get(transport?.selectedCandidatePairId);
    const local = stats.get(pair?.localCandidateId);
    const remote = stats.get(pair?.remoteCandidateId);
    const codec = stats.get(outgoing?.codecId);
    if (pair?.state !== "succeeded" || local?.protocol !== "tcp" || remote?.protocol !== "tcp" ||
        remote.address !== "127.0.0.1" || remote.port !== 28572 || codec?.mimeType?.toLowerCase() !== "audio/pcmu") return null;
    return outgoing.packetsSent;
  })()`);
  const sent = await until(connected, "Selected loopback TCP and outbound PCMU on the Connect peer", 18000);
  await until(async () => (await connected()) > sent + 2, "Advancing outbound PCMU on the same peer", 2500);
  const successful = await owner.evaluate("callbackIntentProbe");
  assert.equal(successful.answers, 1, "The original peer applied one exact answer");
  assert.equal(successful.peers, 1);
  assert.equal(successful.starts.length, 1);
  console.log(`CALLBACK_BROWSER_PHYSICAL_MEDIA ${held.attemptId}`);
  if (mode === "browser-physical-bridge") {
    await verifyJoinedAudio(owner);
    assert.equal(await owner.evaluate("window.stationQA.peer === callbackIntentPeer"), true);
    console.log(`CALLBACK_BROWSER_PHYSICAL_RECIPROCAL ${held.attemptId}`);
  }
  if (physicalPickupMode(mode)) {
    await browserPhysicalPickup(owner, sibling, held, scope, connected, mode);
    if (physicalEndMode(mode)) await browserPhysicalEnd(owner, sibling, held, mode);
  }
  if (connectedMediaMode(mode)) {
    const agentEnd = connectedAgentEndMode(mode);
    const lease = await browserConnectedAfterSetup(owner, sibling, held, scope, connected, agentEnd);
    if (agentEnd) {
      assert.ok(endReadyFile && isAbsolute(endReadyFile), "The host observes reciprocal media before keyboard End");
      await until(() => existsSync(endReadyFile) && readFileSync(endReadyFile, "utf8") === `${held.attemptId}\n`,
        "Independent recipient media observation", 6000);
      await browserPhysicalEnd(owner, sibling, held, mode);
      const teardownMode = mode.endsWith("claim-loss") ? "browser-physical-connected-generation-retire" : "browser-physical-connected-end";
      await browserConnectedTeardown(owner, held, lease, teardownMode);
    }
    if (connectedTeardownMode(mode)) await browserConnectedTeardown(owner, held, lease, mode);
  }
  if (connectedLossMode(mode)) await browserConnectedLoss(owner, held, mode);
  await until(() => owner.evaluate('callbackIntentPeer.connectionState === "closed"'), "Bounded callback browser teardown",
    mode === "browser-physical-connected" ? 65000 : 22000);
  if (physicalCompleteMode(mode)) await browserPhysicalComplete(owner, sibling, held, mode);
  const pollStatuses = owner.responses.filter(([path]) => path === browserIntentPoll).map(([, status]) => status);
  console.log(`CALLBACK_BROWSER_PHYSICAL_POLL_STATUS ${pollStatuses.slice(-12).join(",")}`);
  if (mode === "browser-stale-ready") {
    const timeOrigin = await owner.evaluate("performance.timeOrigin");
    await owner.reload();
    await until(async () => await owner.evaluate("performance.timeOrigin") !== timeOrigin && await owner.visible("#agent"),
      "Callback reload after expired readiness");
    const afterReload = await owner.evaluate("callbackIntentProbe");
    assert.equal(afterReload.peers, 0, "Reload created no replacement browser peer");
    assert.equal(afterReload.starts.length, 0, "Reload issued no new Start");
  }
  for (const session of [owner, sibling]) {
    assert.ok(session.network.every(value => value === "about:blank" || new URL(value).origin === origin));
  }
  console.log("PASS signed-in keyboard Connect used one Chrome peer, one answer and loopback PCMU ICE-TCP.");
}

async function browserPhysicalPickup(owner, sibling, held, scope, outboundPackets, mode) {
  const connectedStatus = () => owner.evaluate(`(() => {
    const status = document.querySelector("#agent-callback-status");
    return status?.getClientRects().length > 0 && status.textContent.trim() === "Callback connected.";
  })()`);
  const exactPeer = () => owner.evaluate(`window.stationQA.peer === callbackIntentPeer && callbackIntentPeer.connectionState === "connected" &&
    callbackIntentProbe.peers === 1 && callbackIntentProbe.answers === 1 && callbackIntentProbe.starts.length === 1`);
  if (connectedLossMode(mode)) {
    await verifyJoinedAudio(owner);
    return;
  }
  if (mode === "browser-physical-pickup-one-way") {
    const minimum = Date.now() + 1000;
    const sent = await outboundPackets();
    const [sample] = await Promise.all([sampleJoinedAudio(owner, true), (async () => {
      do {
        assert.equal(await connectedStatus(), false, "One-way media never showed Callback connected");
        assert.equal(await exactPeer(), true, "One-way scenario kept the original Chrome peer and answer");
        const snapshot = await owner.api("/api/agent");
        assert.equal(snapshot.code, 200);
        assert.equal(snapshot.body?.callbackReserved, true, "Original capacity remained occupied during one-way media");
        assert.equal(snapshot.body?.work ?? null, null);
        assert.equal(snapshot.body?.callbackOffer ?? null, null);
        await pause(100);
      } while (Date.now() < minimum);
    })()]);
    assert.equal(sample?.track, "live", "One-way check measured the original negotiated remote track");
    assert.ok(sample.playing && !sample.matched && (!sample.packets || (sample.samples > 1000 && sample.codec?.toLowerCase() === "audio/pcmu")),
      `One-way media did not deliver the opposite 880 Hz tone. Sample ${JSON.stringify(sample)}`);
    assert.ok((await outboundPackets()) >= sent + 12, "One-way media still carried progressing Chrome PCMU");
    const own = await owner.api(reservation);
    assert.equal(own.code, 200);
    assert.equal(own.body?.reservation?.attemptId, held.attemptId);
    assert.equal(own.body?.reservation?.interactionId, held.interactionId);
    assert.equal(own.body?.reservation?.state, "reserved");
    assert.equal(await connectedStatus(), false);
    assert.equal((await sibling.api(browserIntentPoll, scope)).code, 404);
    console.log(`One-way Chrome sample received ${sample.packets} RTP packets, decoded peak ${sample.peak ?? "unavailable without RTP"}.`);
    console.log(`CALLBACK_BROWSER_PHYSICAL_PICKUP_ONE_WAY ${held.attemptId}`);
    return;
  }

  const [heard] = await Promise.all([
    verifyJoinedAudio(owner),
    until(connectedStatus, "Exact signed-in Callback connected status",
      connectedMediaMode(mode) ? 6000 : 4500)
  ]);
  if (physicalEndMode(mode)) {
    const originalConnected = await owner.evaluate(`(() => {
      const entry = callbackReservation;
      return entry?.state === "connected" && entry.attemptId === ${JSON.stringify(held.attemptId)} &&
        entry.interactionId === ${JSON.stringify(held.interactionId)} && entry.browser?.active &&
        entry.browser.revision === ${held.browser.revision} && entry.browser.endSupported === true &&
        window.stationQA.peer === callbackIntentPeer && callbackIntentPeer.connectionState === "connected" &&
        callbackIntentProbe.peers === 1 && callbackIntentProbe.answers === 1 && callbackIntentProbe.starts.length === 1;
    })()`);
    assert.equal(originalConnected, true, "End starts from the live original Connected scope and one browser answer");
    console.log(`CALLBACK_BROWSER_PHYSICAL_PICKUP ${held.attemptId}`);
    return;
  }
  const [own, samePeer, siblingPoll] = await Promise.all([
    owner.api(reservation), exactPeer(), sibling.api(browserIntentPoll, scope),
  ]);
  assert.equal(own.code, 200);
  assert.equal(own.body?.reservation?.attemptId, held.attemptId);
  assert.equal(own.body?.reservation?.interactionId, held.interactionId);
  assert.equal(own.body?.reservation?.state, "connected");
  assert.equal(own.body?.reservation?.browser?.active, true);
  assert.equal(own.body?.reservation?.browser?.revision, held.browser.revision);
  assert.equal(samePeer, true, "Pickup preserved the original negotiated Chrome peer and its one answer");
  await until(async () => await owner.evaluate(`(async () => {
    for (const report of (await callbackIntentPeer.getStats()).values()) {
      if (report.type === "inbound-rtp" && (report.kind ?? report.mediaType) === "audio") {
        return report.packetsReceived > ${heard.packets};
      }
    }
    return false;
  })()`), "Inbound RTP continued after the same browser reported pickup", 1000);
  assert.equal(await connectedStatus(), true);
  assert.equal(siblingPoll.code, 404);
  console.log(`CALLBACK_BROWSER_PHYSICAL_PICKUP ${held.attemptId}`);
}

async function browserConnectedAfterSetup(owner, sibling, held, scope, outboundPackets, agentEnd) {
  const lease = await until(() => owner.evaluate(`(async () => {
    const a = callbackBrowserAttempt;
    if (!a?.connectedLeaseId || a.peer !== callbackIntentPeer) return null;
    const transport = Array.from((await a.peer.getStats()).values()).find(report =>
      report.type === "transport" && report.selectedCandidatePairId && report.dtlsState === "connected");
    return a?.connectedLeaseId && a.connectedUntil && a.readyUntil && a.peer === callbackIntentPeer && {
      id: a.connectedLeaseId, until: a.connectedUntil, setup: a.readyUntil, cutoff: a.connectedCutoff,
      pair: transport?.selectedCandidatePairId, transport: transport?.id
    };
  })()`), "The original browser receives the acknowledged connected lease", 3000);
  assert.ok(lease.pair && lease.transport);
  assert.ok(Date.parse(lease.setup) < Date.parse(lease.until) && Date.parse(lease.until) <= Date.parse(held.deadline));
  await until(() => owner.evaluate(`Date.now() >= Date.parse(${JSON.stringify(lease.setup)}) + 100 &&
      performance.now() > callbackBrowserAttempt?.readyCutoff`), "The immutable setup cutoff has passed", 6500);
  const sent = await outboundPackets();
  assert.ok(Number.isFinite(sent), "The original ICE/DTLS transport still has advancing PCMU");
  const [heard, exact] = await Promise.all([verifyJoinedAudio(owner), owner.api(browserIntentPoll, scope)]);
  assert.ok(heard.packets >= 12 && (await outboundPackets()) >= sent + 12);
  assert.equal(exact.code, 200);
  assert.equal(exact.body?.connected, true);
  assert.equal(exact.body?.connectedLeaseId, lease.id);
  assert.equal(exact.body?.connectedUntil, lease.until);
  assert.equal(exact.body?.readyUntil, lease.setup);
  assert.equal(exact.body?.answer, undefined);
  assert.equal(exact.body?.endSupported, agentEnd ? true : undefined);
  assert.equal((await sibling.api(browserIntentPoll, scope)).code, 404);
  assert.equal(await owner.evaluate(`(async () => {
    const transport = (await callbackIntentPeer.getStats()).get(${JSON.stringify(lease.transport)});
    return transport?.selectedCandidatePairId === ${JSON.stringify(lease.pair)} && transport.dtlsState === "connected";
  })()`), true, "The same selected ICE pair and DTLS transport stayed live after setup");
  assert.equal(await owner.evaluate(`callbackBrowserAttempt?.peer === callbackIntentPeer && window.stationQA.peer === callbackIntentPeer &&
    callbackIntentPeer.connectionState === "connected" && callbackIntentProbe.peers === 1 && callbackIntentProbe.answers === 1 &&
    callbackIntentProbe.starts.length === 1`), true, "The original peer remained live with one SDP answer");
  console.log(`CALLBACK_BROWSER_CONNECTED_AFTER_SETUP ${held.attemptId} ${lease.id}`);
  return lease;
}

async function browserConnectedTeardown(owner, held, lease, mode) {
  const allowance = 250;
  const wallCutoff = Date.parse(lease.until);
  const setupCutoff = Date.parse(lease.setup);
  assert.ok(Number.isFinite(lease.cutoff), "The original connected peer has a monotonic cutoff");
  const evidence = await until(() => owner.evaluate(`(() => {
    if (callbackIntentPeer?.connectionState !== "closed") return null;
    const probe = callbackIntentProbe;
    return { ...probe.closeEvidence, samePeer: window.stationQA.peer === callbackIntentPeer,
      peers: probe.peers, offers: probe.offers, localDescriptions: probe.localDescriptions,
      answers: probe.answers, media: probe.media, starts: probe.starts.length };
  })()`), "The original Chrome peer closes after the connected teardown trigger", Math.max(0, wallCutoff - Date.now()) + allowance);
  assert.ok(evidence.wall > setupCutoff && evidence.wall <= wallCutoff + allowance && evidence.monotonic <= lease.cutoff + allowance,
    "Chrome closed after setup and within 250 ms of both original connected cutoffs");
  const { wall, monotonic, state, route: stack, ...counts } = evidence;
  assert.deepEqual(counts, { samePeer: true, peers: 1, offers: 1, localDescriptions: 1, answers: 1, media: 1, starts: 1 },
    "Chrome closed its single original peer without another Connect, offer or answer");
  const route = stack?.join("\n") ?? "";
  let cause;
  if (["disconnected", "failed"].includes(state)) cause = "transport";
  else if (route.includes("pollCallbackBrowserMedia")) cause = "poll";
  else if (route.includes("armCallbackBrowserMediaExpiry")) cause = "lease";
  else if (route.includes("syncAgentCallback")) cause = "reservation";
  else if (wall >= wallCutoff || monotonic >= lease.cutoff) cause = "at-cutoff";
  assert.ok(cause, `Unrecognized original peer close route: ${route}`);
  const markers = {
    "browser-physical-connected-adapter-loss": ["CALLBACK_BROWSER_CONNECTED_ADAPTER_CLOSE", "CALLBACK_BROWSER_CONNECTED_ADAPTER_LOSS"],
    "browser-physical-connected-generation-retire": ["CALLBACK_BROWSER_CONNECTED_GENERATION_RETIRE_CLOSE", "CALLBACK_BROWSER_CONNECTED_GENERATION_RETIRE"],
    "browser-physical-connected-end": ["CALLBACK_BROWSER_CONNECTED_END_CLOSE", "CALLBACK_BROWSER_CONNECTED_END"],
  };
  const [closeMarker, successMarker] = markers[mode];
  console.log(`${closeMarker} ${held.attemptId} ${lease.id} ${cause} ${wallCutoff} ${wall}`);
  console.log(`${successMarker} ${held.attemptId}`);
}

async function browserConnectedLoss(owner, held, mode) {
  const setup = await owner.evaluate("callbackIntentProbe.setupReadyUntil");
  assert.ok(setup, "The original browser had setup readiness and no connected lease");
  await until(() => owner.evaluate(`Date.now() >= Date.parse(${JSON.stringify(setup)}) &&
    callbackIntentPeer?.connectionState === "closed" && !callbackBrowserAttempt?.connectedLeaseId &&
    !callbackIntentProbe.connectedLeaseReplies`),
  "The original setup expires without connected authority", 6800);
  assert.equal(await owner.evaluate("callbackIntentProbe.answers === 1 && callbackIntentProbe.peers === 1 && callbackIntentProbe.starts.length === 1"), true);
  if (mode === "browser-physical-connected-native-ack-loss") {
    const closedAt = await owner.evaluate("callbackIntentProbe.closedAt");
    const setupAt = Date.parse(setup);
    assert.ok(Number.isFinite(closedAt) && closedAt <= setupAt + 250,
      "Chrome closed the exact peer by the original setup cutoff within 250 ms of timer scheduling");
    console.log(`CALLBACK_BROWSER_CONNECTED_SETUP_CLOSE ${held.attemptId} ${setupAt} ${closedAt}`);
    console.log(`CALLBACK_BROWSER_CONNECTED_NATIVE_ACK_LOSS ${held.attemptId}`);
    return;
  }
  console.log(`CALLBACK_BROWSER_CONNECTED_CLAIM_LOSS ${held.attemptId}`);
}

async function browserPhysicalEnd(owner, sibling, held, mode) {
  const control = "#agent-callback-end";
  await until(() => owner.visible(`${control}:enabled`), "End call on the original connected callback", 1200);
  await owner.press(control);
  const input = await until(() => owner.evaluate("callbackBrowserAttempt?.endRequest"), "Exact End request from the keyboard", 800);
  assert.equal(input.attemptId, held.attemptId);
  assert.equal(input.interactionId, held.interactionId);
  assert.equal(input.pickupRevision, held.browser.revision + 1);
  assert.match(input.requestId, /^[0-9a-f-]{36}$/);
  const [foreign, originStatus] = await Promise.all([
    sibling.api(physicalEnd, input), owner.rejectWrongOrigin(physicalEnd, input),
  ]);
  assert.equal(foreign.code, 404, "Another signed-in session cannot issue or replay this End");
  assert.equal(originStatus, 403, "The original cookie cannot send End from a foreign Origin");
  const replay = await until(async () => {
    const result = await owner.api(physicalEnd, input);
    return result.code === 200 && result.body?.outcome === "replayed" && result;
  }, "Redacted owner End replay", 1000);
  assert.deepEqual(replay.body, { outcome: "replayed" });
  if (mode === "browser-physical-end-claim-loss" || mode === "browser-physical-connected-agent-end-claim-loss") {
    assert.equal(await owner.evaluate('callbackIntentPeer.connectionState'), "connected",
      "Lost worker acknowledgment kept the original browser peer connected");
  }
  console.log(`CALLBACK_BROWSER_PHYSICAL_END ${held.attemptId}`);
}

async function replayBrowserPhysicalCompletion(owner, mode) {
  const recorded = () => owner.evaluate("callbackIntentProbe.completions");
  if (mode === "browser-physical-complete-loss") {
    const retry = "#work-completion-retry";
    const resolution = await until(async () => {
      const calls = await recorded();
      if (calls?.length === 1 && calls[0].outcome === "replayed") return "transport";
      if (await owner.visible(`${retry}:enabled`)) return "keyboard";
    }, "Recover the same ordinary completion after response loss", 5500);
    // Chromium can transparently replay a request on a pooled connection
    // closed before response bytes. The independent backend proves the loss
    // and the same payload in either transport or keyboard recovery.
    if (resolution === "transport") return;
    await owner.press(retry);
  } else {
    const first = await until(async () => (await recorded())?.find(value => value.outcome === "stored"),
      "Ordinary Complete returned its committed receipt");
    const replay = await owner.api("/api/agent/complete", first.payload);
    assert.equal(replay.code, 200);
    assert.equal(replay.body?.callbackCompletion?.outcome, "replayed");
  }
  const both = await until(async () => {
    const observed = await recorded();
    return observed?.[1]?.outcome === "replayed" && observed;
  }, "Same ordinary Complete request returned the replay outcome");
  assert.equal(both.length, 2);
  assert.deepEqual(both[1].payload, both[0].payload);
}

async function browserPhysicalComplete(owner, sibling, held, mode) {
  const completeControl = '[data-action="complete"]';
  const nextControl = '[data-action="next"]';
  const disposition = "43c35bd3-2550-4dbe-aafa-88845b8c8022";
  const wrap = await until(async () => {
    const snapshot = await owner.api("/api/agent");
    return snapshot.code === 200 && snapshot.body?.callbackWrap?.attemptId === held.attemptId && snapshot.body.callbackWrap;
  }, "The original signed-in Agent sees the settled callback in Wrap-up", 10000);
  assert.equal(wrap.interactionId, held.interactionId);
  assert.deepEqual(wrap.dispositions, [{ id: disposition, label: "Contact reached" }]);
  const [nextBefore, siblingView] = await Promise.all([owner.api("/api/agent/next", {}), sibling.api("/api/agent")]);
  assert.equal(nextBefore.code, 200);
  assert.equal(nextBefore.body?.callbackReserved, true);
  assert.equal(nextBefore.body?.work, null);
  assert.equal(siblingView.body?.callbackWrap, undefined);
  const completionPath = "/api/agent/complete";
  const denied = { id: held.interactionId, attemptId: held.attemptId, revision: wrap.revision,
    requestId: randomUUID(), dispositionId: disposition };
  assert.equal((await sibling.api(completionPath, denied)).code, 404, "Sibling session could not complete the original physical callback");
  assert.equal(await owner.rejectWrongOrigin(completionPath, denied), 403, "Wrong Origin could not complete the original physical callback");
  assert.equal((await owner.api(completionPath, { ...denied, revision: wrap.revision + 1 })).code, 409);
  assert.equal((await owner.api(completionPath, { ...denied, dispositionId: randomUUID() })).code, 409);
  await owner.evaluate("callbackIntentProbe.completions = []");
  await until(() => owner.visible(completeControl), "Ordinary Complete interaction control", 6500);
  await owner.chooseNextOption("#work-disposition");
  assert.equal(await owner.evaluate('document.querySelector("#work-disposition").value'), disposition);
  await owner.press(completeControl);
  await replayBrowserPhysicalCompletion(owner, mode);
  await until(() => owner.visible(`${nextControl}:enabled`), "Ordinary Next after the committed physical completion");
  await owner.press(nextControl);
  const offered = await until(async () => {
    const snapshot = await owner.api("/api/agent");
    return snapshot.code === 200 && snapshot.body?.work?.state === "offered" && snapshot.body.work;
  }, "One ordinary interaction offered to the original Agent");
  assert.notEqual(offered.id, held.interactionId);
  console.log(`CALLBACK_BROWSER_PHYSICAL_COMPLETE ${held.attemptId}`);
}

async function main() {
  const [url, tenant, mode, restartReadyFile] = process.argv.slice(2);
  assert.equal(url, origin);
  assert.match(tenant, /^hqa-[0-9a-f-]{36}$/);
  assert.ok(mode === undefined || mode === "no-dispatch" || mode === "browser-intent" || physicalBrowserMode(mode) ||
    ringingMode(mode) || ringingCancelMode(mode) || joinedMode(mode));
  const pin = await tlsPin();
  const browsers = [];
  try {
    const owner = await browser(pin, tenant, mode);
    browsers.push(owner);
    const sibling = await browser(pin, tenant, mode);
    browsers.push(sibling);
    const next = '[data-action="next"]';
    const reserve = "#agent-callback-reserve";
    await until(() => owner.visible(`${next}:enabled`), "Agent Next");
    await owner.press(next);
    await until(() => owner.visible(`${reserve}:enabled`), "Agent Reserve");
    const originalOffer = ringingCancelMode(mode) ? (await owner.api("/api/agent")).body?.callbackOffer : null;
    if (ringingCancelMode(mode)) assert.ok(originalOffer?.id && Number.isInteger(originalOffer.revision));
    await owner.press(reserve);
    const result = await until(async () => {
      const response = await owner.api(reservation);
      return response.code === 200 && response.body?.reservation;
    }, "Exact signed-in reservation");
    assert.equal(result.state, "reserved");
    assert.ok(Date.parse(result.deadline) > Date.now());
    assert.deepEqual(await sibling.api(reservation), { code: 200, body: { reservation: null } });
    if (mode === "browser-intent") {
      await browserIntent(owner, sibling, result, restartReadyFile);
      for (const session of browsers) {
        assert.ok(session.network.every(value => value === "about:blank" || new URL(value).origin === origin),
          "Normal browser intent requests stayed on the fixture origin");
      }
      console.log("PASS signed-in 390px Chrome recovered the exact pending callback after TLS response loss and Platform process replacement, and rejected cancelled, expired and logged-out requests.");
      return;
    }
    if (physicalBrowserMode(mode)) {
      await browserPhysical(owner, sibling, result, mode, restartReadyFile);
      return;
    }
    if (mode === "no-dispatch") {
      assert.equal((await owner.api(status)).code, 404, "Fixture signaling routes are absent");
      assert.equal(Object.hasOwn(result, "browser"), false, "Default-off reservation keeps its original shape");
      assert.equal(await owner.visible("#agent-callback-connect"), false, "Default-off reservation has no Connect control");
      assert.equal((await owner.api("/api/agent/voice/callback/browser/start", {})).code, 404);
      assert.equal((await owner.api("/api/agent/voice/callback/browser/poll", {})).code, 404);
      const cancel = "#agent-callback-cancel";
      await until(() => owner.visible(`${cancel}:enabled`), "Owner Cancel button");
      await owner.press(cancel);
      await until(async () => {
        const snapshot = await sibling.api("/api/agent");
        return snapshot.code === 200 && snapshot.body && snapshot.body.callbackReserved !== true;
      }, "No-dispatch capacity release");
      assert.deepEqual(await owner.api(reservation), { code: 200, body: { reservation: null } });
      console.log("PASS two-session Chrome no-dispatch reservation privacy, keyboard cancellation, and capacity release.");
      return;
    }
    await establish(owner, sibling, result.attemptId, mode);
    if (ringingCancelMode(mode)) {
      const proofLoss = mode === "ringing-cancel-loss";
      assert.equal(result.interactionId, originalOffer.id);
      await ringingCancel(owner, sibling, result, originalOffer, proofLoss);
      for (const session of browsers) {
        assert.ok(session.network.every(value => value === "about:blank" || new URL(value).origin === origin),
          "Browser requests stayed on the fixture origin");
      }
      console.log(proofLoss
        ? "PASS signed-in 390px Chrome cancelled while ringing and kept capacity held after loss of the Agent receipt."
        : "PASS signed-in 390px Chrome cancelled while ringing, replayed the original result, and received the original callback after returning to Available.");
      return;
    }
    if (ringingMode(mode)) {
      const apply = mode === "ringing-no-answer-apply";
      await ringingNoAnswer(owner, sibling, result, apply);
      for (const session of browsers) {
        assert.ok(session.network.every(value => value === "about:blank" || new URL(value).origin === origin),
          "Browser requests stayed on the fixture origin");
      }
      console.log(apply
        ? "PASS signed-in 390px Chrome observed ringing and held capacity, then received one ordinary offer after exact callback deferral."
        : "PASS signed-in 390px Chrome reserved the callback over loopback ICE-TCP, observed ringing, and kept capacity held after exact no-answer receipt recovery.");
      return;
    }
    if (joinedMode(mode)) {
      await joined(owner, sibling, result, mode);
      await closeJoinedPeer(owner);
      for (const session of browsers) {
        assert.ok(session.network.every(value => value === "about:blank" || new URL(value).origin === origin), "Browser requests stayed on the fixture origin");
      }
      const outcomes = {
        "joined-proof-loss": "PASS signed-in 390px Chrome callback pickup and reciprocal PCMU with capacity retained after loss of terminal proof. Settlement and disposition were denied.",
        "joined-native-end": "PASS signed-in 390px Chrome pickup, reciprocal PCMU, exact durable native End replay, paired terminal receipts, and original-owner disposition.",
        "joined-native-end-proof-loss": "PASS signed-in 390px Chrome pickup and reciprocal PCMU, exact durable native End replay after proof loss, retained capacity, and denied settlement and disposition.",
        joined: "PASS signed-in 390px Chrome callback pickup, reciprocal PCMU, owner End, both terminal receipts, exact disposition and capacity release."
      };
      console.log(outcomes[mode]);
      return;
    }
    await until(async () => (await owner.api(status)).body?.state === "parked", "Exact native Answer and Park");
    assert.ok([403, 404, 409].includes((await sibling.api(status)).code), "Sibling station status denied");
    const cancellation = await owner.api("/api/agent/voice/callback/cancel", { attemptId: result.attemptId });
    assert.equal(cancellation.code, 200);
    assert.equal(cancellation.body?.state, "reserved");
    await until(async () => (await owner.api(status)).body?.state === "held", "Native terminal evidence withheld");
    assert.equal((await owner.api("/api/agent")).body?.callbackReserved, true);
    const nextWhileHeld = await sibling.api("/api/agent/next", {});
    assert.equal(nextWhileHeld.code, 200);
    assert.equal(nextWhileHeld.body?.callbackReserved, true);
    assert.ok(!nextWhileHeld.body?.work && !nextWhileHeld.body?.callbackOffer);
    assert.ok((await sibling.api("/qa/callback-station/receipt", {})).code >= 400, "Sibling settlement denied");
    assert.ok([200, 204].includes((await owner.api("/qa/callback-station/receipt", {})).code), "Exact fixture receipt accepted");
    await until(async () => (await owner.api(status)).body?.state === "settled", "Exact terminal settlement");
    const released = await owner.api("/api/agent");
    assert.equal(released.code, 200);
    assert.notEqual(released.body?.callbackReserved, true);
    assert.ok([200, 204].includes((await owner.api("/qa/callback-station/receipt", {})).code), "Exact terminal replay accepted");
    for (const session of browsers) {
      assert.ok(session.network.every(value => value === "about:blank" || new URL(value).origin === origin), "Browser requests stayed on the fixture origin");
    }
    console.log("PASS signed-in 390px Chrome reserve, loopback ICE-TCP, native station Park, held cancellation and exact terminal replay.");
  } catch (error) {
    const received = browsers.map(session => session.responses.slice(-12));
    if (physicalPickupMode(mode) && browsers[0]) {
      try {
        const diagnostics = await browsers[0].evaluate('window.callbackPickupDiagnostics ?? []');
        console.error(`Physical pickup browser connection diagnostics ${JSON.stringify(diagnostics)}`);
      } catch {
        console.error("Physical pickup Chrome connection diagnostics were unavailable.");
      }
    }
    throw new Error(`${error.message}. Recent fixture endpoints and status codes: ${JSON.stringify(received)}`);
  } finally {
    const results = await Promise.allSettled(browsers.reverse().map(session => session.close()));
    const failure = results.find(result => result.status === "rejected");
    if (failure) throw failure.reason;
  }
}

if (require.main === module) {
  main().catch(error => {
    console.error(error.message);
    process.exitCode = 1;
  });
}

module.exports = { browser, publicKeyPin, sampleJoinedAudio, until };
