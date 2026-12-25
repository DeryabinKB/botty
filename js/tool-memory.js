'use strict';
defineTool({
  name: 'remember', title: 'Запомнить', icon: '✎',
  description: 'Сохраняет факт о пользователе в долговременную память (видна во всех чатах). Не сохраняй пароли, ключи и номера карт.',
  params: {fact: {type: 'string', description: 'факт, коротко, от лица пользователя'}}, required: ['fact'],
  async run({fact}) {
    fact = String(fact).trim();
    if (/парол|токен|секрет|ключ|номер карт|пин-код/i.test(fact)) throw new Error('секреты не сохраняю');
    validateNote(fact);
    if (state.notes.includes(fact)) return {result: 'Уже есть в памяти.', silent: true};
    state.notes.push(fact);
    return {result: 'Запомнила.', note: '✎ Запомнила: ' + fact, undo: {fact}};
  },
  async undo(u) { state.notes = state.notes.filter(n => n !== u.fact); state.autoNotes = state.autoNotes.filter(n => n !== u.fact); },
});
