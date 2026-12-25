'use strict';
// This policy applies to the app's chat actions, including the fast local parsers.
// It does not change the provider's own permissions or user-managed background jobs.
const modeTips=new Map([
  ['normal','Действуют разрешения из настроек.'],
  ['auto','Делает сама, без вопросов: всё, что не выключено в настройках. Спрашивает только про выключение и перезагрузку устройств и про передачу данных в расширения MCP.'],
  ['ask','Каждый инструмент и прямая команда требуют подтверждения. Автозапоминание на паузе.'],
  ['read','Можно искать, читать и считать. Изменения, MCP и автозапоминание выключены.'],
  ['chat','Ответы по чату и вложениям. Инструменты и автозапоминание выключены.']
]);
const readingTools=new Set(['win_ui_list','win_audio_list','win_load','win_apps','task_plan','pc_status','list_windows','calculator','list_files','find_files','read_file','search_documents','weather','web_search','home_status','list_reminders']);
function actionMode(){
  const m=state?.prefs?.actionMode;
  return modeTips.has(m)?m:'normal';
}
function effectivePerm(name){
  const mode=actionMode(), configured=permOf(name);
  if(configured==='off'||mode==='chat'||(mode==='read'&&!readingTools.has(name)))return 'off';
  if(mode==='auto'&&!scheduledRun)return 'allow'; // 0.15.2 «Без спроса»; background jobs still ask
  return mode==='ask'||(scheduledRun&&!readingTools.has(name))?'ask':configured;
}
function drawMode(){
  const mode=actionMode();
  $('actionMode').value=mode;
  $('modeTip').textContent=modeTips.get(mode);
  if($('autoApprove'))$('autoApprove').checked=mode==='auto';
  if(effectivePerm('web_search')==='off')setWeb(false);
}
$('actionMode').onchange=async()=>{
  const prior=actionMode();
  if(busy||saving||reading||!state){drawMode();return;}
  state.prefs.actionMode=$('actionMode').value;
  drawMode();
  if(!await save()){state.prefs.actionMode=prior;drawMode();controls();}
};
function blockedMessage(name){
  const label=TOOLS.get(name)?.title||name;
  if(permOf(name)==='off')return '«'+label+'» выключено в настройках инструментов.';
  return 'Режим «'+$('actionMode').selectedOptions[0].text+'» запрещает действие «'+label+'».';
}
// Arguments can arrive as JSON strings or objects, with different key order.
function toolKey(name,args) {
  if(typeof args==='string'){try{args=JSON.parse(args);}catch{}}
  return JSON.stringify([name,args??{}],(_,v)=>{
    if(!v||typeof v!=='object'||Array.isArray(v))return v;
    return Object.fromEntries(Object.keys(v).sort().map(k=>[k,v[k]]));
  });
}
function changesState(name,args){
  if(name==='repair_log')return !!args?.entry;
  return !!TOOLS.get(name)?.external || ['win_ui_act','win_audio_set','move_file','sort_files','create_document','browser','manage_window','write_file','delete_file','open_app','remember','set_reminder','home_command'].includes(name);
}

// Settings → «Инструменты»: the same switch as a checkbox, as in other assistants.
$('autoApprove')?.addEventListener('change',async()=>{
  if(!state||saving){drawMode();return;}
  const prior=actionMode();
  state.prefs.actionMode=$('autoApprove').checked?'auto':'normal';
  drawMode();
  if(!await save()){state.prefs.actionMode=prior;drawMode();}
});
