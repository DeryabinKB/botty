'use strict';
// 0.14.0 «Настроить ПК» → «Другие движки»: LiteRT-LM, Lemonade, LM Studio, llama.cpp (engines.go).
// The server decides what fits this PC and what may be installed; the page only shows it and sends fixed ops.
(()=>{
 const dlg=$('pcSetup'),rows=$('engineRows'),status=$('setupStatus'),bar=$('setupProgress');
 let job=null;
 const gib=n=>n.toLocaleString('ru-RU',{maximumFractionDigits:1})+' ГБ';
 function button(text,primary,fn){const b=element('button',text);if(primary)b.className='primary';b.onclick=fn;return b}
 function paint(list){
  rows.replaceChildren();
  for(const e of list){
   const desc=element('div',e.Icon+' '+e.Name+' · '+(e.Running?'работает'+(e.Models?.length?' · моделей: '+e.Models.length:' · моделей нет'):e.Installed?'установлен, не запущен':'не установлен'));
   if(e.Recommend)desc.append(element('strong','  ✓ Подходит лучше всего'));
   desc.append(element('small',e.Note));
   for(const w of e.Why||[]){const s=element('span',(e.OK?'• ':'✕ ')+w,'why'+(e.OK?'':' bad'));desc.append(s)}
   const acts=element('div','');acts.className='row';
   if(!e.Installed&&e.CanInstall)acts.append(button('Установить',e.Recommend,()=>act('install',e)));
   if(e.Installed&&!e.Running&&e.Starts)acts.append(button('Запустить',true,()=>act('start',e)));
   if(e.ID==='litert'&&e.Installed&&e.Catalog){
    const pick=document.createElement('select');pick.setAttribute('aria-label','Модель для LiteRT');
    for(const m of e.Catalog){const o=new Option(m.Title+' · '+gib(m.GB)+(m.Name===e.Suggested?' ✓':''),m.Name);if(e.Models?.includes(m.Name))o.text+=' (есть)';pick.append(o)}
    pick.value=e.Suggested||e.Catalog[0].Name;
    acts.append(pick,button('Скачать модель',false,()=>act('pull',e,pick.value)));
   }
   if(e.ID==='lemonade'&&e.Running)acts.append(button('Каталог моделей',false,()=>act('open',e)));
   const row=element('div','');row.className='row';row.append(desc,acts);rows.append(row);
  }
  for(const b of rows.querySelectorAll('button,select'))b.disabled=!!job;
 }
 async function load(){
  try{paint(await (await request('engines')).json())}
  catch(e){rows.textContent='Не удалось проверить движки: '+e.message}
 }
 async function act(op,e,model){
  if(job)return;
  job=new AbortController();
  for(const b of rows.querySelectorAll('button,select'))b.disabled=true;
  bar.hidden=false;bar.removeAttribute('value');status.textContent=e.Name+': начинаю…';
  try{
   const res=await request('engines',{method:'POST',signal:job.signal,body:JSON.stringify({op,id:e.ID,model:model||''})});
   const reader=res.body.pipeThrough(new TextDecoderStream()).getReader();let buf='',done=false;
   while(!done){
    const r=await reader.read();
    if(r.done)throw new Error('Связь прервалась. Нажми «Проверить снова».');
    const lines=(buf+r.value).split('\n');buf=lines.pop();
    for(const line of lines){
     if(!line.trim())continue;
     const m=JSON.parse(line);
     if(m.error)throw new Error(m.error);
     if(m.done){done=true;break}
     status.textContent=e.Name+': '+m.label;
     if(m.total>0){bar.max=m.total;bar.value=m.n}else bar.removeAttribute('value');
    }
   }
   status.textContent=e.Name+': '+({install:e.ID==='lemonade'?'установщик открыт — заверши установку и нажми «Проверить снова».':'установлено.',start:'запущен.',pull:'модель скачана.',open:'открыл каталог в браузере.'}[op]);
   await refresh();
  }catch(err){status.textContent=job.signal.aborted?'Остановлено.':e.Name+': '+err.message}
  finally{job=null;bar.hidden=true;await load()}
 }
 new MutationObserver(()=>{if(dlg.open)load()}).observe(dlg,{attributes:true,attributeFilter:['open']});
 $('setupRefresh').addEventListener('click',()=>load());
 $('setupCancel').addEventListener('click',()=>job?.abort());
})();
