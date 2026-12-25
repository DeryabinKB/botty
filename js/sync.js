'use strict';
// Sync of chats and memory between devices (0.9.2, Claude) through the home relay (/api/sync → /zh/state).
// The local history stays the source of truth for the window; a shared snapshot is merged in:
//   chats  — by id, the newer `updated` wins, deletions are tombstones;
//   notes  — by text with add/delete times;  profile (adaptive character) — the newer one wins.
// Settings, permissions, model choice and the action log stay per device.
let syncTag = '', syncTimer = 0, syncRunning = false, syncDirty = true, syncApplying = false, syncPromise = null;
const syncUid = () => Date.now().toString(36) + Math.random().toString(36).slice(2, 8);

function syncMeta() {
  state.sync = state.sync || {};
  const S = state.sync;
  for (const k of ['chatsDel', 'notesAt', 'notesDel']) S[k] = S[k] || {};
  S.known = S.known || [];
  return S;
}
// Give chats ids, bump `updated` on change, record deletions. Called before every local save.
function syncStamp() {
  const S = syncMeta(), now = Date.now();
  for (const c of state.chats) {
    if (!c.id) c.id = syncUid();
    const sig = c.turns.length + ':' + c.title + ':' + (c.turns.at(-1)?.content.length || 0);
    if (c.sig !== sig) { c.sig = sig; c.updated = now; }
  }
  const ids = new Set(state.chats.map(c => c.id));
  for (const id of S.known) if (!ids.has(id)) S.chatsDel[id] = now;
  S.known = [...ids];
  for (const n of state.notes) if (!S.notesAt[n] || (S.notesDel[n] || 0) >= S.notesAt[n]) S.notesAt[n] = now;
  for (const n of Object.keys(S.notesAt)) if (!state.notes.includes(n) && !(S.notesDel[n] >= S.notesAt[n])) S.notesDel[n] = now;
  const ps = JSON.stringify(state.profile || {});
  if (S.profileSig !== ps) { S.profileSig = ps; S.profileAt = now; }
}
function syncSnapshot() {
  const S = syncMeta();
  return {v: 1, chats: state.chats.map(({id, title, turns, updated}) => ({id, title, turns, updated})),
    chatsDel: S.chatsDel, notesAt: S.notesAt, notesDel: S.notesDel, autoNotes: state.autoNotes,
    profile: state.profile || {}, profileAt: S.profileAt || 0, repairs: state.repairs || {}};
}
// Merge a remote snapshot into the local state. Returns true if anything local changed.
let syncTouched = new Set();   // ids of local chats whose content was replaced by the last merge
function syncMerge(r) {
  syncTouched = new Set();
  if (!r || r.v !== 1) return false;
  const S = syncMeta(), before = JSON.stringify(syncSnapshot());
  for (const [id, t] of Object.entries(r.chatsDel || {})) S.chatsDel[id] = Math.max(S.chatsDel[id] || 0, t);
  for (const [n, t] of Object.entries(r.notesAt || {})) S.notesAt[n] = Math.max(S.notesAt[n] || 0, t);
  for (const [n, t] of Object.entries(r.notesDel || {})) S.notesDel[n] = Math.max(S.notesDel[n] || 0, t);
  const byId = new Map(state.chats.map(c => [c.id, c]));
  for (const rc of r.chats || []) {
    const lc = byId.get(rc.id);
    if (!lc) { const c = {...rc}; delete c.engine; c.sig = c.turns.length + ':' + c.title + ':' + (c.turns.at(-1)?.content.length || 0); state.chats.push(c); byId.set(c.id, c); }
    else if ((rc.updated || 0) > (lc.updated || 0) && !(busy && lc === current)) {
      lc.title = rc.title; lc.turns = rc.turns; lc.updated = rc.updated;      // keep the object: `current` may point at it
      delete lc.summary;  // A different conversation prefix may have the same number of turns.
      syncTouched.add(lc.id);
      lc.sig = lc.turns.length + ':' + lc.title + ':' + (lc.turns.at(-1)?.content.length || 0);
    }
  }
  state.chats = state.chats.filter(c => !(S.chatsDel[c.id] >= (c.updated || 0)) || (busy && c === current));
  state.chats.sort((a, b) => (b.updated || 0) - (a.updated || 0));
  S.known = state.chats.map(c => c.id);
  state.notes = Object.keys(S.notesAt).filter(n => !(S.notesDel[n] >= S.notesAt[n]));
  state.autoNotes = [...new Set([...(state.autoNotes || []), ...(r.autoNotes || [])])].filter(n => state.notes.includes(n));
  // repair journals: union of entries by id
  for (const [dev, list] of Object.entries(r.repairs || {})) {
    const mine = (state.repairs = state.repairs || {})[dev] = state.repairs[dev] || [];
    const ids = new Set(mine.map(e => e.id));
    for (const e of list) if (!ids.has(e.id)) mine.push(e);
    mine.sort((a, b) => a.t - b.t);
  }
  if ((r.profileAt || 0) > (S.profileAt || 0)) { state.profile = r.profile || {}; S.profileAt = r.profileAt; S.profileSig = JSON.stringify(state.profile); }
  return JSON.stringify(syncSnapshot()) !== before;
}
function syncNow() {
  // a run in progress may have started before the latest change: wait for it, then run once more
  if (syncRunning) return syncPromise.then(() => syncRunning ? syncPromise : syncOnce());
  return syncOnce();
}
function syncOnce() {
  if (!state || !homeOn || saving) return Promise.resolve();
  syncRunning = true;
  return syncPromise = syncRun();
}
async function syncRun() {
  try {
    const got = await (await request('sync' + (syncTag && !syncDirty ? '?etag=' + encodeURIComponent(syncTag) : ''))).json();
    if (got.unchanged && !syncDirty) return;
    let remote = got.data || {};
    let tag = got.etag;
    syncStamp();
    const changed = syncMerge(remote);
    if (changed) {
      syncApplying = true;
      try { await save(); } finally { syncApplying = false; }
      sidebar();
      // Re-draw the open chat only if the merge changed it or deleted it, and never lose what is being typed.
      if (current && !busy && !reading && (syncTouched.has(current.id) || !state.chats.includes(current))) {
        const typed = input.value, keep = current; current = undefined;
        select(state.chats.includes(keep) ? keep : state.chats[0] || null);
        if (typed && !input.value) { input.value = typed; resize(); }
      }
      $('count').textContent = state.notes.length;
    }
    let mine = JSON.stringify(syncSnapshot());
    if (mine !== JSON.stringify(remote)) {
      for (let attempt = 0; attempt < 2; attempt++) {
        const res = await fetch('/api/sync', {method: 'PUT', headers: {'X-Botti': '1', 'Content-Type': 'application/json'}, body: JSON.stringify({etag: tag, data: JSON.parse(mine)})});
        const j = await res.json().catch(() => ({}));
        if (res.ok) { tag = j.etag; break; }
        if (res.status !== 409) throw new Error('синхронизация: ' + (j.error || res.status));
        if (attempt === 1) throw new Error('Данные снова изменились. Повторю синхронизацию.');
        // someone else wrote meanwhile: pull, merge, try again
        const again = await (await request('sync')).json();
        if (syncMerge(again.data || {})) { syncApplying = true; try { await save(); } finally { syncApplying = false; } sidebar(); }
        tag = again.etag;
        mine = JSON.stringify(syncSnapshot());
      }
    }
    syncTag = tag;
    // A save can finish while PUT is in flight. Its changes aren't in this receipt.
    syncDirty = mine !== JSON.stringify(syncSnapshot());
    if (syncDirty) {
      clearTimeout(syncTimer);
      syncTimer = setTimeout(syncNow, 500);
      return;
    }
    $('syncState') && ($('syncState').textContent = 'Синхронизировано ' + new Date().toLocaleTimeString('ru-RU', {hour: '2-digit', minute: '2-digit'}));
  } catch (e) {
    $('syncState') && ($('syncState').textContent = 'Синхронизация не удалась: ' + e.message);
  } finally { syncRunning = false; }
}
// Every local save stamps the history and schedules a sync a few seconds later.
const plainSave = save;
save = async function () {
  if (state) syncStamp();
  const ok = await plainSave();
  if (ok && !syncApplying) { syncDirty = true; clearTimeout(syncTimer); syncTimer = setTimeout(syncNow, 4000); }
  return ok;
};
setInterval(() => { if (!busy) syncNow(); }, 60000);
window.addEventListener('focus', () => setTimeout(syncNow, 500));
(function first() { if (!state || !homeOn) return setTimeout(first, 2000); syncNow(); })();
