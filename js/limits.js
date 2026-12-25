'use strict';
// 0.15.7: subscription limits next to the model list when a cloud model is chosen (limits.go).
(()=>{
 const chip=element('span','');chip.id='limits';chip.hidden=true;
 $('refresh').after(chip);
 const isSub=n=>/^(bot|cli):/.test(n||'');
 let seq=0,timer=0;
 function target(){
  if(model.value==='__auto'&&state?.prefs){const f=state.prefs.fast,s=state.prefs.smart;return isSub(s)?s:isSub(f)?f:'';}
  return isSub(model.value)?model.value:'';
 }
 async function update(){
  const name=target(), my=++seq;
  if(!name){chip.hidden=true;return}
  try{
   const r=await (await request('cloudlimits?model='+encodeURIComponent(name))).json();
   if(my!==seq)return;
   if(!r.limits.length){chip.hidden=true;return}
   chip.hidden=false;
   const low=Math.min(...r.limits.map(l=>l.left));
   chip.className=low<=10?'bad':low<=30?'warn':'';
   chip.textContent='⏳ осталось: '+r.limits.map(l=>l.name+' '+l.left+'%').join(' · '); // remaining, not used (VS Code shows used)
   chip.title=modelLabel(name)+' — осталось (израсходовано = 100 − это число):\n'+r.limits.map(l=>{const d=new Date(l.resets);return l.name+': '+l.left+'%'+(l.resets?' · сброс '+(isNaN(d)?l.resets:d.toLocaleString('ru-RU',{weekday:'short',day:'2-digit',month:'2-digit',hour:'2-digit',minute:'2-digit'})):'')}).join('\n');
  }catch{if(my===seq)chip.hidden=true}
 }
 model.addEventListener('change',update);
 let seenModel='';
 setInterval(()=>{if(model.value!==seenModel){seenModel=model.value;update()}},700);
 // after every cloud answer the numbers change: re-read a few seconds later
 new MutationObserver(()=>{clearTimeout(timer);timer=setTimeout(update,4000)}).observe($('messages'),{childList:true});
 setInterval(update,5*60000);
 (function first(){if(typeof state==='undefined'||!state||!model.value)return setTimeout(first,1500);update()})();
 window.updateLimits=update;
})();
