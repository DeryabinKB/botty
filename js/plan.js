'use strict';
// 0.22.0 (Claude): one execution plan for «Авто» (UX_PLAN.md, этап 3). Computed WITHOUT calling any model, from:
// the request, the attachment types, the real model list and capabilities, the quality profile, the cloud boundary and
// an explicit choice. chooseModel(), hybrid.js and the conditions line all read this same plan, so what is shown is what runs.
//   quality  (prefs.quality):    eco — local only, one executor, no cloud planning;
//                                balanced — simple requests → the fast model, hard ones → the stronger one;
//                                max — the strongest compatible model; divisible tasks → offer background helpers.
//   boundary (prefs.cloudAllow): false = nothing leaves this PC while on «Авто», whatever is signed in.
// Permissions for PC actions are separate (actionMode). An explicit model choice always wins over «Авто».
(()=>{
 const QUALITY={eco:'Экономный',balanced:'Сбалансированный',max:'Максимум качества'};
 const quality=()=>QUALITY[state?.prefs?.quality]?state.prefs.quality:'balanced';
 const cloudAllowed=()=>quality()!=='eco'&&state?.prefs?.cloudAllow===true;
 // parameters from the tag: gemma4:12b → 12, qwen3.5:0.8b → 0.8, gemma4:e4b → 4, unknown → 0
 const params=n=>{const m=/(?:^|[:\-_])e?(\d+(?:\.\d+)?)b(?:\b|-)/i.exec(n.replace(/^e:[^:]+:/,''));return m?parseFloat(m[1]):0};
 const local=n=>!isCloudModel(n);
 const W='(?![а-яёa-z0-9])';  // \b does not work with Cyrillic
 const divisible=t=>new RegExp('(?:^|\\s)(?:и|а)\\s+(?:отдельно|параллельно|ещё|также)'+W+'|чек-?лист[\\s\\S]{0,80}\\s(?:и|а также)\\s|по (?:каждому|каждой)'+W+'|(?:^|\\n)\\s*(?:\\d+[.)]|[-•])\\s+[\\s\\S]*\\n\\s*(?:\\d+[.)]|[-•])\\s+','i').test(t);
 function pool(){
  const cloudOk=cloudAllowed();
  return modelNames.filter(n=>n&&n!=='__auto'&&(local(n)||cloudOk));
 }
 // 0.22.1: which installed models fit this PC (/api/fit, the advisor's estimate). «The biggest local model» crashed
 // Ollama when it did not fit in memory. Cached for a minute and per model list.
 let fitCache=null, fitKey='', fitAt=0;
 async function fits(){
  const key=modelNames.join('|');
  if(fitCache&&key===fitKey&&Date.now()-fitAt<60000)return fitCache;
  try{fitCache=await (await request('fit')).json()}catch{fitCache=null}
  fitKey=key;fitAt=Date.now();return fitCache;
 }
 window.resetFit=()=>{fitCache=null};
 // 0.23: the cached estimate for one model (memory of the window, the largest window in video memory), or null.
 window.fitInfo=n=>fitCache?.[n]||null;
 window.loadFit=fits;
 async function fastAndSmart(list){
  const locals=list.filter(local).sort((a,b)=>params(a)-params(b));
  const p=state.prefs, fit=await fits();
  // unknown size (other engines) counts as fitting; without any estimate stay at mid-size models
  const ok=n=>fit?(!fit[n]||fit[n].fits):params(n)<=14;
  const usable=locals.filter(ok);
  // the user's own fast/smart pair wins when it fits the boundary
  const fast=list.includes(p.fast)?p.fast:(usable[0]||locals[0]||list[0]||'');
  const smart=list.includes(p.smart)?p.smart:(usable.at(-1)||locals[0]||list[0]||'');
  return {fast,smart,locals,fit};
 }
 // The plan for the next message. `text` and `files` exactly as send() will pass them.
 async function planRun(text='',files=[],signal){
  const why=[], q=quality(), images=files.some(f=>f.image), docs=files.some(f=>f.text);
  const hard=docs||text.length>500||(typeof hardTask!=='undefined'&&hardTask.test(text));
  const plan={auto:model.value==='__auto',quality:q,cloudAllow:cloudAllowed(),model:'',hybrid:'',helpers:0,background:false,why,error:'',replacement:'',cloudCalls:0};
  if(!plan.auto){
   plan.model=model.value;why.push('выбрана вручную');
  }else{
   const list=pool();
   if(!list.length){
    plan.error=modelNames.some(isCloudModel)&&!plan.cloudAllow?'На этом ПК нет локальной модели, а облако для «Авто» не разрешено.':'Нет ни одной модели для чата.';
    plan.replacement='setup';return plan;
   }
   const {fast,smart}=await fastAndSmart(list);
   if(q==='eco'){plan.model=fast;why.push('экономный режим — одна быстрая локальная модель')}
   else if(q==='max'){
    const clouds=list.filter(isCloudModel);
    plan.model=list.includes(state.prefs.smart)?state.prefs.smart:clouds.length?clouds.find(n=>/gemini(?!-fast)|gpt|claude/.test(n))||clouds[0]:smart;
    why.push('максимум качества — самая сильная доступная модель');
   }else{plan.model=hard?smart:fast;why.push(hard?'сложный запрос или файлы — модель посильнее':'короткий вопрос — быстрая модель')}
  }
  // pictures need a model that sees them: keep the choice when it can, else the first one that can (never a forbidden cloud)
  if(images){
   const sees=async n=>(await capsOf(n,signal)).includes('vision');
   if(!await sees(plan.model)){
    const candidates=plan.auto?pool():modelNames.filter(n=>n!=='__auto'&&(local(n)||!local(plan.model)));
    let alt='';for(const n of candidates)if(await sees(n)){alt=n;break}
    if(plan.auto&&alt){plan.model=alt;why.push('на фото — модель со зрением')}
    else{plan.error=(window.modelLabel?modelLabel(plan.model):plan.model)+' не видит изображения.';plan.replacement=alt;return plan}
   }
  }
  // hybrid: the cloud plans and reviews, a local model works — only across an allowed boundary
  const h=state.prefs.hybrid;
  if(h&&modelNames.includes(h)&&local(plan.model)&&(plan.auto?plan.cloudAllow&&q==='balanced':true)&&!(usingGoose()&&!$('gooseCloud').checked)){
   plan.hybrid=h;plan.cloudCalls=(docs||text.length>200||hard)?2:1;why.push('гибрид: план и проверка в облаке');
  }else if(isCloudModel(plan.model))plan.cloudCalls=1;
  // background helpers: only offered for a divisible task in «Максимум», never started from the chat by themselves
  if(plan.auto&&q==='max'&&divisible(text)){plan.background=true;plan.helpers=Math.min(4,Math.max(2,(text.match(/(?:^|\s)(?:и|а также|отдельно)(?=\s)|(?:^|\n)\s*(?:\d+[.)]|[-•])\s/g)||[]).length));why.push('задачу можно разделить — предложу помощников в фоне')}
  return plan;
 }
 function describe(p){
  if(p.error)return p.error;
  const name=n=>window.modelLabel?modelLabel(n):n;
  return (p.auto?'Авто · '+QUALITY[p.quality]+' → ':'')+name(p.model)+(p.hybrid?' + план и проверка '+name(p.hybrid):'')+(p.why.length?' ('+p.why.join('; ')+')':'');
 }
 window.planRun=planRun;window.planText=describe;window.QUALITY=QUALITY;window.planQuality=quality;window.planCloudAllowed=cloudAllowed;
 window.planDivisible=divisible;window.planFits=fits;window.planParams=params;
})();
