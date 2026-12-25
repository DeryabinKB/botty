'use strict';
// 0.22.1 (Claude): show what is going on while a reply is pending («не видно, когда что-то происходит»).
// callModel / runTool report a phase; the pending reply shows animated dots, the phase and the seconds it takes.
// Phases: wait (request sent), load (a local model is being loaded into memory — no first byte yet),
// think (the model streams its reasoning), write (text arrives — the indicator steps aside), tool (an action runs).
(()=>{
 let phase={kind:'',model:'',since:0,last:0,tool:''};
 window.modelPhase=(kind,model='',tool='')=>{
  const now=Date.now();
  if(kind==='write'){phase.last=now;if(phase.kind==='write')return}
  if(kind!==phase.kind||model!==phase.model)phase={kind,model,since:now,last:kind==='write'?now:phase.last,tool};
 };
 const name=m=>window.modelLabel?modelLabel(m).replace(/^[☁🔐] /u,''):m;
 function text(){
  const s=Math.round((Date.now()-phase.since)/1000), t=s>=2?' · '+s+' с':'';
  switch(phase.kind){
   case 'wait':{
    const local=phase.model&&!isCloudModel(phase.model)&&!phase.model.startsWith('e:');
    if(local&&s>=3)return 'Загружаю '+name(phase.model)+' в память'+t+(s>=20?' — первый запуск модели бывает долгим':'');
    return (phase.model&&isCloudModel(phase.model)?'Жду ответ '+name(phase.model):'Отправляю запрос'+(phase.model?' в '+name(phase.model):''))+t;
   }
   case 'think':return name(phase.model)+' размышляет'+t;
   case 'tool':return 'Выполняю: '+phase.tool+t;
   case 'write':return 'Пишет';
   default:return 'Думаю'+t;
  }
 }
 // Attach to a pending reply; returns stop(). Hidden while text is streaming, back when it pauses.
 window.startActivity=target=>{
  const box=element('div','','activity');box.setAttribute('role','status');box.setAttribute('aria-live','polite');
  const dots=element('span','','dots');dots.append(element('i',''),element('i',''),element('i',''));
  const label=element('span','');box.append(dots,label);
  target.after(box);
  phase={kind:'',model:'',since:Date.now(),last:0,tool:''};
  const tick=()=>{
   const streaming=phase.kind==='write'&&Date.now()-phase.last<1500;
   box.hidden=streaming;
   if(!streaming)label.textContent=phase.kind==='write'?'Пишет':text();
   if(/^(Думаю…|Думаю)$/.test(target.textContent))target.textContent='';
  };
  tick();const timer=setInterval(tick,500);
  return ()=>{clearInterval(timer);box.remove();phase={kind:'',model:'',since:0,last:0,tool:''}};
 };
})();
