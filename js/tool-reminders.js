'use strict';
defineTool({
  name: 'set_reminder', title: 'Напоминание', icon: '⏰',
  description: 'Ставит напоминание: в нужное время на ПК всплывёт окно со звуком.',
  params: {when: {type: 'string', description: 'когда, по-русски: «через 40 минут», «в 18:30», «завтра в 9»'}, text: {type: 'string', description: 'о чём напомнить'}},
  required: ['when', 'text'],
  async run({when, text}) {
    const r = parseReminder('напомни ' + when + ' ' + text);
    if (!r || r.error) throw new Error(r?.error || 'не поняла время');
    const saved = await (await request('reminders', {method: 'POST', body: JSON.stringify(r)})).json();
    return {result: 'Напоминание поставлено: ' + fmtWhen(saved.at) + ' — ' + saved.text, note: '⏰ Напомню ' + fmtWhen(saved.at) + ': ' + saved.text, undo: {id: saved.id}};
  },
  async undo(u) { await request('reminders?id=' + encodeURIComponent(u.id), {method: 'DELETE'}).catch(() => {}); },
});
defineTool({
  name: 'list_reminders', title: 'Список напоминаний', icon: '📋',
  description: 'Показывает активные напоминания.',
  async run() {
    const l = (await (await request('reminders')).json()).filter(r => !r.fired).sort((a, b) => a.at - b.at);
    return {result: l.length ? l.map(r => fmtWhen(r.at) + ' — ' + r.text).join('\n') : 'нет активных напоминаний', silent: true};
  },
});
