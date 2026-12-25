'use strict';
// A saved profile is local. Each task keeps a copy of the instructions and limits
// the user actually chose. The planner can pick a built-in role, never new permissions.
const workerProfiles=(()=>{
 const roles=[
  ['general','Универсальный','Следуй поручению и отделяй наблюдения от предположений.'],
  ['qa','QA-инженер','Составь проверки с приоритетами, предусловиями, воспроизводимыми шагами и ожидаемым результатом. Включи граничные и негативные случаи. Отмечай пробелы в требованиях.'],
  ['review','Ревью кода','Проверь корректность, возможные регрессии, обработку ошибок и достаточность тестов. Для каждой находки укажи место, последствия и способ воспроизведения.'],
  ['developer','Разработчик','Предложи минимальное изменение кода с учётом текущих интерфейсов. Укажи затрагиваемые файлы и проверки. Не утверждай, что применил патч или запускал тесты.'],
  ['analysis','Аналитик','Сопоставь данные, выдели противоречия и приведи основания выводов со ссылками на предоставленные материалы. Отметь, каких данных не хватает.'],
  ['editor','Редактор','Подготовь ясный связный текст для адресата, сохрани факты, термины и числа. Не добавляй выдуманных подробностей.']
 ].map(([id,name,prompt])=>({id,name,prompt}));
 const defaults={id:'auto',name:'Автовыбор',prompt:'',seconds:300,tokens:4096,chars:24000,calls:4};
 const constraints={seconds:[5,1200],tokens:[128,16384],chars:[100,24000],calls:[0,8]};
 const control=k=>$('wp_'+k);
 const dlg=$('workerProfile'),select=control('choice'),notice=control('error');
 let selected={...defaults},onApply=null;
 const builtins=()=>roles.map(({id,name})=>({id,name}));
 const copies=()=>state.workerProfiles||[];
 function withRole(config,id){
  const c={...defaults,...config};
  if(c.id==='auto')Object.assign(c,roles.find(r=>r.id===id)||roles[0]);
  return c;
 }
 const current=()=>({...selected});
 function summary(c){
  return c.name+' · '+c.seconds+' с · до '+c.tokens+' токенов за ответ · '+c.chars+' знаков';
 }
 function reset(){selected={...defaults};$('profileSetup').textContent='Профили и лимиты · '+summary(selected)}
 function choices(c){
  const list=[defaults,...roles.map(r=>({...defaults,...r})),...copies()];
  select.replaceChildren(...list.map(r=>new Option(r.name,r.id)));
  if(!list.some(r=>r.id===c.id))select.add(new Option(c.name,c.id));
  select.value=c.id;
  for(const k of ['name','prompt',...Object.keys(constraints)])control(k).value=c[k];
  control('prompt').disabled=control('name').disabled=c.id==='auto';
  control('remove').hidden=!copies().some(r=>r.id===c.id);
  notice.textContent='';
 }
 select.onchange=()=>{
  const c=[defaults,...roles,...copies()].find(r=>r.id===select.value);
  if(!c)return;
  // Retain the current limits when choosing another built-in specialization.
  const values=Object.fromEntries(Object.keys(constraints).map(k=>[k,control(k).value]));
  choices({...defaults,...values,...c,...(c.id==='auto'?values:{})});
 };
 function read(){
  const cfg={id:select.value,name:control('name').value.trim(),prompt:control('prompt').value.trim()};
  if(!cfg.name||(!cfg.prompt&&cfg.id!=='auto'))throw Error('Заполни название и инструкцию.');
  for(const [k,[min,max]] of Object.entries(constraints)){
   const n=control(k).valueAsNumber;
   if(!Number.isInteger(n)||n<min||n>max){control(k).focus();throw Error('Нужно целое число от '+min+' до '+max+'.')}
   cfg[k]=n;
  }
  return cfg;
 }
 async function persist(list){
  if(saving||busy)throw Error('Дождись завершения ответа и сохранения.');
  const old=state.workerProfiles;state.workerProfiles=list;
  if(!await save()){state.workerProfiles=old;throw Error('Не удалось сохранить профили на ПК.')}
 }
 control('save').onclick=async()=>{
  try{
   const c=read();
   if(c.id==='auto')throw Error('Выбери профиль-основу и измени инструкцию.');
   if(roles.some(r=>r.name===c.name)||c.name===defaults.name)throw Error('Укажи новое название своего профиля.');
   const old=copies().find(r=>r.name===c.name);
   if(old&&!confirm('Заменить профиль «'+c.name+'» на этом ПК?'))return;
   if(!old&&copies().length>=12)throw Error('Можно хранить до 12 своих профилей.');
   c.id=old?.id||crypto.randomUUID();
   await persist([...copies().filter(r=>r!==old),c]);choices(c);notice.textContent='Сохранено на этом ПК. Нажми «Применить», чтобы выбрать для задачи.';
  }catch(e){notice.textContent=e.message}
 };
 control('remove').onclick=async()=>{
  try{
   const id=select.value;
   if(!confirm('Удалить сохранённый профиль? Настройки уже созданных задач сохранятся.'))return;
   await persist(copies().filter(r=>r.id!==id));choices(defaults);
  }catch(e){notice.textContent=e.message}
 };
 control('apply').onclick=async()=>{
  try{const c=read();await onApply(c);dlg.close()}catch(e){notice.textContent=e.message}
 };
 function edit(c,title,apply){
  onApply=apply;control('title').textContent=title;
  choices(c);dlg.showModal();
 }
 $('profileSetup').onclick=()=>edit(selected,'Профиль и лимиты на каждого помощника',c=>{
  selected=c;$('profileSetup').textContent='Профили и лимиты · '+summary(c);
 });
 reset();
 function describe(p){
  const c=p.config;
  if(!c)return '';
  return summary(c)+(p.usedTokens?' · ответ '+p.usedTokens+' ток.':'')+(p.inputTokens?' · вход '+p.inputTokens+' ток.':'')+(p.attempts?' · попыток '+p.attempts:'');
 }
 return {withRole,builtins,current,reset,edit,describe};
})();
