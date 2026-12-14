"use strict";

const TOKEN = document.querySelector('meta[name="app-token"]').content;
const $ = (id) => document.getElementById(id);
const LANG_KEY = "tec.lang";

let lang = "en";
let state = null;
let seedWords = [];

// ---------------- language ----------------

function t(key, vars) {
  const dict = I18N[lang] || I18N.en;
  let s = dict[key];
  if (s === undefined) s = I18N.en[key];
  if (s === undefined) s = key;
  if (vars) {
    for (const k in vars) s = s.split("{" + k + "}").join(vars[k]);
  }
  return s;
}

function errText(err) {
  const code = err && err.code;
  if (code && (I18N[lang]["err." + code] || I18N.en["err." + code])) return t("err." + code);
  return (err && err.message) || String(err);
}

function applyLang(code, save) {
  lang = I18N[code] ? code : "en";
  if (save) {
    try { localStorage.setItem(LANG_KEY, lang); } catch (e) { /* private mode */ }
  }
  document.documentElement.lang = HTML_LANG[lang] || lang;
  document.documentElement.dir = lang === "ar" ? "rtl" : "ltr";
  document.title = t("app.title");
  document.querySelectorAll("[data-i18n]").forEach((el) => {
    el.textContent = t(el.dataset.i18n);
  });
  const logBtn = $("btn-log");
  if (logBtn) logBtn.textContent = t($("log").hidden ? "log.show" : "log.hide");
  const sel = $("lang");
  if (sel) sel.value = lang;
  // a message already on screen is in the old language; drop it rather than leave it mixed
  const toastEl = $("toast");
  if (toastEl) toastEl.hidden = true;
  if (state) render(state);
}

// ---------------- plumbing ----------------

function api(path, body) {
  return fetch(path, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-App-Token": TOKEN },
    body: JSON.stringify(body || {}),
  }).then(async (r) => {
    const data = await r.json().catch(() => ({}));
    if (!r.ok || data.error) {
      const e = new Error(data.error || ("HTTP " + r.status));
      e.code = data.code;
      throw e;
    }
    return data;
  });
}

let toastTimer = null;
function toast(msg, kind) {
  const el = $("toast");
  el.textContent = msg;
  el.className = "toast " + (kind || "");
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.hidden = true; }, kind === "err" ? 9000 : 5000);
}

function setBanner(msg) {
  const b = $("banner");
  if (!msg) { b.hidden = true; return; }
  b.textContent = msg;
  b.hidden = false;
}

// ---------------- rendering ----------------

function render(s) {
  state = s;
  $("pill-demo").hidden = !s.demo;

  const node = s.node || {};
  const pill = $("pill-node");
  if (s.error && !s.ready) {
    pill.textContent = t("pill.down");
    pill.className = "pill warn";
  } else if (node.running) {
    const h = node.height || 0, target = node.target_height || 0;
    const synced = !node.syncing;
    pill.textContent = synced
      ? t("pill.synced", { h: h })
      : t("pill.syncing", { h: h, t: target });
    pill.className = "pill " + (synced ? "ok" : "warn");
  } else if (node.status === "down") {
    // The node answered before and has gone quiet: that is not a node that is
    // still starting, and the user needs to know the difference.
    pill.textContent = t("pill.stopped");
    pill.className = "pill warn";
  } else {
    pill.textContent = t("pill.starting");
    pill.className = "pill";
  }
  $("pill-peers").textContent = t("pill.peers", { n: node.peers || 0 });

  const upd = s.update || {};
  const updEl = $("upd-status");
  if (updEl) {
    switch (upd.status) {
      case "checking": updEl.textContent = t("upd.checking"); break;
      case "latest": updEl.textContent = t("upd.latest", { v: upd.current }); break;
      case "downloading": updEl.textContent = t("upd.downloading", { v: upd.version }); break;
      case "installing": updEl.textContent = t("upd.installing", { v: upd.version }); break;
      case "restarting": updEl.textContent = t("upd.restarting"); break;
      case "failed": updEl.textContent = t("upd.failed", { e: upd.error || "" }); break;
      default: updEl.textContent = t("upd.version", { v: upd.current || "" });
    }
  }
  const updBtn = $("btn-update");
  if (updBtn) updBtn.hidden = !!upd.busy;
  const mining = $("pill-mining");
  mining.hidden = !node.mining;
  if (node.mining) mining.textContent = t("pill.mining", { r: node.hashrate || "…" });

  if (!s.ready) {
    setBanner(s.error ? errText({ code: s.error_code, message: s.error }) : t("banner.bin"));
  } else {
    setBanner("");
  }

  const w = s.wallet || {};
  $("welcome").hidden = !!w.open;
  $("walletview").hidden = !w.open;

  if (w.open) {
    $("address").textContent = w.address || "—";
    $("balance").textContent = w.balance || "0";
    $("unlocked").textContent = w.unlocked || "0";
    $("hashrate").textContent = node.hashrate || "—";
    $("height").textContent = node.height || "—";
    $("peers").textContent = node.peers || 0;
    $("btn-mine-start").hidden = !!node.mining;
    $("btn-mine-stop").hidden = !node.mining;
    // Solo mining only makes sense on a node that has caught up: a block found
    // on a stale tip is thrown away. Keep the button shut and say why.
    const canMine = !!node.running && !node.syncing;
    $("btn-mine-start").disabled = !node.mining && !canMine;
    const syncEl = $("mine-sync");
    if (syncEl) {
      if (!node.mining && !canMine) {
        syncEl.textContent = t("mine.syncwait", { h: node.height || 0, t: node.target_height || 0 });
        syncEl.hidden = false;
      } else {
        syncEl.hidden = true;
      }
    }
    if (node.mining) $("threads").value = node.threads || $("threads").value;

    const pool = s.pool || {};
    $("btn-pool-start").hidden = !!pool.running;
    $("btn-pool-stop").hidden = !pool.running;
    $("pool-hashrate").textContent = pool.running && pool.hashrate ? pool.hashrate : "—";
    $("pool-accepted").textContent = pool.running ? String(pool.accepted || 0) : "—";
    $("pool-rejected").textContent = pool.running ? String(pool.rejected || 0) : "—";
    if (!pool.available) {
      $("pool-state").textContent = t("err.nopoolminer");
    } else if (pool.last_error) {
      $("pool-state").textContent = pool.last_error;
    } else if (pool.running) {
      $("pool-state").textContent = (pool.hashrate || "…") + (pool.uptime ? " · " + pool.uptime : "");
    } else {
      $("pool-state").textContent = "";
    }
  } else {
    const sel = $("open-name");
    const list = w.wallets || [];
    const current = Array.from(sel.options).map((o) => o.value);
    if (JSON.stringify(current) !== JSON.stringify(list)) {
      sel.innerHTML = "";
      list.forEach((name) => {
        const o = document.createElement("option");
        o.value = name;
        o.textContent = name;
        sel.appendChild(o);
      });
    }
    $("no-wallets").hidden = list.length > 0;
    $("btn-open").disabled = list.length === 0;
  }

  const log = $("log");
  if (!log.hidden) {
    log.textContent = (s.log || []).join("\n");
    log.scrollTop = log.scrollHeight;
  }
}

async function poll() {
  try {
    const r = await fetch("/api/state");
    render(await r.json());
  } catch (e) {
    /* the program may be shutting down */
  }
}

// ---------------- wallet ----------------

async function createWallet() {
  const name = $("new-name").value.trim();
  const pass = $("new-pass").value;
  const pass2 = $("new-pass2").value;
  if (!name) return toast(t("t.name"), "err");
  if (pass.length < 8) return toast(t("t.short"), "err");
  if (pass !== pass2) return toast(t("t.mismatch"), "err");
  const btn = $("btn-create");
  btn.disabled = true;
  try {
    const r = await api("/api/wallet/create", { name: name, password: pass });
    $("new-pass").value = "";
    $("new-pass2").value = "";
    showSeed(r.seed || "");
  } catch (e) {
    toast(errText(e), "err");
  } finally {
    btn.disabled = false;
    poll();
  }
}

function showSeed(seed) {
  seedWords = seed.split(/\s+/).filter(Boolean);
  const grid = $("seedgrid");
  grid.innerHTML = "";
  seedWords.forEach((w, i) => {
    const d = document.createElement("div");
    d.className = "w";
    const b = document.createElement("b");
    b.textContent = String(i + 1);
    d.appendChild(b);
    d.appendChild(document.createTextNode(w));
    grid.appendChild(d);
  });
  $("seed-ack").checked = false;
  $("btn-seed-done").disabled = true;
  $("seed-overlay").hidden = false;
}

function hideSeed() {
  seedWords = [];
  $("seedgrid").innerHTML = "";
  $("seed-overlay").hidden = true;
}

async function restoreWallet() {
  const name = $("restore-name").value.trim();
  const pass = $("restore-pass").value;
  const pass2 = $("restore-pass2").value;
  const seed = $("restore-seed").value.trim().replace(/\s+/g, " ");
  if (!name) return toast(t("t.name"), "err");
  if (pass.length < 8) return toast(t("t.short"), "err");
  if (pass !== pass2) return toast(t("t.mismatch"), "err");
  if (seed.split(" ").filter(Boolean).length !== 25) return toast(t("t.need25"), "err");
  if (state && state.wallet && state.wallet.open) {
    const file = (state.data_dir || "") + "/wallets/" + state.wallet.name + ".keys";
    if (!window.confirm(t("restore.closes", { file: file }))) return;
  }
  const btn = $("btn-restore");
  btn.disabled = true;
  try {
    await api("/api/wallet/restore", { name: name, password: pass, seed: seed });
    $("restore-pass").value = "";
    $("restore-pass2").value = "";
    $("restore-seed").value = "";
    toast(t("t.restored"), "ok");
  } catch (e) {
    toast(errText(e), "err");
  } finally {
    btn.disabled = false;
    poll();
  }
}

async function openWallet() {
  const name = $("open-name").value;
  const pass = $("open-pass").value;
  if (!name) return toast(t("t.pick"), "err");
  if (!pass) return toast(t("t.passneed"), "err");
  const btn = $("btn-open");
  btn.disabled = true;
  try {
    await api("/api/wallet/open", { name: name, password: pass });
    $("open-pass").value = "";
    toast(t("t.opened"), "ok");
  } catch (e) {
    toast(errText(e), "err");
  } finally {
    btn.disabled = false;
    poll();
  }
}

async function closeWallet() {
  try {
    await api("/api/wallet/close");
    toast(t("t.closed"), "ok");
  } catch (e) {
    toast(errText(e), "err");
  }
  poll();
}

async function changePassword() {
  const oldp = $("pass-old").value;
  const newp = $("pass-new").value;
  const newp2 = $("pass-new2").value;
  if (!oldp) return toast(t("t.passneed"), "err");
  if (newp.length < 8) return toast(t("t.short"), "err");
  if (newp !== newp2) return toast(t("t.mismatch"), "err");
  const btn = $("btn-pass-go");
  btn.disabled = true;
  try {
    await api("/api/wallet/change-password", { old_password: oldp, new_password: newp });
    $("pass-overlay").hidden = true;
    $("pass-old").value = "";
    $("pass-new").value = "";
    $("pass-new2").value = "";
    toast(t("t.passok"), "ok");
  } catch (e) {
    toast(errText(e), "err");
  } finally {
    btn.disabled = false;
  }
}

async function sendCoins() {
  const addr = $("send-addr").value.trim();
  const amount = $("send-amount").value.trim();
  if (!addr || !amount) return toast(t("t.addramt"), "err");
  const btn = $("btn-send-go");
  btn.disabled = true;
  $("send-note").textContent = t("t.sending");
  try {
    const r = await api("/api/send", { address: addr, amount: amount });
    $("send-overlay").hidden = true;
    $("send-addr").value = "";
    $("send-amount").value = "";
    $("send-note").textContent = t("send.note");
    toast(t("t.sent", { id: r.txid.slice(0, 16) }), "ok");
  } catch (e) {
    $("send-note").textContent = errText(e);
    toast(errText(e), "err");
  } finally {
    btn.disabled = false;
    poll();
  }
}

// ---------------- mining ----------------

async function startMining() {
  let threads = parseInt($("threads").value, 10);
  if (!threads || threads < 1) threads = 1;
  if (threads > 64) threads = 64;
  try {
    await api("/api/mining/start", { threads: threads });
    toast(t("t.mine_on", { n: threads }), "ok");
  } catch (e) {
    toast(errText(e), "err");
  }
  poll();
}

async function stopMining() {
  try {
    await api("/api/mining/stop");
    toast(t("t.mine_off"), "ok");
  } catch (e) {
    toast(errText(e), "err");
  }
  poll();
}

async function startPoolMining() {
  let threads = parseInt($("threads").value, 10);
  if (!threads || threads < 1) threads = 1;
  if (threads > 64) threads = 64;
  try {
    await api("/api/pool/start", { threads: threads });
    toast(t("t.pool_on", { n: threads }), "ok");
  } catch (e) {
    toast(errText(e), "err");
  }
  poll();
}

async function stopPoolMining() {
  try {
    await api("/api/pool/stop");
    toast(t("t.pool_off"), "ok");
  } catch (e) {
    toast(errText(e), "err");
  }
  poll();
}

async function doUpdate() {
  const btn = $("btn-update");
  btn.disabled = true;
  try {
    await api("/api/update");
  } catch (e) {
    toast(errText(e), "err");
  } finally {
    btn.disabled = false;
    poll();
  }
}

// ---------------- wiring ----------------

function wire() {
  const sel = $("lang");
  LANGS.forEach((l) => {
    const o = document.createElement("option");
    o.value = l.code;
    o.textContent = l.label;
    sel.appendChild(o);
  });
  sel.addEventListener("change", () => applyLang(sel.value, true));

  $("btn-create").addEventListener("click", createWallet);
  $("btn-open").addEventListener("click", openWallet);
  // The page going away is the moment the window closes, the tab closes or the phone sleeps.
// Ask the program to stop now instead of leaving the miner running until the idle watchdog
// notices: graceful=1 stops the miner at once and gives a reloading page a few seconds to
// poll again before the node and the wallet are stopped too.
window.addEventListener("pagehide", () => {
  try {
    fetch("/api/shutdown?graceful=1", {
      method: "POST",
      headers: { "X-App-Token": TOKEN },
      keepalive: true,
    });
  } catch (e) { /* the page is going away; nothing to report to */ }
});

$("btn-restore").addEventListener("click", restoreWallet);
  $("toggle-restore").addEventListener("click", (e) => {
    e.preventDefault();
    const card = $("restorecard");
    card.hidden = !card.hidden;
    if (!card.hidden) $("restore-name").focus();
  });
  $("btn-close-wallet").addEventListener("click", closeWallet);
  $("btn-changepass").addEventListener("click", () => { $("pass-overlay").hidden = false; $("pass-old").focus(); });
  $("btn-pass-go").addEventListener("click", changePassword);
  $("btn-pass-cancel").addEventListener("click", () => { $("pass-overlay").hidden = true; });
  $("btn-send-open").addEventListener("click", () => { $("send-overlay").hidden = false; $("send-addr").focus(); });
  $("btn-send-go").addEventListener("click", sendCoins);
  $("btn-send-cancel").addEventListener("click", () => { $("send-overlay").hidden = true; });
  $("btn-mine-start").addEventListener("click", startMining);
  $("btn-mine-stop").addEventListener("click", stopMining);
  $("btn-pool-start").addEventListener("click", startPoolMining);
  $("btn-pool-stop").addEventListener("click", stopPoolMining);
  $("btn-update").addEventListener("click", doUpdate);
  $("btn-log").addEventListener("click", () => {
    const log = $("log");
    log.hidden = !log.hidden;
    $("btn-log").textContent = t(log.hidden ? "log.show" : "log.hide");
    if (!log.hidden) poll();
  });
  $("btn-quit").addEventListener("click", async () => {
    if (!confirm(t("confirm.quit"))) return;
    try { await api("/api/shutdown"); } catch (e) { /* already closing */ }
    document.body.innerHTML = "<div style='padding:40px;font-family:Sans-Serif;color:#eef1ff;background:#0B0E21;height:100vh'></div>";
    document.body.firstChild.textContent = t("page.closed");
  });
  $("btn-copy-addr").addEventListener("click", async () => {
    try {
      await navigator.clipboard.writeText($("address").textContent);
      toast(t("t.copied"), "ok");
    } catch (e) {
      toast(t("t.copyfail"), "err");
    }
  });
  $("seed-ack").addEventListener("change", (e) => { $("btn-seed-done").disabled = !e.target.checked; });
  $("btn-seed-done").addEventListener("click", () => {
    hideSeed();
    toast(t("t.seedok"), "ok");
    poll();
  });

  // The 25 words must not be copyable: no context menu, no selection, no Ctrl+C/A.
  const grid = $("seedgrid");
  grid.addEventListener("contextmenu", (e) => e.preventDefault());
  grid.addEventListener("copy", (e) => e.preventDefault());
  grid.addEventListener("cut", (e) => e.preventDefault());
  grid.addEventListener("selectstart", (e) => e.preventDefault());
  document.addEventListener("keydown", (e) => {
    if ($("seed-overlay").hidden) return;
    const k = e.key.toLowerCase();
    if ((e.ctrlKey || e.metaKey) && (k === "c" || k === "x" || k === "a" || k === "s" || k === "p")) {
      e.preventDefault();
      toast(t("t.nocopy"), "err");
    }
  });

  // sensible default: leave one core for the system, at most 4
  const cores = (navigator.hardwareConcurrency || 2) - 1;
  $("threads").value = Math.max(1, Math.min(4, cores));
}

let savedLang = "en";
try { savedLang = localStorage.getItem(LANG_KEY) || "en"; } catch (e) { /* private mode */ }

wire();
applyLang(savedLang, false);
poll();
setInterval(poll, 2000);
