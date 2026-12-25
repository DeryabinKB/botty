'use strict';
// 0.22.0 (Claude): the controls of the «Авто» plan (js/plan.js): quality profile, the cloud boundary, «Выполнить в фоне».
// Profile, cloud boundary and PC-action permissions are independent. Moving the boundary to the cloud waits for consent.
(()=>{
 const q=document.createElement('select');q.id='quality';q.setAttribute('aria-label','Профиль качества для «Авто»');
 for(const [k,v] of Object.entries(QUALITY))q.append(new Option(v,k));
 const c=document.createElement('select');c.id='cloudAllow';c.setAttribute('aria-label','Где можно обрабатывать данные в «Авто»');
 c.append(new Option('💻 Только этот ПК','local'),new Option('☁ Можно облако','cloud'));
 $('actionMode').before(q,c);
 window.attachHint?.('quality');window.attachHint?.('cloudAllow');
 function draw(){
  if(!state)return;
  const auto=model.value==='__auto';
  q.hidden=c.hidden=!auto;
  q.value=planQuality();c.value=state.prefs.cloudAllow===true?'cloud':'local';
  c.disabled=q.value==='eco'||busy||saving;q.disabled=busy||saving;
  c.title=q.value==='eco'?'В экономном режиме — только этот ПК':'';
 }
 q.onchange=async()=>{
  const prior=state.prefs.quality;state.prefs.quality=q.value;
  if(!await save())state.prefs.quality=prior;
  draw();window.drawConditions?.();
 };
 c.onchange=async()=>{
  const want=c.value==='cloud', prior=state.prefs.cloudAllow===true;
  if(want&&!prior){
   const clouds=modelNames.filter(isCloudModel).map(n=>modelLabel(n)).join(', ')||'пока нет подключённых';
   if(!await confirmAction('Разрешить облако в «Авто»?','Для сложных запросов Железяка сможет выбрать облачную модель. Ей уйдут запрос, недавние реплики, заметки и текст вложений, расходуется лимит подписки. Облачные модели: '+clouds+'.','Выбор конкретной модели вручную по-прежнему важнее.')){draw();return}
  }
  state.prefs.cloudAllow=want;
  if(!await save())state.prefs.cloudAllow=prior;
  draw();window.drawConditions?.();
 };
 model.addEventListener('change',draw);
 window.drawQuality=draw;

 // ---- «Выполнить в фоне»: the draft and the text attachments go to «Задачи» with the plan shown before anything runs
 const bg=element('button','⇢');bg.id='bgRun';bg.type='button';
 bg.title='Выполнить в фоне — открыть «Задачи» с этим черновиком и файлами, посмотреть план и модели до запуска';
 bg.setAttribute('aria-label','Выполнить в фоне');
 $('send').before(bg);
 bg.onclick=async()=>{
  const text=input.value.trim();
  if(!text){$('error').textContent='Напиши задачу, которую выполнить в фоне.';return}
  if(activeFiles().some(f=>f.image)){$('error').textContent='Фоновые помощники работают с текстом. Картинку отправь в чате.';return}
  const plan=await planRun(text,activeFiles());
  openTasks(text,null,activeFiles().filter(f=>f.text),plan);
 };
})();
