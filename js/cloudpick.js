'use strict';
// 0.15.7 «Облачные модели»: which model and reasoning level the subscriptions use (cloudopts.go, llm-bridge).
// Applies to both ☁ server bots and 🔐 signed-in CLIs; empty = the provider's default.
(()=>{
 const ROWS=[['gpt','GPT',true],['gemini','Gemini',false],['geminiFast','Gemini быстрый',false],['claude','Claude',true]];
 const LEVEL={low:'low — быстро',medium:'medium',high:'high — вдумчиво',xhigh:'xhigh — очень вдумчиво',max:'max — максимум'};
 const box=element('div','');box.id='cloudPicks';
 $('cloudBlock').append(element('p','Модель и уровень рассуждения для подписок (и для ☁ ботов, и для 🔐 входа). Пусто — как по умолчанию у сервиса.'),box);
 let opts={gpt:{models:[],efforts:{}},gemini:{models:[],efforts:{}},claude:{models:[],efforts:{}}};
 function merge(info){
  for(const src of [info.server||{},info.local||{}])for(const k of ['gpt','gemini','claude']){
   const o=src[k];if(!o)continue;
   for(const m of o.models||[])if(!opts[k].models.includes(m))opts[k].models.push(m);
   for(const [m,l] of Object.entries(o.efforts||{}))opts[k].efforts[m]=[...new Set([...(opts[k].efforts[m]||[]),...l])];
  }
 }
 function draw(){
  box.replaceChildren();
  const cfg=state?.prefs?.cloud||{};
  for(const [key,title,hasLevel] of ROWS){
   const kind=key==='geminiFast'?'gemini':key, o=opts[kind];
   const row=element('div','');row.className='row cloudRow';
   row.append(element('span',title));
   const m=document.createElement('select');m.id='cloud_'+key;m.className='small';
   m.append(new Option('по умолчанию',''),...o.models.map(x=>new Option(x,x)));
   m.value=o.models.includes(cfg[key]?.model)?cfg[key].model:'';
   row.append(m);
   let e=null;
   if(hasLevel){
    e=document.createElement('select');e.id='cloud_'+key+'_effort';e.className='small';
    const levels=o.efforts[m.value]||o.efforts['*']||(m.value?[]:['low','medium','high','xhigh']);
    e.append(new Option('уровень по умолчанию',''),...levels.map(x=>new Option(LEVEL[x]||x,x)));
    e.value=levels.includes(cfg[key]?.effort)?cfg[key].effort:'';
    e.disabled=false; // 0.16.4: a level alone works (the provider's default model at that level)
    row.append(e);
   }
   const change=async()=>{
    if(!state||saving)return;
    const next={...(state.prefs.cloud||{})};
    next[key]=m.value||(e&&e.value)?{model:m.value||(kind==='claude'?'default':''),effort:e?.value||''}:undefined;
    if(!next[key]?.model&&!next[key]?.effort)delete next[key];
    state.prefs.cloud=next;await save();draw();
   };
   m.onchange=change;if(e)e.onchange=change;
   if(!o.models.length)row.append(element('small',kind==='claude'?'нужен вход в Claude Code':'список появится, когда подключены боты или вход'));
   box.append(row);
  }
 }
 async function load(){
  try{merge(await (await request('cloudopts')).json())}catch{}
  draw();
 }
 new MutationObserver(()=>{if($('prefs').open)load()}).observe($('prefs'),{attributes:true,attributeFilter:['open']});
 // what to send with a request to a cloud model
 window.cloudPickFor=name=>{
  const cfg=state?.prefs?.cloud||{};
  const key=/gemini-fast$/.test(name)?'geminiFast':/gemini$/.test(name)?'gemini':/gpt$/.test(name)?'gpt':/claude$/.test(name)?'claude':'';
  const p=key&&cfg[key];
  return p&&(p.model||p.effort)?{model:p.model||'',...(p.effort?{effort:p.effort}:{})}:null;
 };
 // 0.16.1: the same choice at the top, next to the model list, for the cloud model in use.
 const qm=document.createElement('select'),qe=document.createElement('select');
 qm.id='quickPick';qe.id='quickEffort';qm.title='Модель подписки';qe.title='Уровень рассуждения';
 qm.hidden=qe.hidden=true;
 $('refresh').after(qm,qe);
 const keyOf=n=>/gemini-fast$/.test(n)?'geminiFast':/gemini$/.test(n)?'gemini':/gpt$/.test(n)?'gpt':/claude$/.test(n)?'claude':'';
 async function quick(){
  const name=model.value, key=/^(bot|cli):/.test(name)?keyOf(name):'';
  if(!key){qm.hidden=qe.hidden=true;return}
  try{merge(await (await request('cloudopts')).json())}catch{}
  const kind=key==='geminiFast'?'gemini':key, o=opts[kind], cfg=state?.prefs?.cloud?.[key]||{};
  qm.replaceChildren(new Option('модель: по умолчанию',''),...o.models.map(x=>new Option(x,x)));
  qm.value=o.models.includes(cfg.model)?cfg.model:'';
  const levels=o.efforts[qm.value]||o.efforts['*']||(kind==='gemini'?[]:['low','medium','high','xhigh']);
  qe.replaceChildren(new Option('уровень: по умолчанию',''),...levels.map(x=>new Option(x,x)));
  qe.value=levels.includes(cfg.effort)?cfg.effort:'';
  qm.hidden=!o.models.length;qe.hidden=!levels.length||kind==='gemini';
 }
 async function setQuick(){
  const key=keyOf(model.value);if(!key||!state||saving)return;
  const next={...(state.prefs.cloud||{})};
  const kind=key==='geminiFast'?'gemini':key;
  if(qm.value||qe.value)next[key]={model:qm.value||(kind==='claude'?'default':''),effort:qe.value||''};else delete next[key];
  if(!next[key]?.model&&!next[key]?.effort)delete next[key];
  state.prefs.cloud=next;await save();quick();
 }
 qm.onchange=setQuick;qe.onchange=setQuick;
 model.addEventListener('change',quick);
 // the model can also change without a «change» event (Авто, refresh, a new chat): keep the pickers in step
 let shownFor='';
 setInterval(()=>{if(model.value!==shownFor){shownFor=model.value;quick()}},700);
 (function first(){if(typeof state==='undefined'||!state||!model.value)return setTimeout(first,1500);quick()})();
 window.quickCloud=quick;
})();
