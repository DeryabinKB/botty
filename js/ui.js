'use strict';
// 0.15.0 (Claude) interface: themes, dialogs that close like dialogs, settings with sections, a calmer sidebar.
(()=>{
 // ---------- themes ----------
 const THEMES=[['','Зелёная'],['graphite','Графит'],['orange','Оранжевая на чёрном'],['crimson','Бордовая на чёрном'],['ocean','Океан']];
 function applyTheme(t){
  t=THEMES.some(([id])=>id===t)?t:'';
  if(t)document.documentElement.dataset.theme=t;else delete document.documentElement.dataset.theme;
  try{localStorage.zhTheme=t}catch{}
 }
 window.applyTheme=applyTheme;

 // ---------- dialogs: Esc (native), click on the dimmed background, a close button that stays in view ----------
 // A click counts only if it both starts and ends outside the window, so selecting text never closes it.
 // It goes through the `cancel` event, so dialogs busy with a download keep refusing exactly as with Esc.
 for(const dlg of document.querySelectorAll('dialog')){
  let downOutside=false;
  const outside=e=>{const r=dlg.getBoundingClientRect();return e.clientX<r.left||e.clientX>r.right||e.clientY<r.top||e.clientY>r.bottom};
  dlg.addEventListener('pointerdown',e=>{downOutside=e.target===dlg&&outside(e)});
  dlg.addEventListener('click',e=>{
   if(!(downOutside&&e.target===dlg&&outside(e)))return;
   const ev=new Event('cancel',{cancelable:true});
   if(dlg.dispatchEvent(ev))dlg.close();
  });
  const head=dlg.firstElementChild;
  if(head?.classList.contains('row'))head.classList.add('dlgHead');
 }

 // ---------- settings: sections on the left, one at a time, search ----------
 const prefs=$('prefs');
 const SECTIONS=[
  ['general','Основное','☺',null],
  ['models','Модели','◈',['modelBlock','cloudBlock']],
  ['tools','Инструменты','⚒',['permBlock','mcpBlock']],
  ['voice','Голос','🎤',['voiceBlock']],
  ['files','Файлы','🗀',['filesBlock']],
  ['home','Дом','⌂',['homeBlock']],
  ['daily','Повседневное','☀',['dailyBlock']],
  ['updates','Обновления','↻',['updates']]
 ];
 const head=prefs.firstElementChild, nav=element('nav',''), panes=element('div',''), foot=element('div','');
 nav.id='prefNav';panes.id='prefPanes';foot.id='prefFoot';
 const search=document.createElement('input');
 search.type='search';search.id='prefSearch';search.placeholder='Поиск в настройках';search.setAttribute('aria-label','Поиск в настройках');search.autocomplete='off';
 nav.append(search);
 const paneOf=new Map();
 for(const [id,title,icon,blocks] of SECTIONS){
  const pane=element('section','');pane.className='pane';pane.dataset.pane=id;pane.hidden=true;
  pane.append(element('h4',title,'paneTitle'));
  const b=element('button','');b.dataset.pane=id;b.append(element('span',icon,'ico'),document.createTextNode(title));
  b.onclick=()=>show(id);
  nav.append(b);panes.append(pane);paneOf.set(id,pane);
  for(const block of blocks||[]){
   const el=$(block);if(!el)continue;
   pane.append(el);
   if(el.tagName==='DETAILS'){
    el.open=true;el.classList.add('flat');
    const sum=el.querySelector('summary');
    sum?.addEventListener('click',e=>e.preventDefault()); // a heading now, not a toggle
    if(blocks.length===1&&sum)sum.classList.add('same'); // the section title already says it
   }
  }
 }
 // «Основное»: theme first, then everything that is not a section block, except the save row.
 const general=paneOf.get('general');
 const themeLabel=element('label','Тема оформления');themeLabel.htmlFor='theme';
 const theme=document.createElement('select');theme.id='theme';
 for(const [id,name] of THEMES)theme.append(new Option(name,id));
 const swatches=element('div','');swatches.id='swatches';
 for(const [id,name] of THEMES){
  const sw=element('button','');sw.className='swatch';sw.dataset.theme=id;sw.title=name;sw.setAttribute('aria-label',name);
  sw.onclick=()=>{theme.value=id;theme.onchange()};swatches.append(sw);
 }
 general.append(themeLabel,theme,swatches);
 for(const el of [...prefs.children]){
  if(el===head||el===nav||el===panes||el.id==='apply'||el.id==='prefError')continue;
  if(el.tagName==='DETAILS'&&el.id&&SECTIONS.some(s=>s[3]?.includes(el.id)))continue;
  general.append(el);
 }
 foot.append($('prefError'),$('apply'));
 const body=element('div','');body.id='prefBody';body.append(nav,panes);
 prefs.append(body,foot);
 prefs.classList.add('sectioned');
 theme.onchange=async()=>{
  applyTheme(theme.value);
  for(const s of swatches.children)s.classList.toggle('on',s.dataset.theme===theme.value);
  if(state&&!saving&&(state.prefs.theme||'')!==theme.value){state.prefs.theme=theme.value;await save()}
 };
 let currentPane='general';
 function show(id){
  currentPane=id;
  for(const [k,p] of paneOf)p.hidden=k!==id;
  for(const b of nav.querySelectorAll('button'))b.classList.toggle('on',b.dataset.pane===id);
  panes.scrollTop=0;
 }
 // Old code opened a details block by id; now it means «show that section».
 window.showPrefsPane=block=>{
  const sec=SECTIONS.find(([id,,,blocks])=>id===block||blocks?.includes(block));
  if(!prefs.open)$('settings').click();
  show(sec?sec[0]:'general');
  $(block)?.scrollIntoView?.({block:'nearest'});
 };
 search.oninput=()=>{
  const q=search.value.trim().toLowerCase();
  let first='';
  for(const [id,p] of paneOf){
   const hit=!q||p.textContent.toLowerCase().includes(q)||[...p.querySelectorAll('option')].some(o=>o.text.toLowerCase().includes(q));
   nav.querySelector(`button[data-pane=${id}]`).classList.toggle('dim',!hit);
   if(hit&&!first)first=id;
  }
  if(q&&first)show(first);
 };
 new MutationObserver(()=>{
  if(!prefs.open)return;
  search.value='';search.oninput();show(currentPane||'general');
  theme.value=state?.prefs?.theme||'';
  for(const s of swatches.children)s.classList.toggle('on',s.dataset.theme===theme.value);
 }).observe(prefs,{attributes:true,attributeFilter:['open']});
 show('general');

 // ---------- sidebar: rarely used tools as a compact icon row ----------
 const row=element('div','');row.id='toolRow';
 for(const id of ['showRecipes','apps','reminders','log','memory']){
  const b=$(id);if(!b)continue;
  const label=[...b.childNodes].filter(n=>n.nodeType===3).map(n=>n.textContent).join('').trim();
  b.title=label+(id==='memory'?' — заметки':'');b.setAttribute('aria-label',label);
  row.append(b);
 }
 $('setupOpen').before(row);

 // ---------- the hint line and mode tip: shorter, details on hover ----------
 const hint=document.querySelector('footer .hint');
 if(hint){hint.title=hint.textContent;hint.textContent='Enter — отправить · Shift+Enter — строка · Ctrl+Пробел — голос · наведи, чтобы увидеть все клавиши';}

 // apply the saved theme once the history has loaded
 (function wait(){if(typeof state==='undefined'||!state)return setTimeout(wait,200);applyTheme(state.prefs?.theme||'')})();
 // 0.16.5 debug log: page errors and failed requests go to <profile>\logs too.
 const report=t=>fetch('/api/log',{method:'POST',headers:{'X-Botti':'1','Content-Type':'application/json'},body:JSON.stringify({text:String(t).slice(0,3000)})}).catch(()=>{});
 window.addEventListener('error',e=>report('JS: '+e.message+' @ '+(e.filename||'').split('/').pop()+':'+e.lineno));
 window.addEventListener('unhandledrejection',e=>report('promise: '+(e.reason?.message||e.reason)));
 const plainRequest=request;
 request=async function(path,options){
  try{return await plainRequest(path,options)}
  catch(e){if(e.name!=='AbortError'&&path!=='log')report('request '+path+': '+e.message);throw e}
 };
 $('openLogs').onclick=async()=>{try{const r=await (await fetch('/api/log',{headers:{'X-Botti':'1'}})).json();$('updateMessage').textContent='Журнал: '+r.dir}catch(e){$('updateMessage').textContent=e.message}};
})();
