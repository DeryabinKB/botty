'use strict';
(()=>{
 const dlg=$('pcSetup'),status=$('setupStatus'),bar=$('setupProgress'),cancel=$('setupCancel');
 const gib=n=>(n/2**30).toLocaleString('ru-RU',{maximumFractionDigits:1})+' ГиБ';
 let job=null,measured=null;
 function paint(s){
  if(measured?.Pick)s.Suggested=measured.Pick;
  const info=[s.Threads+' потоков CPU'];
  if(s.RAM)info.push('ОЗУ '+gib(s.RAM)+' · свободно '+gib(s.Free));
  if(s.ModelSpace!=null)info.push('для моделей свободно '+gib(s.ModelSpace));
  const cards=(s.Cards||[]).map(g=>g.Name+' · выделено '+gib(g.Dedicated));
  $('hardware').textContent=[info.join(' · '),...cards.length?cards:['Объём видеопамяти неизвестен']].join('\n');
  $('placement').textContent=(s.Running||[]).map(m=>m.Name+' · '+(m.size_vram>0?'на GPU '+gib(m.size_vram)+(m.Size>0?' из '+gib(m.Size):''):m.size_vram===0?'на CPU':'размещение неизвестно')).join('\n');
  $('setupService').textContent='1. Ollama · '+(s.Online?'на связи':s.Installed?'не запущена':'нет связи');
  $('setupStart').hidden=s.Online||!s.Installed;
  $('setupHelp').hidden=s.Online||!s.Windows;
  $('setupDownload').hidden=s.Online||!s.Windows;
  $('setupDownload').textContent=s.Downloaded?'Скачать заново · 2,1 ГБ':'Скачать Ollama · 2,1 ГБ';
  $('setupLaunch').hidden=s.Online||!s.Downloaded||!s.Windows;
  $('setupMeasure').disabled=!s.Online;
  $('setupHint').textContent=(measured?.Pick?'По замеру скорости лучше всего подходит '+measured.Pick+'.':s.Suggested?'Для старта по памяти ПК подходит '+s.Suggested+'.':'Недостаточно данных или ресурсов для уверенного выбора.')+
    (s.Online?'':' Сначала запусти Ollama.');
  const rows=$('setupModels');
  rows.replaceChildren();
  for(const [i,c] of s.Catalog.entries()){
   const have=s.Local?.includes(c.Name),low=!have&&s.ModelSpace!=null&&s.ModelSpace<c.GB*1e9+2**30;
   const desc=element('div',c.Name+' · '+c.GB.toLocaleString('ru-RU')+' ГБ');
   if(s.Suggested===c.Name)desc.append(element('strong','  ✓ Рекомендую'));
   const pred=measured?.Predictions?.find(p=>p.Name===c.Name);
   if(pred)desc.append(element('small','Ожидается ~'+Math.round(pred.TPS)+' ток/с · '+pred.Note));
   desc.append(element('small',['Лёгкая для слабых ПК и офисных ноутов','Чат, простые задачи, фото','Код, тексты, инструменты · видит картинки','Умнее, нужна видеокарта 10+ ГБ','Самая умная, для мощных ПК (16 ГБ видео, 32 ГБ ОЗУ)'][i]||''));
   const button=element('button',have?'Выбрать':low?'Мало места':'Скачать');
   button.dataset.name=c.Name;
   button.disabled=!s.Online||low;
   if(c.Name===s.Suggested)button.className='primary';
   button.onclick=()=>run(have?'choose':'pull',c.Name);
   const row=element('div','');row.className='row';row.append(desc,button);rows.append(row);
  }
 }
 async function check(signal){
  const s=await (await request('setup',{signal})).json();
  paint(s);
 }
 async function transfer(op,name,signal){
  const res=await request('setup',{method:'POST',signal,body:JSON.stringify({op,model:name})});
  const reader=res.body.pipeThrough(new TextDecoderStream()).getReader();
  let buf='';
  while(true){
   const {value,done}=await reader.read();
   if(done)throw new Error('Связь прервалась. Проверь состояние и повтори.');
   const lines=(buf+value).split('\n');buf=lines.pop();
   for(const line of lines){
    if(!line.trim())continue;
    const e=JSON.parse(line);
    if(e.error)throw new Error(e.error);
    if(e.measured){measured=e.measured;continue}
    if(e.done)return;
    status.textContent=e.label;
    if(e.total>0){
     bar.max=e.total;bar.value=e.n;
     status.textContent+=' · '+Math.floor(100*e.n/e.total)+'% · '+gib(e.n)+' из '+gib(e.total);
    }else bar.removeAttribute('value');
   }
  }
 }
 async function run(op,name){
  if(job||busy||installing)return;
  job=new AbortController();
  const {signal}=job;
  const buttons=[...dlg.querySelectorAll('button:enabled')].filter(b=>b!==cancel);
  for(const b of buttons)b.disabled=true;
  const long=['download','launch','pull','measure'].includes(op);
  cancel.hidden=bar.hidden=!long;bar.removeAttribute('value');
  status.textContent=long?'Подключаюсь…':'Проверяю…';
  let close=false;
  try{
   if(long)await transfer(op,name,signal);
   if(['refresh','start','choose','pull','measure'].includes(op))await refresh(op==='start');
   if(name){
    if(![...model.options].some(o=>o.value===name))throw new Error('Модель ещё не появилась. Нажми «Проверить снова».');
    preferredModel=model.value=state.model=name;
    if(!await save())throw new Error('Не удалось сохранить выбор модели.');
    close=true;
   }
   await check(signal);
   if(op==='measure'&&measured)status.textContent='Тестовая модель: '+measured.TPS.toFixed(1)+' ток/с, '+(measured.OnGPU>=0.9?'целиком на видеокарте':measured.OnGPU>0?'частично на видеокарте':'на процессоре')+'. Рекомендую '+measured.Pick+'.'+(measured.Removed?' Тестовую модель удалила, она была нужна только для замера.':'');
   else status.textContent=op==='download'?'Файл проверен. Теперь открой установщик.':op==='launch'?'Установщик запущен. Заверши установку и нажми «Проверить снова».':op==='start'?$('connection').textContent:'';
  }catch(e){status.textContent=signal.aborted?'Остановлено. Загрузку можно повторить.':e.message}
  finally{
   for(const b of buttons)b.disabled=false;
   cancel.hidden=bar.hidden=true;job=null;
   if(close){dlg.close();input.focus()}
  }
 }
 cancel.onclick=()=>job?.abort();
 dlg.oncancel=e=>{if(job){e.preventDefault();job.abort()}};
 $('setupClose').onclick=()=>dlg.close();
 $('setupRefresh').onclick=()=>run('refresh');
 $('setupStart').onclick=()=>run('start');
 $('setupDownload').onclick=()=>run('download');
 $('setupLaunch').onclick=()=>run('launch');
 $('setupMeasure').onclick=()=>run('measure');
 $('setupOpen').onclick=$('setupQuick').onclick=()=>{
  if(!state||busy||connecting||checkingEngine||saving||installing||reading)return;
  $('sidebar').classList.remove('open');
  dlg.showModal();dlg.scrollTop=0;run('info');
 };
 $('setupBench').onclick=()=>{dlg.close();$('benchOpen').click()};
 $('setupSpeech').onclick=()=>{dlg.close();showPrefsPane('voiceBlock')};
})();
