// Железяка 0.5.0 (Claude): model choice + auto routing, reminders, web search, voice, screenshots, action log.
// Loaded after the main script; uses its globals (state, save, request, element, $, attach, input, send…).
'use strict';

// ---------------- action log ----------------
function logAction(kind,text,undo){
  state.actions=state.actions||[];
  state.actions.push({t:Date.now(),kind,text:String(text).slice(0,300),undo:undo||null});
  // Undo payloads with whole chats are heavy: keep them only for the last 5 deletions.
  let chats=0;
  for(let i=state.actions.length-1;i>=0;i--){
    const a=state.actions[i];
    if(a.undo?.type==='chat'&&++chats>5)a.undo=null;
  }
  if(state.actions.length>200)state.actions.splice(0,state.actions.length-200);
}
const actionIcons={test:'🧪',file:'📁',launch:'▶',note:'✎',unnote:'✕',reminder:'⏰',unreminder:'⏰',profile:'☺',chat:'🗑',search:'🌐',screenshot:'📷',voice:'🎤',undo:'↶'};
async function undoAction(a){
  if(busy||saving||!a.undo||a.undone)return;
  const u=a.undo;
  try{
    if(u.point){
      await applyFilePoint({op:'one',id:u.point});
    }else if(u.type==='note'){
      state.notes=state.notes.filter(n=>n!==u.text);
      state.autoNotes=state.autoNotes.filter(n=>n!==u.text);
    }else if(u.type==='renote'){
      if(!state.notes.includes(u.text))state.notes.push(u.text);
    }else if(u.type==='reminder'){
      await request('reminders?id='+encodeURIComponent(u.id),{method:'DELETE'}).catch(()=>{});
    }else if(u.type==='rereminder'){
      if(u.at<=Date.now()+30000)throw new Error('Время этого напоминания уже прошло.');
      await request('reminders',{method:'POST',body:JSON.stringify({at:u.at,text:u.text})});
    }else if(u.type==='profile'){
      state.profile=u.profile;
    }else if(u.type==='fileRemove'){
      await files('remove',{path:u.path});
    }else if(u.type==='fileRestore'){
      await files('restore',{path:u.path,to:u.backup});
    }else if(u.tool){
      await TOOLS.get(u.tool)?.undo?.(u);
    }else if(u.type==='chat'){
      state.chats.splice(Math.min(u.index,state.chats.length),0,u.chat);
    }
    a.undone=true;
    logAction('undo','Отменено: '+a.text);
    await save();
    sidebar();drawLog();
    if($('reminderList'))drawReminders();
  }catch(e){$('logError').textContent=e.message;}
}
let pointRequest=0,rewinding=false;
async function applyFilePoint(data){
 const r=await request('file-points',{method:'POST',body:JSON.stringify(data)});
 const {ids}=await r.json();
 for(const a of state.actions||[])if(ids.includes(a.undo?.point))a.undone=data.op!=='redo';
}
async function showFilePoints(){
 const seq=++pointRequest,box=$('fileHistory');
 if(!$('fileVersions').open)return;
 box.textContent='Загружаю версии…';
 try{
  const {revision,points,redo}=await (await request('file-points')).json();
  if(seq!==pointRequest)return;
  box.replaceChildren();
  async function run(op,id,preview){
   if(busy||saving||rewinding)return;
   rewinding=true;
   try{
    const title=op==='redo'?'Вернуть последние отменённые изменения?':'Вернуть файлы к состоянию до этого ответа?';
    if(!await confirmAction(title,'Проверь список. Будут затронуты только перечисленные файлы.',preview))return;
    await applyFilePoint({op,id,revision});
    logAction('undo',op==='redo'?'Повторены изменения файлов':'Файлы возвращены к предыдущей версии');
    await save();drawLog();
   }catch(e){$('logError').textContent=e.message}
   finally{rewinding=false}
  }
  if(redo){
   const b=element('button','Повторить отменённые изменения');
   b.onclick=()=>run('redo','',redo.join('\n'));box.append(b);
  }
  if(!points.length)box.append(element('p','Для этой папки пока нет точек возврата.'));
  for(let i=points.length-1;i>=0;){
   const end=i,group=points[i].Batch;
   while(i>=0&&points[i].Batch===group)i--;
   const start=i+1,first=points[start],row=element('article','');
   const when=new Date(first.At).toLocaleString('ru-RU');
   const names=[...new Set(points.slice(start,end+1).flatMap(p=>p.Names))];
   const b=element('button','Вернуть к этой точке');
   b.onclick=()=>run('rewind',first.ID,[...new Set(points.slice(start).flatMap(p=>p.Names))].join('\n'));
   row.append(element('small',when+' · операций с этого момента — '+(points.length-start)),element('pre',names.join('\n')),b);
   box.append(row);
  }
 }catch(e){if(seq===pointRequest)box.textContent=e.message}
}
$('fileVersions').ontoggle=showFilePoints;
function drawLog(){
  void showFilePoints();
  const box=$('actionList');
  if(!box)return;
  box.replaceChildren();
  $('logError').textContent='';
  const list=(state.actions||[]).slice().reverse();
  if(!list.length)box.append(element('p','Пока пусто. Здесь будут запуски программ, заметки, напоминания, поиск и удаления.'));
  for(const a of list){
    const row=element('div','','row');
    const when=new Date(a.t).toLocaleString('ru-RU',{day:'2-digit',month:'2-digit',hour:'2-digit',minute:'2-digit'});
    const label=element('span',(actionIcons[a.kind]||TOOLS.get(a.kind)?.icon||'•')+' '+a.text);
    label.prepend(element('small',when));
    row.append(label);
    if(a.undo&&!a.undone){
      const b=element('button','Отменить');
      b.onclick=()=>undoAction(a);
      row.append(b);
    }else if(a.undone)row.append(element('small','отменено','muted'));
    box.append(row);
  }
}

// ---------------- models: fast / smart / auto ----------------
const AUTO='__auto';
let modelNames=[];
function autoReady(){return state?.prefs.autoModel&&state.prefs.fast&&state.prefs.smart&&modelNames.includes(state.prefs.fast)&&modelNames.includes(state.prefs.smart)}
function decorateModels(names){
  modelNames=names;
  // 0.19.1 (Claude): Gemini (bot or Google sign-in) no longer switches the chat to «Авто: Gemini» by itself —
  // that silently moved local chats to the cloud. «Авто» is set up only by the user (Settings → Модели).
  if(!state||!names.length)return;
  // 0.22: «Авто» is always offered — js/plan.js picks the model by the quality profile and the cloud boundary.
  // A user who set an «Авто» pair with a cloud model in it earlier did choose the cloud: keep that working.
  const p=state.prefs;
  if(p.cloudAllow===undefined&&p.autoModel&&[p.fast,p.smart].some(n=>n&&isCloudModel(n)))p.cloudAllow=true;
  const q=window.QUALITY?.[p.quality]||'Сбалансированный';
  const o=new Option('Авто · '+q+(autoReady()?': '+modelLabel(p.fast)+' / '+modelLabel(p.smart):''),AUTO);
  model.prepend(o);
  // New users start on «Авто» (balanced, this PC only); everyone else keeps the model they had.
  const fresh=window.freshProfile&&p.view==='simple'&&!state.chats.length;
  if(preferredModel===AUTO||state.model===AUTO||(!state.model&&(autoReady()||fresh)))model.value=AUTO;
}
function modelLabel(n){
  if(n?.startsWith('ollama-cloud:'))return '☁ Ollama Cloud · '+n.slice(13);
  const bot={'bot:gemini':'☁ Gemini (подписка)','bot:gemini-fast':'☁ Gemini быстрый','bot:gpt':'☁ GPT (подписка)',
    'cli:gpt':'🔐 GPT · вход ChatGPT','cli:gemini':'🔐 Gemini · вход Google','cli:gemini-fast':'🔐 Gemini быстрый · вход Google','cli:claude':'🔐 Claude · вход Claude'}[n];
  if(bot)return bot;
  if(n&&n.startsWith('e:')){const [,eng,...id]=n.split(':');const e={litert:['⚡','LiteRT'],lemonade:['🍋','Lemonade'],lmstudio:['🎛','LM Studio'],llamacpp:['🦙','llama.cpp']}[eng]||['⚙',eng];return e[0]+' '+id.join(':')+' · '+e[1];}
  return n;
}
function localFallback(current){
  if(!current||!isCloudModel(current))return '';
  const local=modelNames.filter(n=>!isCloudModel(n));
  return local.find(n=>/gemma4/.test(n))||local.find(n=>/gpt-oss|qwen/.test(n))||local[0]||'';
}
window.modelLabel=modelLabel;window.localFallback=localFallback;
const hardTask=/почему|объясни|сравни|план|стратег|код|скрипт|программ(?!у )|ошибк|баг|посчитай|рассчитай|бюджет|сколько|процент|проанализ|разбер|подробн|по шагам|логик|задач|докажи|как (?:сделать|настроить|починить|исправить)|напиши (?:текст|сценар|статью|письмо)|переведи|придумай/i;
function fillModelPrefs(){
  for(const id of ['fastModel','smartModel']){
    const sel=$(id),key=id==='fastModel'?'fast':'smart';
    sel.replaceChildren(new Option('— не выбрана —',''),...modelNames.map(n=>new Option(modelLabel(n),n)));
    sel.value=modelNames.includes(state.prefs[key])?state.prefs[key]:'';
  }
  $('autoModel').checked=!!state.prefs.autoModel;
  // 0.7: show what each model can do (👁 pictures, 🛠 tools) — read from Ollama.
  for(const n of modelNames)capsOf(n).then(c=>{
    const badge=(c.includes('vision')?' 👁':'')+(c.includes('tools')?' 🛠':'');
    for(const o of document.querySelectorAll('#fastModel option,#smartModel option'))if(o.value===n)o.textContent=modelLabel(n)+badge;
  });
}

// ---------------- reminders ----------------
const units={сек:1e3,секунд:1e3,секунду:1e3,секунды:1e3,мин:6e4,минуту:6e4,минуты:6e4,минут:6e4,час:36e5,часа:36e5,часов:36e5,день:864e5,дня:864e5,дней:864e5,сутки:864e5};
const words={одну:1,один:1,одна:1,две:2,два:2,три:3,четыре:4,пять:5,шесть:6,семь:7,восемь:8,девять:9,десять:10,пятнадцать:15,двадцать:20,тридцать:30,сорок:40,пятьдесят:50,полтора:1.5,полторы:1.5};
function parseReminder(text){
  const m=normalize(text).match(/^(?:(?:железяка|ботти)[, ]+)?(?:пожалуйста[, ]+)?напомни(?:ть)?(?: мне)?[, ]+([\s\S]+)$/);
  if(!m)return null;
  let rest=m[1].trim(),at=null,now=new Date();
  const rel=rest.match(/^через ((?:(?:\d+(?:[.,]\d+)?|[а-я]+) ?(?:сек[а-я]*|мин[а-я]*|час[а-я]*|дн[а-я]*|день|сутки)[, и]*)+|полчаса|час|минуту|пару минут)(?=\s|$)/);
  const abs=rest.match(/^(?:(сегодня|завтра|послезавтра) )?в (\d{1,2})(?:[:.](\d{2}))?(?: (?:час(?:а|ов)?|утра|вечера|дня|ночи))*(?=\s|$|[,:])/)
         ||rest.match(/^(сегодня|завтра|послезавтра) в (\d{1,2})(?:[:.](\d{2}))?(?=\s|$|[,:])/);
  if(rel){
    let ms=0;
    const phrase=rel[1];
    if(phrase==='полчаса')ms=18e5;else if(phrase==='час')ms=36e5;else if(phrase==='минуту')ms=6e4;else if(phrase==='пару минут')ms=12e4;
    else for(const [,num,unit] of phrase.matchAll(/(\d+(?:[.,]\d+)?|[а-я]+)? ?(сек[а-я]*|мин[а-я]*|час[а-я]*|дн[а-я]*|день|сутки)/g)){
      const n=num===undefined?1:/\d/.test(num)?parseFloat(num.replace(',','.')):words[num];
      const u=Object.entries(units).find(([k])=>unit.startsWith(k)&&(unit===k||k.length>=3))?.[1]||units[unit];
      if(!n||!u)return {error:'Не поняла время. Пример: «Напомни через 40 минут выключить духовку».'};
      ms+=n*u;
    }
    at=Date.now()+ms;rest=rest.slice(rel[0].length);
  }else if(abs){
    const day=abs[1]||'';
    let h=+abs[2];const min=+(abs[3]||0);
    if(/вечера|дня/.test(abs[0])&&h<12)h+=12;
    if(h>23||min>59)return {error:'Не поняла время. Пример: «Напомни в 18:30 позвонить маме».'};
    const d=new Date(now);d.setHours(h,min,0,0);
    if(day==='завтра')d.setDate(d.getDate()+1);
    else if(day==='послезавтра')d.setDate(d.getDate()+2);
    else if(d<=now)d.setDate(d.getDate()+1);
    at=d.getTime();rest=rest.slice(abs[0].length);
  }else return {error:'Укажи, когда напомнить: «через 40 минут …», «в 18:30 …» или «завтра в 9 …».'};
  const what=text.trim().slice(text.trim().length-rest.length).replace(/^[\s,:—-]*(?:(?:о том,? )?что(?:бы)?|про|о|об)\s+/i,'').replace(/^[\s,:—-]+/,'').trim();
  if(!what)return {error:'О чём напомнить? Например: «Напомни через 40 минут выключить духовку».'};
  if(at-Date.now()<5000)return {error:'Слишком маленький интервал.'};
  return {at,text:what.charAt(0).toUpperCase()+what.slice(1)};
}
function fmtWhen(at){
  const d=new Date(at),now=new Date(),mins=Math.round((at-Date.now())/6e4);
  const time=d.toLocaleTimeString('ru-RU',{hour:'2-digit',minute:'2-digit'});
  const sameDay=d.toDateString()===now.toDateString();
  const tomorrow=new Date(now);tomorrow.setDate(now.getDate()+1);
  const day=sameDay?'сегодня':d.toDateString()===tomorrow.toDateString()?'завтра':d.toLocaleDateString('ru-RU',{day:'numeric',month:'long'});
  const left=mins<60?mins+' мин':mins<1440?Math.floor(mins/60)+' ч '+(mins%60?mins%60+' мин':''):Math.round(mins/1440)+' дн';
  return day+' в '+time+' (через '+left.trim()+')';
}
async function createReminder(r){
  const saved=await (await request('reminders',{method:'POST',body:JSON.stringify(r)})).json();
  logAction('reminder','Напоминание '+fmtWhen(saved.at)+': '+saved.text,{type:'reminder',id:saved.id});
  return 'Напомню '+fmtWhen(saved.at)+': '+saved.text+'.\nВсплывёт окно со звуком, если Железяка запущена (можно свёрнутой в трей).';
}
async function drawReminders(){
  const box=$('reminderList');
  box.replaceChildren();
  try{
    const list=(await (await request('reminders')).json()).filter(r=>!r.fired).sort((a,b)=>a.at-b.at);
    if(!list.length)box.append(element('p','Активных напоминаний нет. Напиши в чате «Напомни через 40 минут выключить духовку».'));
    for(const r of list){
      const row=element('div','','row');
      const label=element('span',r.text);label.prepend(element('small',fmtWhen(r.at)));
      const del=element('button','Удалить');
      del.onclick=async()=>{
        await request('reminders?id='+r.id,{method:'DELETE'});
        logAction('unreminder','Удалено напоминание: '+r.text,{type:'rereminder',at:r.at,text:r.text});
        await save();drawReminders();
      };
      row.append(label,del);box.append(row);
    }
  }catch(e){box.append(element('p',e.message,'notice'));}
}

// ---------------- web search ----------------
let webNext=false;
function setWeb(on){webNext=on;$('web').classList.toggle('on',on);$('web').setAttribute('aria-pressed',on)}
const searchCue=/^(?:(?:железяка|ботти)[, ]+)?(?:найди|поищи|загугли|погугли|глянь|посмотри|проверь)(?: мне)?(?: (?:в интернете|в сети|в гугле|в яндексе|онлайн))[, :]*(.+)$|^(?:(?:железяка|ботти)[, ]+)?(?:загугли|погугли)[, :]+(.+)$/i;
function searchQuery(text){
  const m=text.trim().match(searchCue);
  if(m)return (m[1]||m[2]).trim();
  if(webNext)return text.trim();
  return '';
}
async function webContext(query,signal){
  const res=await (await request('search',{method:'POST',signal,body:JSON.stringify({query:query.slice(0,300)})})).json();
  return res;
}

// ---------------- voice ----------------
let recorder=null,voiceChunks=[],voiceTimer=0,spokenTurn=false;
function voiceLabel(t){$('voiceInfo').textContent=t||''}
async function voiceReady(){
  try{return (await (await request('voice')).json());}catch{return {ready:false}}
}
async function startVoice(){
  if(recorder){recorder.stop();return}
  if(busy||saving||!state)return;
  const st=await voiceReady();
  if(!st.ready){openVoiceSettings('Сначала установи распознавание речи — это офлайн, один раз.');return}
  let stream;
  try{stream=await navigator.mediaDevices.getUserMedia({audio:{channelCount:1,echoCancellation:true,noiseSuppression:true}})}
  catch{voiceLabel('Нет доступа к микрофону. Разреши его для Железяки и проверь, что микрофон подключён.');return}
  voiceChunks=[];
  recorder=new MediaRecorder(stream);
  recorder.ondataavailable=e=>e.data.size&&voiceChunks.push(e.data);
  recorder.onstop=async()=>{
    clearTimeout(voiceTimer);
    stream.getTracks().forEach(t=>t.stop());
    recorder=null;$('mic').classList.remove('on');
    voiceLabel('Распознаю…');
    try{
      const wav=await toWav(new Blob(voiceChunks));
      const text=(await (await request('transcribe',{method:'POST',headers:{'Content-Type':'audio/wav'},body:wav})).text()).trim();
      voiceLabel('');
      if(!text){voiceLabel('Ничего не расслышала. Попробуй ещё раз.');return}
      input.value=(input.value.trim()?input.value.trim()+' ':'')+text;resize();
      logAction('voice','Голосом: '+text);
      if(state.prefs.voiceSend!==false){spokenTurn=true;await send();}
      else input.focus();
    }catch(e){voiceLabel(e.message)}
  };
  recorder.start();
  $('mic').classList.add('on');
  voiceLabel('🎙 Слушаю… Нажми 🎤 или Ctrl+Alt+V ещё раз, чтобы закончить.');
  voiceTimer=setTimeout(()=>recorder&&recorder.stop(),60000);
}
window.startVoice=startVoice;
async function toWav(blob){
  const ctx=new AudioContext();
  const audio=await ctx.decodeAudioData(await blob.arrayBuffer());
  ctx.close();
  const rate=16000,len=Math.ceil(audio.duration*rate);
  const off=new OfflineAudioContext(1,len,rate);
  const src=off.createBufferSource();src.buffer=audio;src.connect(off.destination);src.start();
  const pcm=(await off.startRendering()).getChannelData(0);
  const buf=new ArrayBuffer(44+pcm.length*2),v=new DataView(buf);
  const str=(o,s)=>[...s].forEach((c,i)=>v.setUint8(o+i,c.charCodeAt(0)));
  str(0,'RIFF');v.setUint32(4,36+pcm.length*2,true);str(8,'WAVE');str(12,'fmt ');
  v.setUint32(16,16,true);v.setUint16(20,1,true);v.setUint16(22,1,true);v.setUint32(24,rate,true);
  v.setUint32(28,rate*2,true);v.setUint16(32,2,true);v.setUint16(34,16,true);str(36,'data');v.setUint32(40,pcm.length*2,true);
  for(let i=0;i<pcm.length;i++)v.setInt16(44+i*2,Math.max(-1,Math.min(1,pcm[i]))*32767,true);
  return new Blob([buf],{type:'audio/wav'});
}
// Speech: neural Supertonic-3 (offline, via the app) or the Windows voice as a fallback.
let ttsAudio=null,ttsQueue=[],ttsGen=0;
function speakingNow(){return !!(ttsAudio&&!ttsAudio.paused)||ttsQueue.length>0||(typeof speechSynthesis!=='undefined'&&speechSynthesis.speaking)}
function stopSpeaking(){ttsGen++;ttsQueue=[];if(ttsAudio){ttsAudio.pause();ttsAudio=null}if('speechSynthesis' in window)speechSynthesis.cancel()}
function cleanForSpeech(text){
  return text.replace(/https?:\S+/g,'').replace(/\[(\d+)\]/g,'').replace(/[*_#`>|]+/g,' ')
    .replace(/[\u{1F300}-\u{1FAFF}\u{2600}-\u{27BF}\u{FE0F}]/gu,'').replace(/\s+\n/g,'\n').trim().slice(0,3000);
}
function windowsSpeak(text){
  if(!('speechSynthesis' in window))return;
  const u=new SpeechSynthesisUtterance(text);u.lang='ru-RU';
  const ru=speechSynthesis.getVoices().find(v=>v.lang.startsWith('ru'));if(ru)u.voice=ru;
  speechSynthesis.speak(u);
}
async function speak(text){
  stopSpeaking();
  text=cleanForSpeech(text);
  if(!text)return;
  const voice=state?.prefs.ttsVoice??'3';
  if(voice==='win'){windowsSpeak(text);return}
  // Short chunks by sentences: the first one plays while the rest are synthesized.
  const parts=[];let cur='';
  for(const s of text.split(/(?<=[.!?…])\s+|\n+/)){if((cur+' '+s).length>350&&cur){parts.push(cur);cur=s}else cur=(cur?cur+' ':'')+s}
  if(cur)parts.push(cur);
  const gen=++ttsGen;ttsQueue=parts.slice();
  const synth=t=>request('tts',{method:'POST',body:JSON.stringify({text:t,voice:+voice})}).then(r=>r.blob());
  let next=synth(ttsQueue.shift());
  while(gen===ttsGen){
    let blob;
    try{blob=await next}catch(e){if(gen===ttsGen){ttsQueue=[];voiceLabel(e.message.trim()+' Говорю голосом Windows.');windowsSpeak(text)}return}
    next=ttsQueue.length?synth(ttsQueue.shift()):null;
    if(gen!==ttsGen)return;
    const url=URL.createObjectURL(blob);ttsAudio=new Audio(url);
    await new Promise(done=>{ttsAudio.onended=ttsAudio.onerror=done;ttsAudio.play().catch(done)});
    URL.revokeObjectURL(url);
    if(!next)break;
  }
  if(gen===ttsGen)ttsAudio=null;
}
async function drawTTS(){
  let st={};try{st=await (await request('tts')).json()}catch{}
  const sel=$('ttsVoice');sel.value=state.prefs.ttsVoice??'3';
  $('installTTS').hidden=st.ready||st.installing||sel.value==='win';
  $('ttsState').textContent=sel.value==='win'?'Стандартный голос Windows.':st.ready?'Нейросетевой голос установлен (офлайн).':
    st.installing?'Скачиваю: '+st.stage+' — '+(st.total>0?Math.floor(st.done*100/st.total)+'%':Math.round(st.done/1048576)+' МБ'):
    (st.error||'Нужно один раз скачать ~165 МБ. Работает без интернета.');
  if(st.installing&&$('prefs').open)setTimeout(drawTTS,1500);
}
let voicePoll=0;
async function drawVoice(note){
  const st=await voiceReady();
  const info=$('voiceState'),btn=$('installVoice');
  btn.hidden=st.ready||st.installing;
  if(st.ready)info.textContent='Распознавание установлено (офлайн, '+st.model+'). 🎤 или Ctrl+Alt+V — говорить.';
  else if(st.installing){
    const pct=st.total>0?Math.floor(st.done*100/st.total)+'%':Math.round(st.done/1048576)+' МБ';
    info.textContent='Скачиваю: '+st.stage+' — '+pct+'. Можно закрыть настройки, загрузка продолжится.';
  }else info.textContent=(note?note+' ':'')+(st.error||'Не установлено. Нужно один раз скачать ~580 МБ (программа whisper.cpp и модель речи). Работает без интернета, ничего никуда не отправляет.');
  clearTimeout(voicePoll);
  if(st.installing&&$('prefs').open)voicePoll=setTimeout(()=>drawVoice(),1500);
}
function openVoiceSettings(note){
  $('settings').click();
  window.showPrefsPane?showPrefsPane('voiceBlock'):($('voiceBlock').open=true);
  drawVoice(note);
  $('voiceBlock').scrollIntoView({block:'nearest'});
}

// ---------------- screenshots ----------------
async function screenshotToChat(capture){
  if(!state||busy||saving||reading)return;
  try{
    const res=await request('screenshot',{method:capture?'POST':'GET'});
    const blob=await res.blob();
    const file=new File([blob],'Скриншот '+new Date().toLocaleTimeString('ru-RU',{hour:'2-digit',minute:'2-digit'})+'.png',{type:'image/png'});
    await attach([file]);
    if(!input.value.trim()){input.value='Что на экране? Если там ошибка — объясни её и как исправить.';resize();}
    input.focus();input.select();
    logAction('screenshot','Скриншот экрана в чат');
  }catch(e){$('error').textContent=e.message;}
}
window.onScreenshot=()=>screenshotToChat(false);

// ---------------- wiring ----------------
function bindFeatures(){
  $('web').onclick=()=>setWeb(!webNext);
  $('mic').onclick=()=>startVoice();
  $('shot').onclick=()=>screenshotToChat(true);
  $('log').onclick=()=>{$('sidebar').classList.remove('open');drawLog();$('journal').showModal()};
  $('reminders').onclick=()=>{$('sidebar').classList.remove('open');drawReminders();$('reminderDialog').showModal()};
  $('installVoice').onclick=async()=>{await request('voice/install',{method:'POST'});drawVoice()};
  document.addEventListener('keydown',e=>{
    if(e.ctrlKey&&e.code==='Space'&&!document.querySelector('dialog[open]')){e.preventDefault();startVoice();}
  });
  if('speechSynthesis' in window)speechSynthesis.getVoices();
  $('test').onclick=()=>testFile();
  $('wsPick').onclick=async()=>{try{$('wsPath').value=(await files('pick')).path}catch(e){$('wsError').textContent=e.message}};
  $('wsSave').onclick=async()=>{try{const r=await files('set',{path:$('wsPath').value.trim()});logAction('file','Доступ к папке: '+r.root);await save();drawWorkspace()}catch(e){$('wsError').textContent=e.message}};
  $('wsOff').onclick=async()=>{await files('set',{path:''});logAction('file','Доступ к файлам отключён');await save();drawWorkspace()};
  $('ttsVoice').onchange=()=>{state.prefs.ttsVoice=$('ttsVoice').value;drawTTS()};
  $('installTTS').onclick=async()=>{await request('tts/install',{method:'POST'});drawTTS()};
  $('testTTS').onclick=()=>speak('Привет! Я Железяка. Так теперь звучит мой голос.');
}
bindFeatures();

// ---------------- hands-free: always listening for «Железяка, …» (0.5.1) ----------------
// Energy-based voice activity detection in the audio thread; only speech segments of 0.6–12 s go to Whisper.
// A segment is acted on only if it starts with the wake word, so TV and chatter are transcribed and dropped.
const wake=/^[\s,.!?…—-]*(?:ж[еиэ]л[еиэ]з[яе]к[аоуие]?|железк[аи]|ботти)[\s,.!?…—-]*/i;
const hf={ctx:null,stream:null,node:null,armedUntil:0,busy:false};
function beep(freq=880,ms=120){
  try{const c=new AudioContext(),o=c.createOscillator(),g=c.createGain();o.frequency.value=freq;g.gain.value=.08;o.connect(g);g.connect(c.destination);o.start();setTimeout(()=>{o.stop();c.close()},ms)}catch{}
}
function wavFrom(chunks,rate){
  const len=chunks.reduce((n,c)=>n+c.length,0),pcm=new Float32Array(len);let off=0;
  for(const c of chunks){pcm.set(c,off);off+=c.length}
  // resample to 16 kHz by linear interpolation
  const outLen=Math.floor(len*16000/rate),out=new Int16Array(outLen);
  for(let i=0;i<outLen;i++){const x=i*rate/16000,j=Math.floor(x),f=x-j;const v=(pcm[j]||0)*(1-f)+(pcm[j+1]||0)*f;out[i]=Math.max(-1,Math.min(1,v))*32767}
  const buf=new ArrayBuffer(44+out.length*2),v=new DataView(buf);
  const str=(o,s)=>[...s].forEach((c,i)=>v.setUint8(o+i,c.charCodeAt(0)));
  str(0,'RIFF');v.setUint32(4,36+out.length*2,true);str(8,'WAVE');str(12,'fmt ');v.setUint32(16,16,true);v.setUint16(20,1,true);v.setUint16(22,1,true);
  v.setUint32(24,16000,true);v.setUint32(28,32000,true);v.setUint16(32,2,true);v.setUint16(34,16,true);str(36,'data');v.setUint32(40,out.length*2,true);
  new Int16Array(buf,44).set(out);
  return new Blob([buf],{type:'audio/wav'});
}
async function onSegment(blob){
  if(hf.busy||recorder)return;
  hf.busy=true;$('ears').classList.add('heard');
  try{
    const text=(await (await request('transcribe',{method:'POST',headers:{'Content-Type':'audio/wav'},body:blob})).text()).trim();
    const armed=Date.now()<hf.armedUntil;
    const m=text.match(wake);
    if(!m&&!armed)return;
    const command=(m?text.slice(m[0].length):text).replace(/^[\s,.!?…—-]+/,'').trim();
    if(!command||command.length<2){hf.armedUntil=Date.now()+8000;beep(660);return}   // «Железяка!» … pause … command
    hf.armedUntil=0;beep();
    await request('show',{method:'POST'}).catch(()=>{});
    if(busy||saving||reading){speak('Подожди, я ещё отвечаю.');return}
    input.value=command;resize();
    logAction('voice','Голосом (без рук): '+command);
    const chat=current;
    spokenTurn=false;
    await send();
    const last=(current||chat)?.turns?.at(-1);
    if(last?.role==='assistant'&&last.content)speak(last.content.split('\n\nИсточники:')[0]);
  }catch(e){console.log('hands-free',e.message)}
  finally{hf.busy=false;$('ears').classList.remove('heard')}
}
async function startHandsFree(){
  if(hf.ctx)return;
  const st=await voiceReady();
  if(!st.ready){$('ears').hidden=true;voiceLabel('Для режима «слушать постоянно» сначала установи распознавание речи в настройках.');return}
  try{hf.stream=await navigator.mediaDevices.getUserMedia({audio:{channelCount:1,echoCancellation:true,noiseSuppression:true,autoGainControl:true}})}
  catch{voiceLabel('Нет доступа к микрофону — режим «слушать постоянно» выключен.');return}
  const ctx=hf.ctx=new AudioContext(),src=ctx.createMediaStreamSource(hf.stream);
  const node=hf.node=ctx.createScriptProcessor(4096,1,1);
  let noise=0.004,speech=[],pre=[],loud=0,quiet=0;
  node.onaudioprocess=e=>{
    const d=new Float32Array(e.inputBuffer.getChannelData(0));
    let sum=0;for(const x of d)sum+=x*x;const rms=Math.sqrt(sum/d.length);
    const block=d.length/ctx.sampleRate;
    if(!speech.length){
      noise=noise*.97+Math.min(rms,.05)*.03;            // adaptive noise floor
      pre.push(d);if(pre.length>3)pre.shift();          // keep ~0.25 s before speech starts
      if(rms>Math.max(.012,noise*3)){speech=[...pre,d];loud=block;quiet=0}
      return;
    }
    speech.push(d);
    if(rms>Math.max(.009,noise*2.2)){loud+=block;quiet=0}else quiet+=block;
    const dur=speech.length*block;
    if(quiet>.8||dur>12){
      const seg=speech;speech=[];pre=[];
      if(loud>.45&&dur>.6&&!speakingNow())onSegment(wavFrom(seg,ctx.sampleRate));
    }
  };
  src.connect(node);node.connect(ctx.destination);
  $('ears').hidden=false;
}
function stopHandsFree(){
  hf.node?.disconnect();hf.stream?.getTracks().forEach(t=>t.stop());hf.ctx?.close();
  hf.ctx=hf.node=hf.stream=null;$('ears').hidden=true;
}
function syncHandsFree(){state?.prefs.handsFree?startHandsFree():stopHandsFree()}
window.syncHandsFree=syncHandsFree;
(function waitState(){if(!state)return setTimeout(waitState,500);syncHandsFree();files('root').then(r=>{wsRoot=r.root||''}).catch(()=>{})})();

// ---------------- files in the workspace folder (0.6.0) ----------------
let wsRoot='';
async function files(op,args={},signal){
  const res=await fetch('/api/files',{method:'POST',signal,headers:{'X-Botti':'1','Content-Type':'application/json'},body:JSON.stringify({op,...args})});
  if(res.status===409)return {exists:true};
  if(!res.ok)throw new Error((await res.text()).trim());
  return res.status===204?{}:res.json();
}
async function drawWorkspace(){
  try{wsRoot=(await files('root')).root||''}catch{}
  $('wsRoot').textContent=wsRoot?'Доступ к папке: '+wsRoot:'Папка не выбрана — Железяка не трогает файлы на ПК.';
  $('wsPath').value=wsRoot;$('wsOff').hidden=!wsRoot;$('wsError').textContent='';
}
function confirmAction(title,text,preview=''){
  return new Promise(done=>{
    const d=$('confirmFile');$('cfTitle').textContent=title;$('cfText').textContent=text;$('cfPreview').textContent=preview;
    $('cfYes').onclick=()=>{d.close();done(true)};$('cfNo').onclick=()=>{d.close();done(false)};d.oncancel=()=>done(false);
    d.showModal();
  });
}
function lastFile(){
  for(const turn of (current?.turns||[]).slice().reverse()){
    const m=(turn.content||'').match(/(?:💾 Создала|✏️ Перезаписала|📄 Прочитала) (\S+)/)||(turn.role==='user'&&(turn.content||'').match(/([\w\-а-яё./]+\.(?:html|md|txt|csv|json|py|css|js|ts|go|xml|ini|cfg|yaml|yml))/i));
    if(m)return m[1];
  }
  return '';
}
// «💾 В файл» under answers with a code block: saving no longer depends on the model obeying.
function addSaveButton(tools,turn){
  const blocks=[...(turn.content||'').matchAll(/```[\w-]*\n([\s\S]*?)```/g)].map(m=>m[1]);
  if(!blocks.length)return;
  const b=element('button','В файл');b.prepend(icon('save'));b.title='Сохранить код из ответа в рабочую папку';
  b.onclick=async()=>{
    if(!wsRoot){try{wsRoot=(await files('root')).root||''}catch{}}
    if(!wsRoot){$('error').textContent='Сначала выбери папку: Настройки → «Файлы на ПК».';return}
    const code=blocks.reduce((a,c)=>c.length>a.length?c:a,'');
    const name=prompt('Имя файла в рабочей папке:',lastFile()||'file.txt');
    if(!name)return;
    const r=await runTool('write_file',{path:name.trim(),content:code});
    b.textContent=r.note||r.text;await save();
  };
  tools.append(b);
}
window.addSaveButton=addSaveButton;

// ---------------- «🧪 Проверить» HTML from the workspace (0.6.5) ----------------
function probe(path){
  return new Promise(done=>{
    const f=document.createElement('iframe');
    f.setAttribute('sandbox','allow-scripts');
    f.style.cssText='position:fixed;left:0;top:0;width:1024px;height:768px;border:0;opacity:0.01;pointer-events:none;z-index:-1';   // must intersect the viewport, or rAF is throttled
    const finish=r=>{removeEventListener('message',on);clearTimeout(t);f.remove();done(r)};
    const on=e=>{if(e.source===f.contentWindow&&e.data?.zhProbe)finish(e.data)};
    addEventListener('message',on);
    const t=setTimeout(()=>finish({timeout:true,errors:[],frames:0,canvases:[]}),12000);
    f.src='/probe?path='+encodeURIComponent(path);
    document.body.append(f);
  });
}
function probeVerdict(r){
  const problems=[];
  if(r.timeout)problems.push('страница не ответила за 12 секунд (зависла или бесконечный цикл)');
  for(const e of r.errors||[])problems.push('ошибка: '+e);
  const blank=(r.canvases||[]).filter(c=>c.colors<=1);
  if(r.canvases?.length&&blank.length===r.canvases.length)problems.push('холст пустой — ничего не нарисовано (один цвет)');
  if(r.canvases?.length&&!r.frames)problems.push('игровой цикл не запустился (requestAnimationFrame ни разу не сработал)');
  return problems;
}
let probing=false;
async function testFile(rounds=3){
  if(probing||busy||saving||effectivePerm('test_html')==='off')return;
  if(!wsRoot){try{wsRoot=(await files('root')).root||''}catch{}}
  if(!wsRoot){$('error').textContent='Сначала выбери папку: Настройки → «Файлы на ПК».';return}
  let path=lastFile();
  if(!/\.html?$/i.test(path)){
    const list=(await files('find',{query:'.htm'}).catch(()=>[])).filter(e=>!e.dir&&/\.html?$/i.test(e.path));
    path=list.length===1?list[0].path:'';
  }
  path=prompt('Какой HTML проверить (путь в рабочей папке)?',path||'game.html');
  if(!path)return;
  probing=true;$('test').classList.add('on');
  try{
    for(let round=1;round<=rounds;round++){
      const perm=effectivePerm('test_html');
      if(perm==='off'||(perm==='ask'&&!await confirmAction('Проверить HTML?',path)))return;
      voiceLabel('🧪 Проверяю '+path+(round>1?' (круг '+round+')':'')+'… ~6 сек');
      const r=await probe(path);
      const problems=probeVerdict(r);
      logAction('test','Проверка '+path+': '+(problems.length?problems.length+' проблем':'ок'));
      if(!problems.length){
        voiceLabel('');
        input.value='';await localNote('🧪 '+path+': ошибок нет, рисуется ('+(r.canvases||[]).map(c=>c.colors+' цветов').join(', ')+'), игровой цикл крутится. Как играется — проверь сам: баланс автоматикой не поймать.');
        return;
      }
      voiceLabel('');
      if(round===rounds||!model.value){await localNote('🧪 '+path+' — осталось:\n- '+problems.join('\n- '));return}
      input.value='🧪 Автопроверка файла '+path+' нашла проблемы:\n- '+problems.join('\n- ')+
        '\nПрочитай файл '+path+' (read_file), исправь именно эти проблемы, запиши файл целиком (write_file) и проверь снова (test_html). Картинки base64 не используй — рисуй фигурами.';
      resize();
      await send();
      if($('error').textContent)return;
    }
  }finally{probing=false;$('test').classList.remove('on');voiceLabel('')}
}
// A local (non-model) message in the current chat.
async function localNote(text){
  if(!current){current={title:'Проверка',turns:[]};state.chats.unshift(current)}
  const turn={role:'assistant',content:text,local:true,info:'Автопроверка'};
  current.turns.push(turn);bubble(turn);feed.scrollTop=feed.scrollHeight;$('welcome').hidden=true;
  await save();sidebar();
}
window.testFile=testFile;
