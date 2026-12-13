const shareMatch = location.pathname.match(/^\/s\/([^/]+)\/?$/);
const shareToken = shareMatch ? decodeURIComponent(shareMatch[1]) : "";

function streamAPI(id, rest) {
  const tail = rest || "";
  if (shareToken) return `/api/v1/shared/${encodeURIComponent(shareToken)}${tail}`;
  return `/api/v1/streams/${encodeURIComponent(id)}${tail}`;
}

function eventsURL() {
  if (shareToken) return `/api/v1/shared/${encodeURIComponent(shareToken)}/events`;
  return "/api/v1/events";
}

const state = {
  streams: new Map(),
  selected: null,
  group: null,
  follow: true,
  filter: "",
  seq: new Map(),
  logText: "",
  mode: "live",
  saved: [],
  savedIds: new Set(),
  selectedSaved: null,
  files: { linked: false },
};

const els = {
  conn: document.getElementById("conn"),
  count: document.getElementById("count"),
  list: document.getElementById("stream-list"),
  railEmpty: document.getElementById("rail-empty"),
  empty: document.getElementById("empty"),
  pane: document.getElementById("pane"),
  title: document.getElementById("title"),
  subtitle: document.getElementById("subtitle"),
  view: document.getElementById("view"),
  toBottom: document.getElementById("to-bottom"),
  status: document.getElementById("status-line"),
  follow: document.getElementById("follow"),
  search: document.getElementById("search"),
  searchWrap: document.getElementById("search-wrap"),
  save: document.getElementById("save"),
  drive: document.getElementById("drive"),
  showLive: document.getElementById("show-live"),
  showSaved: document.getElementById("show-saved"),
  emptyLive: document.getElementById("empty-live"),
  emptySaved: document.getElementById("empty-saved"),
  emptySavedText: document.getElementById("empty-saved-text"),
  share: document.getElementById("share"),
  shareBar: document.getElementById("share-bar"),
  shareURL: document.getElementById("share-url"),
  shareCopy: document.getElementById("share-copy"),
  copy: document.getElementById("copy"),
  raw: document.getElementById("raw"),
  dismiss: document.getElementById("dismiss"),
  help: document.getElementById("help"),
  clearEnded: document.getElementById("clear-ended"),
  cleanWrap: document.querySelector(".clean-wrap"),
  cleanMore: document.getElementById("clean-more"),
  cleanMenu: document.getElementById("clean-menu"),
  cleanForm: document.getElementById("clean-form"),
  cleanOlder: document.getElementById("clean-older"),
  sessionBar: document.getElementById("session-bar"),
  login: document.getElementById("login"),
  loginToken: document.getElementById("login-token"),
  loginError: document.getElementById("login-error"),
  shell: document.getElementById("shell"),
  split: document.getElementById("split"),
};

// A share failure sits in the footer. Log updates must not wipe it.
let pinnedStatus = "";
// Ignore scroll events caused by replacing or jumping the view.
let suspendFollow = false;

function writeStatus(text) {
  if (pinnedStatus) return;
  els.status.textContent = text;
}

function pinStatus(text) {
  pinnedStatus = text;
  els.status.textContent = text;
}

function clearPinnedStatus() {
  pinnedStatus = "";
}

async function copyText(text) {
  if (!text) return false;
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch { /* denied, or the click gesture expired */ }
  }
  const area = document.createElement("textarea");
  area.value = text;
  area.setAttribute("readonly", "");
  area.style.position = "fixed";
  area.style.top = "0";
  area.style.left = "0";
  area.style.opacity = "0";
  document.body.appendChild(area);
  area.focus();
  area.select();
  let ok = false;
  try { ok = document.execCommand("copy"); } catch { ok = false; }
  area.remove();
  return ok;
}

function byCreated(a, b) {
  return new Date(b.created_at) - new Date(a.created_at);
}

function parseHash() {
  const raw = location.hash.replace(/^#/, "");
  const params = new URLSearchParams(raw);
  return { s: params.get("s"), g: params.get("g"), saved: params.get("saved") };
}

function hashId() {
  return parseHash().s;
}

function setHash(id, group) {
  const p = new URLSearchParams();
  const g = group !== undefined ? group : state.group;
  if (g) p.set("g", g);
  if (id) p.set("s", id);
  const q = p.toString();
  const next = q ? `#${q}` : "#";
  if (location.hash !== next) history.replaceState(null, "", next);
}

function sessionKey(st) {
  return st.session_id || st.meta?.session_id || "";
}

function sessionLabel(st) {
  return st.session_title || st.meta?.session_title || (sessionKey(st) ? sessionKey(st).slice(0, 8) : "Ungrouped");
}

function sessionGroups() {
  const map = new Map();
  for (const st of ordered()) {
    const k = sessionKey(st);
    if (!map.has(k)) {
      map.set(k, {
        id: k,
        title: sessionLabel(st),
        count: 0,
        latest: st.updated_at || st.created_at,
        opened: st.created_at,
        running: 0,
        machine: st.meta?.machine || "",
      });
    }
    const g = map.get(k);
    g.count++;
    if (st.status === "running") g.running++;
    const t = st.updated_at || st.created_at;
    if (new Date(t) > new Date(g.latest)) {
      g.latest = t;
      g.title = sessionLabel(st);
      g.machine = st.meta?.machine || g.machine;
    }
    if (st.created_at && (!g.opened || new Date(st.created_at) < new Date(g.opened))) {
      g.opened = st.created_at;
    }
  }
  return [...map.values()].sort((a, b) => new Date(b.latest) - new Date(a.latest));
}

function visibleStreams() {
  const all = ordered();
  if (state.group === null) return all;
  return all.filter((st) => sessionKey(st) === state.group);
}

function setConn(up) {
  els.conn.textContent = up ? "live" : "reconnecting";
  els.conn.className = "pill " + (up ? "up" : "down");
}

function upsert(stream) {
  if (!stream || !stream.id) return;
  const prev = state.streams.get(stream.id) || {};
  state.streams.set(stream.id, { ...prev, ...stream });
}

function ordered() {
  return [...state.streams.values()].sort(byCreated);
}

function renderRail() {
  if (state.mode === "saved") {
    renderSavedRail();
    return;
  }
  if (els.showLive) els.showLive.classList.add("on");
  if (els.showSaved) els.showSaved.classList.remove("on");
  if (els.cleanWrap) els.cleanWrap.classList.remove("hidden");
  const groups = sessionGroups();
  const showGroups = groups.length > 1 || (groups.length === 1 && groups[0].id);
  els.sessionBar.classList.toggle("hidden", !showGroups);
  els.sessionBar.replaceChildren();
  if (showGroups) {
    for (const g of groups) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "session-chip" + (state.group === g.id ? " active" : "") + (g.running ? " running" : "");
      btn.title = sessionTip(g);
      const label = document.createElement("span");
      label.textContent = g.title;
      const age = document.createElement("span");
      age.className = "n";
      age.textContent = formatAge(g.latest);
      const n = document.createElement("span");
      n.className = "n";
      n.textContent = String(g.count);
      if (g.machine) {
        const machine = document.createElement("span");
        machine.className = "n";
        machine.textContent = g.machine;
        btn.append(label, machine, age, n);
      } else {
        btn.append(label, age, n);
      }
      btn.addEventListener("click", () => selectGroup(g.id));
      els.sessionBar.appendChild(btn);
    }
  }

  const streams = visibleStreams();
  const total = ordered().length;
  els.count.textContent = total ? `${streams.length}/${total}` : "";
  els.railEmpty.classList.toggle("hidden", streams.length > 0 || total === 0);
  if (total > 0 && streams.length === 0) {
    els.railEmpty.textContent = "No streams in this session.";
    els.railEmpty.classList.remove("hidden");
  } else {
    els.railEmpty.textContent = "Waiting for an agent to push a log, preview, or file.";
  }
  els.list.replaceChildren();
  for (const st of streams) {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = `stream ${st.status || ""}`;
    if (st.id === state.selected) btn.classList.add("active");
    btn.innerHTML = `<span class="dot"></span>
      <span><div class="name"></div><div class="meta"></div></span>
      <span class="kind"></span>`;
    btn.title = statusLine(st);
    btn.querySelector(".name").textContent = st.title || st.id;
    btn.querySelector(".meta").textContent = metaLine(st);
    btn.querySelector(".kind").textContent = st.kind || "log";
    btn.addEventListener("click", () => select(st.id));
    els.list.appendChild(btn);
  }
}

function renderSavedRail() {
  if (els.showLive) els.showLive.classList.remove("on");
  if (els.showSaved) els.showSaved.classList.add("on");
  if (els.cleanWrap) els.cleanWrap.classList.add("hidden");
  els.sessionBar.classList.add("hidden");
  const items = state.saved;
  els.count.textContent = items.length ? String(items.length) : "";
  els.list.replaceChildren();
  if (items.length === 0) {
    els.railEmpty.classList.remove("hidden");
    els.railEmpty.textContent = state.files.linked
      ? "Nothing saved yet. Open a stream and press save."
      : "Link Google Drive with stage files login.";
    return;
  }
  els.railEmpty.classList.add("hidden");
  for (const rec of items) {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "stream done";
    if (rec.stream_id === state.selectedSaved) btn.classList.add("active");
    btn.innerHTML = `<span class="dot"></span>
      <span><div class="name"></div><div class="meta"></div></span>
      <span class="kind"></span>`;
    btn.querySelector(".name").textContent = rec.title || rec.stream_id;
    const when = formatWhen(rec.saved_at, false);
    btn.querySelector(".meta").textContent = when || "saved";
    btn.querySelector(".kind").textContent = rec.kind || "saved";
    btn.addEventListener("click", () => openSaved(rec.stream_id));
    els.list.appendChild(btn);
  }
}

function selectGroup(id) {
  state.group = id;
  const streams = visibleStreams();
  const keep = streams.find((st) => st.id === state.selected);
  select(keep ? keep.id : streams[0]?.id || null);
}

function metaLine(st) {
  const bits = [st.status || ""];
  if (st.exit_code != null) bits.push(`exit ${st.exit_code}`);
  if (st.bytes) bits.push(formatBytes(st.bytes));
  const stamp = formatWhen(st.created_at, false);
  const age = formatAge(st.created_at);
  if (stamp) bits.push(stamp);
  const openedMs = new Date(st.created_at).getTime();
  const activeMs = new Date(st.updated_at || st.created_at).getTime();
  if (age && !Number.isNaN(openedMs) && !Number.isNaN(activeMs) && activeMs - openedMs > 60 * 1000) {
    bits.push(`open ${age}`, `active ${formatAge(st.updated_at)}`);
  } else if (age) {
    bits.push(age);
  }
  return bits.filter(Boolean).join(" · ");
}

function whenLine(st) {
  if (!st) return "";
  const parts = [];
  const opened = formatWhen(st.created_at, true);
  if (opened) parts.push(`opened ${opened} (${formatAge(st.created_at)})`);
  const openedMs = new Date(st.created_at).getTime();
  const activeMs = new Date(st.updated_at || st.created_at).getTime();
  if (!Number.isNaN(openedMs) && !Number.isNaN(activeMs) && activeMs - openedMs > 60 * 1000) {
    parts.push(`active ${formatWhen(st.updated_at, true)} (${formatAge(st.updated_at)})`);
  }
  return parts.join(" · ");
}

function statusSource() {
  if (state.mode === "saved") {
    const rec = state.saved.find((r) => r.stream_id === state.selectedSaved);
    if (!rec) return null;
    return { status: "saved", bytes: rec.bytes, created_at: rec.saved_at, updated_at: rec.saved_at };
  }
  return state.streams.get(state.selected);
}

function statusLine(st) {
  const parts = [st.status || ""];
  if (st.exit_code != null) parts.push(`exit ${st.exit_code}`);
  if (st.bytes) parts.push(formatBytes(st.bytes));
  const when = whenLine(st);
  if (when) parts.push(when);
  return parts.filter(Boolean).join(" · ");
}

function sessionTip(g) {
  const lines = [g.id || "Ungrouped"];
  if (g.opened) lines.push(`opened ${formatWhen(g.opened, true)} (${formatAge(g.opened)})`);
  if (g.latest) lines.push(`active ${formatWhen(g.latest, true)} (${formatAge(g.latest)})`);
  return lines.join("\n");
}

function formatAge(iso) {
  const t = new Date(iso).getTime();
  if (!iso || Number.isNaN(t)) return "";
  let sec = Math.round((Date.now() - t) / 1000);
  if (sec < 0) sec = 0;
  if (sec < 60) return "now";
  const min = Math.floor(sec / 60);
  if (min < 60) return `${min}m`;
  const hr = Math.floor(min / 60);
  if (hr < 24) return `${hr}h`;
  const day = Math.floor(hr / 24);
  if (day < 14) return `${day}d`;
  return `${Math.floor(day / 7)}w`;
}

function formatWhen(iso, withTime) {
  const d = new Date(iso);
  if (!iso || Number.isNaN(d.getTime())) return "";
  const now = new Date();
  const sameDay = d.toDateString() === now.toDateString();
  if (sameDay && !withTime) {
    return d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  }
  const opts = { month: "short", day: "numeric" };
  if (d.getFullYear() !== now.getFullYear()) opts.year = "numeric";
  if (withTime) {
    opts.hour = "2-digit";
    opts.minute = "2-digit";
  }
  return d.toLocaleString([], opts);
}

function parseAge(raw) {
  const s = String(raw || "").trim().toLowerCase();
  const m = /^(\d+)\s*(s|secs?|seconds?|m|mins?|minutes?|h|hrs?|hours?|d|days?|w|weeks?)$/.exec(s);
  if (!m) return null;
  const n = Number(m[1]);
  if (!n) return null;
  const unit = m[2];
  const ms = unit.startsWith("s") ? 1000
    : unit.startsWith("m") ? 60000
    : unit.startsWith("h") ? 3600000
    : unit.startsWith("d") ? 86400000
    : 7 * 86400000;
  return n * ms;
}

function formatBytes(n) {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

async function select(id) {
  state.mode = "live";
  if (id !== state.selected) clearPinnedStatus();
  if (!id || !state.streams.has(id)) {
    const groups = sessionGroups();
    if (state.group !== null && groups.length && !groups.some((g) => g.id === state.group)) {
      state.group = groups[0].id;
      const next = visibleStreams()[0];
      if (next) return select(next.id);
    }
    state.selected = null;
    setHash("");
    els.empty.classList.remove("hidden");
    els.pane.classList.add("hidden");
    if (els.emptyLive) els.emptyLive.classList.remove("hidden");
    if (els.emptySaved) els.emptySaved.classList.add("hidden");
    renderRail();
    return;
  }
  state.selected = id;
  const st = state.streams.get(id);
  if (st && state.group === null) state.group = sessionKey(st);
  setHash(id, state.group);
  els.empty.classList.add("hidden");
  els.pane.classList.remove("hidden");
  renderRail();
  await renderPane();
}

function logKind(kind) {
  return kind === "log" || kind === "diff" || kind === "text";
}

function scrollTarget() {
  const frame = els.view.querySelector("iframe");
  if (frame) {
    try {
      const doc = frame.contentDocument;
      const el = doc && (doc.scrollingElement || doc.documentElement);
      if (el) return el;
    } catch { /* cross-origin preview */ }
  }
  return els.view;
}

function fromBottom(el) {
  return el.scrollHeight - el.scrollTop - el.clientHeight;
}

function syncToBottom() {
  if (!els.toBottom) return;
  const el = scrollTarget();
  const overflow = el.scrollHeight - el.clientHeight > 40;
  els.toBottom.classList.toggle("hidden", !(overflow && fromBottom(el) > 40));
}

function scrollToBottom() {
  const el = scrollTarget();
  suspendFollow = true;
  el.scrollTop = el.scrollHeight;
  suspendFollow = false;
  const st = state.streams.get(state.selected);
  if (st && logKind(st.kind)) {
    state.follow = true;
    els.follow.classList.toggle("on", true);
  }
  syncToBottom();
}

function watchInnerScroll() {
  const frame = els.view.querySelector("iframe");
  if (!frame || frame.dataset.bottomWatch === "1") return;
  frame.dataset.bottomWatch = "1";
  const arm = () => {
    try {
      const el = scrollTarget();
      if (el !== els.view && el.dataset.bottomWatch !== "1") {
        el.dataset.bottomWatch = "1";
        el.addEventListener("scroll", syncToBottom, { passive: true });
      }
    } catch { /* cross-origin preview */ }
    syncToBottom();
  };
  frame.addEventListener("load", arm);
  arm();
}

async function renderPane() {
  const st = state.streams.get(state.selected);
  if (!st) {
    syncToBottom();
    return;
  }
  els.title.textContent = st.title || st.id;
  const sub = [];
  if (st.meta?.cmd) sub.push(st.meta.cmd);
  else if (st.meta?.url) sub.push(st.meta.url);
  else if (st.meta?.file) sub.push(st.meta.file);
  else sub.push(st.kind);
  els.subtitle.textContent = sub.join(" · ");
  els.raw.href = streamAPI(st.id, "/content");
  const isLog = logKind(st.kind);
  els.follow.classList.toggle("hidden", !isLog);
  els.searchWrap.classList.toggle("hidden", !isLog);
  els.follow.classList.toggle("on", state.follow);
  writeStatus(statusLine(st));
  if (els.dismiss) els.dismiss.textContent = "remove";
  if (els.share) els.share.classList.remove("hidden");
  if (els.save) {
    const on = state.savedIds.has(st.id);
    els.save.classList.toggle("on", on);
    els.save.classList.remove("hidden");
    els.save.disabled = false;
    els.save.textContent = on ? "saved" : "save";
  }
  const savedRec = state.saved.find((r) => r.stream_id === st.id);
  if (els.drive) {
    if (savedRec && savedRec.web_view_link) {
      els.drive.href = savedRec.web_view_link;
      els.drive.classList.remove("hidden");
    } else {
      els.drive.classList.add("hidden");
    }
  }
  hideShare();
  loadShare(st.id);

  try {
    if (isLog) {
      await loadLog(st.id);
      return;
    }
    if (st.kind === "url") {
      const url = st.meta?.url || (await (await fetch(streamAPI(st.id, "/content"))).text()).trim();
      els.view.replaceChildren();
      const iframe = document.createElement("iframe");
      iframe.className = "frame";
      iframe.src = url;
      iframe.title = st.title;
      els.view.appendChild(iframe);
      return;
    }
    if (st.kind === "image" || st.kind === "audio" || st.kind === "video") {
      renderMedia(st.kind, `${streamAPI(st.id, "/content")}?seq=${st.seq}`);
      return;
    }
    if (st.kind === "html") {
      const html = await (await fetch(streamAPI(st.id, "/content"))).text();
      els.view.replaceChildren();
      const iframe = document.createElement("iframe");
      iframe.className = "frame";
      iframe.sandbox = "allow-scripts allow-forms";
      iframe.srcdoc = html;
      iframe.title = st.title;
      els.view.appendChild(iframe);
      return;
    }
    const raw = await (await fetch(streamAPI(st.id, "/content"))).text();
    if (st.kind === "markdown") {
      const div = document.createElement("article");
      div.className = "doc";
      div.innerHTML = renderMarkdown(raw);
      els.view.replaceChildren(div);
      await paintMermaid(div);
      return;
    }
    const pre = document.createElement("pre");
    pre.className = "json";
    if (st.kind === "json") {
      try {
        pre.textContent = JSON.stringify(JSON.parse(raw), null, 2);
      } catch {
        pre.textContent = raw;
      }
    } else {
      pre.textContent = raw;
    }
    els.view.replaceChildren(pre);
  } finally {
    watchInnerScroll();
    syncToBottom();
  }
}

function renderMedia(kind, src) {
  els.view.replaceChildren();
  const wrap = document.createElement("div");
  wrap.className = kind === "image" ? "image-wrap" : "media-wrap";
  if (kind === "image") {
    const img = document.createElement("img");
    img.alt = "";
    img.src = src;
    wrap.appendChild(img);
  } else {
    const el = document.createElement(kind);
    el.controls = true;
    el.src = src;
    wrap.appendChild(el);
  }
  els.view.appendChild(wrap);
}

async function loadLog(id) {
  const res = await fetch(streamAPI(id, "/content"));
  const text = await res.text();
  const fetchedSeq = Number(res.headers.get("X-Seq") || 0);
  const liveSeq = state.seq.get(id) || 0;
  if (state.mode !== "live" || id !== state.selected) return;
  if (liveSeq > fetchedSeq && state.logText.length >= text.length) {
    paintLog();
    return;
  }
  state.seq.set(id, Math.max(fetchedSeq, liveSeq));
  state.logText = text;
  paintLog();
}

function paintLog() {
  const pre = document.createElement("pre");
  pre.className = "log";
  const filter = state.filter.trim().toLowerCase();
  const lines = foldTerminal(state.logText);
  const frag = document.createDocumentFragment();
  let shown = 0;
  const start = Math.max(0, lines.length - 20000);
  for (let i = start; i < lines.length; i++) {
    const raw = lines[i];
    if (filter && !raw.toLowerCase().includes(filter)) continue;
    const line = document.createElement("div");
    line.className = "line";
    line.innerHTML = ansiToHtml(raw);
    frag.appendChild(line);
    shown++;
  }
  pre.appendChild(frag);
  const keepTop = state.follow ? 0 : els.view.scrollTop;
  suspendFollow = true;
  els.view.replaceChildren(pre);
  const when = whenLine(statusSource());
  writeStatus(`${shown} lines` + (filter ? ` matching “${state.filter}”` : "") + (when ? ` · ${when}` : ""));
  if (state.follow) els.view.scrollTop = els.view.scrollHeight;
  else els.view.scrollTop = keepTop;
  suspendFollow = false;
  syncToBottom();
}

function consumeEsc(s, i) {
  if (s.charCodeAt(i) !== 0x1b) return { kind: "other", next: i + 1 };
  const n = s[i + 1];
  if (n === "[") {
    let j = i + 2;
    if (s[j] === "?") j++;
    while (j < s.length) {
      const c = s.charCodeAt(j);
      if (c >= 0x40 && c <= 0x7e) {
        const body = s.slice(i + 2, j);
        const final = s[j];
        const num = parseInt(body.replace("?", "").split(";")[0], 10);
        const kind = final === "m" ? "sgr"
          : final === "K" ? "el"
          : final === "J" ? "ed"
          : final === "G" ? "cha"
          : final === "A" ? "cuu"
          : "csi";
        return { kind, final, body, n: Number.isFinite(num) ? num : 0, raw: s.slice(i, j + 1), next: j + 1 };
      }
      j++;
      if (j - i > 96) break;
    }
    return { kind: "other", next: i + 2 };
  }
  if (n === "]") {
    let j = i + 2;
    while (j < s.length) {
      if (s.charCodeAt(j) === 7) return { kind: "osc", next: j + 1 };
      if (s[j] === "\x1b" && s[j + 1] === "\\") return { kind: "osc", next: j + 2 };
      j++;
    }
    return { kind: "osc", next: s.length };
  }
  if (n === "(" || n === ")") return { kind: "other", next: Math.min(s.length, i + 3) };
  return { kind: "other", next: Math.min(s.length, i + 2) };
}

function foldTerminal(text) {
  const lines = [];
  let cur = "";
  let i = 0;
  const pushLine = () => {
    lines.push(cur);
    cur = "";
  };
  while (i < text.length) {
    const code = text.charCodeAt(i);
    if (code === 10) {
      pushLine();
      i++;
      continue;
    }
    if (code === 13) {
      if (text.charCodeAt(i + 1) === 10) {
        pushLine();
        i += 2;
        continue;
      }
      pushLine();
      i++;
      continue;
    }
    if (code === 8 || code === 127) {
      cur = cur.replace(/(?:\x1b\[[0-9;]*m)*.$/, "");
      i++;
      continue;
    }
    if (code === 0x1b) {
      const seq = consumeEsc(text, i);
      i = seq.next;
      if (seq.kind === "sgr") cur += seq.raw;
      else if (seq.kind === "el") cur = "";
      else if (seq.kind === "ed") cur = "";
      else if (seq.kind === "cuu") {
        if (cur) cur = "";
        else if (lines.length) lines.pop();
      }
      continue;
    }
    if (code < 32 && code !== 9) {
      i++;
      continue;
    }
    cur += text[i];
    i++;
  }
  if (cur) lines.push(cur);
  while (lines.length && lines[lines.length - 1] === "") lines.pop();
  return lines;
}

function ansiToHtml(input) {
  const out = [];
  let i = 0;
  let style = defaultStyle();
  const push = (text) => {
    if (!text) return;
    out.push(`<span class="${styleClass(style)}" style="${styleAttr(style)}">${escapeHtml(text)}</span>`);
  };
  while (i < input.length) {
    if (input.charCodeAt(i) === 0x1b) {
      const seq = consumeEsc(input, i);
      if (seq.kind === "sgr") applySgr(style, seq.body);
      i = seq.next;
      continue;
    }
    let j = i + 1;
    while (j < input.length && input.charCodeAt(j) !== 0x1b) j++;
    push(input.slice(i, j));
    i = j;
  }
  return out.join("") || "&nbsp;";
}

function defaultStyle() {
  return { bold: false, dim: false, italic: false, underline: false, strike: false, inverse: false, fg: null, bg: null };
}

function applySgr(style, body) {
  if (body === "") body = "0";
  const parts = body.split(";").map((n) => Number(n));
  for (let i = 0; i < parts.length; i++) {
    const n = parts[i];
    if (n === 0) Object.assign(style, defaultStyle());
    else if (n === 1) style.bold = true;
    else if (n === 2) style.dim = true;
    else if (n === 3) style.italic = true;
    else if (n === 4) style.underline = true;
    else if (n === 7) style.inverse = true;
    else if (n === 9) style.strike = true;
    else if (n === 22) { style.bold = false; style.dim = false; }
    else if (n === 23) style.italic = false;
    else if (n === 24) style.underline = false;
    else if (n === 27) style.inverse = false;
    else if (n === 29) style.strike = false;
    else if (n === 39) style.fg = null;
    else if (n === 49) style.bg = null;
    else if (n === 38 || n === 48) {
      const isFg = n === 38;
      const mode = parts[i + 1];
      if (mode === 5) {
        const color = xterm256(parts[i + 2]);
        if (isFg) style.fg = color; else style.bg = color;
        i += 2;
      } else if (mode === 2) {
        const color = `rgb(${parts[i + 2]||0},${parts[i + 3]||0},${parts[i + 4]||0})`;
        if (isFg) style.fg = color; else style.bg = color;
        i += 4;
      }
    } else if ((n >= 30 && n <= 37) || (n >= 90 && n <= 97)) style.fg = ansiColor(n);
    else if ((n >= 40 && n <= 47) || (n >= 100 && n <= 107)) style.bg = ansiColor(n - 10);
  }
}

const BASIC = {
  30: "#4b5563", 31: "#f87171", 32: "#34d399", 33: "#fbbf24",
  34: "#60a5fa", 35: "#c084fc", 36: "#22d3ee", 37: "#e5e7eb",
  90: "#9ca3af", 91: "#fca5a5", 92: "#6ee7b7", 93: "#fde68a",
  94: "#93c5fd", 95: "#d8b4fe", 96: "#67e8f9", 97: "#ffffff",
};

function ansiColor(n) {
  return BASIC[n] || null;
}

function xterm256(n) {
  if (n == null || Number.isNaN(n)) return null;
  if (n < 16) {
    const map = [30, 31, 32, 33, 34, 35, 36, 37, 90, 91, 92, 93, 94, 95, 96, 97];
    return BASIC[map[n]];
  }
  if (n >= 232) {
    const v = 8 + (n - 232) * 10;
    return `rgb(${v},${v},${v})`;
  }
  n -= 16;
  const r = Math.floor(n / 36);
  const g = Math.floor((n % 36) / 6);
  const b = n % 6;
  const c = (x) => (x === 0 ? 0 : 55 + x * 40);
  return `rgb(${c(r)},${c(g)},${c(b)})`;
}

function styleClass(s) {
  const cls = [];
  if (s.bold) cls.push("ansi-bold");
  if (s.dim) cls.push("ansi-dim");
  if (s.italic) cls.push("ansi-italic");
  if (s.underline) cls.push("ansi-underline");
  if (s.strike) cls.push("ansi-strike");
  return cls.join(" ");
}

function styleAttr(s) {
  let fg = s.fg, bg = s.bg;
  if (s.inverse) { const t = fg; fg = bg || "#e8edf4"; bg = t || "#11141a"; }
  const bits = [];
  if (fg) bits.push(`color:${fg}`);
  if (bg) bits.push(`background:${bg}`);
  return bits.join(";");
}

function escapeHtml(s) {
  return s.replace(/[&<>"']/g, (ch) => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
  }[ch]));
}

let mermaidLoader = null;

function loadMermaid() {
  if (window.mermaid) return Promise.resolve(window.mermaid);
  if (mermaidLoader) return mermaidLoader;
  mermaidLoader = new Promise((resolve, reject) => {
    const s = document.createElement("script");
    s.src = "https://cdn.jsdelivr.net/npm/mermaid@11/dist/mermaid.min.js";
    s.onload = () => {
      window.mermaid.initialize({
        startOnLoad: false,
        theme: "dark",
        securityLevel: "strict",
        fontFamily: "ui-sans-serif, system-ui, sans-serif",
        themeVariables: {
          darkMode: true,
          background: "#11141a",
          primaryColor: "#134e4a",
          primaryTextColor: "#e8edf4",
          primaryBorderColor: "#5eead4",
          lineColor: "#5eead4",
          secondaryColor: "#171b23",
          tertiaryColor: "#0b0d11",
          noteBkgColor: "#171b23",
          noteTextColor: "#e8edf4",
        },
      });
      resolve(window.mermaid);
    };
    s.onerror = () => reject(new Error("failed to load mermaid"));
    document.head.appendChild(s);
  });
  return mermaidLoader;
}

async function paintMermaid(root) {
  const nodes = [...root.querySelectorAll(".mermaid")];
  if (!nodes.length) return;
  try {
    const mermaid = await loadMermaid();
    await mermaid.run({ nodes });
  } catch (err) {
    for (const n of nodes) {
      if (n.getAttribute("data-processed")) continue;
      const pre = document.createElement("pre");
      pre.className = "mermaid-error";
      pre.textContent = `mermaid failed: ${err.message || err}\n\n${n.textContent}`;
      n.replaceWith(pre);
    }
  }
}

function renderMarkdown(src) {
  const fences = [];
  let text = escapeHtml(src).replace(/```(\w*)\n([\s\S]*?)```/g, (_, lang, code) => {
    if (lang.toLowerCase() === "mermaid") {
      fences.push(`<div class="mermaid">${code}</div>`);
    } else {
      fences.push(`<pre><code class="lang-${lang}">${code}</code></pre>`);
    }
    return `\u0000F${fences.length - 1}\u0000`;
  });
  const lines = text.split("\n");
  const out = [];
  let list = null;
  let listBuf = [];
  const flushList = () => {
    if (!list) return;
    out.push(`<${list}>${listBuf.join("")}</${list}>`);
    list = null;
    listBuf = [];
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (isTableRow(line)) {
      const block = [line];
      let j = i + 1;
      while (j < lines.length && (isTableRow(lines[j]) || !lines[j].trim())) {
        block.push(lines[j]);
        j++;
      }
      const rows = block.filter((l) => l.trim());
      if (rows.length >= 2 && isTableSep(rows[1])) {
        flushList();
        out.push(renderTable(rows));
        i = j - 1;
        continue;
      }
    }
    const heading = line.match(/^(#{1,6})\s+(.*)$/);
    if (heading) {
      flushList();
      const n = heading[1].length;
      out.push(`<h${n}>${inlineMd(heading[2])}</h${n}>`);
      continue;
    }
    if (/^---+$/.test(line.trim())) { flushList(); out.push("<hr>"); continue; }
    const ul = line.match(/^\s*[-*]\s+(.*)$/);
    if (ul) {
      if (list !== "ul") { flushList(); list = "ul"; }
      listBuf.push(`<li>${inlineMd(ul[1])}</li>`);
      continue;
    }
    const ol = line.match(/^\s*\d+\.\s+(.*)$/);
    if (ol) {
      if (list !== "ol") { flushList(); list = "ol"; }
      listBuf.push(`<li>${inlineMd(ol[1])}</li>`);
      continue;
    }
    if (line.startsWith("&gt; ")) { flushList(); out.push(`<blockquote>${inlineMd(line.slice(5))}</blockquote>`); continue; }
    if (!line.trim()) { flushList(); continue; }
    flushList();
    out.push(`<p>${inlineMd(line)}</p>`);
  }
  flushList();
  return out.join("\n").replace(/\u0000F(\d+)\u0000/g, (_, i) => fences[Number(i)]);
}

function isTableRow(line) {
  const t = line.trim();
  return t.startsWith("|") && t.indexOf("|", 1) !== -1;
}

function isTableSep(line) {
  return /^\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)+\|?\s*$/.test(line.trim());
}

function splitTableCells(line) {
  let t = line.trim();
  if (t.startsWith("|")) t = t.slice(1);
  if (t.endsWith("|")) t = t.slice(0, -1);
  return t.split("|").map((c) => c.trim());
}

function renderTable(rows) {
  const aligns = splitTableCells(rows[1]).map((cell) => {
    const left = cell.startsWith(":");
    const right = cell.endsWith(":");
    if (left && right) return "center";
    if (right) return "right";
    return "left";
  });
  const cell = (tag, value, i) =>
    `<${tag} style="text-align:${aligns[i] || "left"}">${inlineMd(value)}</${tag}>`;
  const head = splitTableCells(rows[0]).map((c, i) => cell("th", c, i)).join("");
  const body = rows.slice(2).map((row) => {
    const tds = splitTableCells(row).map((c, i) => cell("td", c, i)).join("");
    return `<tr>${tds}</tr>`;
  }).join("");
  return `<div class="table-wrap"><table><thead><tr>${head}</tr></thead><tbody>${body}</tbody></table></div>`;
}

function inlineMd(s) {
  return s
    .replace(/`([^`]+)`/g, "<code>$1</code>")
    .replace(/\*\*([^*]+)\*\*/g, "<strong>$1</strong>")
    .replace(/\*([^*]+)\*/g, "<em>$1</em>")
    .replace(/\[([^\]]+)\]\(([^)]+)\)/g, '<a href="$2" rel="noreferrer" target="_blank">$1</a>');
}

function applySessionTitle(sessionID, title) {
  if (!sessionID || !title) return;
  for (const [id, st] of state.streams) {
    if (sessionKey(st) !== sessionID) continue;
    const meta = { ...(st.meta || {}), session_title: title };
    state.streams.set(id, { ...st, session_id: sessionID, session_title: title, meta });
  }
}

function applyEvent(ev) {
  if (state.mode === "saved" && ev.type !== "focus") {
    if (ev.type === "snapshot" && Array.isArray(ev.streams)) {
      state.streams = new Map(ev.streams.map((s) => [s.id, s]));
      return;
    }
    if (ev.type === "session") {
      applySessionTitle(ev.session_id, ev.session_title);
      if (ev.stream) upsert(ev.stream);
      return;
    }
    if (ev.stream) upsert(ev.stream);
    if (ev.type === "deleted" && ev.stream_id) state.streams.delete(ev.stream_id);
    return;
  }
  if (ev.type === "session") {
    applySessionTitle(ev.session_id, ev.session_title);
    if (ev.stream) upsert(ev.stream);
    renderRail();
    return;
  }
  if (ev.type === "snapshot" && Array.isArray(ev.streams)) {
    state.streams = new Map(ev.streams.map((s) => [s.id, s]));
    const h = parseHash();
    if (h.g !== null) state.group = h.g;
    renderRail();
    const want = h.s || visibleStreams()[0]?.id || ev.streams.slice().sort(byCreated)[0]?.id;
    if (want) {
      const st = state.streams.get(want);
      if (st && state.group === null) state.group = sessionKey(st);
      select(want);
    } else select(null);
    return;
  }
  if (ev.stream) upsert(ev.stream);
  if (ev.type === "deleted") {
    const gone = ev.stream_id;
    state.streams.delete(gone);
    if (state.selected === gone) {
      const next = visibleStreams()[0];
      select(next ? next.id : null);
      return;
    }
  }
  if (ev.type === "append" && ev.stream_id === state.selected) {
    const last = state.seq.get(ev.stream_id) || 0;
    if (ev.seq && last && ev.seq > last + 1) {
      loadLog(ev.stream_id);
    } else if (!ev.seq || ev.seq > last) {
      state.logText += ev.data || "";
      if (ev.seq) state.seq.set(ev.stream_id, ev.seq);
      paintLog();
    }
  }
  if ((ev.type === "updated" || ev.type === "closed") && ev.stream_id === state.selected) {
    const cur = state.streams.get(state.selected);
    if (cur) writeStatus(statusLine(cur));
    if (cur && (cur.kind === "log" || cur.kind === "diff" || cur.kind === "text")) {
      loadLog(cur.id);
    } else if (cur) {
      renderPane();
    }
  }
  renderRail();
  if (ev.type === "created" && ev.stream) {
    const g = sessionKey(ev.stream);
    if (state.group === null || state.group === g) {
      state.group = g;
      if (!hashId() || sessionKey(state.streams.get(state.selected) || {}) === g) {
        select(ev.stream.id);
      }
    }
  }
  if (ev.type === "focus") {
    if (ev.session_id) state.group = ev.session_id;
    if (ev.stream_id && state.streams.has(ev.stream_id)) select(ev.stream_id);
    else if (ev.session_id) selectGroup(ev.session_id);
    try { window.focus(); } catch { /* browsers often ignore this */ }
  }
}

function connect() {
  const es = new EventSource(eventsURL());
  es.onopen = () => setConn(true);
  es.onerror = () => {
    setConn(false);
    es.close();
    setTimeout(connect, 1000);
  };
  es.onmessage = (msg) => {
    try { applyEvent(JSON.parse(msg.data)); } catch { /* ignore malformed */ }
  };
}

els.follow.addEventListener("click", () => {
  if (state.follow) {
    state.follow = false;
    els.follow.classList.toggle("on", false);
    syncToBottom();
    return;
  }
  scrollToBottom();
});
els.toBottom.addEventListener("click", () => { scrollToBottom(); });
els.search.addEventListener("input", () => {
  state.filter = els.search.value;
  paintLog();
});
function hideShare() {
  els.shareBar.classList.add("hidden");
  els.shareURL.value = "";
  els.share.classList.remove("on");
  els.share.disabled = false;
  els.share.textContent = "share";
}

function showShare(url) {
  els.shareBar.classList.remove("hidden");
  els.shareURL.value = url;
  els.share.classList.add("on");
  els.share.disabled = false;
  els.share.textContent = "shared";
}

async function loadShare(id) {
  if (shareToken) return;
  const res = await fetch(streamAPI(id, "/share"));
  if (state.selected !== id) return;
  if (!res.ok) return;
  const data = await res.json();
  if (data.url) showShare(data.url);
}

async function shareSelected() {
  if (shareToken || state.mode === "saved") return;
  const id = state.selected;
  if (!id || els.share.disabled) return;
  els.share.disabled = true;
  els.share.textContent = "sharing…";
  const res = await fetch(streamAPI(id, "/share"), { method: "POST" });
  if (state.selected !== id) return;
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    pinStatus(data.error || "share failed");
    els.share.disabled = false;
    els.share.textContent = "share";
    return;
  }
  const data = await res.json();
  clearPinnedStatus();
  showShare(data.url);
  const copied = await copyText(data.url);
  if (copied) {
    els.shareCopy.textContent = "copied";
    setTimeout(() => { els.shareCopy.textContent = "copy link"; }, 1200);
  } else {
    pinStatus("link is in the bar — copy it from there");
    els.shareURL.focus();
    els.shareURL.select();
  }
}

els.share.addEventListener("click", () => { shareSelected(); });
els.shareCopy.addEventListener("click", async () => {
  if (!els.shareURL.value) return;
  const copied = await copyText(els.shareURL.value);
  els.shareCopy.textContent = copied ? "copied" : "copy failed";
  setTimeout(() => { els.shareCopy.textContent = "copy link"; }, 1200);
});
els.copy.addEventListener("click", async () => {
  let kind = "";
  let url = "";
  if (state.mode === "saved") {
    const rec = state.saved.find((r) => r.stream_id === state.selectedSaved);
    if (!rec) return;
    kind = rec.kind;
    url = `/api/v1/archive/${encodeURIComponent(rec.stream_id)}/content`;
  } else {
    const st = state.streams.get(state.selected);
    if (!st) return;
    kind = st.kind;
    url = streamAPI(st.id, "/content");
  }
  const text = kind === "log" || kind === "diff" || kind === "text"
    ? state.logText
    : await (await fetch(url)).text();
  const copied = await copyText(text);
  els.copy.textContent = copied ? "copied" : "copy failed";
  setTimeout(() => { els.copy.textContent = "copy"; }, 1200);
});
async function dismissSelected() {
  if (shareToken || state.mode === "saved") return;
  const id = state.selected;
  if (!id) return;
  await fetch(`/api/v1/streams/${id}`, { method: "DELETE" });
}

async function loadFiles() {
  if (shareToken) return;
  let res;
  try {
    res = await fetch("/api/v1/files");
  } catch {
    return;
  }
  if (res.status === 404) {
    if (els.showSaved) els.showSaved.classList.add("hidden");
    return;
  }
  if (!res.ok) return;
  state.files = await res.json();
  const arch = await fetch("/api/v1/archive");
  if (!arch.ok) return;
  const data = await arch.json();
  state.saved = data.items || [];
  state.savedIds = new Set(state.saved.map((r) => r.stream_id));
}

function rememberSaved(rec) {
  if (!rec || !rec.stream_id) return;
  state.savedIds.add(rec.stream_id);
  const idx = state.saved.findIndex((r) => r.stream_id === rec.stream_id);
  if (idx >= 0) state.saved[idx] = rec;
  else state.saved.unshift(rec);
}

async function saveSelected() {
  if (shareToken || state.mode === "saved") return;
  const id = state.selected;
  if (!id || !els.save || els.save.disabled) return;
  els.save.disabled = true;
  els.save.textContent = "saving…";
  const res = await fetch(`/api/v1/streams/${encodeURIComponent(id)}/save`, { method: "POST" });
  const data = await res.json().catch(() => ({}));
  if (res.ok) rememberSaved(data);
  if (state.mode !== "live" || state.selected !== id) return;
  if (res.status === 409 && data.linked === false) {
    els.save.disabled = false;
    els.save.textContent = "save";
    els.status.textContent = "Link Google Drive with stage files login";
    return;
  }
  if (!res.ok) {
    els.save.disabled = false;
    els.save.textContent = "save";
    els.status.textContent = data.error || "save failed";
    return;
  }
  rememberSaved(data);
  els.save.disabled = false;
  els.save.classList.add("on");
  els.save.textContent = "saved";
  if (data.web_view_link && els.drive) {
    els.drive.href = data.web_view_link;
    els.drive.classList.remove("hidden");
  }
}

async function openSaved(id) {
  state.mode = "saved";
  state.selectedSaved = id || null;
  const p = new URLSearchParams();
  if (id) p.set("saved", id);
  const next = p.toString() ? `#${p}` : "#";
  if (location.hash !== next) history.replaceState(null, "", next);
  const rec = state.saved.find((r) => r.stream_id === id);
  renderRail();
  if (!rec) {
    els.empty.classList.remove("hidden");
    els.pane.classList.add("hidden");
    if (els.emptyLive) els.emptyLive.classList.add("hidden");
    if (els.emptySaved) els.emptySaved.classList.remove("hidden");
    if (els.emptySavedText) {
      els.emptySavedText.textContent = state.files.linked
        ? "Open a stream and press save. The copy stays in Google Drive after clean."
        : "Run stage files login once, then press save on a stream.";
    }
    return;
  }
  els.empty.classList.add("hidden");
  els.pane.classList.remove("hidden");
  await renderSaved(rec);
}

async function renderSaved(rec) {
  const st = {
    id: rec.stream_id,
    title: rec.title,
    kind: rec.kind,
    bytes: rec.bytes,
    status: "saved",
    created_at: rec.saved_at,
    updated_at: rec.saved_at,
  };
  els.title.textContent = st.title || st.id;
  const sub = [];
  if (rec.session_title) sub.push(rec.session_title);
  if (rec.name) sub.push(rec.name);
  else sub.push(st.kind || "saved");
  els.subtitle.textContent = sub.join(" · ");
  const url = `/api/v1/archive/${encodeURIComponent(rec.stream_id)}/content`;
  els.raw.href = url;
  els.follow.classList.add("hidden");
  els.searchWrap.classList.add("hidden");
  hideShare();
  if (els.share) els.share.classList.add("hidden");
  if (els.save) els.save.classList.add("hidden");
  if (els.dismiss) els.dismiss.textContent = "drop";
  if (els.drive) {
    if (rec.web_view_link) {
      els.drive.href = rec.web_view_link;
      els.drive.classList.remove("hidden");
    } else els.drive.classList.add("hidden");
  }
  els.status.textContent = statusLine(st);
  if (st.kind === "image" || st.kind === "audio" || st.kind === "video") {
    renderMedia(st.kind, url);
    return;
  }
  if (st.kind === "url") {
    const raw = (await (await fetch(url)).text()).trim();
    if (state.mode !== "saved" || state.selectedSaved !== rec.stream_id) return;
    els.view.replaceChildren();
    const iframe = document.createElement("iframe");
    iframe.className = "frame";
    iframe.src = raw;
    iframe.title = st.title;
    els.view.appendChild(iframe);
    return;
  }
  const raw = await (await fetch(url)).text();
  if (state.mode !== "saved" || state.selectedSaved !== rec.stream_id) return;
  if (st.kind === "log" || st.kind === "diff" || st.kind === "text") {
    state.logText = raw;
    paintLog();
    return;
  }
  if (st.kind === "html") {
    els.view.replaceChildren();
    const iframe = document.createElement("iframe");
    iframe.className = "frame";
    iframe.sandbox = "allow-scripts allow-forms";
    iframe.srcdoc = raw;
    iframe.title = st.title;
    els.view.appendChild(iframe);
    return;
  }
  if (st.kind === "markdown") {
    const div = document.createElement("article");
    div.className = "doc";
    div.innerHTML = renderMarkdown(raw);
    els.view.replaceChildren(div);
    await paintMermaid(div);
    return;
  }
  const pre = document.createElement("pre");
  pre.className = "json";
  if (st.kind === "json") {
    try { pre.textContent = JSON.stringify(JSON.parse(raw), null, 2); }
    catch { pre.textContent = raw; }
  } else pre.textContent = raw;
  els.view.replaceChildren(pre);
}

async function dropSelected() {
  if (shareToken || state.mode !== "saved") return;
  const id = state.selectedSaved;
  if (!id) return;
  const rec = state.saved.find((r) => r.stream_id === id);
  const name = rec && rec.title ? rec.title : id;
  if (!window.confirm(`Drop “${name}” from Google Drive?`)) return;
  const res = await fetch(`/api/v1/archive/${encodeURIComponent(id)}`, { method: "DELETE" });
  if (!res.ok && res.status !== 204) {
    const data = await res.json().catch(() => ({}));
    els.status.textContent = data.error || "drop failed";
    return;
  }
  const idx = state.saved.findIndex((r) => r.stream_id === id);
  state.saved = state.saved.filter((r) => r.stream_id !== id);
  state.savedIds.delete(id);
  const next = state.saved[idx] || state.saved[idx - 1];
  await openSaved(next ? next.stream_id : "");
}

if (els.save) els.save.addEventListener("click", () => { saveSelected(); });
if (els.showLive) els.showLive.addEventListener("click", () => {
  const id = state.selected && state.streams.has(state.selected) ? state.selected : visibleStreams()[0]?.id;
  select(id || null);
});
if (els.showSaved) els.showSaved.addEventListener("click", async () => {
  await loadFiles();
  const keep = state.saved.some((r) => r.stream_id === state.selectedSaved);
  const id = keep ? state.selectedSaved : (state.saved[0] && state.saved[0].stream_id) || "";
  await openSaved(id);
});
els.dismiss.addEventListener("click", () => {
  if (state.mode === "saved") dropSelected();
  else dismissSelected();
});
els.clearEnded.addEventListener("click", async () => {
  closeCleanMenu();
  for (const st of visibleStreams()) {
    if (st.status === "running") continue;
    await fetch(`/api/v1/streams/${st.id}`, { method: "DELETE" });
  }
});

function closeCleanMenu() {
  els.cleanMenu.classList.add("hidden");
  els.cleanMore.setAttribute("aria-expanded", "false");
}

function toggleCleanMenu() {
  const willOpen = els.cleanMenu.classList.contains("hidden");
  els.cleanMenu.classList.toggle("hidden", !willOpen);
  els.cleanMore.setAttribute("aria-expanded", willOpen ? "true" : "false");
}

async function cleanOlder(spec) {
  const ms = parseAge(spec);
  if (ms == null) {
    els.cleanOlder.setCustomValidity("use 1d, 12h, 30m, or 1w");
    els.cleanOlder.reportValidity();
    return;
  }
  els.cleanOlder.setCustomValidity("");
  const cutoff = Date.now() - ms;
  const victims = ordered().filter((st) => {
    const t = new Date(st.updated_at || st.created_at).getTime();
    return !Number.isNaN(t) && t < cutoff;
  });
  closeCleanMenu();
  if (victims.length === 0) {
    const prev = els.cleanMore.textContent;
    els.cleanMore.textContent = "0";
    setTimeout(() => { els.cleanMore.textContent = prev; }, 800);
    return;
  }
  const running = victims.filter((st) => st.status === "running").length;
  let msg = `Remove ${victims.length} stream${victims.length === 1 ? "" : "s"} idle longer than ${spec}?`;
  if (running === 1) msg += "\n1 of them still says running.";
  else if (running) msg += `\n${running} of them still say running.`;
  if (!window.confirm(msg)) return;
  const res = await fetch("/api/v1/clean", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ older_than: spec }),
  });
  if (!res.ok) {
    const data = await res.json().catch(() => ({}));
    pinStatus(data.error || "clean failed");
  }
}

els.cleanMore.addEventListener("click", (e) => {
  e.stopPropagation();
  toggleCleanMenu();
});
els.cleanMenu.addEventListener("click", (e) => {
  const btn = e.target.closest("button[data-older]");
  if (!btn) return;
  cleanOlder(btn.dataset.older);
});
els.cleanForm.addEventListener("submit", (e) => {
  e.preventDefault();
  cleanOlder(els.cleanOlder.value);
});
document.addEventListener("click", (e) => {
  if (!els.cleanWrap.contains(e.target)) closeCleanMenu();
});
els.view.addEventListener("scroll", () => {
  if (!suspendFollow && fromBottom(els.view) > 40) state.follow = false;
  els.follow.classList.toggle("on", state.follow);
  syncToBottom();
});
els.view.addEventListener("load", (e) => {
  if (e.target && e.target.tagName === "IMG") syncToBottom();
}, true);
if (window.ResizeObserver) new ResizeObserver(() => syncToBottom()).observe(els.view);
window.addEventListener("resize", () => {
  syncToBottom();
  restoreRail();
});

const RAIL_KEY = "stage-rail";
const RAIL_DEFAULT = 320;
const RAIL_MIN = 180;
const PANE_MIN = 280;

function railMax() {
  const total = els.shell ? els.shell.clientWidth : 0;
  if (total < RAIL_MIN + PANE_MIN) return Math.max(120, total - 160);
  return total - PANE_MIN;
}

function clampRail(px) {
  const max = railMax();
  return Math.round(Math.min(max, Math.max(Math.min(RAIL_MIN, max), px)));
}

function applyRail(px, save) {
  if (!els.shell || els.shell.clientWidth < 160) return;
  const width = clampRail(px);
  document.documentElement.style.setProperty("--rail", width + "px");
  if (els.split) {
    els.split.setAttribute("aria-valuenow", String(width));
    els.split.setAttribute("aria-valuemax", String(Math.round(railMax())));
  }
  if (!save) return;
  try { localStorage.setItem(RAIL_KEY, String(width)); } catch { /* private mode */ }
}

function savedRail() {
  try {
    const n = Number(localStorage.getItem(RAIL_KEY));
    if (Number.isFinite(n) && n > 0) return n;
  } catch { /* private mode */ }
  return RAIL_DEFAULT;
}

function restoreRail() {
  applyRail(savedRail(), false);
}

function railWidth() {
  const rail = document.querySelector(".rail");
  return rail ? rail.getBoundingClientRect().width : RAIL_DEFAULT;
}

if (els.split) {
  let drag = null;
  const endDrag = () => {
    drag = null;
    document.body.classList.remove("resizing");
    els.split.classList.remove("dragging");
  };
  els.split.addEventListener("pointerdown", (e) => {
    if (e.button !== 0) return;
    e.preventDefault();
    drag = { pointer: e.pointerId, x: e.clientX, width: railWidth() };
    els.split.setPointerCapture(e.pointerId);
    document.body.classList.add("resizing");
    els.split.classList.add("dragging");
  });
  els.split.addEventListener("pointermove", (e) => {
    if (!drag || e.pointerId !== drag.pointer) return;
    applyRail(drag.width + (e.clientX - drag.x), false);
  });
  els.split.addEventListener("pointerup", (e) => {
    if (!drag || e.pointerId !== drag.pointer) return;
    applyRail(drag.width + (e.clientX - drag.x), true);
    endDrag();
  });
  els.split.addEventListener("pointercancel", endDrag);
  els.split.addEventListener("dblclick", () => applyRail(RAIL_DEFAULT, true));
  els.split.addEventListener("keydown", (e) => {
    const widerPane = e.key === "ArrowLeft" || e.key === "ArrowUp";
    const narrowerPane = e.key === "ArrowRight" || e.key === "ArrowDown";
    if (!widerPane && !narrowerPane) return;
    e.preventDefault();
    const step = e.shiftKey ? 64 : 24;
    applyRail(railWidth() + (narrowerPane ? step : -step), true);
  });
  restoreRail();
}

document.addEventListener("keydown", (e) => {
  if (e.key === "Escape") closeCleanMenu();
  if (e.key === "?" && !inField(e)) { e.preventDefault(); els.help.showModal(); }
  if (e.key === "/" && !inField(e) && !els.searchWrap.classList.contains("hidden")) {
    e.preventDefault();
    els.search.focus();
  }
  if (e.key === "a" && !inField(e)) {
    e.preventDefault();
    saveSelected();
  }
  if (e.key === "s" && !inField(e)) {
    e.preventDefault();
    shareSelected();
  }
  if (e.key === "f" && !inField(e)) {
    if (state.follow) {
      state.follow = false;
      els.follow.classList.toggle("on", false);
      syncToBottom();
    } else scrollToBottom();
  }
  if (e.key === "x" && !inField(e)) {
    e.preventDefault();
    if (state.mode === "saved") dropSelected();
    else dismissSelected();
  }
  if ((e.key === "j" || e.key === "k") && !inField(e)) {
    if (state.mode === "saved") {
      const ids = state.saved.map((r) => r.stream_id);
      const idx = ids.indexOf(state.selectedSaved);
      const next = e.key === "j" ? idx + 1 : idx - 1;
      if (ids[next]) openSaved(ids[next]);
      return;
    }
    const ids = visibleStreams().map((s) => s.id);
    const idx = ids.indexOf(state.selected);
    const next = e.key === "j" ? idx + 1 : idx - 1;
    if (ids[next]) select(ids[next]);
  }
});

function inField(e) {
  const t = e.target;
  return t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.isContentEditable);
}

if (shareToken) document.body.classList.add("shared");

async function boot() {
  if (shareToken) {
    connect();
    return;
  }
  let res;
  try {
    res = await fetch("/api/v1/streams");
  } catch {
    connect();
    return;
  }
  if (res.status === 401 && els.login) {
    els.login.classList.remove("hidden");
    if (els.shell) els.shell.classList.add("hidden");
    return;
  }
  await loadFiles();
  const h = parseHash();
  if (h.saved) {
    state.mode = "saved";
    state.selectedSaved = h.saved;
  }
  connect();
  if (state.mode === "saved") await openSaved(state.selectedSaved);
}

if (els.login) {
  els.login.addEventListener("submit", async (e) => {
    e.preventDefault();
    const token = els.loginToken ? els.loginToken.value : "";
    const res = await fetch("/api/v1/login", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ token }),
    });
    if (!res.ok) {
      if (els.loginError) els.loginError.textContent = "That token was refused.";
      return;
    }
    els.login.classList.add("hidden");
    if (els.shell) els.shell.classList.remove("hidden");
    connect();
  });
}

boot();
setInterval(() => {
  renderRail();
  if (state.mode === "saved") return;
  const cur = state.streams.get(state.selected);
  if (!cur || els.pane.classList.contains("hidden")) return;
  const isLog = cur.kind === "log" || cur.kind === "diff" || cur.kind === "text";
  if (!isLog) {
    writeStatus(statusLine(cur));
    return;
  }
  const when = whenLine(cur);
  const base = els.status.textContent.split(" · opened ")[0];
  writeStatus(when ? `${base} · ${when}` : base);
}, 30000);
