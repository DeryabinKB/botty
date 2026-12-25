'use strict';
defineTool({
  name: 'open_app', title: 'Запуск программы', icon: '▶',
  description: 'Запускает установленную программу на ПК.',
  params: {app: {type: 'string', enum: Object.keys(programs), description: 'одна из: ' + Object.entries(programs).map(([id, n]) => id + ' (' + n[0] + ')').join(', ')}},
  required: ['app'],
  async run({app}) {
    const id = programs[app] ? app : aliases.get(normalize(String(app)));
    if (!id) throw new Error('нет такой программы в списке: ' + app);
    if (id === 'ollama') { const msg = await refresh(true); return {result: msg, note: '▶ Ollama'}; }
    await request('launch', {method: 'POST', body: JSON.stringify({app: id})});
    return {result: 'Запуск запрошен: ' + programs[id][0], note: '▶ Запустила ' + programs[id][0]};
  },
});
