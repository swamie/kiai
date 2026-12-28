"use strict";

const ROW = 76; // pixels, must match --row in style.css
const OVERSCAN = 6;
const $ = (id) => document.getElementById(id);
const num = (n) => Number(n || 0).toLocaleString("en-US");
const count = (n, one, many) => `${num(n)} ${n === 1 ? one : many}`;
const maps = (n) => count(n, "map", "maps");

const app = {
  server: null, // State from the API
  job: null, // newest JobSnapshot
  jobHidden: true, // the bar at the bottom was closed, or never needed
  active: new Map(), // ActiveDownload by set id
  failed: new Map(), // reason by set id
  done: new Set(), // set ids downloaded while this page is open
  queued: new Set(), // set ids asked for and not started yet
  asked: new Map(), // collection id by set id, for every set in the current job
  coll: null, // open collection, its sets shortened by slimSet
  collId: 0,
  shown: [], // coll.sets after the filter
  rows: new Map(), // row element by index in shown
  playing: 0, // set id of the preview
  browse: { kind: "popular", query: "", next: "", loaded: false, token: 0 },
  homeScroll: 0,
};

// API

async function api(path, body) {
  const opts = body === undefined ? {} : {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  };
  let res;
  try {
    res = await fetch("/api/" + path, opts);
  } catch {
    throw new Error("Kiai is not running. Start it again.");
  }
  const data = await res.json().catch(() => null);
  if (!res.ok) throw new Error(data?.error || "Kiai could not do that. Try again.");
  return data;
}

let toastTimer;
function toast(text) {
  $("toast").textContent = text;
  // The newest popover is drawn on top, so hide and show it to put it above the settings dialog.
  $("toast").hidePopover?.();
  $("toast").showPopover?.();
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => $("toast").hidePopover?.(), 5000);
}

// Runs an action from a click, shows its error, and blocks double clicks.
async function run(button, action) {
  if (button) button.disabled = true;
  try {
    await action();
  } catch (err) {
    toast(err.message);
  } finally {
    if (button) button.disabled = false;
    if (app.coll) renderHeader();
  }
}

// Live events

let events, offlineTimer;
function connect() {
  events = new EventSource("/api/events");
  events.onopen = () => {
    clearTimeout(offlineTimer);
    offlineTimer = 0;
    if (!$("offline").hidden) {
      $("offline").hidden = true;
      loadState().catch((err) => toast(err.message));
    }
  };
  events.onerror = () => {
    offlineTimer ||= setTimeout(() => showOffline("Kiai is not running. Start it again."), 4000);
    if (events.readyState === EventSource.CLOSED) setTimeout(connect, 2000);
  };
  events.addEventListener("job", (e) => onJob(JSON.parse(e.data)));
  events.addEventListener("open", (e) => {
    // The browser fires its own "open" on connect, and that one has no data.
    if (e.data) openCollection(JSON.parse(e.data).id);
  });
}

function showOffline(text) {
  $("offline").textContent = text;
  $("offline").hidden = false;
}

// Routing

function openCollection(id) {
  if (!id) return;
  if ($("settings").open) $("settings").close();
  const hash = "#/c/" + id;
  if (location.hash === hash) loadCollection(id);
  else location.hash = hash;
}

function route() {
  $("toast").hidePopover?.();
  const id = Number(location.hash.match(/^#\/c\/(\d+)/)?.[1] || 0);
  if (!$("home").hidden && id) app.homeScroll = scrollY;
  stopPreview();
  $("home").hidden = id > 0;
  $("collection").hidden = !id;
  if (id) {
    loadCollection(id);
    return;
  }
  app.collId = 0;
  app.coll = null;
  app.shown = [];
  clearRows();
  document.title = "Kiai";
  if (!app.browse.loaded) loadBrowse(app.browse.kind);
  scrollTo(0, app.homeScroll);
}

// Home

function onPaste(e) {
  e.preventDefault();
  const text = $("paste-box").value.trim();
  if (!text) return;
  const id = text.match(/collections\/(\d+)/i)?.[1] || text.match(/^#?(\d+)$/)?.[1];
  if (id) openCollection(Number(id));
  else if (/^\w+:\/\/|osucollector\.com/i.test(text)) toast("That is not a collection link. It should look like osucollector.com/collections/123.");
  else loadBrowse("search", text);
}

async function loadBrowse(kind, query = "", cursor = "") {
  const b = app.browse;
  const token = ++b.token;
  if (!cursor) {
    Object.assign(b, { kind, query, next: "", loaded: true });
    $("cards").replaceChildren();
  }
  for (const tab of $("tabs").children) tab.setAttribute("aria-pressed", tab.dataset.kind === kind);
  $("more").hidden = true;
  if (kind === "search" && !query) {
    $("browse-note").textContent = "Type a name in the box above, then press Go.";
    $("paste-box").focus();
    return;
  }
  $("browse-note").textContent = "Loading collections...";
  try {
    const page = await api("browse?" + new URLSearchParams({ kind, q: query, cursor }));
    if (token !== b.token) return;
    const cards = page.collections || [];
    $("cards").append(...cards.map(makeCard));
    b.next = page.next || "";
    $("more").hidden = !b.next;
    $("browse-note").textContent = $("cards").childElementCount ? "" : query ? `No collections found for "${query}".` : "osucollector.com sent no collections. Try again later.";
  } catch (err) {
    if (token !== b.token) return;
    b.loaded = $("cards").childElementCount > 0;
    b.next = cursor;
    $("more").hidden = !cursor;
    $("browse-note").textContent = err.message;
  }
}

function el(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function makeCard(c) {
  const card = el("a", "card");
  card.href = "#/c/" + c.id;
  card.title = c.name;
  // The site counts every difficulty, not every set.
  const circle = el("span", "circle", c.beatmapCount > 9999 ? Math.round(c.beatmapCount / 1000) + "k" : String(c.beatmapCount));
  circle.append(el("small", "", c.beatmapCount === 1 ? "diff" : "diffs"));
  const text = el("div");
  text.append(
    el("b", "", c.name || "Collection " + c.id),
    el("span", "", c.uploader ? "by " + c.uploader : ""),
    el("span", "", count(c.favourites, "favourite", "favourites")),
  );
  card.append(circle, text);
  return card;
}

// Collection

// Keeps only what a row draws, so big collections use less memory.
function slimSet(s) {
  const stars = (s.diffs || []).map((d) => d.stars).filter((n) => n > 0);
  return {
    id: s.id,
    title: s.title || "Mapset " + s.id,
    artist: s.artist || "",
    creator: s.creator || "",
    have: !!s.have,
    diffs: (s.diffs || []).length,
    lo: stars.length ? Math.min(...stars) : 0,
    hi: stars.length ? Math.max(...stars) : 0,
  };
}

let collToken = 0;
async function loadCollection(id) {
  const token = ++collToken;
  const refresh = app.coll?.id === id;
  app.collId = id;
  $("coll-retry").hidden = true;
  if (!refresh) {
    app.coll = null;
    $("coll-body").hidden = true;
    $("coll-note").textContent = "Loading maps...";
    $("filter").value = "";
    scrollTo(0, 0);
    setTimeout(() => {
      if (token === collToken && app.collId === id && !app.coll && $("coll-retry").hidden) $("coll-note").textContent = "Loading maps... Big collections can take half a minute.";
    }, 3000);
  }
  try {
    const c = await api("collection?id=" + id);
    if (token !== collToken || app.collId !== id) return;
    app.coll = { id: c.id, name: c.name, uploader: c.uploader, beatmaps: c.beatmapCount, sets: (c.sets || []).map(slimSet) };
    $("coll-note").textContent = "";
    $("coll-body").hidden = false;
    document.title = "Kiai: " + (c.name || "Collection " + c.id);
    showBanner(c.sets?.[0]?.id);
    guessQueue();
    renderHeader();
    applyFilter();
  } catch (err) {
    if (token !== collToken || app.collId !== id) return;
    if (refresh) return toast(err.message);
    $("coll-note").textContent = err.message;
    $("coll-retry").hidden = false;
  }
}

function showBanner(setId) {
  const img = $("banner");
  const src = setId ? `https://assets.ppy.sh/beatmaps/${setId}/covers/cover.jpg` : "";
  if (img.getAttribute("src") === src) return;
  img.classList.remove("ok");
  if (src) img.src = src;
  else img.removeAttribute("src");
}

const have = (s) => s.have || app.done.has(s.id);

// The job does not say which sets still wait, so the page writes down what it
// asked for. A reload reads that back, and so does "Try failed again".
const ASKED = "kiai-asked";

function saveAsked() {
  try { localStorage.setItem(ASKED, JSON.stringify([...app.asked])); } catch {} // without storage, a reload only loses the Waiting labels
}

function loadAsked() {
  try { app.asked = new Map(JSON.parse(localStorage.getItem(ASKED)) || []); } catch { app.asked = new Map(); }
}

// Covers a job this browser did not start: mark every missing set as queued if
// the job has at least that many left.
function guessQueue() {
  const j = app.job;
  if (!j?.running || !app.coll || j.collectionId !== app.coll.id || app.queued.size) return;
  const waiting = app.coll.sets.filter((s) => !have(s) && !app.failed.has(s.id));
  if (j.total - finished(j) >= waiting.length) for (const s of waiting) app.queued.add(s.id);
}

const missingSets = () => app.coll.sets.filter((s) => !have(s));
const isBusy = (s) => app.queued.has(s.id) || app.active.has(s.id) || (app.job?.running && app.failed.has(s.id));

function renderHeader() {
  const c = app.coll;
  const missing = missingSets();
  const free = missing.filter((s) => !isBusy(s)).length;
  const owned = c.sets.length - missing.length;
  $("coll-name").textContent = c.name || "Collection " + c.id;
  $("coll-by").textContent = c.uploader ? "by " + c.uploader : "";
  $("coll-counts").textContent = `${maps(c.sets.length)}, ${num(owned)} downloaded already`;
  $("coll-link").href = "https://osucollector.com/collections/" + c.id;
  $("colldb").hidden = !app.server?.collDbPath;
  const button = $("download");
  button.disabled = !free;
  if (!c.sets.length) button.textContent = "This collection is empty";
  else if (!missing.length) button.textContent = "You have every map";
  else if (!free) button.textContent = `Downloading ${maps(missing.length)}`;
  else button.textContent = `Download ${num(free)} missing ${free === 1 ? "map" : "maps"}`;
}

async function startDownload(id, setIds) {
  const wanted = setIds.length || !app.coll ? setIds : missingSets().map((s) => s.id);
  const snapshot = await api("download", { id, setIds });
  if (!app.job?.running) app.asked.clear();
  for (const setId of wanted) {
    app.queued.add(setId);
    app.asked.set(setId, id);
  }
  saveAsked();
  app.jobHidden = false;
  onJob(snapshot);
}

function downloadMissing() {
  // Sets already in the queue are left out so they are not asked for twice.
  const free = missingSets().filter((s) => !isBusy(s)).map((s) => s.id);
  return startDownload(app.coll.id, free.length === missingSets().length ? [] : free);
}

// A job can hold sets from several collections, and the API takes one at a time.
async function retryFailed() {
  const byCollection = new Map();
  for (const { setId } of app.job.failed) {
    const id = app.asked.get(setId) || app.job.collectionId;
    byCollection.set(id, [...(byCollection.get(id) || []), setId]);
  }
  for (const [id, setIds] of byCollection) await startDownload(id, setIds);
}

async function addToOsu() {
  const { added } = await api("colldb", { id: app.coll.id });
  toast(added ? `Added ${count(added, "difficulty", "difficulties")} to your osu! collections.` : "osu! already has this collection.");
}

function applyFilter() {
  if (!app.coll) return;
  const words = $("filter").value.toLowerCase().split(/\s+/).filter(Boolean);
  const { sets } = app.coll;
  app.shown = words.length ? sets.filter((s) => {
    const hay = `${s.title} ${s.artist} ${s.creator} ${s.id}`.toLowerCase();
    return words.every((w) => hay.includes(w));
  }) : sets;
  $("filter-count").textContent = !words.length ? "" : app.shown.length ? maps(app.shown.length) : "No maps match";
  $("list").style.height = app.shown.length * ROW + "px";
  clearRows();
  renderRows();
}

// Rows. Only the visible ones exist.

const spare = [];
let coverTimer, framePending = false;

function recycle(index) {
  const row = app.rows.get(index);
  app.rows.delete(index);
  row.remove();
  row.querySelector("img").removeAttribute("src");
  if (spare.length < 30) spare.push(row);
}

function clearRows() {
  for (const index of [...app.rows.keys()]) recycle(index);
}

function onScroll() {
  if (framePending || !app.coll) return;
  framePending = true;
  requestAnimationFrame(() => { framePending = false; renderRows(); });
}

function renderRows() {
  if (!app.coll) return;
  const list = $("list");
  const top = -list.getBoundingClientRect().top;
  const start = Math.max(0, Math.floor(top / ROW) - OVERSCAN);
  const end = Math.min(app.shown.length, Math.ceil((top + innerHeight) / ROW) + OVERSCAN);
  for (const index of [...app.rows.keys()]) if (index < start || index >= end) recycle(index);
  // Goes from the bottom up, because insertBefore needs the row below. This keeps the tab order right.
  let next = null;
  for (let i = end - 1; i >= start; i--) {
    let row = app.rows.get(i);
    if (!row) {
      row = spare.pop() || $("row").content.firstElementChild.cloneNode(true);
      fillRow(row, app.shown[i], i);
      list.insertBefore(row, next);
      app.rows.set(i, row);
    }
    next = row;
  }
  // Covers load 90 ms after the last scroll, so a fast scroll does not fetch hundreds.
  clearTimeout(coverTimer);
  coverTimer = setTimeout(loadCovers, 90);
}

function loadCovers() {
  for (const row of app.rows.values()) {
    const img = row.querySelector("img");
    if (!img.hasAttribute("src")) img.src = `https://assets.ppy.sh/beatmaps/${row.dataset.id}/covers/list.jpg`;
  }
}

function fillRow(row, set, index) {
  row.dataset.id = set.id;
  row.style.transform = `translateY(${index * ROW}px)`;
  row.ariaPosInSet = String(index + 1);
  row.ariaSetSize = String(app.shown.length);
  row.querySelector("img").classList.remove("ok");
  row.querySelector(".title").textContent = set.title;
  row.querySelector(".sub").textContent = [set.artist, set.creator && "mapped by " + set.creator].filter(Boolean).join(", ");
  row.querySelector(".get").ariaLabel = row.querySelector(".get").title = "Download " + set.title;
  const same = set.lo.toFixed(1) === set.hi.toFixed(1);
  paintChip(row.querySelector(".lo"), same ? 0 : set.lo);
  paintChip(row.querySelector(".hi"), set.hi);
  row.querySelector(".stars").title = count(set.diffs, "difficulty", "difficulties");
  paintStatus(row, set);
  paintPlaying(row, set);
}

function statusOf(set) {
  const a = app.active.get(set.id);
  if (a) {
    const part = a.size > 0 ? Math.min(1, a.got / a.size) : 0;
    return { kind: "active", text: a.size > 0 ? `${Math.floor(part * 100)}%` : a.got > 0 ? `${(a.got / 1e6).toFixed(1)} MB` : "Starting", part };
  }
  if (app.done.has(set.id)) return { kind: "done", text: "Downloaded" };
  if (set.have) return { kind: "have", text: "You have it" };
  if (app.failed.has(set.id)) return { kind: "failed", text: "Failed", hint: app.failed.get(set.id) };
  if (app.queued.has(set.id)) return { kind: "queued", text: "Waiting" };
  return { kind: "missing", text: "" };
}

function paintStatus(row, set) {
  const { kind, text, hint = "", part = 0 } = statusOf(set); // hint is the full reason, shown on hover
  if (row.dataset.status !== kind) row.dataset.status = kind;
  const label = row.querySelector(".status-text");
  if (label.textContent !== text) label.textContent = text;
  if (label.title !== hint) label.title = hint;
  row.querySelector(".status .bar i").style.transform = `translateX(${(part - 1) * 100}%)`;
}

function paintPlaying(row, set) {
  const on = app.playing === set.id;
  row.classList.toggle("playing", on);
  row.querySelector(".play").ariaLabel = (on ? "Stop " : "Play ") + set.title;
  row.querySelector(".playline").style.transform = `scaleX(${on ? playedPart() : 0})`;
}

function eachRow(paint) {
  for (const [index, row] of app.rows) paint(row, app.shown[index]);
}

// osu! difficulty colours, blended the way the osu! site does it (gamma 2.2).
const STAR_STOPS = [0.1, 1.25, 2, 2.5, 3.3, 4.2, 4.9, 5.8, 6.7, 7.7, 9];
const STAR_COLOURS = ["4290fb", "4fc0ff", "4fffd5", "7cff4f", "f6f05c", "ff8068", "ff4e6f", "c645b8", "6563de", "18158e", "000000"]
  .map((hex) => [0, 2, 4].map((i) => parseInt(hex.slice(i, i + 2), 16)));

function starColour(stars) {
  if (stars < 0.1) return "#aaaaaa";
  if (stars >= 9) return "#000000";
  const i = STAR_STOPS.findIndex((stop) => stars < stop);
  const t = (stars - STAR_STOPS[i - 1]) / (STAR_STOPS[i] - STAR_STOPS[i - 1]);
  const mix = STAR_COLOURS[i].map((to, c) => Math.round(((1 - t) * STAR_COLOURS[i - 1][c] ** 2.2 + t * to ** 2.2) ** (1 / 2.2)));
  return `rgb(${mix})`;
}

function paintChip(chip, stars) {
  chip.hidden = !stars;
  if (!stars) return;
  chip.textContent = stars.toFixed(1) + "\u2605";
  chip.style.background = starColour(stars);
  chip.style.color = stars < 6.5 ? "#1a1420" : "#ffd966";
}

// Preview

const audio = new Audio();
audio.volume = 0.3;
audio.preload = "none";
const playedPart = () => (audio.duration > 0 ? audio.currentTime / audio.duration : 0);

function togglePreview(id) {
  if (app.playing === id) return stopPreview();
  app.playing = id;
  audio.src = `https://b.ppy.sh/preview/${id}.mp3`;
  audio.play().catch(() => {}); // the error event below shows the message
  eachRow(paintPlaying);
}

function stopPreview() {
  if (!app.playing) return;
  app.playing = 0;
  audio.pause();
  audio.removeAttribute("src");
  audio.load();
  eachRow(paintPlaying);
}

audio.addEventListener("timeupdate", () => { if (app.playing) eachRow(paintPlaying); });
audio.addEventListener("ended", stopPreview);
audio.addEventListener("error", () => {
  if (!app.playing) return;
  stopPreview();
  toast("Could not play the preview for this map.");
});

// Download job

const finished = (j) => Math.min(j.total, j.done + j.skipped + (j.failed || []).length);

function onJob(job) {
  if (!job) { // Kiai was restarted, or has not downloaded anything yet
    if (app.job) app.jobHidden = true;
    app.job = null;
    app.asked.clear();
    saveAsked();
    for (const group of [app.queued, app.active, app.failed]) group.clear();
    renderJob();
    if (app.coll) {
      renderHeader();
      eachRow(paintStatus);
    }
    return;
  }
  // The first snapshot after a page load brings back the waiting and failed sets.
  if (!app.job) {
    if (job.running) for (const id of app.asked.keys()) app.queued.add(id);
    if (job.failed?.length) app.jobHidden = false;
  }
  app.job = job;
  if (job.running) app.jobHidden = false;
  else app.queued.clear();
  app.active = new Map((job.active || []).map((a) => [a.setId, a]));
  app.failed = new Map((job.failed || []).map((f) => [f.setId, f.reason]));
  for (const id of job.doneIds || []) app.done.add(id);
  for (const ids of [app.done, app.active, app.failed]) for (const id of ids.keys()) app.queued.delete(id);
  guessQueue();
  renderJob();
  if (app.coll) {
    renderHeader();
    eachRow(paintStatus);
  }
}

function timeLeft(j) {
  const left = j.total - finished(j);
  const seen = j.done + (j.active || []).length / 2;
  if (!(j.bytesPerSec > 0) || !seen || !j.bytes) return "";
  const seconds = (left * j.bytes) / seen / j.bytesPerSec;
  if (seconds < 60) return ", less than a minute left";
  if (seconds < 5400) return `, about ${count(Math.round(seconds / 60), "minute", "minutes")} left`;
  return `, about ${Math.round(seconds / 3600)} hours left`;
}

function jobText(j) {
  const failed = (j.failed || []).length;
  const speed = j.bytesPerSec >= 50000 ? `, ${(j.bytesPerSec / 1e6).toFixed(1)} MB/s` : "";
  if (j.running) return `${num(finished(j))} of ${maps(j.total)}${speed}${speed && timeLeft(j)}`;
  const word = finished(j) < j.total ? "Stopped." : "Done.";
  return `${word} ${maps(j.done)} downloaded` + (j.skipped ? `, ${num(j.skipped)} you already had` : "") + (failed ? `, ${num(failed)} failed` : "");
}

function renderJob() {
  const j = app.job;
  const visible = !!j && j.total > 0 && !app.jobHidden;
  $("job").hidden = !visible;
  document.body.classList.toggle("has-job", visible);
  if (!visible) return;
  const failed = j.failed || [];
  const partial = (j.active || []).reduce((sum, a) => sum + (a.size > 0 ? Math.min(1, a.got / a.size) : 0), 0);
  const part = Math.min(1, (finished(j) + partial) / j.total);
  $("job-text").textContent = jobText(j);
  $("job-bar").ariaValueNow = String(Math.round(part * 100));
  $("job-bar").firstElementChild.style.transform = `translateX(${(part - 1) * 100}%)`;
  $("job-cancel").hidden = !j.running;
  $("job-close").hidden = j.running;
  $("job-show").hidden = !failed.length;
  $("job-retry").hidden = j.running || !failed.length;
  if (!failed.length) toggleFailed(false);
  else if (!$("job-failed").hidden) renderFailed(failed);
}

function toggleFailed(open) {
  $("job-failed").hidden = !open;
  $("job-show").textContent = open ? "Hide failed" : "Show failed";
  $("job-show").ariaExpanded = String(open);
  if (open) renderFailed(app.job.failed || []);
  else $("job-failed").replaceChildren();
}

function renderFailed(failed) {
  const box = $("job-failed");
  if (box.dataset.count === String(failed.length) && box.childElementCount) return;
  box.dataset.count = failed.length;
  box.replaceChildren(...failed.slice(0, 200).map((f) => {
    const line = el("p", "", (f.title || "Mapset " + f.setId) + " ");
    line.append(el("span", "", f.reason));
    return line;
  }));
  if (failed.length > 200) box.append(el("p", "", `And ${num(failed.length - 200)} more.`));
}

// Settings

async function loadState() {
  setServer(await api("state"));
  onJob(app.server.job);
}

function dirStatus(good, text) {
  $("dir-status").textContent = text;
  $("dir-status").classList.toggle("bad", !good);
}

function setServer(state) {
  app.server = state;
  const { settings } = state;
  $("hint").hidden = state.songsDirOk;
  for (const id of ["hint-dir", "set-dir"]) if (document.activeElement !== $(id)) $(id).value = settings.songsDir;
  dirStatus(state.songsDirOk, state.songsDirOk ? "Kiai can save maps in this folder." : "Kiai cannot save maps in this folder. Check the path or use another folder.");
  $("set-parallel").value = settings.parallel;
  $("set-novideo").checked = settings.noVideo;
  $("protocol-line").hidden = !state.protocolCan;
  $("set-protocol").checked = state.protocol;
  if (app.coll) renderHeader();
}

// The API takes all settings at once, so saves run one after another. Otherwise
// each of two quick changes would send the old value of the other.
let saving = Promise.resolve();
function saveSettings(change) {
  const save = saving.then(async () => {
    try {
      app.server ||= await api("state");
      setServer(await api("settings", { ...app.server.settings, ...change }));
    } catch (err) {
      if (app.server) setServer(app.server); // put the old values back
      throw err;
    }
  });
  saving = save.catch(() => {});
  return save;
}

async function saveFolder(form) {
  const songsDir = form.elements.dir.value.trim();
  try {
    await saveSettings({ songsDir });
  } catch (err) {
    form.elements.dir.value = songsDir; // keep the typed path so it can be fixed
    dirStatus(false, err.message);
    if ($("settings").open) return; // the error already shows under the box
    throw err;
  }
  $("hint-dir").value = $("set-dir").value = app.server.settings.songsDir;
  if ($("settings").open) dirStatus(true, "Saved. Kiai can save maps in this folder.");
  else toast("Songs folder saved.");
  if (app.server.songsDirOk && app.collId) loadCollection(app.collId);
}

async function quit() {
  await api("quit", {});
  events.close();
  clearTimeout(offlineTimer);
  $("settings").close();
  stopPreview();
  showOffline("Kiai is closed. You can close this tab.");
}

// Wiring

function onListClick(e) {
  const button = e.target.closest("[data-act]");
  if (!button) return;
  const id = Number(button.closest(".row").dataset.id);
  if (button.dataset.act === "play") togglePreview(id);
  else run(button, () => startDownload(app.coll.id, [id]));
}

function onListKey(e) {
  if (e.key !== " " || !e.target.classList.contains("row")) return;
  e.preventDefault();
  if (!e.repeat) togglePreview(Number(e.target.dataset.id));
}

function onClick(id, action) {
  $(id).addEventListener("click", (e) => run(e.currentTarget, action));
}

function wire() {
  addEventListener("hashchange", route);
  addEventListener("scroll", onScroll, { passive: true });
  addEventListener("resize", onScroll);

  $("paste").addEventListener("submit", onPaste);
  $("tabs").addEventListener("click", (e) => {
    const { kind } = e.target.dataset;
    if (kind) loadBrowse(kind, kind === "search" ? app.browse.query : "");
  });
  $("more").addEventListener("click", () => loadBrowse(app.browse.kind, app.browse.query, app.browse.next));

  const list = $("list");
  list.addEventListener("click", onListClick);
  list.addEventListener("keydown", onListKey);
  list.addEventListener("load", (e) => e.target.classList.add("ok"), true);
  $("banner").addEventListener("load", (e) => e.target.classList.add("ok"));
  let filterTimer;
  $("filter").addEventListener("input", () => {
    clearTimeout(filterTimer);
    filterTimer = setTimeout(applyFilter, 120);
  });

  $("coll-retry").addEventListener("click", () => loadCollection(app.collId));
  onClick("download", downloadMissing);
  onClick("colldb", addToOsu);
  onClick("job-cancel", async () => onJob(await api("cancel", {})));
  onClick("job-retry", retryFailed);
  $("job-show").addEventListener("click", () => toggleFailed($("job-failed").hidden));
  $("job-close").addEventListener("click", () => { app.jobHidden = true; renderJob(); });

  $("open-settings").addEventListener("click", () => $("settings").showModal());
  $("close-settings").addEventListener("click", () => $("settings").close());
  $("settings").addEventListener("click", (e) => { if (e.target === $("settings")) $("settings").close(); });
  for (const form of document.querySelectorAll("[data-folder]")) {
    form.addEventListener("submit", (e) => {
      e.preventDefault();
      run(form.querySelector("button"), () => saveFolder(form));
    });
  }
  $("set-parallel").addEventListener("change", (e) => {
    const parallel = Math.min(16, Math.max(1, Math.round(Number(e.target.value)) || 1));
    run(null, () => saveSettings({ parallel }));
  });
  $("set-novideo").addEventListener("change", (e) => run(null, () => saveSettings({ noVideo: e.target.checked })));
  $("set-protocol").addEventListener("change", (e) => run(null, async () => {
    try {
      setServer(await api("protocol", { enable: e.target.checked }));
    } catch (err) {
      setServer(app.server);
      throw err;
    }
  }));
  onClick("quit", quit);
}

wire();
loadAsked();
connect();
loadState().catch((err) => toast(err.message));
route();
