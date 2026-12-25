'use strict';
defineTool({
 name:'create_document',title:'Создание документа',icon:'📄',available:wsReady,unavailableHint:wsHint,
 description:'Создать новый .docx, .xlsx или .pdf в рабочей папке. Для таблицы разделяй строки переносами, колонки табуляцией. Без перезаписи.',
 params:{path:{type:'string'},content:{type:'string'}},required:['path','content'],
 mustAsk:({path})=>'Сохранить новый файл «'+path+'»?',
 async run({path,content},{reply}={}){
  const r=await (await request('document',{method:'POST',body:JSON.stringify({path,content,batch:fileBatch(reply)})})).json();
  return {result:'Сохранён '+r.path,note:'📄 Создала '+r.path,undo:{path:r.path,point:r.point}};
 },
 async undo({path}){await files('remove',{path});}
});
defineTool({
 name:'browser',title:'Отдельный браузер',icon:'🌐',defaultPerm:'ask',
 description:'Отдельный Chrome/Edge. open открывает url в новой вкладке, tabs список, switch и read по номеру tab, click и fill по tab, полному url из read и точному field. end закрывает сеанс. Сравнивай страницы по прочитанным данным. Никогда не вводи пароли и коды.',
 params:{op:{type:'string',enum:['open','tabs','switch','read','click','fill','end']},tab:{type:'number'},url:{type:'string'},field:{type:'string'},text:{type:'string'}},required:['op'],
 mustAsk(a){
  const label={open:'Открыть сайт',tabs:'Показать заголовки вкладок',switch:'Перейти на вкладку',read:'Прочитать страницу',click:'Нажать элемент',fill:'Заполнить поле',end:'Закрыть все вкладки Железяки'}[a.op];
  if(!label)throw new Error('Неизвестная команда браузера.');
  return [label,a.tab?'Вкладка '+a.tab:'',a.url,a.field,a.text,'Модель получит результат. Не подтверждай передачу секретов.'].filter(Boolean).join('\n');
 },
 async run(args,{signal}){
  const r=await (await request('browser',{method:'POST',signal,body:JSON.stringify(args)})).json();
  return {result:r.text,note:'🌐 Браузер · '+args.op};
 }
});
