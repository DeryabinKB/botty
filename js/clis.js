'use strict';
// 0.14.0 «Облачные по подписке»: Codex / Antigravity / Claude Code CLIs signed in through the browser (clis.go),
// plus «Войти в Ollama» for Ollama's own cloud models. Install and sign-in open a visible console window.
(()=>{
 const dlg=$('pcSetup'),rows=$('cliRows'),status=$('setupStatus');
 function button(text,primary,fn){const b=element('button',text);if(primary)b.className='primary';b.onclick=fn;return b}
 function row(title,state,detail,actions){
  const desc=element('div',title+' · '+state);
  if(detail)desc.append(element('small',detail));
  const acts=element('div','');acts.className='row';acts.append(...actions);
  const r=element('div','');r.className='row';r.append(desc,acts);return r;
 }
 async function load(){
  rows.textContent='Проверяю вход…';
  try{
   const info=await (await request('clis')).json();
   rows.replaceChildren();
   for(const c of info.clis){
    const state=!c.Installed?'не установлен':c.LoggedIn?'✓ вход выполнен':'установлен, вход не выполнен';
    const acts=[];
    if(!c.Installed&&c.CanInstall)acts.push(button('Установить',false,e=>install(c,e.target)));
    if(c.Installed&&!c.LoggedIn)acts.push(button('Войти · '+c.Account,true,()=>act('login',c.ID)));
    if(c.Installed&&c.LoggedIn)acts.push(button('Сменить аккаунт',false,()=>act('login',c.ID)));
    rows.append(row(c.Title,state,c.Detail||(c.Installed?'':'Официальный файл (адрес и SHA-256 из каталога winget), winget не нужен.'),acts));
   }
   rows.append(row('Ollama Cloud (GLM, Kimi, DeepSeek…)',info.ollama?'войди, чтобы появились облачные модели Ollama':'нужна Ollama',
    'Облачные модели Ollama с бесплатным лимитом — после входа обнови список моделей.',info.ollama?[button('Войти в Ollama',false,()=>act('login','ollama'))]:[]));
  }catch(e){rows.textContent='Не удалось проверить: '+e.message}
 }
 // Install streams progress into the row itself, so it is visible where the button was pressed.
 async function install(c,btn){
  // the button sits in an inner .row; the description is the first div of the outer row
  const line=btn.closest('#cliRows > .row').firstElementChild;let note=line.querySelector('small');
  if(!note){note=element('small','');line.append(note)}
  for(const b of rows.querySelectorAll('button'))b.disabled=true;
  try{
   const res=await request('clis',{method:'POST',body:JSON.stringify({op:'install',id:c.ID})});
   const reader=res.body.pipeThrough(new TextDecoderStream()).getReader();let buf='';
   for(;;){
    const r=await reader.read();if(r.done)throw new Error('Связь прервалась.');
    const lines=(buf+r.value).split('\n');buf=lines.pop();
    for(const l of lines){if(!l.trim())continue;const m=JSON.parse(l);
     if(m.error)throw new Error(m.error);
     if(m.done){note.textContent='Установлено. Теперь «Войти».';await load();refresh();return}
     note.textContent=m.label+(m.total>0?' · '+Math.floor(100*m.n/m.total)+'%':'');}
   }
  }catch(e){note.textContent='✕ '+e.message;for(const b of rows.querySelectorAll('button'))b.disabled=false}
 }
 // After «Войти» the sign-in finishes in the browser: re-check every few seconds for two minutes.
 let watching=0;
 function watchLogin(id){
  const my=++watching;let n=0;
  const tick=async()=>{
   if(my!==watching||!dlg.open||++n>20)return;
   try{const info=await (await request('clis')).json();const c=info.clis.find(x=>x.ID===id);
    if(c?.LoggedIn){await load();refresh();status.textContent='✓ Вход в '+c.Account+' выполнен — модели появились в списке.';return}}catch{}
   setTimeout(tick,6000);
  };
  setTimeout(tick,6000);
 }
 async function act(op,id){
  try{
   const res=await request('clis',{method:'POST',body:JSON.stringify({op,id})});
   status.textContent=(await res.json()).message||'';
   if(op==='login'&&id!=='ollama')watchLogin(id);
  }catch(e){status.textContent=e.message}
 }
 new MutationObserver(()=>{if(dlg.open)load()}).observe(dlg,{attributes:true,attributeFilter:['open']});
 $('setupRefresh').addEventListener('click',()=>{load();refresh()});
 $('cloudSetup').onclick=()=>{$('prefs').close();$('setupOpen').click()};
})();
