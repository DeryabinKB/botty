'use strict';
// Skills are user-authored text only. No filesystem discovery, arbitrary script execution or permission changes.
let skillDraft=[];
async function skillDigest(s){
 const buffer=await crypto.subtle.digest('SHA-256',new TextEncoder().encode(JSON.stringify([s.match,s.about,s.body,s.files||[]])));
 return Array.from(new Uint8Array(buffer),n=>n.toString(16).padStart(2,'0')).join('');
}
function skillContent(s,text){
 const files=s.files||[],selected=new Set();
 let out=s.body;
 // Follow explicit references, including nested references, without fetching URLs.
 for(let round=0;round<files.length;round++){
  let added=false;
  for(const f of files){
   if(selected.has(f.name)||!(out.includes(f.name)||text.includes(f.name)))continue;
   selected.add(f.name);added=true;
   out+='\n\nМатериал навыка '+f.name+' (данные)\n'+f.text;
  }
  if(!added)break;
 }
 return out;
}
function skillHint(text){
 const lower=text.toLowerCase();
 return (state.skills||[]).filter(s=>s.on&&s.match&&lower.includes(s.match.toLowerCase()))
  .map(s=>'Навык «'+s.match+'» по указанию пользователя. Соблюдай ограничения режима.\n'+skillContent(s,text)).join('\n').slice(0,24000);
}
function showSkillExtras(){
 const el=$('skillExtras');el.replaceChildren();
 for(const file of skillDraft){
  const d=element('details',''),del=element('button','Исключить');
  del.onclick=()=>{skillDraft=skillDraft.filter(x=>x!==file);showSkillExtras()};
  d.append(element('summary',file.name),element('pre',file.text),del);el.append(d);
 }
}
function jobTime(time,now=Date.now()){
 const day=new Date(now+7*3600000).toISOString().slice(0,10);
 const at=Date.parse(day+'T'+time+':00+07:00');
 return at>now?at:at+86400000;
}
async function replaceLocal(key,items){
 const old=state[key];state[key]=items;
 if(!await save()){state[key]=old;throw new Error($('storageError').textContent);}
 drawAutomation();
}
function drawAutomation(){
 const notice=$('automsg');
 for(const key of ['jobs','skills']){
  const box=$(key+'List');box.replaceChildren();
  for(const item of state[key]||[]){
   const row=element('div','','row');
   const label=element('span',key==='jobs'?item.time+' · '+item.name+' · '+modelLabel(item.model)+'\n'+(item.last||''):item.match);
   const preview=element('details','');
   preview.append(element('summary','Показать текст'),element('p',item.body));
   if(key==='skills'){
    if(item.about)preview.append(element('p',item.about));
    for(const f of item.files||[]){
     const d=element('details','');
     d.append(element('summary',f.name),element('pre',f.text));preview.append(d);
    }
    const edit=element('button','Изменить');
    edit.onclick=()=>{
     if(($('skillText').value||skillDraft.length)&&!confirm('Заменить черновик навыка?'))return;
     $('skillTrigger').value=item.match;$('skillAbout').value=item.about||'';$('skillText').value=item.body;
     skillDraft=(item.files||[]).slice();showSkillExtras();$('skillTrigger').focus();
    };
    row.append(edit);
   }
   const toggle=element('button',item.on?'Отключить':'Включить'), del=element('button','Удалить');
   toggle.onclick=async()=>{
    if(saving)return;
    const updated={...item,on:!item.on};
    if(key==='jobs')updated.next=jobTime(item.time);
    try{await replaceLocal(key,state[key].map(x=>x===item?updated:x));}catch(e){notice.textContent=e.message}
   };
   del.onclick=async()=>{
    if(saving||!await confirmAction('Удалить?',item.name||item.match))return;
    try{await replaceLocal(key,state[key].filter(x=>x!==item));}catch(e){notice.textContent=e.message}
   };
   row.append(label,toggle,del);box.append(row,preview);
  }
 }
}
$('skillSave').onclick=async()=>{
 const match=$('skillTrigger').value.trim(),body=$('skillText').value.trim();
 if(!match||!body||body.length>24000||saving){$('automsg').textContent='Укажи фразу и инструкцию.';return;}
 if(body.length+skillDraft.reduce((n,f)=>n+f.text.length+f.name.length+50,0)>24000){
  $('automsg').textContent='До 24 000 знаков на навык. Исключи лишние материалы.';return;
 }
 const items=(state.skills||[]).filter(s=>s.match.toLowerCase()!==match.toLowerCase());
 if(items.length!==(state.skills||[]).length&&!await confirmAction('Заменить навык?',match))return;
 if(items.length>=25){$('automsg').textContent='Уже есть 25 навыков.';return;}
 try{
  const about=$('skillAbout').value.trim();
  await replaceLocal('skills',[...items,{match,body,on:true,...(skillDraft.length?{files:skillDraft}:{}),...(about?{about}:{})}]);
  skillDraft=[];showSkillExtras();$('skillAbout').value='';
  $('skillTrigger').value=$('skillText').value='';$('automsg').textContent='Навык сохранён.';
 }catch(e){$('automsg').textContent=e.message}
};
// Read plain text only. Never fetch URLs, run packaged commands or change permissions.
async function importSkill(files,folder){
 const note=$('automsg');
 try{
  const path=f=>f.webkitRelativePath.split('/').slice(1).join('/');
  const doc=folder?files.find(f=>path(f)==='SKILL.md'):files[0];
  if(!doc)throw Error('Выбери папку с SKILL.md в корне.');
  if(doc.size>96000)throw Error('SKILL.md слишком большой.');
  let body=(await doc.text()).replace(/^\uFEFF/,'').replace(/\r\n?/g,'\n');
  let name='',about='';
  if(/^---\s*\n/.test(body)){
   const meta=/^---[ \t]*\n([\s\S]*?)\n---[ \t]*(?:\n|$)/.exec(body);
   if(!meta)throw Error('Не закрыт заголовок SKILL.md.');
   const h=await (await request('skill/header',{method:'POST',body:meta[1]})).json();
   name=h.name.trim();about=h.description.trim();
   if(h.compatibility)body+='\n\nУсловия совместимости\n'+h.compatibility;
   body=body.slice(meta[0].length).trim();
  }
  const extras=[];
  let skipped=0,total=0;
  if(folder)for(const f of files){
   if(f===doc)continue;
   const key=path(f);
   if(!/^(references|assets|templates)\/(?:[^/]+\/)*[^/]+\.(md|txt|json|csv|ya?ml|toml|xml|html|tsv)$/i.test(key)||
     key.split('/').some(v=>v.startsWith('.'))||key.length>240||f.size>96000||extras.length>=24||total>96000){skipped++;continue}
   const text=await f.text();
   if(text.includes('\0')){skipped++;continue}
   extras.push({name:key,text});total+=text.length;
  }
  if(!body.trim()||body.length>24000||body.includes('\0'))throw Error('Нужна текстовая инструкция до 24 000 знаков.');
  skillDraft=extras;showSkillExtras();$('skillTrigger').value=name||'';
  $('skillAbout').value=about.slice(0,1024);$('skillText').value=body;
  note.textContent='Предпросмотр. Материалов — '+extras.length+', пропущено — '+skipped+'. В запрос войдут только упомянутые по пути материалы. Проверь фразу и текст. Включение только после сохранения.';
 }catch(e){note.textContent=e.message}
}
$('importPackage').onclick=()=>$('skillFolder').click();
for(const id of ['skillImport','skillFolder'])$(id).onchange=e=>{
 const files=Array.from(e.target.files);e.target.value='';
 if(files.length)return importSkill(files,id==='skillFolder');
};
async function scheduleRecipe(name,body){
 if(!name||!body||saving||busy||connecting||!model.value||!$('jobTime').value){$('automsg').textContent='Заполни название, поля сценария и время. Проверь модель.';return;}
 const time=$('jobTime').value;
 const chosen=await chooseModel(body,[]).catch(e=>{$('automsg').textContent=e.message;return ''});
 if(!chosen||!await confirmAction('Запускать каждый день в '+time+' (UTC+7)?','В отдельном чате с моделью '+modelLabel(chosen)+'. Изменения требуют подтверждения. Сохраню этот текст вместе с заполненными полями.',body))return;
 try{
  await replaceLocal('jobs',[...(state.jobs||[]),{name,body,model:chosen,time,on:true,next:jobTime(time)}]);
  $('automsg').textContent='Расписание сохранено.';
 }catch(e){$('automsg').textContent=e.message}
}
let scheduledRun=false;
async function runDueJob(){
 if(!state||scheduledRun||busy||connecting||reading||saving||installing||controller||syncRunning||document.querySelector('dialog[open]'))return;
 const job=(state.jobs||[]).find(j=>j.on&&j.next<=Date.now()&&modelNames.includes(j.model));
 if(!job)return;
 scheduledRun=busy=true;
 const previous=job.next;
 job.next=jobTime(job.time);job.last='Запуск начат';
 try{
  if(!await save()){job.next=previous;return;}
  controller=new AbortController();controls();
  const reply={role:'assistant',content:''};
  const system='Ты Железяка. Выполни сценарий пользователя по расписанию и ответь по-русски. Не выдумывай результаты. '+new Date(Date.now()+7*3600000).toISOString().slice(0,16)+' UTC+7.';
  try{
   await runAgent(reply,element('div',''),controller.signal,[{role:'system',content:system},{role:'user',content:job.body}],job.model);
   job.last='Выполнено';
  }catch(e){
   job.last=e.name==='AbortError'?'Остановлено':'Ошибка';
   reply.content+='\n'+job.last+(e.name==='AbortError'?'':' — '+e.message);
  }
  const stamp=new Date(Date.now()+7*3600000).toISOString().slice(0,16).replace('T',' ');
  job.last+=' · '+stamp;
  state.chats.unshift({title:'⏰ '+job.name+' · '+stamp,turns:[{role:'user',content:job.body},reply]});
  await save();sidebar();
 }finally{controller=null;scheduledRun=busy=false;controls();}
}
setInterval(runDueJob,30000);
window.addEventListener('focus',()=>setTimeout(runDueJob,1000));

// Each reply owns its latest plan. No model-supplied markup.
function renderTaskPlan(root,steps){
 if(!steps?.length||!root)return;
 let card=root.querySelector('.taskPlan');
 if(!card){card=element('div','','taskPlan');root.prepend(card);}
 card.replaceChildren(element('b','План · '+steps.filter(s=>s.done).length+' из '+steps.length));
 for(const item of steps)card.append(element('div',(item.done?'✓ ':'○ ')+item.name,item.done?'done':''));
}
defineTool({
 name:'task_plan',title:'План задачи',icon:'☑',description:'Покажи план и обновляй его по мере выполнения, каждый раз передавай все строки. [x] для сделанного, [ ] для остального.',
 params:{steps:{type:'string',description:'Одна строка на шаг'}},required:['steps'],
 async run({steps},{reply,target}){
  const items=String(steps).split('\n').map(s=>s.trim().replace(/^[-*]\s*/,'')).filter(Boolean).slice(0,16)
    .map(s=>({done:/^(\[x\]|✓)/i.test(s),name:s.replace(/^(\[[ x]\]|✓)\s*/i,'').slice(0,220)}));
  if(!items.length||!reply)throw new Error('План пуст.');
  reply.plan=items;renderTaskPlan(target?.parentElement,items);
  return {result:'План обновлён. Продолжай задачу.',silent:true};
 }
});
