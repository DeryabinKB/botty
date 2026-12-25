'use strict';
// Files inside the workspace folder only (the jail is in files.go). Readers per type live in readers.go.
const wsReady = () => !!wsRoot;
const wsHint = 'папка не выбрана — пользователь выбирает её в Настройки → «Файлы на ПК»';
defineTool({
  name: 'list_files', title: 'Список файлов', icon: '📂', available: wsReady, unavailableHint: wsHint,
  description: 'Показывает содержимое папки внутри рабочей папки пользователя на ПК.',
  params: {path: {type: 'string', description: 'папка относительно рабочей, пусто — корень'}},
  async run({path = ''}, {signal}) {
    const l = await files('list', {path}, signal);
    return {result: l.length ? l.map(e => (e.dir ? '[папка] ' : '') + e.path + (e.dir ? '' : ' (' + e.size + ' Б, ' + e.mtime + ')')).join('\n') : '(пусто)',
      note: '📂 Посмотрела ' + (path || 'рабочую папку'), silent: true};
  },
});
defineTool({
  name: 'find_files', title: 'Поиск файлов', icon: '🔎', available: wsReady, unavailableHint: wsHint,
  description: 'Ищет файлы и папки по части имени во всей рабочей папке.',
  params: {query: {type: 'string', description: 'часть имени файла'}}, required: ['query'],
  async run({query}, {signal}) {
    const l = await files('find', {query}, signal);
    return {result: l.length ? l.map(e => (e.dir ? '[папка] ' : '') + e.path + ' — ' + e.mtime).join('\n') : 'ничего не найдено', note: '🔎 Искала «' + query + '»', silent: true};
  },
});
defineTool({
  name: 'read_file', title: 'Чтение файла', icon: '📄', available: wsReady, unavailableHint: wsHint,
  description: 'Читает файл из рабочей папки: текст и код, Markdown, CSV, JSON, DOCX, XLSX, PDF; картинки передаются тебе как изображение.',
  params: {path: {type: 'string', description: 'путь относительно рабочей папки'}}, required: ['path'],
  async run({path}, {signal}) {
    const r = await files('read', {path}, signal);
    if (r.binary) {
      const blob = await (await fetch('data:' + r.mime + ';base64,' + r.binary)).blob();
      const parts = await readFile(new File([blob], path.split('/').pop(), {type: r.mime}));   // pdf.js / image scaling from tools.js
      const text = parts.filter(p => p.text).map(p => p.text).join('\n');
      const images = parts.filter(p => p.image).map(p => p.image.split(',')[1]);
      return {result: (text || '') + (images.length ? '\n(' + images.length + ' изображ. переданы отдельно)' : ''), images, note: '📄 Прочитала ' + r.path, silent: true};
    }
    return {result: r.text, note: '📄 Прочитала ' + r.path, silent: true};
  },
});
defineTool({
  name: 'write_file', title: 'Запись файла', icon: '💾', available: wsReady, unavailableHint: wsHint,
  description: 'Создаёт или перезаписывает текстовый файл в рабочей папке (полное содержимое). Исполняемые файлы и скрипты запрещены.',
  params: {path: {type: 'string', description: 'путь относительно рабочей папки, например notes/plan.md'}, content: {type: 'string', description: 'полное содержимое файла'}},
  required: ['path', 'content'],
  async mustAsk({path,content}) {
    const clean = path.replace(/\\/g,'/').replace(/^\/+/, '');
    const l = await files('find', {query:clean.split('/').pop()}).catch(() => []);
    if (!l.some(e=>!e.dir && e.path.toLowerCase()===clean.toLowerCase())) return '';
    const msg = 'Железяка хочет перезаписать «' + path + '». Старая версия сохранится в .Железяка-корзина, вернуть можно из журнала.';
    if (!/\.(txt|md|csv|json|html|css|xml|yaml|yml|log)$/i.test(clean)) return msg;
    const prior = await files('read',{path}).catch(()=>null);
    if (typeof prior?.text!=='string') return msg;
    const before=prior.text.split(/\r?\n/), after=String(content).split(/\r?\n/);
    let i=0;
    while (i<before.length && before[i]===after[i]) i++;
    if (i===before.length && i===after.length) return msg;
    const show=line=>line===undefined?'(нет строки)':line.length>300?line.slice(0,300)+'…':line;
    return msg+'\nПервое отличие в строке '+(i+1)+'\n− '+show(before[i])+'\n+ '+show(after[i]);
  },
  async run({path, content}, {signal, confirmedExtra, reply}={}) {
    const batch=fileBatch(reply);
    let r = await files('write', {batch, path, content});
    if (r.exists) {
      // The file may have appeared since the preflight lookup.
      signal?.throwIfAborted();
      if (!confirmedExtra && !await confirmAction('💾 Запись файла?', 'Файл «' + path + '» уже существует. Перезаписать?', content.slice(0, 2000)))
        return {result:'Пользователь не разрешил перезапись.', note:'✋ Не перезаписала ' + path, silent:true};
      signal?.throwIfAborted();
      r = await files('write', {batch, path, content, overwrite: true});
      return {result: 'Файл перезаписан: ' + r.path, note: '✏️ Перезаписала ' + r.path, undo: {point:r.point, kind: 'restore', path: r.path, backup: r.backup}};
    }
    return {result: 'Файл создан: ' + r.path, note: '💾 Создала ' + r.path, undo: {point:r.point, kind: 'remove', path: r.path}};
  },
  async undo(u) { u.kind === 'remove' ? await files('remove', {path: u.path}) : await files('restore', {path: u.path, to: u.backup}); },
});
defineTool({
  name: 'delete_file', title: 'Удаление файла', icon: '🗑', defaultPerm: 'ask', available: wsReady, unavailableHint: wsHint,
  description: 'Удаляет файл или папку в рабочей папке (переносит в .Железяка-корзина).',
  params: {path: {type: 'string', description: 'путь относительно рабочей папки'}}, required: ['path'],
  async run({path},{reply}={}) {
    const r = await files('delete', {path,batch:fileBatch(reply)});
    return {result: 'Удалено: ' + r.path, note: '🗑 Удалила ' + r.path, undo: {point:r.point, kind: 'restore', path: r.path, backup: r.backup}};
  },
  async undo(u) { await files('restore', {path: u.path, to: u.backup}); },
});
defineTool({
  name: 'test_html', title: 'Проверка HTML', icon: '🧪', available: wsReady, unavailableHint: wsHint,
  description: 'Запускает HTML-файл из рабочей папки в песочнице на 6 секунд и сообщает об ошибках JavaScript, пустом холсте и незапущенном игровом цикле.',
  params: {path: {type: 'string', description: 'путь к .html'}}, required: ['path'],
  async run({path}) {
    const problems = probeVerdict(await probe(path));
    return {result: problems.length ? 'Проблемы:\n- ' + problems.join('\n- ') : 'Ошибок нет, рисуется, игровой цикл работает.',
      note: '🧪 Проверила ' + path + ': ' + (problems.length ? problems.length + ' пробл.' : 'ок')};
  },
});
