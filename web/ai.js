// KI-Filtervorschläge für den JSON-Wandler.
// Nutzt aus index.html: $, el, state, nf, toast, setMode, setFilter, run.
"use strict";
(() => {
  const AI_STORE = "jsonwandler.ai.v1";

  // Vorschläge für die Modellauswahl; "Modelle laden" holt die aktuelle Liste vom Anbieter.
  const PROVIDERS = {
    anthropic: {label: "Anthropic", def: "claude-sonnet-5-5", keyPh: "sk-ant-…", keyHint: "Erstellen unter console.anthropic.com → API Keys",
      models: ["claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-2"]},
    openai: {label: "OpenAI", def: "gpt-6.2-sol", keyPh: "sk-…", keyHint: "Erstellen unter platform.openai.com → API keys",
      models: ["gpt-6.2-astra", "gpt-6.2-sol", "gpt-5.6-terra", "gpt-5.6-luna"]},
    google: {label: "Google Gemini", def: "gemini-3.7-flash", keyPh: "AIza…", keyHint: "Erstellen unter aistudio.google.com → API-Schlüssel",
      models: ["gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash", "gemini-3.5-flash-lite"]},
    compat: {label: "OpenAI-kompatibler Endpunkt", def: "", keyPh: "optional – bei lokalem Ollama/LM Studio leer lassen", keyHint: "Wird als „Authorization: Bearer …“ gesendet",
      models: ["llama3.3", "qwen3", "mistral-small-latest", "mistral-large-latest"]},
  };

  const DEFAULTS = {
    provider: "anthropic",
    providers: {
      anthropic: {apiKey: "", model: PROVIDERS.anthropic.def},
      openai: {apiKey: "", model: PROVIDERS.openai.def},
      google: {apiKey: "", model: PROVIDERS.google.def},
      compat: {apiKey: "", model: "", baseURL: "http://localhost:11434/v1"},
    },
    prompts: {jq: "", gjson: ""}, // leer = Standard des Servers
    context: "schema",
    maxChars: 6000,
    count: 3,
    repair: true,
    storeKeys: true,
    consent: {},       // je Anbieter bestätigt
    open: false,
    lastPrompt: "",
  };

  let info = {enabled: false, customURL: false, serverKeys: {}, defaultPrompts: {jq: "", gjson: ""}};
  let cfg = loadCfg();
  let loadedModels = {};   // Anbieter → Liste vom Server
  let aiCtrl = null;
  let last = null;         // letzte Antwort inkl. Modus

  const a = {
    toggle: $("aiToggle"), settingsBtn: $("aiSettingsBtn"), bar: $("aiBar"), prompt: $("aiPrompt"),
    go: $("aiGo"), preview: $("aiPreview"), notice: $("aiNotice"), results: $("aiResults"),
    dlg: $("aiDlg"), form: $("aiForm"), dlgNotice: $("aiDlgNotice"),
    sProvider: $("sProvider"), sBaseURL: $("sBaseURL"), sURLHint: $("sURLHint"), sKey: $("sKey"), sKeyShow: $("sKeyShow"),
    sKeyHint: $("sKeyHint"), sModel: $("sModel"), modelList: $("modelList"), sLoadModels: $("sLoadModels"), sTestMsg: $("sTestMsg"),
    sPromptJQ: $("sPromptJQ"), sPromptGJSON: $("sPromptGJSON"), sContext: $("sContext"), sMaxChars: $("sMaxChars"),
    sCount: $("sCount"), sRepair: $("sRepair"), sStoreKeys: $("sStoreKeys"),
    consentDlg: $("aiConsentDlg"), consentText: $("aiConsentText"),
    sentDlg: $("aiSentDlg"), sentSummary: $("aiSentSummary"), sentSystem: $("aiSentSystem"), sentUser: $("aiSentUser"),
  };

  // ---------- Konfiguration ----------
  function loadCfg() {
    const c = structuredClone(DEFAULTS);
    try {
      const s = JSON.parse(localStorage.getItem(AI_STORE) || "null");
      if (s) {
        for (const [k, v] of Object.entries(s)) {
          if (k === "providers" || k === "prompts" || k === "consent") continue;
          if (k in c) c[k] = v;
        }
        for (const p of Object.keys(c.providers)) Object.assign(c.providers[p], s.providers?.[p] || {});
        Object.assign(c.prompts, s.prompts || {});
        Object.assign(c.consent, s.consent || {});
      }
    } catch (_) {}
    return c;
  }
  function saveCfg() {
    try {
      const c = structuredClone(cfg);
      if (!c.storeKeys) for (const p of Object.values(c.providers)) p.apiKey = "";
      localStorage.setItem(AI_STORE, JSON.stringify(c));
    } catch (_) {}
  }

  // ---------- Hinweis zur Datenübertragung ----------
  function isLocalURL(u) {
    try { return /^(localhost|127\.|\[::1\]|0\.0\.0\.0)/.test(new URL(u).hostname); } catch (_) { return false; }
  }
  function recipient(c) {
    const pc = c.providers[c.provider];
    if (c.provider === "compat") return (pc.baseURL || "(keine URL)") + (isLocalURL(pc.baseURL) ? " – lokaler Endpunkt" : "");
    return PROVIDERS[c.provider].label;
  }
  function noticeHTML(c, withLink) {
    const pc = c.providers[c.provider];
    const what = {
      none: "der Prompt (ohne Eingabedaten)",
      schema: "der Prompt und die <b>Struktur</b> der Eingabedaten (Feldnamen und Typen, keine Werte)",
      sample: `der Prompt und ein <b>Auszug der Eingabedaten mit echten Werten</b> (max. ${nf.format(c.maxChars)} Zeichen)`,
    }[c.context];
    const local = c.provider === "compat" && isLocalURL(pc.baseURL);
    let h = `<b>Hinweis zur Datenübertragung:</b> Beim Erzeugen von Vorschlägen werden ${what} sowie der aktuelle Filter ` +
      `über diesen Server an <b>${esc(recipient(c))}</b>${pc.model ? ` (Modell ${esc(pc.model)})` : ""} übertragen. `;
    h += local
      ? "Die Daten bleiben auf diesem Rechner, sofern der Endpunkt hier lokal läuft."
      : "Dort gelten die Datenschutz- und Nutzungsbedingungen des Anbieters. Personenbezogene oder vertrauliche Daten nur mit entsprechender Freigabe senden.";
    if (withLink) h += ` <a href="#" data-open-settings>Einstellungen</a>`;
    return {html: h, local};
  }
  function updateNotice() {
    const n = noticeHTML(cfg, true);
    a.notice.innerHTML = n.html;
    a.notice.classList.toggle("local", n.local);
  }
  function esc(s) { return String(s).replace(/[&<>"']/g, c => ({"&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;"}[c])); }

  // ---------- KI-Leiste ----------
  function setOpen(open) {
    cfg.open = open;
    a.bar.hidden = !open;
    a.toggle.classList.toggle("on", open);
    a.toggle.setAttribute("aria-expanded", String(open));
    saveCfg();
    if (open) { updateNotice(); a.prompt.focus(); }
  }

  async function post(url, body, signal) {
    const r = await fetch(url, {method: "POST", headers: {"Content-Type": "application/json"}, body: JSON.stringify(body), signal});
    return r.json().catch(() => ({error: `HTTP ${r.status} ${r.statusText}`}));
  }

  function payload(dryRun) {
    const pc = cfg.providers[cfg.provider];
    return {
      provider: cfg.provider, apiKey: pc.apiKey, model: pc.model, baseURL: pc.baseURL || "",
      mode: state.mode, prompt: a.prompt.value, globalPrompt: cfg.prompts[state.mode] || "",
      currentFilter: el.filter.value, format: el.format.selectedOptions[0]?.textContent || el.format.value,
      input: el.input.value, slurp: el.slurp.checked,
      context: cfg.context, maxChars: cfg.maxChars, count: cfg.count, repair: cfg.repair, dryRun,
    };
  }

  function status(text, kind, spinner) {
    a.results.textContent = "";
    const d = document.createElement("div");
    d.className = "aistatus " + (kind || "");
    if (spinner) { const sp = document.createElement("span"); sp.className = "busy on"; d.append(sp); }
    d.append(text);
    a.results.append(d);
  }

  function askConsent() {
    const n = noticeHTML(cfg, false);
    a.consentText.innerHTML = n.html;
    a.consentText.classList.toggle("local", n.local);
    a.consentDlg.showModal();
    return new Promise(resolve => {
      const done = v => { a.consentDlg.close(); cleanup(); resolve(v); };
      const yes = () => done(true), no = () => done(false), cancel = () => { cleanup(); resolve(false); };
      const settings = () => { done(false); openSettings(); };
      const cleanup = () => {
        $("aiConsentYes").removeEventListener("click", yes);
        $("aiConsentNo").removeEventListener("click", no);
        $("aiConsentSettings").removeEventListener("click", settings);
        a.consentDlg.removeEventListener("cancel", cancel);
      };
      $("aiConsentYes").addEventListener("click", yes);
      $("aiConsentNo").addEventListener("click", no);
      $("aiConsentSettings").addEventListener("click", settings);
      a.consentDlg.addEventListener("cancel", cancel);
    });
  }

  async function generate() {
    if (aiCtrl) { aiCtrl.abort(); return; } // zweiter Klick = abbrechen
    const prompt = a.prompt.value.trim();
    if (!prompt) { toast("Bitte zuerst beschreiben, was der Filter tun soll"); a.prompt.focus(); return; }
    const pc = cfg.providers[cfg.provider];
    if (!pc.apiKey && cfg.provider !== "compat" && !info.serverKeys[cfg.provider]) {
      openSettings();
      setTestMsg(`Bitte ein API-Token für ${PROVIDERS[cfg.provider].label} eintragen.`, "err");
      a.sKey.focus();
      return;
    }
    if (!pc.model) { openSettings(); setTestMsg("Bitte ein Modell auswählen.", "err"); a.sModel.focus(); return; }
    if (!cfg.consent[cfg.provider]) {
      if (!await askConsent()) return;
      cfg.consent[cfg.provider] = true;
    }
    cfg.lastPrompt = a.prompt.value;
    saveCfg();

    const mode = state.mode;
    aiCtrl = new AbortController();
    a.go.textContent = "Abbrechen";
    status(`Anfrage an ${recipient(cfg)} läuft …`, "", true);
    try {
      const d = await post("api/ai/suggest", payload(false), aiCtrl.signal);
      if (d.error) { status(d.error, "err"); return; }
      last = {...d, mode};
      renderResults();
    } catch (e) {
      status(e.name === "AbortError" ? "Abgebrochen." : "Server nicht erreichbar: " + e.message, e.name === "AbortError" ? "" : "err");
    } finally {
      aiCtrl = null;
      a.go.textContent = "Vorschläge erzeugen";
    }
  }

  function renderResults() {
    a.results.textContent = "";
    if (!last?.suggestions?.length) { status("Keine Vorschläge erhalten.", "err"); return; }
    for (const sg of last.suggestions) {
      const card = document.createElement("div");
      card.className = "sug " + (sg.ok ? "ok" : sg.unchecked ? "" : "err");
      const head = document.createElement("div");
      head.className = "sughead";
      const code = document.createElement("code");
      code.textContent = sg.filter;
      const badge = document.createElement("span");
      badge.className = "badge " + (sg.ok ? "ok" : sg.unchecked ? "" : "err");
      badge.textContent = sg.ok ? `✓ ${nf.format(sg.count)} ${sg.count === 1 ? "Ergebnis" : "Ergebnisse"}` : sg.unchecked ? "ungeprüft" : "✗ Fehler";
      badge.title = "Lokal gegen die Eingabedaten geprüft";
      const take = document.createElement("button");
      take.type = "button";
      take.textContent = "Übernehmen";
      take.onclick = () => apply(sg.filter);
      const copy = document.createElement("button");
      copy.type = "button";
      copy.textContent = "⧉";
      copy.title = "Filter kopieren";
      copy.onclick = async () => { try { await navigator.clipboard.writeText(sg.filter); toast("Filter kopiert"); } catch (_) { toast("Kopieren nicht möglich"); } };
      head.append(code, badge, take, copy);
      card.append(head);
      if (sg.explanation) { const ex = document.createElement("div"); ex.className = "expl"; ex.textContent = sg.explanation; card.append(ex); }
      if (sg.preview) { const pv = document.createElement("div"); pv.className = "prev"; pv.textContent = "→ " + sg.preview; card.append(pv); }
      if (sg.error) { const er = document.createElement("div"); er.className = sg.unchecked ? "prev" : "serr"; er.textContent = sg.error; card.append(er); }
      a.results.append(card);
    }
    const s = last.sent || {};
    const parts = [s.provider, s.model,
      {none: "ohne Daten", schema: "Struktur", sample: "Auszug"}[s.context],
      `${nf.format(s.chars || 0)} Zeichen gesendet`];
    if (s.inputTokens || s.outputTokens) parts.push(`${nf.format(s.inputTokens)} / ${nf.format(s.outputTokens)} Tokens`);
    if (s.calls > 1) parts.push(`${s.calls} Anfragen`);
    parts.push(last.ms < 1000 ? `${nf.format(Math.round(last.ms))} ms` : `${nf.format(+(last.ms / 1000).toFixed(1))} s`);
    if (last.repaired) parts.push("nachgebessert");
    if (last.mode !== state.mode) parts.push(`für ${last.mode === "jq" ? "jq" : "GJSON"}`);
    const meta = document.createElement("div");
    meta.className = "aimeta";
    meta.textContent = parts.filter(Boolean).join(" · ");
    a.results.append(meta);
  }

  function apply(filter) {
    if (last && last.mode !== state.mode) setMode(last.mode);
    setFilter(filter);
    run();
    toast("Filter übernommen");
  }

  async function showSent() {
    if (!a.prompt.value.trim()) { toast("Bitte zuerst einen Prompt eingeben"); a.prompt.focus(); return; }
    const d = await post("api/ai/suggest", payload(true)).catch(e => ({error: e.message}));
    if (d.error) { status(d.error, "err"); return; }
    const pc = cfg.providers[cfg.provider];
    a.sentSummary.innerHTML = `Empfänger: <b>${esc(recipient(cfg))}</b>${pc.model ? ` · Modell <b>${esc(pc.model)}</b>` : ""} · ` +
      `${nf.format(d.sent.chars)} Zeichen · Weg: Browser → dieser Server → Anbieter`;
    a.sentSystem.textContent = d.system;
    a.sentUser.textContent = d.user;
    a.sentDlg.showModal();
  }

  // ---------- Einstellungsdialog ----------
  let draft = null;

  function defaultPrompt(mode) { return info.defaultPrompts?.[mode] || ""; }

  function fillProviderFields() {
    const p = a.sProvider.value, pc = draft.providers[p], meta = PROVIDERS[p];
    for (const n of a.dlg.querySelectorAll("[data-compat]")) n.hidden = p !== "compat";
    a.sKey.value = pc.apiKey || "";
    a.sKey.placeholder = info.serverKeys[p] ? "leer lassen = Token des Servers verwenden" : meta.keyPh;
    a.sKeyHint.textContent = info.serverKeys[p] ? "Auf dem Server ist ein Token hinterlegt. " + meta.keyHint : meta.keyHint;
    a.sModel.value = pc.model || "";
    a.sModel.placeholder = meta.def || "Modellname, z. B. llama3.3";
    a.sBaseURL.value = pc.baseURL || "";
    a.sURLHint.textContent = info.customURL ? "Der Server ruft diese URL auf – auch lokale Adressen." :
      "Auf diesem Server deaktiviert (Start mit -ai-custom-url=on).";
    fillModelList(p);
    setTestMsg("");
  }
  function readProviderFields() {
    const p = a.sProvider.value, pc = draft.providers[p];
    pc.apiKey = a.sKey.value.trim();
    pc.model = a.sModel.value.trim();
    if (p === "compat") pc.baseURL = a.sBaseURL.value.trim();
  }
  function fillModelList(p) {
    a.modelList.textContent = "";
    const ids = [...new Set([...(loadedModels[p] || []), ...PROVIDERS[p].models])];
    for (const id of ids) { const o = document.createElement("option"); o.value = id; a.modelList.append(o); }
  }
  function setTestMsg(t, kind) { a.sTestMsg.textContent = t || ""; a.sTestMsg.className = "testmsg " + (kind || ""); }
  function updateDlgNotice() {
    readProviderFields();
    draft.provider = a.sProvider.value;
    draft.context = a.sContext.value;
    draft.maxChars = +a.sMaxChars.value || DEFAULTS.maxChars;
    const n = noticeHTML(draft, false);
    a.dlgNotice.innerHTML = n.html;
    a.dlgNotice.classList.toggle("local", n.local);
  }

  function openSettings() {
    draft = structuredClone(cfg);
    a.sProvider.value = draft.provider;
    a.sProvider.querySelector('[value="compat"]').disabled = !info.customURL && draft.provider !== "compat";
    fillProviderFields();
    a.sPromptJQ.value = draft.prompts.jq || defaultPrompt("jq");
    a.sPromptGJSON.value = draft.prompts.gjson || defaultPrompt("gjson");
    a.sContext.value = draft.context;
    a.sMaxChars.value = draft.maxChars;
    a.sCount.value = draft.count;
    a.sRepair.checked = draft.repair;
    a.sStoreKeys.checked = draft.storeKeys;
    a.sKey.type = "password";
    updateDlgNotice();
    if (!a.dlg.open) a.dlg.showModal();
  }

  function saveSettings() {
    readProviderFields();
    draft.provider = a.sProvider.value;
    const pj = a.sPromptJQ.value.trim(), pg = a.sPromptGJSON.value.trim();
    draft.prompts.jq = pj === defaultPrompt("jq").trim() ? "" : pj;
    draft.prompts.gjson = pg === defaultPrompt("gjson").trim() ? "" : pg;
    draft.context = a.sContext.value;
    draft.maxChars = Math.min(100000, Math.max(500, +a.sMaxChars.value || DEFAULTS.maxChars));
    draft.count = Math.min(5, Math.max(1, +a.sCount.value || DEFAULTS.count));
    draft.repair = a.sRepair.checked;
    draft.storeKeys = a.sStoreKeys.checked;
    // Umfang der Übertragung erweitert → Bestätigung erneut einholen
    const order = {none: 0, schema: 1, sample: 2};
    if (order[draft.context] > order[cfg.context]) draft.consent = {};
    cfg = draft;
    saveCfg();
    updateNotice();
    toast("KI-Einstellungen gespeichert");
  }

  async function loadModels() {
    readProviderFields();
    const p = a.sProvider.value, pc = draft.providers[p];
    setTestMsg("Verbinde …");
    a.sLoadModels.disabled = true;
    try {
      const d = await post("api/ai/models", {provider: p, apiKey: pc.apiKey, baseURL: pc.baseURL || ""});
      if (d.error) { setTestMsg("✗ " + d.error, "err"); return; }
      loadedModels[p] = d.models || [];
      fillModelList(p);
      const known = pc.model && loadedModels[p].includes(pc.model);
      setTestMsg(`✓ Verbindung in Ordnung – ${nf.format(loadedModels[p].length)} Modelle verfügbar` +
        (pc.model && !known ? `. Achtung: „${pc.model}“ ist nicht in der Liste.` : "."), pc.model && !known ? "err" : "ok");
      if (!pc.model && loadedModels[p][0]) { a.sModel.value = loadedModels[p][0]; updateDlgNotice(); }
    } catch (e) {
      setTestMsg("✗ Server nicht erreichbar: " + e.message, "err");
    } finally {
      a.sLoadModels.disabled = false;
    }
  }

  // ---------- Ereignisse ----------
  a.toggle.onclick = () => setOpen(a.bar.hidden);
  a.settingsBtn.onclick = openSettings;
  a.go.onclick = generate;
  a.preview.onclick = showSent;
  a.prompt.addEventListener("keydown", e => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) { e.preventDefault(); generate(); }
  });
  a.prompt.addEventListener("input", () => { cfg.lastPrompt = a.prompt.value; saveCfg(); });
  document.addEventListener("click", e => {
    if (e.target.closest("[data-open-settings]")) { e.preventDefault(); openSettings(); }
    const close = e.target.closest("[data-close]");
    if (close) close.closest("dialog").close();
    const reset = e.target.closest("[data-reset]");
    if (reset) $(reset.dataset.reset).value = defaultPrompt(reset.dataset.reset === "sPromptJQ" ? "jq" : "gjson");
  });
  a.sProvider.addEventListener("change", () => {
    const prev = draft.provider;
    // Felder des bisherigen Anbieters sichern, dann neuen anzeigen
    const cur = a.sProvider.value;
    a.sProvider.value = prev; readProviderFields(); a.sProvider.value = cur;
    draft.provider = cur;
    fillProviderFields();
    updateDlgNotice();
  });
  for (const n of [a.sModel, a.sBaseURL, a.sContext, a.sMaxChars]) n.addEventListener("input", updateDlgNotice);
  a.sContext.addEventListener("change", updateDlgNotice);
  a.sKeyShow.onclick = () => { a.sKey.type = a.sKey.type === "password" ? "text" : "password"; };
  a.sLoadModels.onclick = loadModels;
  a.form.addEventListener("submit", saveSettings);

  // ---------- Start ----------
  a.prompt.value = cfg.lastPrompt || "";
  fetch("api/ai/info").then(r => r.json()).then(d => {
    info = d;
    if (!info.enabled) return; // KI auf dem Server abgeschaltet → keine Bedienelemente
    a.toggle.hidden = false;
    a.settingsBtn.hidden = false;
    setOpen(!!cfg.open);
  }).catch(() => {});
})();
