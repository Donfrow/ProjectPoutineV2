"use strict";
// GUI-3. Runs before any application or tenant code populates the document.
// Only authored nodes are visited. Never observe or translate rendered data.
(({ features, messages }) => {
  const storageKey = "poutine.ui.language";
  const tipKey = "poutine.ui.tips";
  function read(key) {
    try { return localStorage.getItem(key); } catch { return null; }
  }
  const locale = read(storageKey) === "fr-CA" ? "fr-CA" : "en-US";
  const french = locale === "fr-CA";
  document.documentElement.lang = locale;
  function translator(scope) {
    const pairs = messages[scope];
    return source => french && pairs && Object.hasOwn(pairs, source) ? pairs[source] : source;
  }
  globalThis.PoutineUI = Object.freeze({ locale, translator, error: translator("errors"), helpButton });
  const text = translator("static");
  function staticText(source, key) {
    return text(key && Object.hasOwn(messages.static, key) ? key : source);
  }
  function localize(root) {
    for (const el of root.querySelectorAll("*")) {
      if (el.closest('script, style, noscript, [translate="no"]')) continue;
      if (el.tagName === "TEMPLATE") localize(el.content);
      for (const attr of ["title", "aria-label", "placeholder", "alt"]) {
        if (el.hasAttribute(attr)) el.setAttribute(attr, staticText(el.getAttribute(attr), el.getAttribute("data-i18n-" + attr)));
      }
      if (el.closest("textarea, code, pre, datalist, option:not([value])")) continue;
      for (const node of el.childNodes) {
        if (node.nodeType !== Node.TEXT_NODE || !node.data.trim()) continue;
        const source = node.data.trim().replace(/\s+/g, " ");
        const translated = staticText(source, el.dataset.i18n);
        if (translated !== source) node.data = node.data.replace(/\S[\s\S]*\S|\S/, () => translated);
      }
    }
  }
  if (french) localize(document);

  const byID = id => document.getElementById(id);
  const host = document.querySelector(".topbar, .visitor-brand");
  if (!host) return;
  const make = (tag, value, className) => {
    const el = document.createElement(tag);
    if (value) el.textContent = value;
    if (className) el.className = className;
    return el;
  };
  const tools = make("div", "", "page-tools");
  const language = make("select");
  language.id = "ui-language";
  language.setAttribute("aria-label", french ? "Langue" : "Language");
  for (const [tag, label] of [["en-US", "English (US)"], ["fr-CA", "Français (Canada)"]]) {
    const option = new Option(label, tag);
    option.lang = tag;
    language.add(option);
  }
  language.value = locale;
  const note = make("span", "", "language-note");
  note.setAttribute("role", "status");
  language.addEventListener("change", () => {
    try {
      localStorage.setItem(storageKey, language.value);
    } catch {
      language.value = locale;
      note.textContent = french ? "Autorisez le stockage dans votre navigateur pour changer de langue." :
        "Allow browser storage to change the language.";
      return;
    }
    note.textContent = "";
    if (language.value === locale) return;
    const welcome = byID("welcome");
    // Never reload a live session, invitation, or partially completed sign-in.
    if (welcome && !welcome.hidden && !Array.from(welcome.querySelectorAll("input")).some(i => !i.readOnly && i.value)) {
      location.reload();
      return;
    }
    note.lang = language.value;
    note.textContent = language.value === "fr-CA" ?
      "Langue enregistrée pour le prochain chargement de la page." : "Language saved for the next page load.";
  });
  const heading = f => french ? f.titleFR : f.title;
  const hint = f => french ? f.hintFR : f.hint;
  function activePage() {
    if (byID("chat-main")) return "chat";
    const section = document.querySelector(".content > section:not([hidden])");
    if (!section) return "welcome";
    if (section.id === "system" && section.dataset.page) return "console." + section.dataset.page;
    if (section.id === "admin" || section.id === "quality") {
      const key = byID("navigation").querySelector('[aria-current="page"]')?.dataset.section;
      if (key) return section.id + "." + key;
    }
    return section.id;
  }
  function matching(key) {
    return features.filter(f => f.key === key || f.key.startsWith(key + "."));
  }
  const panel = make("dialog", "", "help-dialog");
  panel.setAttribute("aria-labelledby", "help-title");
  const bar = make("div", "", "help-bar");
  const title = make("h2");
  title.id = "help-title";
  const close = make("button", french ? "Fermer" : "Close", "secondary");
  close.type = "button";
  close.onclick = () => panel.close();
  bar.append(title, close);
  const toggle = make("input");
  toggle.type = "checkbox";
  toggle.checked = read(tipKey) !== "off";
  toggle.onchange = () => {
    try { localStorage.setItem(tipKey, toggle.checked ? "on" : "off"); } catch { /* Current page only. */ }
  };
  const label = make("label", "", "tips-toggle");
  label.append(toggle, french ? "Afficher les infobulles" : "Show hover tips");
  const topics = make("dl");
  panel.append(bar, label, topics);
  document.body.append(panel);

  const tooltip = make("div", "", "help-tip");
  tooltip.id = "ui-help-tip";
  tooltip.setAttribute("role", "tooltip");
  tooltip.hidden = true;
  document.body.append(tooltip);
  function hideTip() {
    tooltip.hidden = true;
    document.querySelector('.help-button[aria-describedby="ui-help-tip"]')?.removeAttribute("aria-describedby");
  }
  document.addEventListener("keydown", e => { if (e.key === "Escape") hideTip(); });
  document.addEventListener("scroll", hideTip, true);
  window.addEventListener("resize", hideTip);

  function helpButton(key) {
    const help = make("button", "?", "secondary help-button");
    help.type = "button";
    const base = french ? "Aide" : "Help";
    const feature = key && features.find(f => f.key === key);
    help.setAttribute("aria-label", feature ? base + " · " + heading(feature) : base);
    help.setAttribute("aria-haspopup", "dialog");
    const current = () => matching(key || activePage());
    function showTip() {
      if (!toggle.checked || panel.open) return;
      hideTip();
      const first = current()[0] || matching("shared.help")[0];
      tooltip.textContent = hint(first);
      tooltip.hidden = false;
      const rect = help.getBoundingClientRect();
      const left = Math.max(8, Math.min(rect.left, document.documentElement.clientWidth - tooltip.offsetWidth - 8));
      const top = rect.bottom + 8 + tooltip.offsetHeight > innerHeight ? rect.top - 8 - tooltip.offsetHeight : rect.bottom + 8;
      tooltip.style.left = left + "px";
      tooltip.style.top = Math.max(8, top) + "px";
      help.setAttribute("aria-describedby", tooltip.id);
    }
    const dismiss = () => { hideTip(); help.removeAttribute("aria-describedby"); };
    help.onmouseenter = help.onfocus = showTip;
    help.onblur = help.onmouseleave = dismiss;
    help.onclick = () => {
      dismiss();
      title.textContent = help.getAttribute("aria-label");
      topics.replaceChildren();
      for (const f of [...current(), ...matching("shared")]) {
        const term = make("dt", heading(f));
        term.dataset.feature = f.key;
        topics.append(term, make("dd", hint(f)));
      }
      panel.showModal();
      panel.scrollTop = 0;
      close.focus();
    };
    return help;
  }
  tools.append(language, helpButton(), note);
  host.append(tools);
  for (const el of document.querySelectorAll("[data-help]")) el.append(helpButton(el.dataset.help));
})(/*UI_CATALOGUE*/);
