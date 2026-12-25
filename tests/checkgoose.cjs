// Optional end-to-end Linux test with Goose CLI 1.64.0 in PATH, real ACP and simulated Ollama.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process'),path=require('node:path');
const posts=[],errors=[],cloud=[];
let exercise=false,toolsExpected=true,stopCase=false;
const server=http.createServer(async(req,res)=>{
  req.setEncoding('utf8');let raw='';for await(const chunk of req)raw+=chunk;
  const data=raw?JSON.parse(raw):{};
  const send=(x,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(x));};
  if(req.url==='/api/tags')return send({models:[{name:'other:cloud',remote_host:'cloud'},{name:'tiny',model:'tiny',size:128,digest:'a'.repeat(64),modified_at:'2025-01-01T10:00:00Z',details:{family:'llama',families:['llama'],format:'gguf',parameter_size:'8B',quantization_level:'Q4_0',parent_model:''}}]});
  if(req.url==='/api/show')return send({capabilities:['tools','completion','vision'],model_info:{'general.architecture':'llama','llama.context_length':32768}});
  if(req.url==='/api/version')return send({version:'0.18.0'});
  if(req.url==='/api/chat'&&data.model==='other:cloud'){
    cloud.push(data);
    return send({done:true,message:{content:cloud.length===1?'CLOUD_PLAN':'OK'}});
  }
  if(req.url==='/api/chat')return send({done:true,message:{role:'assistant',content:'Родной движок'}});
  if(req.url!=='/v1/chat/completions')return send({},404);
  const names=(data.tools||[]).map(t=>t.function.name);
  const calc=names.includes('zhelezyaka__calculator'), used=data.messages.find(m=>m.role==='tool');
  console.log('SSE',data.model,'tools',names.length,'calc',calc,'result',used?.content?.slice(0,80));
  if(names.some(k=>k!=='load_skill'&&!k.startsWith('zhelezyaka__')))errors.push('unexpected extension');
  posts.push(data);
  const request=exercise&&calc&&!used;
  res.writeHead(200,{'Content-Type':'text/event-stream','Cache-Control':'no-cache'});
  function emit(delta,finish_reason=null){
    res.write('data: '+JSON.stringify({id:'chatcmpl-test',object:'chat.completion.chunk',created:Math.floor(Date.now()/1000),model:'tiny',choices:[{index:0,delta,finish_reason}]})+'\n\n')
  }
  if(request)emit({role:'assistant',content:null,tool_calls:[{index:0,id:'call_1001',type:'function',function:{name:'zhelezyaka__calculator',arguments:'{"expression":"7*8"}'}}]});
  else {
    emit({role:'assistant',content:'Поток '});
    if(stopCase)return;
    emit({content:used&&JSON.stringify(used).includes('56')?'расчёт 56':'завершён'});
  }
  emit({},request?'tool_calls':'stop');
  res.end('data: [DONE]\n\n');
});
(async()=>{
 const cache=fs.mkdtempSync(path.join(require('node:os').tmpdir(),'zh-goose-ui-'));
 let b,app,p;
 try{
  await new Promise(ok=>server.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache,PATH:process.env.PATH},stdio:'ignore'});await new Promise(r=>setTimeout(r,950));
  b=await chromium.launch();
  p=await b.newPage({viewport:{width:1024,height:690}});await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});
  p.on('pageerror',e=>errors.push(e.message));p.setDefaultTimeout(22000);
  const wait=()=>p.waitForFunction(()=>state&&!checkingEngine&&!connecting&&!saving&&!reading&&!busy);
  const send=async text=>{await p.fill('#input',text);await p.click('#send');};
  const turn=async text=>{await send(text);await wait()};
  const last=()=>p.locator('.assistant .content').last().textContent();
  await p.goto('http://127.0.0.1:17541');await wait();
  const eng=p.locator('select').filter({has:p.locator('option[value="goose"]')}).first();
  const original=await eng.inputValue();
  assert.notEqual(original,'goose');
  await p.selectOption('#model','tiny');
  await turn('Проверка родного');assert.match(await last(),/Родной движок/);
  await eng.selectOption('goose');await wait();
  assert.equal(await eng.inputValue(),'goose');
  await turn('Скажи МАРКЕР_1');
  assert.match(await last(),/Поток завершён/);assert.equal(posts.length,1);
  assert.equal(posts[0].model,'tiny');assert.ok(JSON.stringify(posts[0].messages).includes('МАРКЕР_1'));
  await turn('Что я написал ранее? МАРКЕР_2');
  assert.match(await last(),/Поток завершён/);assert.equal(posts.length,2);
  assert.ok(JSON.stringify(posts[1].messages).includes('МАРКЕР_1'));
  if(toolsExpected){
   exercise=true;await turn('Проверь цену закупки через калькулятор');
   assert.match(await last(),/расчёт 56/);exercise=false;
   await p.selectOption('#actionMode','chat');await wait();await turn('Только общаемся');
   assert.ok(!(posts.at(-1).tools||[]).some(t=>t.function.name.startsWith('zhelezyaka__')));
  }
  await p.selectOption('#hybridCloud','ollama-cloud:other:cloud');await wait();
  await turn('Составь план '+ 'проверки '.repeat(30));assert.equal(cloud.length,0);
  await p.check('#gooseCloud');
  await turn('Составь план '+ 'проверки '.repeat(30));
  assert.equal(cloud.length,2);
  assert.ok(JSON.stringify(posts.at(-1)).includes('CLOUD_PLAN'));
  await p.selectOption('#hybridCloud','');await wait();
  await p.setInputFiles('#filePicker',{name:'data.txt',mimeType:'text/plain',buffer:Buffer.from('DOC_MARKER')});
  await wait();await turn('Что в документе?');
  assert.ok(JSON.stringify(posts.at(-1).messages).includes('DOC_MARKER'));
  await p.setInputFiles('#filePicker',__dirname+'/pic.png');await wait();
  await turn('Опиши снимок');assert.ok(JSON.stringify(posts.at(-1).messages).includes('Описание изображений локальной моделью'));
  await p.click('#new');await wait();await eng.selectOption('goose');await wait();
  await p.selectOption('#model','ollama-cloud:other:cloud');
  const before=posts.length;
  p.once('dialog',d=>d.dismiss());await turn('Отказ');assert.equal(posts.length,before);
  p.once('dialog',d=>d.accept());await turn('ТЕСТ_ОБЛАКА');
  assert.equal(posts.at(-1).model,'other:cloud');
  await p.selectOption('#model','tiny');
  stopCase=true;
  await send('Тест остановки');
  await p.waitForFunction(()=>busy&&document.querySelectorAll('.assistant .content')[document.querySelectorAll('.assistant .content').length-1].textContent.includes('Поток'));
  await p.click('#send');await wait();stopCase=false;
  await eng.selectOption(original);await wait();await turn('Снова родной');
  assert.match(await last(),/Родной движок/);assert.deepEqual(errors,[]);
  await p.click('#new');await wait();assert.equal(await eng.inputValue(),original);
  assert.deepEqual(errors,[]);
  console.log('PASS real Goose ACP, fake Ollama, model, history, stop, switch and back; tools='+toolsExpected);
 }catch(e){if(p)console.log(errors,(await p.locator('body').innerText()).slice(-470));throw e}
 finally{app?.kill();if(b)await b.close();server.closeAllConnections();server.close();fs.rmSync(cache,{recursive:true,force:true});}
})().catch(e=>{console.error('FAIL',e);process.exit(1)});
