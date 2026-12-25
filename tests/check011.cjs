// Device-local action policy. Both native calls and subscription text go through runTool.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const posts=[],bots=[];
let script=[];
const server=http.createServer(async(req,res)=>{
  req.setEncoding('utf8');let raw='';for await(const chunk of req)raw+=chunk;
  const data=raw?JSON.parse(raw):{};
  const send=(x,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(x));};
  if(req.url==='/api/tags')return send({models:[{name:'tiny'}]});
  if(req.url==='/api/show')return send({capabilities:['tools','completion']});
  if(req.url==='/api/chat'){
    posts.push(data);
    const step=script.shift()||'Ответ';
    const message=typeof step==='string'?{content:step}:{content:'',tool_calls:step.map(([name,args])=>({function:{name,arguments:args}}))};
    return send({done:true,message});
  }
  if(req.url==='/llm/bot/models')return send({models:['gpt']});
  if(req.url==='/llm/bot/chat'){bots.push(data);return send({content:script.shift()||'Ответ',model:data.model});}
  send({},404);
});
(async()=>{
 const cache=fs.mkdtempSync(__dirname+'/modes-'),ws=fs.mkdtempSync(__dirname+'/ws-');
 fs.mkdirSync(cache+'/Botti');fs.writeFileSync(cache+'/Botti/home.json',JSON.stringify({token:'test-only-1234567890123456789',url:'http://127.0.0.1:11434'}));
 const b=await chromium.launch();let app;
 try{
  await new Promise(ok=>server.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage({viewport:{width:1024,height:690}});await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});
  const errors=[];p.on('pageerror',e=>errors.push(e.message));p.setDefaultTimeout(20000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  const mode=async m=>{await p.selectOption('#actionMode',m);await wait()};
  const send=async text=>{await p.fill('#input',text);await p.click('#send');};
  const turn=async text=>{await send(text);await wait();};
  let launches=0;
  await p.route('**/api/launch',r=>{launches++;return r.fulfill({json:{}})});
  await p.goto('http://127.0.0.1:17541');await wait();
  await p.evaluate(async ws=>{await files('set',{path:ws});wsRoot=ws},ws);
  await p.click('#showRecipes');await p.click('#skillsPanel summary');
  await p.fill('#skillTrigger','чайник');await p.fill('#skillText','Уточняй объём колбы');await p.click('#skillSave');await wait();
  await p.selectOption('#recipeChoice','-1');await p.fill('#recipeName','Обзор');await p.fill('#recipeBody','Покажи прогноз');
  await p.click('#jobsPanel summary');await p.fill('#jobTime','07:10');await p.click('#scheduleRecipe');await p.click('#cfYes');await wait();
  assert.equal(await p.evaluate(()=>state.jobs.length),1);
  await p.keyboard.press('Escape');
  script=[ [ ['task_plan',{steps:'[ ] Сравнение\n[ ] Итог'}] ],[ ['task_plan',{steps:'[x] Сравнение\n[x] Итог'}] ],'Готово'];
  await turn('Выбери чайник по шагам');
  assert.match(posts[0].messages[0].content,/объём колбы/);
  assert.match(await p.locator('.taskPlan').last().textContent(),/2 из 2/);
  await p.fill('#input','не трогать');
  const before=posts.length;
  await p.evaluate(async()=>{state.jobs[0].next=1;await runDueJob();await runDueJob();});
  assert.equal(posts.length,before+1);
  assert.equal(posts.at(-1).messages.at(-1).content,'Покажи прогноз');
  assert.equal(await p.inputValue('#input'),'не трогать');
  assert.equal(await p.evaluate(()=>state.chats[0].title.includes('Обзор')),true);
  const win=[];
  await p.route('**/api/pc',r=>r.fulfill({json:[{id:'one',title:'Приложение'}]}));
  await p.route('**/api/win-assist',r=>{
    const d=r.request().postDataJSON();win.push(d);
    if(d.op==='ui_list')return r.fulfill({json:{items:[{kind:'Edit',enabled:true,name:'Тема'},{kind:'Button',enabled:true,name:'Вперёд'},{kind:'Edit',enabled:true,blocked:true,name:'Пароль'}]}});
    if(d.op==='audio_list')return r.fulfill({json:{devices:[{name:'Динамики',id:'s',volume:25,default:true}]}});
    return r.fulfill({json:{name:d.name||'Динамики',volume:d.level}});
  });
  const denied=await p.evaluate(()=>runTool('win_ui_act',{window:'one',name:'Пароль',action:'fill',value:'тест'}));
  assert.match(denied.text,/секрета/);
  const run=async(name,args,approve=true)=>{
    const task=p.evaluate(([n,a])=>runTool(n,a,{model:'bot:gpt'}),[name,args]);
    await p.waitForSelector('#confirmFile[open]');
    await p.click(approve?'#cfYes':'#cfNo');return task;
  };
  await run('win_audio_set',{action:'volume',level:40});assert.equal(win.at(-1).level,40);
  await run('win_ui_act',{window:'one',name:'Тема',action:'fill',value:'новости'});
  assert.equal(win.at(-1).op,'ui_set');assert.ok(win.at(-1).confirmed);
  await run('win_ui_act',{window:'one',name:'Вперёд',action:'press'},false);
  assert.ok(!win.some(w=>w.op==='ui_invoke'));
  const r=await run('create_document',{path:'hello.docx',content:'Привет'});
  assert.ok(fs.existsSync(ws+'/hello.docx'),r.text);
  await run('move_file',{path:'hello.docx',to:'new.docx'});
  assert.ok(fs.existsSync(ws+'/new.docx'));
  await run('sort_files',{path:''});
  assert.ok(fs.existsSync(ws+'/Документы/new.docx'));
  await p.evaluate(()=>undoAction(state.actions.at(-1)));await wait();
  assert.ok(fs.existsSync(ws+'/new.docx'));
  await mode('read');
  assert.ok(await p.evaluate(()=>['win_audio_set','win_ui_act','sort_files','move_file','browser','create_document'].every(k=>effectivePerm(k)==='off')));
  assert.deepEqual(errors,[]);console.log('PASS 0.11 skills, isolated jobs, plans, audio/UIA, exports, sorting and undo');
 }finally{app?.kill();await b.close();server.close()}
})().catch(e=>{console.error('FAIL',e);process.exit(1)});
