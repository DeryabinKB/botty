// Real browser and local app. All model responses below are deterministic.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const calls=[],errors=[];
let failure='chars';
const server=http.createServer(async(req,res)=>{
 let raw='';for await(const chunk of req)raw+=chunk;
 const send=x=>res.end(JSON.stringify(x));
 if(req.url==='/api/tags')return send({models:[{name:'tiny'}]});
 if(req.url==='/api/show')return send({capabilities:['tools','completion']});
 if(req.url!=='/api/chat')return send({});
 const b=JSON.parse(raw),sys=b.messages[0].content;
 let content='Итог';
 if(sys.startsWith('Ты руководитель субагентов'))content=JSON.stringify({tasks:[
  {title:'Проверить',task:'QA_ONE',worker:1,role:'qa'},
  {title:'Исправить',task:'DEV_TWO',worker:1,role:'developer'}]});
 if(sys.startsWith('Ты самостоятельный')){
  calls.push(b);
  if(b.messages[1].content.includes('DEV_TWO')&&failure==='time')return;
  content=b.messages[1].content.includes('DEV_TWO')&&failure==='chars'?'X'.repeat(220):'Проверено';
 }
 send({done:true,eval_count:13,prompt_eval_count:66,message:{role:'assistant',content}});
});
(async()=>{
 const cache=fs.mkdtempSync(__dirname+'/test-019-'),browser=await chromium.launch();
 const ws=cache+'/ws';fs.mkdirSync(ws);fs.writeFileSync(ws+'/old.txt','первый');
 let app,p;
 try{
  await new Promise((ok,fail)=>server.once('error',fail).listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache,HOME:cache},stdio:'ignore'});
  await new Promise(r=>setTimeout(r,1050));
  p=await browser.newPage({viewport:{width:1080,height:840}});await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});
  p.setDefaultTimeout(12500);p.on('pageerror',e=>errors.push(e.message));
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy&&!$('teamOpen').disabled);
  await p.goto('http://127.0.0.1:17541');await wait();
  const click=id=>p.click('#'+id),fill=(id,v)=>p.fill('#'+id,v);
  const button=name=>p.getByRole('button',{name,exact:true}).click();
  const points=()=>p.evaluate(async()=>await (await request('file-points')).json());
  await p.evaluate(async ws=>{
   await files('set',{path:ws});wsRoot=ws;
   state.prefs.actionMode='auto';
   const reply={};
   for(const [path,content] of [['old.txt','второй'],['new.md','создан'],['old.txt','третий']]){
    const r=await runTool('write_file',{path,content},{reply});
    if(r.text.startsWith('Ошибка'))throw Error(r.text);
   }
   await save();
  },ws);
  assert.equal((await points()).points.length,3);
  assert.equal(new Set((await points()).points.map(p=>p.Batch)).size,1);
  await p.reload();await wait();await click('log');await p.click('#fileVersions summary');
  fs.writeFileSync(ws+'/new.md','ручная правка');
  await button('Вернуть к этой точке');await click('cfYes');
  await p.waitForFunction(()=>$('logError').textContent.includes('изменён'));
  assert.equal(fs.readFileSync(ws+'/old.txt','utf8'),'третий');
  assert.equal(fs.readFileSync(ws+'/new.md','utf8'),'ручная правка');
  fs.writeFileSync(ws+'/new.md','создан');
  await button('Вернуть к этой точке');await click('cfYes');
  await p.waitForSelector('#fileHistory button');
  await button('Повторить отменённые изменения');
  assert.equal(fs.readFileSync(ws+'/old.txt','utf8'),'первый');
  assert.ok(!fs.existsSync(ws+'/new.md'));
  await click('cfYes');await p.waitForFunction(()=>$('fileHistory').textContent.includes('Вернуть к этой точке'));
  assert.equal(fs.readFileSync(ws+'/old.txt','utf8'),'третий');
  assert.equal(fs.readFileSync(ws+'/new.md','utf8'),'создан');
  await p.click('#journal [data-close]');
  await click('teamOpen');await fill('teamPrompt','Проверить и исправить');await p.check('#teamDelegate');
  await p.selectOption('#agentEngine','native');await p.check('#agentGate');await click('profileSetup');
  await fill('wp_tokens','7');await click('wp_apply');assert.match(await p.textContent('#wp_error'),/128/);
  await fill('wp_tokens','777');await fill('wp_chars','130');await fill('wp_seconds','5');await click('wp_apply');
  await click('teamAdd');
  await p.waitForFunction(()=>$('teamList').textContent.includes('Одобрить и запустить'));
  assert.match(await p.textContent('#teamList'),/QA-инженер/);
  assert.match(await p.textContent('#teamList'),/Разработчик/);
  await p.locator('.agentRow button').first().click();
  await fill('wp_name','Мой QA');await fill('wp_prompt','SPECIFIC_QA_PROMPT');await fill('wp_tokens','900');await click('wp_save');
  await p.waitForFunction(()=>$('wp_error').textContent.includes('Сохранено'));await click('wp_apply');
  await button('Одобрить и запустить');
  const disk=()=>JSON.parse(fs.readFileSync(cache+'/Botti/tasks.json','utf8')).jobs[0];
  const until=async fn=>{for(let n=0;n<200;n++){if(fn())return;await new Promise(r=>setTimeout(r,90))}throw Error('timeout '+disk().state+' '+disk().note)};
  await until(()=>disk().state==='failed');
  assert.equal(calls.length,2);assert.match(calls[0].messages[0].content,/SPECIFIC_QA_PROMPT/);
  assert.doesNotMatch(calls[1].messages[0].content,/SPECIFIC_QA_PROMPT/);
  assert.equal(calls[0].options.num_predict,900);assert.equal(calls[1].options.num_predict,777);
  assert.equal(disk().parts[0].usedTokens,13);assert.match(disk().note,/знаков/);
  failure='time';await button('Продолжить');await until(()=>calls.length===3&&disk().state==='failed');
  assert.match(disk().note,/Истёк лимит/);
  failure='';await p.reload();await wait();await click('teamOpen');
  assert.equal(await p.evaluate(()=>state.workerProfiles[0].name),'Мой QA');
  await p.locator('.agentRow summary').last().click();await button('Профиль и лимиты');
  await fill('wp_tokens','1200');await click('wp_apply');await button('Продолжить');
  await until(()=>disk().state==='done');assert.equal(calls.length,4);assert.equal(calls[3].options.num_predict,1200);
  assert.equal(disk().parts[1].attempts,3);assert.equal(disk().parts[0].attempts,1);
  assert.deepEqual(errors,[]);
  console.log('PASS 0.19 group rollback, conflict, reboot, redo, auto QA, profile override, limits on tokens/time/text, resume');
 }catch(e){if(p)console.log(errors,(await p.locator('dialog[open]').allInnerTexts()).join(' ').slice(-540));throw e}
 finally{app?.kill();await browser.close();server.closeAllConnections();server.close();fs.rmSync(cache,{recursive:true,force:true})}
})().catch(e=>{console.error(e);process.exit(1)});
