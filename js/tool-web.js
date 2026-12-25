'use strict';
defineTool({
  name: 'web_search', title: 'Поиск в интернете', icon: '🌐',
  description: 'Ищет в интернете (DuckDuckGo/Bing) и читает первые страницы. Используй для свежих фактов, цен, новостей, курсов, расписаний. В ответе ссылайся на источники [1], [2].',
  params: {query: {type: 'string', description: 'поисковый запрос'}}, required: ['query'],
  async run({query}, {signal}) {
    const found = await webContext(query, signal);
    return {result: found.map((r, i) => ({n: i + 1, title: r.title, url: r.url, snippet: r.snippet, text: r.text || undefined})),
      note: '🌐 Искала: ' + query + ' (' + found.length + ')', sources: found.map((r, i) => '[' + (i + 1) + '] ' + r.title + ' — ' + r.url)};
  },
});
