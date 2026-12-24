"use strict";

(() => {
  // Match weeklySchedule.open. Interpret the instant in the node's zone,
  // including the following day's portion of overnight and 24-hour windows.
  function weekly(config, instant) {
    if (config.mode !== "weekly" || !config.zone || !Array.isArray(config.intervals) || config.intervals.length > 56) return null;
    const formatter = new Intl.DateTimeFormat("en-GB", {
      timeZone: config.zone, weekday: "short", hour: "2-digit", minute: "2-digit", hourCycle: "h23"
    });
    const parts = Object.fromEntries(formatter.formatToParts(instant).map(p => [p.type, p.value]));
    const day = ["Mon","Tue","Wed","Thu","Fri","Sat","Sun"].indexOf(parts.weekday) + 1;
    const clock = parts.hour + ":" + parts.minute;
    const valid = /^(?:[01]\d|2[0-3]):[0-5]\d$/;
    let open = false;
    for (const w of config.intervals) {
      if (!Number.isInteger(w.day) || w.day < 1 || w.day > 7 || !valid.test(w.start) ||
          (!valid.test(w.end) && w.end !== "24:00")) return null;
      if (w.day === day && clock >= w.start && (w.end <= w.start || clock < w.end)) open = true;
      if (w.end <= w.start && day === w.day % 7 + 1 && clock < w.end) open = true;
    }
    return { open, local: parts.weekday + " " + clock + " · " + config.zone };
  }

  function add(parent, tag, text, cls) {
    const el = document.createElement(tag);
    if (text != null) el.textContent = text;
    if (cls) el.className = cls;
    parent.append(el);
    return el;
  }

  function button(parent, label, action, primary = false) {
    const b = add(parent, "button", label, primary ? "" : "secondary");
    b.type = "button";
    b.onclick = action;
    return b;
  }

  async function playTone(b) {
    b.disabled = true;
    let context;
    try {
      context = new AudioContext();
      await context.resume();
      const oscillator = context.createOscillator();
      const gain = context.createGain();
      oscillator.connect(gain).connect(context.destination);
      oscillator.frequency.value = 440;
      const t = context.currentTime;
      gain.gain.setValueAtTime(0, t);
      gain.gain.linearRampToValueAtTime(.06, t + .015);
      gain.gain.setValueAtTime(.06, t + .58);
      gain.gain.linearRampToValueAtTime(0, t + .6);
      await new Promise(resolve => {
        oscillator.onended = resolve;
        oscillator.start(t);
        oscillator.stop(t + .6);
      });
    } catch {
      b.textContent = "Tone unavailable";
    } finally {
      if (context) void context.close();
      b.disabled = false;
    }
  }

  window.flowSimulator = (root, ui) => {
    root.replaceChildren();
    const nodes = ui.graph.nodes;
    const index = new Map(nodes.map(n => [n.id,n]));
    const queues = new Map(ui.queues);
    const extensions = new Map(ui.extensions);
    let instant = new Date().toISOString().slice(0,16);
    let step = 0, effects = 0;
    const box = add(root,"section",null,"vf-sim");
    const top = add(box,"div",null,"vf-sim-actions");
    add(top,"h3","Call simulator");
    button(top,"Restart",reset);
    button(top,"Back to editor",() => ui.closeSimulation());
    add(box,"p","Local test only. No calls, recordings or callbacks are created. Waits are skipped. Each run allows 128 steps and 16 voice effects.","hint");
    const body = add(box,"div",null,"vf-sim-body");
    const stage = add(body,"div",null,"vf-sim-stage");
    const aside = add(body,"div",null,"vf-sim-log");
    add(aside,"strong","Path taken");
    const trace = add(aside,"ol");
    trace.tabIndex = 0;
    trace.setAttribute("aria-label","Simulation path");
    function record(text) {
      add(trace,"li",text);
      trace.scrollTop = trace.scrollHeight;
    }
    function title(text) {
      stage.replaceChildren();
      const h = add(stage,"h4",text);
      h.tabIndex = -1;
      h.focus({preventScroll:true});
    }
    function stop(text, error = true) {
      title(error ? "Simulation stopped" : "Path complete");
      add(stage,"p",text,error ? "vf-sim-error" : "vf-sim-result");
      record(text);
      button(stage,"Run again",reset,true);
    }
    function reset() {
      step = effects = 0;
      trace.replaceChildren();
      const starts = nodes.filter(n => n.kind === "start");
      if (starts.length !== 1 || index.size !== nodes.length) return stop("Use unique step IDs and exactly one start.");
      visit(starts[0]);
    }
    function visit(n, previous, via) {
      if (!n) return stop("A destination is missing. Connect this path in the editor.");
      if (++step > 128) return stop("Step limit reached. Check for a loop.");
      if (["musicOnHold","audio","menu","voicemail"].includes(n.kind) && ++effects > 16) return stop("Voice effect limit reached. Shorten this path.");
      const c = n.config || {};
      const out = n.exits || {};
      const label = ui.title(n) + " · " + n.id;
      function take(key, outcome) {
        record(label + " → " + (outcome || ui.name(key)));
        if (!out[key]) return stop("Connect “" + ui.name(key) + "” on " + n.id + " to continue.");
        visit(index.get(out[key]), n, key);
      }
      if (n.kind === "start") {
        if (previous) return stop("An exit cannot return to Start.");
        return take("next");
      }
      title(label);
      const actions = () => add(stage,"div",null,"vf-sim-actions");
      switch (n.kind) {
        case "menu": {
          add(stage,"p","Choose a caller response.");
          const controls = actions();
          for (const key of ui.exits(n)) {
            button(controls,key === "noInput" ? "No input · 5 s" : ui.name(key),() => take(key),key.startsWith("digit:"));
          }
          break;
        }
        case "audio":
        case "musicOnHold": {
          const tone = n.kind === "audio";
          const spoken=tone&&typeof c.announcement==="string"&&c.announcement;
          add(stage,"p",spoken|| (tone ? "Fixed 440 Hz cue · 0.6 seconds" : "Music on hold · 2 seconds"));
          const controls = actions();
          if(spoken){
            const speech=window.speechSynthesis;
            speech?.getVoices();
            button(controls,"Play announcement",e=>{
              const voice=speech?.getVoices().find(v=>v.localService&&v.lang.startsWith("en"));
              if(!voice){e.currentTarget.textContent="No local English voice";return;}
              const utterance=new SpeechSynthesisUtterance(spoken.slice(0,300));
              utterance.voice=voice;
              speech.cancel();speech.speak(utterance);
              const watcher=new MutationObserver(()=>{
                if(!controls.isConnected){speech.cancel();watcher.disconnect();}
              });
              watcher.observe(document.body,{childList:true,subtree:true});
              utterance.onend=utterance.onerror=()=>watcher.disconnect();
            });
          } else if (tone && window.AudioContext) button(controls,"Play cue",e => playTone(e.currentTarget));
          button(controls,"Continue",() => take("next",tone ? "Cue played" : "Hold elapsed"),true);
          break;
        }
        case "schedule": {
          add(stage,"p","Test weekly hours or simulate a holiday.");
          const field = add(stage,"label","Call arrival (UTC)");
          const input = add(field,"input");
          input.type = "datetime-local";
          input.value = instant;
          const summary = add(stage,"p");
          summary.setAttribute("role","status");
          const controls = actions();
          const follow = button(controls,"Continue",null,true);
          function check() {
            let result;
            follow.disabled = true;
            try {
              if (input.value) result = weekly(c,new Date(input.value + "Z"));
            } catch { /* Invalid date or IANA zone. */ }
            if (!result) {
              summary.textContent = "Check the UTC date, time zone and weekly hours.";
              return;
            }
            instant = input.value;
            const key = result.open ? "open" : "closed";
            const exit = out[key] ? key : "otherwise";
            summary.textContent = result.local + " · " + ui.name(key);
            follow.textContent = "Follow " + ui.name(exit);
            follow.disabled = false;
            follow.onclick = () => take(exit,summary.textContent + (exit === "otherwise" ? " → Otherwise" : ""));
          }
          input.oninput = check;
          check();
          button(controls,"Simulate holiday",() => take(out.holiday ? "holiday" : "otherwise",out.holiday ? "Holiday" : "Holiday → Otherwise"));
          break;
        }
        case "condition": {
          if (c.mode !== "overflow") return stop("Custom conditions require the workflow preview.");
          add(stage,"p","Planning only · Choose the simulated queue outcome.");
          const controls = actions();
          for (const [key,text] of [["otherwise","Capacity available"],["branch:overflow","Overflow"],["branch:timeout","Timeout · " + c.seconds + " s"]]) {
            button(controls,text,() => take(key,text),key === "otherwise");
          }
          break;
        }
        case "transferToAgent":
          if (!extensions.has(c.extensionId)) return stop("Choose an available extension on " + n.id + ".");
          return stop(label + " → " + extensions.get(c.extensionId) + " (planning only)",false);
        case "enqueue":
        case "voicemail":
        case "callback": {
          if (!queues.has(c.queueId)) return stop("Choose an available queue on " + n.id + ".");
          if (n.kind === "voicemail" && previous?.kind !== "audio") return stop("Voicemail requires an audio cue directly before it.");
          if (n.kind === "callback" && (previous?.kind !== "menu" || via !== "digit:1" || previous.config?.digit !== "1")) {
            return stop("A callback must be confirmed with key 1 on a one-key menu.");
          }
          if (n.kind === "callback") {
            const fallback = index.get(out.failure);
            if (fallback?.kind !== "enqueue" || fallback.config?.queueId !== c.queueId ||
                previous.exits.noInput !== out.failure || previous.exits.error !== out.failure) {
              return stop("Connect Failure, No input and Invalid key to one enqueue step for the callback queue.");
            }
            add(stage,"p","Test a callback request for " + queues.get(c.queueId) + ". The lab DID route cannot run callbacks.");
            const controls = actions();
            button(controls,"Request accepted",() => stop(label + " → " + queues.get(c.queueId),false),true);
            button(controls,"Request failed",() => take("failure"));
            break;
          }
          return stop(label + " → " + queues.get(c.queueId),false);
        }
        case "disconnect": return stop(label + " · Call ended",false);
        default: return stop("Use the workflow preview for " + n.kind + ".");
      }
    }
    reset();
  };
})();
