'use strict';
// 0.21.0 (Claude): first-start wizard and a short guided tour (UX_PLAN.md, этап 2).
// Not a modal: the card lives on the empty chat screen, the chat stays usable. Skippable, reopened from «Помощь».
// Shown by itself only on a brand-new profile (and never again after it is finished or skipped, also after updates).
// It reuses the «Настроить ПК» back end (/api/setup: hardware, Ollama state, free space, catalog, pull with progress).
// Picking the cloud only explains and lists what is signed in: nothing is switched on because an account exists.
(()=>{
 const TRIAL='Требование: «Ключ должен состоять из 16 цифр». Составь пять негативных проверок для этого требования: входные данные, ожидаемый результат и почему проверка важна.';
 const card=element('section','');card.id='wizard';card.hidden=true;card.setAttribute('aria-labelledby','wizTitle');
 $('welcome').after(card);
 const help=element('button','');help.id='helpOpen';help.append(element('span','?','ico'),document.createTextNode(' Помощь'));
 help.title='Мастер первого запуска и короткий тур по окну';
 $('settings').before(help);
 const gb=n=>n.toLocaleString('ru-RU',{maximumFractionDigits:1})+' ГБ';
 let job=null, info=null;

 function frame(title,...body){
  const head=element('div','','wizHead');
  const h=element('h2',title);h.id='wizTitle';
  const skip=element('button','Пропустить');skip.type='button';skip.className='wizSkip';skip.onclick=()=>finish();
  head.append(h,skip);
  card.replaceChildren(head,...body);
  card.hidden=false;$('welcome').hidden=true;
 }
 function btn(text,fn,primary){const b=element('button',text);b.type='button';if(primary)b.className='primary';b.onclick=fn;return b}
 function row(...a){const r=element('div','','row');r.append(...a);return r}
 async function finish(){
  job?.abort();job=null;
  card.hidden=true;card.replaceChildren();
  $('welcome').hidden=!!current;
  if(state&&state.prefs.wizard!=='done'){state.prefs.wizard='done';await save()}
 }
 window.closeWizard=finish;

 // ---- 1. what is already there
 async function start(){
  if(!state)return;
  if(current)select(null);
  frame('Добро пожаловать',element('p','Проверяю, что уже установлено на этом ПК…'));
  try{info=await (await request('setup')).json()}
  catch(e){info=null}
  const cloud=modelNames.filter(n=>isCloudModel(n)), local=(info?.Local||[]).filter(n=>modelNames.includes(n));
  if(local.length){
   const pick=model.value&&!isCloudModel(model.value)?model.value:local[0];
   return frame('Всё готово',
    element('p','На этом ПК уже есть '+(local.length===1?'модель ':'модели: ')+local.join(', ')+'. Ничего скачивать не нужно — можно сразу попробовать.'),
    row(btn('Пробный запрос',()=>trial(pick),true),btn('Где обрабатывать данные',where)));
  }
  if(!info||!info.Online){
   const offline=info&&!info.Installed;
   return frame('Нужна Ollama',
    element('p',offline?'Для работы на этом ПК нужна бесплатная программа Ollama — она запускает модели. Установку проведёт «Настроить ПК».':'Ollama установлена, но не отвечает. Запусти её — значок появится в трее.'),
    element('p',cloud.length?'Можно и без неё: подключены облачные модели — '+cloud.map(n=>modelLabel(n)).join(', ')+'.':'Без Ollama работают только облачные модели по подписке.','muted'),
    row(btn(offline?'Установить Ollama':'Запустить Ollama',()=>{finish();offline?$('setupOpen').click():$('startOllama').click()},true),btn('Где обрабатывать данные',where),btn('Проверить снова',start)));
  }
  where();
 }

 // ---- 2. where to process the data
 function where(){
  const cloud=modelNames.filter(n=>isCloudModel(n));
  const local=btn('💻 На этом ПК',choose,true);
  local.title='Без аккаунта. Запрос и файлы не уходят в интернет.';
  const remote=btn('☁ В облаке',()=>clouds(cloud));
  frame('Где обрабатывать данные?',
   element('p','На этом ПК — бесплатно и без аккаунта: запрос и файлы никуда не уходят. Скорость зависит от видеокарты.'),
   element('p','В облаке — умнее и быстрее на слабом ПК, но запрос, недавние реплики, заметки и текст вложений уходят поставщику и тратят лимит подписки.'),
   row(local,remote));
 }
 function clouds(list){
  const rows=list.map(n=>row(element('span',modelLabel(n)),btn('Использовать в этом чате',()=>{
   model.value=n;model.dispatchEvent(new Event('change'));state.model=n;save();
   trial(n);
  })));
  frame('Облачные модели',
   element('p','Облако включается только твоим выбором. Подключённый вход само по себе ничего не включает.'),
   ...(rows.length?[element('p','Подключено:'),...rows]:[element('p','Пока ничего не подключено. Вход по подписке (ChatGPT, Google, Claude) — в «Настроить ПК» → «Облачные модели».')]),
   row(btn('Открыть «Настроить ПК»',()=>{$('setupOpen').click()}),btn('Назад',where)));
 }

 // ---- 3. one suitable model, others on request
 async function choose(){
  if(!info)try{info=await (await request('setup')).json()}catch{}
  if(!info?.Online)return start();
  const cat=info.Catalog||[], best=cat.find(c=>c.Name===info.Suggested)||cat[0];
  const why=c=>{
   const card=(info.Cards||[]).find(g=>g.Dedicated>0);
   const vram=card?' Видеокарта '+card.Name+' — '+gb(card.Dedicated/2**30)+' видеопамяти.':' Отдельной видеокарты не видно — модель будет работать на процессоре, поэтому небольшая.';
   return 'Подходит по памяти этого ПК.'+vram;
  };
  const space=c=>info.ModelSpace==null||info.ModelSpace>=c.GB*1e9+2**30;
  const offer=c=>{
   const have=info.Local?.includes(c.Name);
   const b=btn(have?'Выбрать':space(c)?'Скачать · '+gb(c.GB):'Мало места на диске',()=>have?use(c.Name):pull(c),c===best);
   b.disabled=!have&&!space(c);
   return row(element('span',c.Name+' · '+gb(c.GB)),b);
  };
  const more=element('details','');more.append(element('summary','Другие варианты'),...cat.filter(c=>c!==best).map(offer));
  frame('Модель для этого ПК',
   element('p','Рекомендую '+best.Name+' ('+gb(best.GB)+' для скачивания). '+why(best)),
   element('p',info.ModelSpace==null?'Свободное место для моделей проверить не удалось.':'Свободно для моделей: '+gb(info.ModelSpace/1e9)+(space(best)?'.':' — не хватает, освободи место или выбери модель поменьше.'),'muted'),
   offer(best),more,row(btn('Назад',where)));
 }
 async function pull(c){
  const status=element('p','Скачиваю '+c.Name+'…'), bar=element('progress','');
  const stop=btn('Отменить',()=>job?.abort());
  frame('Скачиваю '+c.Name,status,bar,row(stop));
  job=new AbortController();
  try{
   const res=await request('setup',{method:'POST',signal:job.signal,body:JSON.stringify({op:'pull',model:c.Name})});
   const reader=res.body.pipeThrough(new TextDecoderStream()).getReader();let buf='',ok=false;
   while(!ok){
    const {value,done}=await reader.read();
    if(done)throw new Error('Связь прервалась.');
    const lines=(buf+value).split('\n');buf=lines.pop();
    for(const l of lines){
     if(!l.trim())continue;const e=JSON.parse(l);
     if(e.error)throw new Error(e.error);
     if(e.done){ok=true;break}
     status.textContent=e.label+(e.total>0?' · '+Math.round(e.n/e.total*100)+'%':'');
     if(e.total>0){bar.max=e.total;bar.value=e.n}
    }
   }
   job=null;await refresh();use(c.Name);
  }catch(e){
   const cancelled=e.name==='AbortError';job=null;
   frame(cancelled?'Загрузка отменена':'Не получилось скачать',
    element('p',cancelled?'Ничего страшного: скачанная часть сохранится, повтор продолжит с того же места.':e.message+' Проверь интернет и место на диске.'),
    row(btn('Повторить',()=>pull(c),true),btn('Выбрать другую',choose)));
  }
 }
 function use(name){
  if([...model.options].some(o=>o.value===name)){model.value=name;model.dispatchEvent(new Event('change'));state.model=name;save()}
  trial(name);
 }

 // ---- 4. a trial on a made-up requirement, then the tour
 function trial(name){
  frame('Пробный запрос',
   element('p','Попробуем на вымышленном требовании «Ключ должен состоять из 16 цифр»: Железяка составит пять негативных проверок. Текст попадёт в поле ввода — его можно поправить перед отправкой.'),
   element('p','Модель: '+(name==='__auto'?'Авто — подберу по запросу':window.modelLabel?modelLabel(name):name)+'.','muted'),
   row(btn('Вставить и отправить',async()=>{
    const old=input.value;
    input.value=old.trim()?TRIAL+'\n'+old:TRIAL;resize();
    card.hidden=true;
    const sent=send();
    tour();
    await sent;
   },true),btn('Показать, где что',()=>{card.hidden=true;$('welcome').hidden=!!current;tour()})));
 }
 const STEPS=[
  ['attach','Скрепка — приложить документ, код или фото. Можно и перетащить файл в окно или вставить скриншот Ctrl+V.'],
  ['conds','Условия работы: где обрабатываются данные и что Железяке можно делать на ПК. Нажми, чтобы посмотреть и изменить.'],
  ['send','Отправить. Пока идёт ответ, здесь квадрат ■ — нажми, чтобы остановить.'],
  ['teamOpen','Задачи — долгие задания в фоне. Результат появится здесь, даже если ты ушёл в другой чат.'],
  ['helpOpen','Мастер и этот тур можно открыть снова здесь.']
 ];
 const tip=element('div','');tip.id='tour';tip.setAttribute('role','dialog');tip.setAttribute('aria-live','polite');tip.hidden=true;
 document.body.append(tip);
 function tour(i=0){
  const steps=STEPS.filter(([id])=>{const el=$(id);return el&&el.getClientRects().length});
  if(i>=steps.length){tip.hidden=true;document.querySelector('.tourOn')?.classList.remove('tourOn');finish();return}
  const [id,text]=steps[i], el=$(id);
  document.querySelector('.tourOn')?.classList.remove('tourOn');el.classList.add('tourOn');
  const next=btn(i===steps.length-1?'Готово':'Дальше',()=>tour(i+1),true);
  const end=btn('Закрыть',()=>tour(steps.length));
  tip.replaceChildren(element('p',text),row(element('small',(i+1)+' из '+steps.length),end,next));
  tip.hidden=false;
  const r=el.getBoundingClientRect(), w=Math.min(300,innerWidth-16);
  tip.style.width=w+'px';
  tip.style.left=Math.max(8,Math.min(r.left,innerWidth-w-8))+'px';
  const h=tip.offsetHeight;
  tip.style.top=(r.top-h-10>8?r.top-h-10:Math.min(r.bottom+10,innerHeight-h-8))+'px';
  next.focus();
 }
 tip.addEventListener('keydown',e=>{if(e.key==='Escape'){e.preventDefault();tour(99)}});
 window.startTour=tour;

 help.onclick=()=>{$('sidebar').classList.remove('open');start()};
 // A brand-new profile in the simple view: open by itself, once.
 (function wait(){
  if(typeof state==='undefined'||!state||connecting||!window.viewReady)return setTimeout(wait,200);
  if(window.freshProfile&&state.prefs.wizard!=='done'&&state.prefs.view==='simple'&&!state.chats.length)start();
 })();
 // keep the help button in step with the other sidebar buttons
 help.disabled=false;
 new MutationObserver(()=>{help.disabled=$('settings').disabled}).observe($('settings'),{attributes:true,attributeFilter:['disabled']});
})();
