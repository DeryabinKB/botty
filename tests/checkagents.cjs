// Real Goose 1.64 ACP, simulated Ollama, no external inference or filesystem tools.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const calls=[],workers=[],problems=[];
let fail=true,busy=0,peak=0;
const server=http.createServer(async(req,res)=>{
 let raw='';for await(const chunk of req)raw+=chunk;
 const send=x=>{res.writeHead(200,{'Content-Type':'application/json'});res.end(JSON.stringify(x))};
 if(req.url==='/api/tags')return send({models:[{name:'tiny',model:'tiny',size:128,digest:'a'.repeat(64),modified_at:'2025-01-01T10:00:00Z',details:{family:'llama',families:['llama'],format:'gguf',parameter_size:'8B',quantization_level:'Q4_0',parent_model:''}},{name:'other:cloud',remote_host:'cloud'}]});
 if(req.url==='/api/show')return send({capabilities:['tools','completion']});
 if(req.url==='/api/version')return send({version:'0.18.0'});
 if(!raw)return send({});
 const b=JSON.parse(raw);
 if(req.url==='/api/chat'){
  const sys=b.messages[0].content;
  let content='FINAL';
  if(sys.startsWith('Ты руководитель субагентов'))content=JSON.stringify({tasks:[
   {title:'Первый',task:'ALPHA_TASK',worker:1,files:[1],skill:'qa-test'},
   {title:'Второй',task:'BETA_TASK',worker:1,files:[2]}]});
  if(sys.startsWith('Ты самостоятельный'))content=b.messages.at(-1).content.includes('INNER_REQUEST')?'INNER_RESULT':'OUTER_RESULT';
  calls.push(b);
  return send({done:true,message:{role:'assistant',content}});
 }
 if(req.url!=='/v1/chat/completions'){res.writeHead(404);res.end();return}
 workers.push(b);
 const a=raw.includes('ALPHA_TASK'),used=b.messages.some(m=>m.role==='tool');
 const names=(b.tools||[]).map(t=>t.function.name);
 if(names.some(k=>!['load_skill','zhelezyaka__calculator'].includes(k)))problems.push(names);
 const calc=a&&!used&&names.includes('zhelezyaka__calculator');
 busy++;peak=Math.max(busy,peak);
 await new Promise(r=>setTimeout(r,700));busy--;
 res.writeHead(200,{'Content-Type':'text/event-stream','Cache-Control':'no-cache'});
 function emit(delta,finish_reason=null){
  res.write('data: '+JSON.stringify({id:'chatcmpl-test',object:'chat.completion.chunk',created:Math.floor(Date.now()/1000),model:'tiny',choices:[{index:0,delta,finish_reason}]})+'\n\n');
 }
 if(calc)emit({role:'assistant',content:null,tool_calls:[{index:0,id:'case1',type:'function',function:{name:'zhelezyaka__calculator',arguments:'{"expression":"7*8"}'}}]});
 else emit({role:'assistant',content:a?'ALPHA_RESULT':fail?' ':'BETA_RESULT'});
 emit({},calc?'tool_calls':'stop');res.end('data: [DONE]\n\n');
});
(async()=>{
 const cache=fs.mkdtempSync(__dirname+'/test-agents-'),browser=await chromium.launch();
 let app,p;
 try{
  await new Promise((ok,fail)=>server.once('error',fail).listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache,HOME:cache},stdio:'ignore'});
  await new Promise(r=>setTimeout(r,950));
  p=await browser.newPage({viewport:{width:1140,height:840}});await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});
  p.setDefaultTimeout(14000);p.on('pageerror',e=>problems.push(e.message));
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy&&!$('teamOpen').disabled);
  await p.goto('http://127.0.0.1:17541');await wait();
  const click=id=>p.click('#'+id);
  await p.evaluate(async()=>{
   state.notes=['PRIVATE_NOTE'];
   state.skills=[{match:'qa-test',about:'Инструкция QA',on:true,body:'QA_BODY references/a.md',files:[{name:'references/a.md',text:'QA_DOC'},{name:'assets/b.txt',text:'UNUSED_DOC'}]}];
   state.recipes=[{name:'Внутренний',body:'INNER_REQUEST'},{name:'Внешний',body:'OUTER_REQUEST {{>Внутренний}}'}];
   await save();
  });await wait();
  await click('teamOpen');await p.fill('#teamPrompt','Раздели проверку');await p.check('#teamDelegate');
  for(const id of ['teamParallel','agentGate','agentCalc','agentSkills','agentMap'])await p.check('#'+id);
  assert.equal(await p.locator('#teamWork option[value*="cloud"]').count(),0);
  await p.setInputFiles('#teamFiles',['ONE','TWO'].map(n=>({name:n+'.py',mimeType:'text/plain',buffer:Buffer.from('def known_'+n+'():\n  return "DOC_'+n+'"')})));
  await p.waitForFunction(()=>$('teamDocs').textContent.includes('TWO.py'));
  await click('teamAdd');
  const disk=()=>JSON.parse(fs.readFileSync(cache+'/Botti/tasks.json','utf8')).jobs;
  const until=async fn=>{for(let n=0;n<240;n++){if(fn())return;await new Promise(r=>setTimeout(r,100))}throw Error('timeout '+JSON.stringify(disk().map(x=>[x.state,x.note])))};
  const button=name=>p.getByRole('button',{name,exact:true}).click();
  await until(()=>disk()[0].awaiting);
  assert.equal(workers.length,0);assert.match(JSON.stringify(calls),/known_ONE/);assert.doesNotMatch(JSON.stringify(calls),/QA_BODY|DOC_ONE|PRIVATE_NOTE/);
  await p.locator('.agentRow button').first().click();
  await p.fill('#wp_tokens','843');await click('wp_apply');
  await button('Одобрить и запустить');
  await until(()=>disk()[0].state==='failed');
  assert.ok(workers.every(x=>x.options?.num_predict===(JSON.stringify(x).includes('ALPHA_TASK')?843:4096)));
  assert.equal(peak,2);assert.equal(disk()[0].parts[0].answer,'ALPHA_RESULT');
  assert.deepEqual(disk()[0].parts[0].log,['7*8 = 56']);
  assert.doesNotMatch(JSON.stringify(workers),/PRIVATE_NOTE|UNUSED_DOC/);
  const a=workers.filter(x=>JSON.stringify(x).includes('ALPHA_TASK'));
  assert.match(JSON.stringify(a),/QA_DOC/);assert.match(JSON.stringify(a),/DOC_ONE/);
  assert.doesNotMatch(JSON.stringify(a),/DOC_TWO|BETA_TASK/);
  assert.doesNotMatch(JSON.stringify(workers.filter(x=>JSON.stringify(x).includes('BETA_TASK'))),/DOC_ONE|QA_BODY|ALPHA_TASK/);
  const betaCount=()=>workers.filter(x=>JSON.stringify(x).includes('BETA_TASK')).length;
  const previous=betaCount(); // Goose can retry an empty completion internally.
  fail=false;await p.reload();await wait();await click('teamOpen');await button('Продолжить');
  await until(()=>disk()[0].state==='done');
  assert.equal(workers.filter(x=>JSON.stringify(x).includes('ALPHA_TASK')).length,a.length);
  assert.match(JSON.stringify(calls.at(-1)),/ALPHA_RESULT/);assert.match(JSON.stringify(calls.at(-1)),/BETA_RESULT/);
  assert.equal(betaCount(),previous+1);const beforeRetry=workers.length;
  await p.click('.agentRow summary');p.once('dialog',d=>d.accept());await p.locator('.agentRow button').first().click();
  await until(()=>workers.length>beforeRetry&&disk()[0].state==='done');
  assert.equal(betaCount(),previous+1);
  await p.click('#team [data-close]');await click('showRecipes');
  await p.selectOption('#recipeChoice','-1');await p.fill('#recipeName','Итог');
  await p.fill('#recipeBody','Итог по {{>Внешний}}');await click('recipeStages');
  await p.selectOption('#agentEngine','native');await p.uncheck('#agentGate');await click('teamAdd');
  await until(()=>disk()[1]?.state==='done');
  assert.equal(disk()[1].parts[1].answer,'OUTER_RESULT');
  assert.match(JSON.stringify(calls.at(-2)),/INNER_RESULT/);assert.match(JSON.stringify(calls.at(-1)),/OUTER_RESULT/);
  assert.deepEqual(problems,[]);
  console.log('PASS agents real Goose, parallel sessions, gate, skills, calculator, isolated files, failure, reload, selective retry, recipe graph');
 }catch(e){if(p)console.log(problems,workers.length,calls.length,(await p.locator('#team').innerText()).slice(-790));throw e}
 finally{app?.kill();await browser.close();server.closeAllConnections();server.close();fs.rmSync(cache,{recursive:true,force:true})}
})().catch(e=>{console.error(e);process.exit(1)});
