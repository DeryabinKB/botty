'use strict';
// «Повседневное» (0.9.2): weather, clipboard, semantic search in the workspace, repair journal, morning summary.
// City: the tool argument, else «Настройки → Повседневное» (prefs.city). No built-in default city.
const weatherCity = c => String(c || state?.prefs?.city || '').trim();
const weatherText = async city => (await request('weather?city=' + encodeURIComponent(city))).text();
defineTool({
  name: 'weather', title: 'Погода', icon: '🌤',
  description: 'Погода сейчас и на 3 дня (Open-Meteo). Без city — город пользователя из настроек.',
  params: {city: {type: 'string', description: 'город, если спрашивают не про свой'}},
  async run({city} = {}) {
    const c = weatherCity(city);
    if (!c) return {result: 'Город для погоды не задан. Спроси пользователя, какой город, и вызови weather с city. Свой город можно указать в Настройках → Повседневное.', silent: true};
    const t = await weatherText(c);
    return {result: t, note: '🌤 ' + t.split('\n')[0], silent: true};
  },
});
defineTool({
  name: 'read_clipboard', title: 'Буфер обмена', icon: '📋', defaultPerm: 'ask',
  description: 'Читает текст из буфера обмена Windows (то, что пользователь скопировал).',
  async run() {
    const t = await (await request('clipboard')).text();
    return {result: t, note: '📋 Прочитала буфер обмена (' + t.length + ' зн.)'};
  },
});
defineTool({
  name: 'search_documents', title: 'Поиск по смыслу', icon: '📚', available: () => !!wsRoot, unavailableHint: wsHint,
  description: 'Ищет по СМЫСЛУ в документах рабочей папки (txt, md, docx, xlsx, код…) — не по имени, а по содержанию. Возвращает фрагменты и пути.',
  params: {query: {type: 'string', description: 'что найти, своими словами'}}, required: ['query'],
  async run({query}) {
    const hits = await (await request('docs', {method: 'POST', body: JSON.stringify({op: 'search', query})})).json();
    return {result: hits.map((h, i) => '[' + (i + 1) + '] ' + h.path + ' (' + h.score.toFixed(2) + ')\n' + h.text.slice(0, 1500)).join('\n\n'),
      note: '📚 Искала по смыслу: ' + query + ' → ' + [...new Set(hits.map(h => h.path))].slice(0, 3).join(', '), silent: true};
  },
});
// Repair journal: one log per device («DualShock 4», «AD5X»…), entries are synced between computers.
const repairs = () => (state.repairs = state.repairs || {});
const devKey = d => String(d).trim().replace(/\s+/g, ' ');
defineTool({
  name: 'repair_log', title: 'Журнал ремонта', icon: '🔧',
  description: 'Журнал ремонта устройства: записать шаг/замер (entry) или, без entry, показать записи. Помогает помнить, на каком шаге ремонт.',
  params: {device: {type: 'string', description: 'устройство, например «DualShock 4»'}, entry: {type: 'string', description: 'что сделано или намерено (пусто — показать журнал)'}},
  required: ['device'],
  async run({device, entry}) {
    const key = Object.keys(repairs()).find(k => k.toLowerCase() === devKey(device).toLowerCase()) || devKey(device);
    const log = repairs()[key] = repairs()[key] || [];
    if (!entry) return {result: log.length ? log.map(e => new Date(e.t).toLocaleString('ru-RU', {day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit'}) + ' — ' + e.text).join('\n') : 'Записей по «' + key + '» нет.', silent: true};
    const item = {id: Date.now().toString(36) + Math.random().toString(36).slice(2, 6), t: Date.now(), text: String(entry).slice(0, 2000)};
    log.push(item);
    return {result: 'Записано в журнал «' + key + '».', note: '🔧 ' + key + ': ' + item.text.slice(0, 120), undo: {device: key, id: item.id}};
  },
  async undo(u) { const l = repairs()[u.device]; if (l) repairs()[u.device] = l.filter(e => e.id !== u.id); },
});

// ---- clipboard hotkey: Ctrl+Alt+C → text into the chat + quick actions ----
const CLIP_ACTIONS = {'Переведи': 'Переведи на русский (если уже русский — на английский):', 'Сократи': 'Сократи до главного:', 'Исправь ошибки': 'Исправь ошибки и опечатки, верни исправленный текст:',
  'Объясни': 'Объясни простыми словами, что здесь написано:', 'Ответь': 'Помоги ответить на это сообщение:'};
async function onClipboard() {
  if (!state || busy) return;
  let text;
  try { text = await (await request('clipboard')).text(); } catch (e) { $('error').textContent = e.message; return; }
  if (!text.trim()) { $('error').textContent = 'В буфере обмена нет текста.'; return; }
  const box = $('clipActions');
  box.replaceChildren(element('span', '📋 ' + (text.length > 60 ? text.slice(0, 60) + '…' : text)));
  for (const [label, prefix] of Object.entries(CLIP_ACTIONS)) {
    const b = element('button', label);
    b.onclick = async () => { box.replaceChildren(); input.value = prefix + '\n\n' + text; resize(); await send(); };
    box.append(b);
  }
  const x = element('button', '✕'); x.onclick = () => box.replaceChildren(); box.append(x);
  input.focus();
}
window.onClipboard = onClipboard;

// ---- morning summary ----
async function morningSummary(force) {
  if (!state || (!force && !state.prefs.morning)) return;
  const today = new Date().toDateString();
  const [h, m] = (state.prefs.morningAt || '09:00').split(':').map(Number);
  const now = new Date();
  if (!force && (state.lastMorning === today || now.getHours() * 60 + now.getMinutes() < h * 60 + m || busy || saving)) return;
  state.lastMorning = today;
  const parts = ['☀ Доброе утро! ' + now.toLocaleDateString('ru-RU', {weekday: 'long', day: 'numeric', month: 'long'}) + '.'];
  if (weatherCity()) try { parts.push('🌤 ' + await weatherText(weatherCity())); } catch {}
  try {
    const end = new Date(); end.setHours(23, 59, 59, 999);
    const rem = (await (await request('reminders')).json()).filter(r => !r.fired && r.at <= end.getTime()).sort((a, b) => a.at - b.at);
    parts.push(rem.length ? '⏰ Сегодня:\n' + rem.map(r => '- ' + new Date(r.at).toLocaleTimeString('ru-RU', {hour: '2-digit', minute: '2-digit'}) + ' ' + r.text).join('\n') : '⏰ Напоминаний на сегодня нет.');
  } catch {}
  if (homeOn) try { const d = await home('devices'); parts.push('🏠 ' + ['pc', 'laptop', 'hub'].map(k => DEV[k] + (d[k]?.online ? ' ✓' : ' ✗')).join(', ') + (d.hub?.info?.printer?.state ? ', принтер: ' + d.hub.info.printer.state : '')); } catch {}
  const open = Object.entries(state.repairs || {}).filter(([, l]) => l.length && Date.now() - l.at(-1).t < 14 * 864e5);
  if (open.length) parts.push('🔧 Ремонт в процессе:\n' + open.map(([d, l]) => '- ' + d + ': ' + l.at(-1).text.slice(0, 100)).join('\n'));
  const text = parts.join('\n\n');
  let chat = state.chats.find(c => c.title === 'Утренние сводки');
  if (!chat) { chat = {title: 'Утренние сводки', turns: []}; state.chats.unshift(chat); }
  chat.turns.push({role: 'assistant', content: text, local: true, info: 'Утренняя сводка'});
  if (chat.turns.length > 60) chat.turns.splice(0, chat.turns.length - 60);
  await save(); sidebar();
  if (current === chat) select(chat);
  if (state.prefs.morningSpeak) speak(text);
  notifyLocal('☀ Утренняя сводка готова');
}
function notifyLocal(t) { $('voiceInfo').textContent = t; setTimeout(() => { if ($('voiceInfo').textContent === t) $('voiceInfo').textContent = ''; }, 8000); }
setInterval(() => morningSummary(false), 5 * 60 * 1000);
window.addEventListener('focus', () => setTimeout(() => morningSummary(false), 1500));

// ---- settings glue ----
async function drawDocs() {
  try {
    const st = await (await request('docs', {method: 'POST', body: JSON.stringify({op: 'status'})})).json();
    const embedModels = modelNames.filter(n => !isCloudModel(n) && /embed/i.test(n));
    const sel = $('embedModel');
    sel.replaceChildren(...(embedModels.length ? embedModels : ['']).map(n => new Option(n || '— нет модели для поиска —', n)));
    if (st.model && embedModels.includes(st.model)) sel.value = st.model;
    $('docsState').textContent = (st.status || (st.chunks ? 'В индексе ' + st.chunks + ' фрагментов.' : 'Ещё не индексировано.')) +
      (embedModels.length ? '' : ' Нужна модель для поиска: в терминале «ollama pull embeddinggemma» (~600 МБ), потом ↻.');
    $('docsIndex').disabled = !embedModels.length || st.busy;
    if (st.busy && $('prefs').open) setTimeout(drawDocs, 2000);
  } catch (e) { $('docsState').textContent = e.message; }
}
function bindDaily() {
  $('docsIndex').onclick = async () => { await request('docs', {method: 'POST', body: JSON.stringify({op: 'reindex', model: $('embedModel').value})}); drawDocs(); };
  $('morningNow').onclick = () => { $('prefs').close(); morningSummary(true); };
}
bindDaily();
