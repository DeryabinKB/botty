'use strict';
// 0.20.0 (Claude): a short plain-language hint for every setting (UX_PLAN.md, этап 1):
// what changes, when to turn it on, where the data goes and what it costs.
// A small «?» next to the control; the hint opens on hover, on keyboard focus and on click (touch), Esc closes it.
(()=>{
 const HINTS={
  // chat window
  model:'Модель для этого чата. С пометкой ☁ или 🔐 — облачные: запрос уходит в интернет и тратит лимит подписки. Остальные работают на этом ПК.',
  chatEngine:'Кто ведёт чат. «Железяка» — встроенный движок, работает со всеми моделями. «Goose» — экспериментальный внешний агент, только с локальными моделями Ollama.',
  actionMode:'Что Железяке можно делать на ПК в этом чате: по настройкам, без спроса, с подтверждением каждого шага, только читать или совсем без действий. Модель и историю не меняет.',
  quality:'Для «Авто». Экономный — только быстрая локальная модель. Сбалансированный — простое быстрой, сложное моделью посильнее. Максимум — самая сильная модель; делимые задачи можно отдать помощникам в фоне.',
  cloudAllow:'Для «Авто»: можно ли выбирать облачные модели. «Только этот ПК» — ни одного запроса в облако, даже если вход в Gemini или GPT выполнен. Разрешение облака спрашивает подтверждение.',
  modeBar:'Модель — вверху окна: ☁ и 🔐 облачные, остальные работают на этом ПК. Здесь, слева направо: движок чата (Железяка или экспериментальный Goose), для «Авто» — профиль качества и где можно обрабатывать данные, режим действий на ПК (по настройкам, без спроса, спрашивать, только чтение, только чат) и гибрид (облако планирует и проверяет, работает локальная модель). Наведи на любой переключатель, чтобы увидеть его название.',
  hybridCloud:'Облачная модель пишет план и проверяет ответ, работу с файлами и инструментами делает локальная. Облако видит запрос, несколько последних реплик и итог, но не заметки и не файлы. Лимита уходит меньше, чем в полностью облачном чате.',
  // Основное
  viewMode:'Простой вид — только чат и строка условий, остальное по клику. Расширенный — все переключатели сразу. Модель, права и история при смене вида не меняются.',
  theme:'Только цвета окна. Больше ни на что не влияет.',
  tone:'Манера ответов. Меняет только стиль текста, а модель и скорость остаются прежними.',
  style:'Твои постоянные пожелания к ответам. Добавляются к каждому запросу; если модель облачная — уходят вместе с ним.',
  adaptive:'Железяка замечает, как ты просишь отвечать (короче, без шуток…), и подстраивается. Хранится на этом ПК, сбрасывается кнопкой «Сбросить предпочтения».',
  auto:'Запоминает простые факты о тебе («я работаю…», «у меня RTX…»). Пароли, ключи, номера и ссылки — никогда. Заметки видит модель в каждом чате, облачная тоже.',
  // Инструменты
  autoApprove:'Разрешённые действия выполняются без окна подтверждения. Всё равно спросит перед выключением устройств и передачей данных в расширения. Включай, когда доверяешь задаче.',
  focusTools:'Модели показываются только инструменты, подходящие к запросу. Экономит контекст и ускоряет слабые модели. Если подходящих не нашлось, показывается весь набор.',
  mcpUrl:'Подключение внешнего сервера инструментов (MCP). Он получает аргументы вызовов — то есть данные из чата. Подключай только свои или проверенные.',
  // Модели
  contextSize:'Сколько текста модель держит в голове за раз. Больше — помнит длинные чаты и файлы, но нужно больше видеопамяти и ответ медленнее.',
  fastModel:'Для коротких вопросов в режиме «Авто». Лучше небольшая локальная модель — отвечает быстрее.',
  smartModel:'Для сложных задач, файлов и кода в режиме «Авто». Если выбрать облачную, такие запросы будут уходить в облако.',
  autoModel:'Для каждого запроса сама выбирает быструю или умную модель. Если одна из них облачная, часть запросов уйдёт в облако.',
  think:'Размышления перед ответом: точнее на логике и коде, но дольше и тратит больше токенов. Работает только у моделей, которые это умеют.',
  // Голос
  installVoice:'Скачивает распознавание речи Whisper (~580 МБ). Работает на этом ПК, голос никуда не отправляется.',
  voiceSend:'Распознанный текст сразу уходит в чат. Выключи, если хочешь сначала его поправить.',
  ttsVoice:'Голос для озвучки ответов. Озвучка работает на этом ПК.',
  voiceSpeak:'Ответы на голосовые сообщения зачитываются вслух.',
  handsFree:'Микрофон слушает постоянно и ждёт слова «Железяка». Всё распознаётся на этом ПК, но расходует процессор.',
  // Дом
  homeToken:'Связь с твоим сервером: пульт ПК и ноута и синхронизация чатов и памяти между ними. При этом чаты хранятся и на сервере.',
  // Файлы
  wsPath:'Единственная папка, с которой Железяка может работать. За её пределы она не выходит, удалённое попадает в корзину внутри папки.',
  embedModel:'Модель для поиска по смыслу в документах рабочей папки. Индекс строится на этом ПК.',
  // Повседневное
  morning:'Каждое утро в указанное время — сводка: погода, напоминания на день, дом. Погода берётся из интернета.',
  morningSpeak:'Утренняя сводка зачитывается голосом.'
 };
 const pop=element('div','');pop.id='hintPop';pop.setAttribute('role','tooltip');pop.hidden=true;
 document.body.append(pop);
 let owner=null;
 function show(btn){
  owner=btn;pop.textContent=HINTS[btn.dataset.hint];pop.hidden=false;
  const host=btn.closest('dialog')||document.body;if(pop.parentElement!==host)host.append(pop);
  const r=btn.getBoundingClientRect(), w=Math.min(320,innerWidth-16);
  pop.style.maxWidth=w+'px';
  const left=Math.max(8,Math.min(r.left-w/2+r.width/2,innerWidth-w-8));
  pop.style.left=left+'px';
  const below=r.bottom+8, h=pop.offsetHeight;
  pop.style.top=(below+h>innerHeight-8?Math.max(8,r.top-h-8):below)+'px';
  btn.setAttribute('aria-expanded','true');
 }
 function hide(){if(owner)owner.setAttribute('aria-expanded','false');owner=null;pop.hidden=true}
 function attach(id){
  const el=$(id);if(!el||!HINTS[id]||el.dataset.hinted)return;
  el.dataset.hinted='1';
  const b=element('button','?','hintBtn');b.type='button';b.dataset.hint=id;
  const text=element('span',HINTS[id]);text.id='hint_'+id;text.hidden=true;
  b.setAttribute('aria-label','Подсказка');b.setAttribute('aria-describedby',text.id);b.setAttribute('aria-expanded','false');
  b.addEventListener('mouseenter',()=>show(b));b.addEventListener('mouseleave',()=>{if(document.activeElement!==b)hide()});
  b.addEventListener('focus',()=>show(b));b.addEventListener('blur',hide);
  b.addEventListener('click',e=>{e.preventDefault();e.stopPropagation();owner===b&&!pop.hidden?hide():show(b)});
  b.addEventListener('keydown',e=>{if(e.key==='Escape'&&!pop.hidden){e.preventDefault();e.stopPropagation();hide()}});
  // Inside the control's label when there is one (a click there must not toggle the checkbox: preventDefault above).
  const lab=el.closest('label')||document.querySelector('label[for="'+id+'"]');
  if(lab)lab.append(b,text);else el.after(b,text);
 }
 // the chat controls share one «?» at the end of the mode bar — five of them in a row looked like a fence
 const inBar=new Set(['model','chatEngine','actionMode','hybridCloud','quality','cloudAllow']);
 for(const id of inBar){const el=$(id);if(el&&HINTS[id]&&!el.title)el.title=HINTS[id]}
 for(const id of Object.keys(HINTS))if(!inBar.has(id)&&id!=='modeBar')attach(id);
 {const bar=$('modeBar'),b=element('button','?','hintBtn');b.type='button';b.dataset.hint='modeBar';
  const text=element('span',HINTS.modeBar);text.id='hint_modeBar';text.hidden=true;
  b.setAttribute('aria-label','Подсказка: переключатели чата');b.setAttribute('aria-describedby',text.id);b.setAttribute('aria-expanded','false');
  b.addEventListener('mouseenter',()=>show(b));b.addEventListener('mouseleave',()=>{if(document.activeElement!==b)hide()});
  b.addEventListener('focus',()=>show(b));b.addEventListener('blur',hide);
  b.addEventListener('click',e=>{e.preventDefault();owner===b&&!pop.hidden?hide():show(b)});
  b.addEventListener('keydown',e=>{if(e.key==='Escape'&&!pop.hidden){e.preventDefault();hide()}});
  $('modeTip').before(b,text);}
 window.addEventListener('resize',hide);document.addEventListener('scroll',hide,true);
 window.attachHint=attach;
})();
