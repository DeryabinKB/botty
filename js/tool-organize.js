'use strict';
// 0.11.0 (Claude): move/rename and sort-by-type inside the workspace. Server side: organize.go (POST /api/organize).
// mustAsk always fetches the plan and shows EVERY move; run applies only that plan (hash), the server refuses if it changed.
const organize = async (body, signal) => {
  const r = await request('organize', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify(body), signal});
  const t = await r.text();
  if (!r.ok) throw new Error(t.trim() || 'Ошибка ' + r.status);
  return JSON.parse(t);
};
const orgPlans = new WeakMap();
const orgKey = (_, a) => a;
function orgTool(mode, spec) {
  defineTool({
    ...spec, available: wsReady, unavailableHint: wsHint,
    async mustAsk(a) {
      const key = orgKey(mode, a);
      try {
        const p = await organize({op: 'plan', mode, path: a.path || '', to: a.to || ''});
        orgPlans.set(key, p);
        if (!p.moves?.length) return '';
        return spec.icon + ' Железяка хочет переместить ' + p.moves.length + ' файл(ов):\n' +
          p.moves.map(m => m.from + ' → ' + m.to).join('\n') +
          (p.skipped?.length ? '\n\nПропущу:\n' + p.skipped.join('\n') : '') + '\n\nОтменить можно из журнала.';
      } catch (e) { orgPlans.set(key, {error: e.message}); return ''; }
    },
    async run(a, {signal, confirmedExtra, reply}) {
      const key = orgKey(mode, a), p = orgPlans.get(key);
      orgPlans.delete(key);
      if (p?.error) return {result: 'Ошибка: ' + p.error, note: '✋ ' + p.error, silent: true};
      if (!p?.moves?.length) return {result: 'Перемещать нечего.' + (p?.skipped?.length ? ' Пропущено:\n' + p.skipped.join('\n') : ''), silent: true};
      if (!confirmedExtra) return {result: 'План не подтверждён пользователем.', silent: true};
      signal?.throwIfAborted();
      let r;
      try { r = await organize({op: 'apply', batch:fileBatch(reply), mode, path: a.path || '', to: a.to || '', hash: p.hash}); }
      catch (e) { return {result: 'Ничего не сделала: ' + e.message + ' Составь план заново.', note: '✋ ' + e.message, silent: true}; }
      const done = r.done || [];
      const list = done.map(m => m.from + ' → ' + m.to).join('\n');
      return {result: (done.length ? 'Перемещено:\n' + list : 'Ничего не перемещено.') + (r.error ? '\nОстановилась: ' + r.error : ''),
        note: spec.icon + ' ' + (done.length === 1 ? done[0].from + ' → ' + done[0].to : 'Переместила ' + done.length + ' файл(ов)'),
        undo: done.length ? {moves: done, point:r.point} : undefined, silent: !done.length};
    },
    async undo(u) {
      const r = await organize({op: 'undo', moves: u.moves});
      if (r.errors?.length) throw new Error('Вернула ' + r.restored + ', не вышло: ' + r.errors.join('; '));
    },
  });
}
orgTool('move', {
  name: 'move_file', title: 'Перемещение файла', icon: '🚚',
  description: 'Перемещает или переименовывает один файл внутри рабочей папки. Если to — существующая папка или кончается на /, файл кладётся туда с прежним именем; просто новое имя — переименование на месте. Не перезаписывает, папки и скрипты не трогает.',
  params: {path: {type: 'string', description: 'какой файл, относительно рабочей папки'}, to: {type: 'string', description: 'новый путь, папка/ или новое имя'}},
  required: ['path', 'to'],
});
orgTool('sort', {
  name: 'sort_files', title: 'Сортировка файлов', icon: '🗂',
  description: 'Раскладывает файлы из папки (без вложенных) по подпапкам по типу: Картинки, документы, Таблицы, Презентации, Архивы, Музыка, Видео, Код, Прочее. Пользователь видит весь план перед подтверждением.',
  params: {path: {type: 'string', description: 'папка относительно рабочей, пусто — корень'}},
});
