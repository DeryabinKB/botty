'use strict';
// Stage 3 (GOOSE_PLAN.md): Железяка's tools for Goose. Server side: goose_bridge.go.
// gooseToolSpecs() declares the allowed local tools for one request.
// gooseDispatch() runs one {"tool":{id,name,args}} event from the stream through runTool
// (permissions, confirmations, journal, undo) and answers once on /api/goose/result.

// Keep in sync with gooseAllowed in goose_bridge.go. No MCP extensions, memory, clipboard,
// screenshots, reminders, smart home or web search.
const GOOSE_TOOLS = new Set(['calculator',
  'list_files','find_files','read_file','write_file','delete_file','move_file','sort_files','create_document','test_html',
  'browser',
  'pc_status','list_windows','manage_window','open_app',
  'win_ui_list','win_ui_act','win_audio_list','win_audio_set','win_load','win_apps']);
const GOOSE_CATALOG_LIMIT = 60000;   // bytes, the Go side refuses more than 64 KB
const gooseHandled = new Set();      // event ids already processed
const gooseAttempted = new WeakMap(); // reply -> keys of state-changing calls in this answer

const gooseUsable = name => GOOSE_TOOLS.has(name) && activeTools().some(t => t.name === name && !t.external);

function gooseToolSpecs(q='',requested='') {
  const specs = [], encoder = new TextEncoder();
  let size = 0;
  for (const t of toolsFor(q,requested)) {
    if (t.external || !GOOSE_TOOLS.has(t.name)) continue;
    const fn = toolSchema(t).function;
    let inputSchema;
    try { inputSchema = JSON.parse(JSON.stringify(fn.parameters || {type:'object', properties:{}})); } catch { continue; }
    if (!inputSchema || inputSchema.type !== 'object') continue;
    const spec = {name:t.name, description:String(fn.description || t.title || '').slice(0, 2000), inputSchema};
    const bytes = encoder.encode(JSON.stringify(spec)).length;
    if (size + bytes > GOOSE_CATALOG_LIMIT) continue;
    size += bytes;
    specs.push(spec);
  }
  return specs;
}

// Returns {text, note, error} for display, or null for an invalid or repeated event.
async function gooseDispatch(tool, ctx = {}) {
  const id = typeof tool?.id === 'string' && /^[0-9a-f]{32}$/.test(tool.id) ? tool.id : '';
  if (!id || gooseHandled.has(id)) return null;
  gooseHandled.add(id);
  if (gooseHandled.size > 500) gooseHandled.delete(gooseHandled.values().next().value);
  const name = typeof tool.name === 'string' ? tool.name : '';
  const args = tool.args;
  let text, note = '', error = false;
  try {
    ctx.signal?.throwIfAborted();
    if (!args || typeof args !== 'object' || Array.isArray(args)) {
      text = 'Некорректные параметры инструмента. Действие не выполнялось.'; error = true;
    } else if (!gooseUsable(name)) {
      text = name && TOOLS.has(name) && GOOSE_TOOLS.has(name) ? blockedMessage(name) + ' Действие не выполнялось.'
        : 'Инструмент «' + name.slice(0, 64) + '» недоступен. Действие не выполнялось.';
      error = true;
    } else {
      const key = changesState(name, args) ? toolKey(name, args) : '';
      let seen = null;
      if (key && ctx.reply && typeof ctx.reply === 'object') {
        seen = gooseAttempted.get(ctx.reply) || new Set();
        gooseAttempted.set(ctx.reply, seen);
      }
      if (key && seen?.has(key)) {
        text = 'Эта команда уже запрашивалась. Повторно не выполнялась. Используй предыдущий результат.';
        note = '↷ Пропущен повтор — ' + TOOLS.get(name).title;
      } else {
        seen?.add(key);
        const out = await runTool(name, structuredClone(args),
          {question:ctx.question, signal:ctx.signal, model:ctx.model, reply:ctx.reply, target:ctx.target});
        text = String(out.text ?? '');
        note = out.note || '';
        if (out.images?.length) text += '\n(Изображения в Goose не передаются.)';
        if (text === 'Пользователь запретил это действие.') { text += ' Не повторяй его без новой просьбы пользователя.'; error = true; }
        else if (/^Ошибка/.test(text)) error = true;
      }
    }
  } catch (e) {
    error = true;
    text = e?.name === 'AbortError' ? 'Пользователь остановил запрос. Результат действия неизвестен, не повторяй его.'
      : 'Ошибка: ' + (e?.message || e);
  }
  if (text.length > 100000) text = text.slice(0, 100000) + '… (сокращено)';
  // No abort signal here: a stop must still reach the waiting MCP call. A stale id (timeout, closed bridge) is ignored.
  try { await request('goose/result', {method:'POST', body:JSON.stringify({id, text, error})}); } catch {}
  return {text, note, error};
}
