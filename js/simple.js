'use strict';
// 0.20.0 (Claude): «Простой / Расширенный» вид (UX_PLAN.md, этап 1).
// The simple view keeps the input, attachments, send/stop and ONE line of the current conditions:
// where the data goes, which model, what actions are allowed. A click on the line explains them and shows
// the usual controls (model, engine, actions, hybrid) right where they always are — nothing is moved or copied,
// so every handler stays the same. Switching the view changes prefs.view only: never the model, permissions,
// engine, jobs, history or the cloud consent.
(()=>{
 const root=document.documentElement;
 const viewOf=()=>state?.prefs?.view==='simple'?'simple':'advanced';
 const actionText={normal:'действия — по настройкам',auto:'действия без спроса',ask:'спрашивать перед действиями',read:'только чтение',chat:'только чат, без действий'};

 // ---------- the conditions line ----------
 const line=element('button','');line.id='conds';line.type='button';
 line.setAttribute('aria-expanded','false');line.setAttribute('aria-controls','condPanel');
 const panel=element('div','');panel.id='condPanel';panel.hidden=true;panel.setAttribute('role','region');panel.setAttribute('aria-label','Условия работы');
 const offer=element('div','');offer.id='viewOffer';offer.hidden=true;offer.setAttribute('role','status');
 $('modeBar').before(offer,line,panel);

 const label=n=>(window.modelLabel?modelLabel(n):n).replace(/^[☁🔐] /u,'');
 const cloud=n=>!!n&&typeof isCloudModel==='function'&&isCloudModel(n);
 const localModels=()=>modelNames.filter(n=>!cloud(n));
 function hybridOn(m){
  const h=state?.prefs?.hybrid;
  return !!h&&modelNames.includes(h)&&!cloud(m)&&localModels().length>0&&!(usingGoose()&&!$('gooseCloud').checked);
 }
 // What happens to the next message — the same rules streamReply / chooseModel / hybrid.js apply.
 function where(){
  const m=model.value;
  if(!m)return {icon:'○',short:'модель не выбрана',cloud:false,text:'Модель не выбрана. Открой «Настроить ПК» и выбери модель — Железяка подскажет подходящую.'};
  if(m==='__auto'){
   // the same plan chooseModel() will use for the current draft and attachments (js/plan.js)
   const p=preview, prof=(window.QUALITY?.[planQuality()]||'').toLowerCase();
   if(!p)return {icon:'…',short:'авто · '+prof,cloud:false,text:'Авто: модель подбирается по запросу.'};
   if(p.error)return {icon:'⚠',short:'авто · '+p.error,cloud:false,text:p.error+' '+(p.replacement==='setup'?'Открой «Настроить ПК» или разреши облако для «Авто».':'')};
   const c=cloud(p.model)||!!p.hybrid, w=c?(p.hybrid?'гибрид':'в облаке'):'на этом ПК';
   const where=c?(p.hybrid?'Облако '+label(p.hybrid)+' пишет план и проверяет ответ, работает '+p.model+' на этом ПК.':'Запрос, недавние реплики, заметки и текст вложений уйдут в '+label(p.model)+'.'):'Запрос и вложения обработаются на этом ПК, в интернет не уйдут.';
   return {icon:c?(p.hybrid?'🤝':'☁'):'💻',short:'авто · '+prof+' · '+w+' → '+label(p.model),cloud:c,
    text:'Авто, профиль «'+QUALITY[planQuality()]+'», облако '+(planCloudAllowed()?'разрешено':'не разрешено')+'. Для этого запроса: '+label(p.model)+' — '+p.why.join('; ')+'. '+where+(p.background?' Задачу можно разделить на '+p.helpers+' помощников — кнопка ⇢ «Выполнить в фоне».':'')};
  }
  if(cloud(m))return {icon:'☁',short:'в облаке · '+label(m),cloud:true,
   text:label(m)+' — облачная модель. Запрос, недавние реплики, заметки и текст вложений уходят в интернет и расходуют лимит подписки.'};
  if(hybridOn(m)){
   const h=state.prefs.hybrid;
   return {icon:'🤝',short:'гибрид · '+label(h)+' → '+m,cloud:true,
    text:'Гибрид: '+label(h)+' в облаке пишет план и проверяет ответ, работу с файлами и инструментами делает '+m+' на этом ПК. Облако видит запрос, несколько последних реплик и итог — без заметок и содержимого файлов.'};
  }
  const engine=m.startsWith('e:')?' через '+label(m).split(' · ').at(-1):'';
  return {icon:'💻',short:'на этом ПК · '+(m.startsWith('e:')?label(m):m),cloud:false,
   text:'Запрос и вложения обрабатывает '+m.replace(/^e:[^:]+:/,'')+engine+' на этом ПК. В интернет они не уходят — кроме поиска, если попросишь найти что-то в интернете.'};
 }
 function draw(){
  if(!state)return;
  if(typeof refreshPlan==='function'&&model.value==='__auto'&&planKey()!==previewKey)setTimeout(refreshPlan,0);
  const w=where(), mode=typeof actionMode==='function'?actionMode():'normal', goose=usingGoose();
  const sync=typeof homeOn!=='undefined'&&homeOn;
  const ico={'💻':'monitor','☁':'cloud','🤝':'handshake'}[w.icon];
  line.replaceChildren(ico&&window.icon?icon(ico):element('span',w.icon,'ico'),element('span',w.short+' · '+actionText[mode]+(goose?' · Goose':'')+(sync?' · синхронизация':''),'what'),element('span','▾','more'));
  line.classList.toggle('cloud',w.cloud);
  line.title='Условия работы: нажми, чтобы посмотреть подробности и изменить';
  const p=[
   ['Где обрабатываются данные',w.text],
   ['Что можно делать',(typeof modeTips!=='undefined'?modeTips.get(mode):'')+(state.prefs.actionMode==='auto'?'':' Перед действием на ПК Железяка спросит, если в настройках так задано.')],
   ['Движок',goose?'Goose — экспериментальный агент, работает только с локальными моделями Ollama.':'Железяка — встроенный движок.']
  ];
  if(sync)p.push(['Синхронизация','Чаты и память копируются на твой сервер, чтобы были видны на ПК и ноуте (Настройки → Дом).']);
  const rows=p.map(([h,t])=>{const r=element('p','');r.append(element('b',h+'. '),t);return r});
  const how=element('p','Модель — вверху окна, режим действий и гибрид — ниже. Всё остальное — в настройках.','how');
  const adv=element('button','Расширенный вид');adv.type='button';adv.onclick=()=>setView('advanced');
  const all=element('button','Все настройки');all.type='button';all.onclick=()=>$('settings').click();
  const row=element('div','','row');row.append(adv,all);
  panel.replaceChildren(...rows,how,row);
 }
 function openPanel(open){
  panel.hidden=!open;line.setAttribute('aria-expanded',String(open));
  root.classList.toggle('condsOpen',open);
 }
 line.onclick=()=>{draw();openPanel(panel.hidden)};
 document.addEventListener('keydown',e=>{if(e.key==='Escape'&&!panel.hidden&&!document.querySelector('dialog[open]')){openPanel(false);line.focus()}});
 model.addEventListener('change',draw);
 // «Авто»: preview the plan for the current draft; recomputed when anything it depends on changes
 let preview=null, previewKey='', timer=0;
 function planKey(){return [model.value,planQuality(),planCloudAllowed(),state?.prefs?.hybrid,input.value.trim(),activeFiles().map(f=>f.name+(f.image?'#i':'')).join('|'),modelNames.join('|'),current?.engine].join('\n')}
 async function refreshPlan(){
  if(!state||model.value!=='__auto'){preview=null;previewKey='';return}
  const key=planKey();if(key===previewKey)return;previewKey=key;
  try{const p=await planRun(input.value.trim()||'привет',activeFiles());if(key===previewKey){preview=p;draw()}}catch{}
 }
 input.addEventListener('input',()=>{clearTimeout(timer);timer=setTimeout(refreshPlan,250)});


 // ---------- switching ----------
 async function setView(v){
  if(!state)return;
  const prior=state.prefs.view;
  apply(v);
  if(prior===v&&state.prefs.viewOffered)return;
  state.prefs.view=v;state.prefs.viewOffered=true;
  if(!await save()){state.prefs.view=prior;apply(prior==='simple'?'simple':'advanced')}
 }
 window.setView=setView;
 function apply(v){
  root.classList.toggle('simple',v==='simple');
  try{localStorage.zhView=v}catch{}
  if(v!=='simple')openPanel(false);
  offer.hidden=true;
  const sel=$('viewMode');if(sel)sel.value=v;
  draw();
 }
 // quick switch back from the advanced view
 const toSimple=element('button','Простой вид');toSimple.id='toSimple';toSimple.type='button';
 toSimple.title='Оставить только чат и строку условий. Модель и права не меняются.';
 toSimple.onclick=()=>setView('simple');
 $('modeBar').append(toSimple);
 // settings → «Основное»
 const general=document.querySelector('#prefPanes [data-pane=general]');
 if(general){
  const l=element('label','Вид окна');l.htmlFor='viewMode';
  const sel=document.createElement('select');sel.id='viewMode';
  sel.append(new Option('Простой — чат и строка условий','simple'),new Option('Расширенный — все переключатели','advanced'));
  sel.onchange=()=>setView(sel.value);
  general.querySelector('#swatches')?.after(l,sel);
 }

 // ---------- the first start and the update ----------
 (function wait(){
  if(typeof state==='undefined'||!state||connecting)return setTimeout(wait,150);
  window.viewReady=true;
  if(state.prefs.view==='simple'||state.prefs.view==='advanced'){apply(state.prefs.view);return}
  // A new profile opens simple. An updated one keeps its view and is offered the simple one once.
  let stored='';try{stored=localStorage.zhView||''}catch{}
  if(window.freshProfile){
   const v=stored==='advanced'?'advanced':'simple';setView(v);
   // 0.22: a new user in the simple view starts on «Авто» (balanced, this PC only)
   if(v==='simple'&&!state.model&&[...model.options].some(o=>o.value==='__auto')){model.value='__auto';model.dispatchEvent(new Event('change'))}
   return;
  }
  apply('advanced');
  if(state.prefs.viewOffered)return;
  offer.replaceChildren(element('span','Новое: простой вид — только чат и одна строка условий, остальное по клику. Модель и права не меняются.'));
  const yes=element('button','Попробовать');yes.type='button';yes.className='primary';yes.onclick=()=>setView('simple');
  const no=element('button','Не сейчас');no.type='button';no.onclick=()=>setView('advanced');
  offer.append(yes,no);offer.hidden=false;
 })();

 // ---------- empty screen: three examples that fill an editable draft ----------
 const ex=document.querySelector('#welcome .examples.simpleOnly');
 for(const b of ex?.querySelectorAll('button')||[])b.onclick=()=>{
  const t=b.dataset.example, old=input.value;
  // An existing draft is never wiped: the example goes in front of it.
  input.value=old.trim()?t+'\n'+old:t;
  resize();input.focus();input.setSelectionRange(t.length,t.length);
  if(b.dataset.attach&&!activeFiles().length&&!old.trim())$('fileInfo').textContent='Прикрепи документ скрепкой слева или перетащи файл в окно.';
 };

 window.drawConditions=draw;
})();
