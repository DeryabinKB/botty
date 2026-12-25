'use strict';
// 0.16.0 «Подобрать модели»: 2–3 models for this PC from the live catalogs (advisor.go), with what each is for.
(()=>{
 const host=element('div','');host.id='advice';
 $('setupMeasure').closest('.row').after(host);
 const btn=element('button','🔎 Подобрать модели');btn.id='adviseBtn';btn.className='primary';
 $('setupMeasure').before(btn);
 const CAP={vision:'👁 видит картинки',tools:'🛠 инструменты',thinking:'💭 размышляет',audio:'🎧 понимает звук'};
 const ENG={ollama:'Ollama',lemonade:'🍋 Lemonade',litert:'⚡ LiteRT'};
 // 0.23: the context window costs video memory too — the choice changes which models stay fast.
 const ctxSel=element('select','');ctxSel.id='adviseCtx';ctxSel.title='Сколько текста модель держит в голове. Больше окно — больше видеопамяти.';
 for(const [v,t] of [[8192,'контекст 8K — короткие чаты'],[16384,'контекст 16K — обычно'],[24576,'контекст 24K — длинные файлы']])ctxSel.append(new Option(t,v));
 ctxSel.value='16384';ctxSel.onchange=()=>{ctxSel.dataset.touched='1'};
 btn.after(ctxSel);
 // 0.23.1: what the window is and which one to pick (the user asked for the theory right here).
 const ctxHelp=element('details','');ctxHelp.id='adviseCtxHelp';
 ctxHelp.append(element('summary','Что такое контекст и какой выбрать?'));
 for(const t of [
  'Контекст — рабочая память модели: сколько текста она видит за раз. Туда входит всё: твоё сообщение, история чата, файлы, результаты инструментов и сам ответ. Что не влезло — модель не видит.',
  '1K токенов ≈ 2–3 тысячи символов русского текста (полторы страницы). 8K ≈ 10 страниц, 16K ≈ 20, 24K ≈ 30.',
  'Каждый 1K окна занимает видеопамять (у средних моделей ≈0,1–0,15 ГБ). Пока модель с окном целиком в видеопамяти — быстро; не влезла — часть уходит в ОЗУ, и скорость падает в разы.',
  'В чате окно подбирается само под каждое сообщение. Здесь выбор значит, под какую нагрузку подбирать модели: в основном болтаешь — 8K (предложу модели покрупнее), не знаешь — 16K, часто кидаешь файлы и PDF — 24K (предложу те, что не будут тормозить на больших документах).'
 ])ctxHelp.append(element('p',t));
 $('setupMeasure').closest('.row').after(ctxHelp);
 const gbs=x=>x.toLocaleString('ru-RU',{maximumFractionDigits:1});
 const kTok=n=>n>=1024?Math.floor(n/1024)+'K':String(n);
 const nameFor=m=>m.engine==='ollama'?m.id:m.engine==='lemonade'?'e:lemonade:'+m.id:'e:litert:'+m.id;
 let busyAdv=false;
 async function stream(path,body,note){
  const res=await request(path,{method:'POST',body:JSON.stringify(body)});
  const reader=res.body.pipeThrough(new TextDecoderStream()).getReader();let buf='';
  for(;;){
   const r=await reader.read();if(r.done)throw new Error('Связь прервалась.');
   const lines=(buf+r.value).split('\n');buf=lines.pop();
   for(const l of lines){if(!l.trim())continue;const e=JSON.parse(l);
    if(e.error)throw new Error(e.error);if(e.done)return;
    note.textContent=e.label+(e.total>0?' · '+Math.floor(100*e.n/e.total)+'%':'');}
  }
 }
 async function useModel(name,role){
  await refresh();
  if(![...model.options].some(o=>o.value===name))throw new Error('Модель ещё не появилась в списке — нажми «Проверить снова».');
  if(role==='Быстрая')state.prefs.fast=name;
  else if(role==='Умная')state.prefs.smart=name;
  else{preferredModel=model.value=state.model=name;}
  await save();
 }
 function card(a){
  const m=a.Model, box=element('div','');box.className='adviceCard';
  const head=element('div','');head.append(element('b',a.Role+': '),element('span',m.label||m.id));
  box.append(head);
  box.append(element('small',(m.source==='hf'?'🤗 Hugging Face → Ollama':ENG[m.engine])+' · '+gbs(m.gb)+' ГБ'+(a.KVGB?' + '+gbs(a.KVGB)+' ГБ на контекст':'')+' · ~'+a.TPS+' ток/с'+(a.InVRAM?' · целиком в видеопамяти':' · часть в ОЗУ')+(m.have?' · уже скачана':'')+(m.bench?' · твой тест: '+m.bench+'%':'')));
  if(m.engine==='ollama')box.append(element('small',a.MaxCtx?'Влезает в видеопамять с контекстом до '+kTok(a.MaxCtx)+'.':'Даже с маленьким контекстом не влезает в видеопамять целиком — будет медленнее.'));
  if(a.Why)box.append(element('p',a.Why));
  const caps=(m.caps||[]).map(c=>CAP[c]).filter(Boolean);
  if(caps.length)box.append(element('small',caps.join(' · ')));
  if(m.desc)box.lastChild.title=m.desc;
  const note=element('small','');const row=element('div','');row.className='row';
  const label=a.Role==='Быстрая'?'Сделать быстрой':a.Role==='Умная'?'Сделать умной':'Выбрать';
  const act=element('button',m.have?label:'Скачать'+(m.gb?' ('+gbs(m.gb)+' ГБ)':''));act.className=a.Role==='Основная'?'primary':'';
  act.onclick=async()=>{
   if(busyAdv)return;busyAdv=true;act.disabled=true;
   try{
    if(!m.have){
     if(m.engine==='ollama')await stream('setup',{op:'pull',model:m.id},note);
     else await stream('engines',{op:'pull',id:m.engine,model:m.id},note);
     m.have=true;
    }
    await useModel(nameFor(m),a.Role);
    note.textContent='✓ Готово: '+(a.Role==='Быстрая'?'быстрая модель для «Авто»':a.Role==='Умная'?'умная модель для «Авто»':'выбрана в чате');
    act.textContent=label;
   }catch(e){note.textContent='✕ '+e.message}
   finally{busyAdv=false;act.disabled=false}
  };
  row.append(act,note);box.append(row);
  return box;
 }
 btn.onclick=async()=>{
  if(busyAdv)return;busyAdv=true;btn.disabled=true;
  host.replaceChildren(element('p','Смотрю свежие каталоги моделей (Ollama, Hugging Face, Lemonade, LiteRT) и прикидываю скорость и память на этом ПК…'));
  // state loads after this script: take the saved choice on the first click, then remember changes
  if(!ctxSel.dataset.touched&&[8192,16384,24576].includes(state.prefs?.adviseCtx))ctxSel.value=String(state.prefs.adviseCtx);
  else if(state.prefs&&state.prefs.adviseCtx!==Number(ctxSel.value)){state.prefs.adviseCtx=Number(ctxSel.value);save();}
  try{
   const r=await (await request('advisor?ctx='+ctxSel.value)).json();
   host.replaceChildren();
   if(!r.Measured)host.append(element('p','Скорость прикинута по видеокарте. Нажми «⚡ Замерить скорость» — оценка станет точной.'));
   if(r.Note)host.append(element('p',r.Note));
   for(const a of r.Picks||[])host.append(card(a));
   if(!(r.Picks||[]).length)host.append(element('p','Подходящих моделей не нашлось.'));
   if((r.More||[]).length){
    const more=element('details','');more.className='adviceMore';
    more.append(element('summary','Ещё варианты ('+r.More.length+') — для сравнения'));
    for(const a of r.More)more.append(card(a));
    host.append(more);
   }
   host.append(element('p','Скорость — прогноз. Проверить на деле: «Бенчмарк» → «Полный тест модели».'));
  }catch(e){host.replaceChildren(element('p','✕ '+e.message))}
  finally{busyAdv=false;btn.disabled=false}
 };
})();
