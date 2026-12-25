// Optional end-to-end Linux test with Goose CLI 1.64.0 in PATH, real ACP and simulated Ollama.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process'),path=require('node:path');
const posts=[],errors=[];
let paused=false,wrong=false;
const server=http.createServer(async(req,res)=>{
  req.setEncoding('utf8');let raw='';for await(const chunk of req)raw+=chunk;
  const data=raw?JSON.parse(raw):{};
  const send=(x,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(x));};
  if(req.url==='/api/tags')return send({models:[{name:'other:cloud',remote_host:'cloud'},{name:'tiny',model:'tiny',size:128,digest:'a'.repeat(64),modified_at:'2025-01-01T10:00:00Z',details:{family:'llama',families:['llama'],format:'gguf',parameter_size:'8B',quantization_level:'Q4_0',parent_model:''}}]});
  if(req.url==='/api/show')return send({capabilities:['tools','completion'],model_info:{'general.architecture':'llama','llama.context_length':32768}});
  if(req.url==='/api/version')return send({version:'0.18.0'});
  if(!['/api/chat','/v1/chat/completions'].includes(req.url))return send({},404);
  if(paused)return;
  const g=req.url==='/v1/chat/completions';
  const user=data.messages.filter(m=>m.role==='user').at(-1)?.content||'';
  const content=JSON.stringify(user), tools=data.messages.filter(m=>m.role==='tool');
  const files=content.includes('price.txt'),calc=content.includes('137*29');
  const step=tools.length;
  const requires=files?['read_file','calculator']:calc?['calculator']:[];
  const op=requires[step];
  if(JSON.stringify(data).includes('БЕНЧ_ЛИЧНОЕ')||data.model!=='tiny')errors.push('unexpected private input or model');
  if(files&&step&&!JSON.stringify(tools[0]).includes('86'))errors.push('missing price');
  const args=op==='read_file'?{path:'price.txt'}:{expression:files?'86*37':'137*29'};
  const answer=wrong?'ошибка':files?'3182':calc?'3973':content.includes('2049')?'Север 2049':content.includes('819')?'604':content.includes('ВЕСНА')?'ВЕСНА':'ТЕСТ';
  posts.push([g,answer,op]);
  if(!g)return send({done:true,message:op?{role:'assistant',content:'',tool_calls:[{function:{name:op,arguments:args}}]}:{role:'assistant',content:answer}});
  res.writeHead(200,{'Content-Type':'text/event-stream','Cache-Control':'no-cache'});
  function emit(delta,finish_reason=null){
    res.write('data: '+JSON.stringify({id:'chatcmpl-test',object:'chat.completion.chunk',created:Math.floor(Date.now()/1000),model:'tiny',choices:[{index:0,delta,finish_reason}]})+'\n\n');
  }
  emit(op?{role:'assistant',content:null,tool_calls:[{index:0,id:'call_'+step,type:'function',function:{name:'zhelezyaka__'+op,arguments:JSON.stringify(args)}}]}:{role:'assistant',content:answer});
  emit({},op?'tool_calls':'stop');
  res.end('data: [DONE]\n\n');
});
(async()=>{
 const cache=fs.mkdtempSync(path.join(require('node:os').tmpdir(),'zh-bench-ui-'));
 let b,app,p;
 try{
  await new Promise((ok,fail)=>server.once('error',fail).listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,950));
  b=await chromium.launch();
  p=await b.newPage({viewport:{width:1024,height:690}});await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});
  p.on('pageerror',e=>errors.push(e.message));p.setDefaultTimeout(30000);
  const wait=()=>p.waitForFunction(()=>state&&!checkingEngine&&!connecting&&!saving&&!reading&&!busy);
  await p.goto('http://127.0.0.1:17541');await wait();
  await p.fill('#input','БЕНЧ_ЛИЧНОЕ');
  await p.evaluate(()=>state.notes.push('БЕНЧ_ЛИЧНОЕ'));
  const prev=await p.evaluate(()=>JSON.stringify(state.chats));
  await p.click('#settings');await p.click('#benchOpen');
  await p.waitForFunction(()=>!document.getElementById('benchPair').disabled);
  assert.equal(await p.inputValue('#benchSuite'),'model');
  await p.selectOption('#benchSuite','engine');
  await p.check('#benchPair');
  assert.deepEqual(await p.locator('#benchModel option').allTextContents(),['tiny']);
  assert.ok(await p.isChecked('#benchPair'));
  await p.selectOption('#benchRounds','1');
  await p.click('#benchStart');
  await p.waitForFunction(()=>!busy&&document.querySelector('#benchStatus').textContent.includes('Готово'),null,{timeout:100000});
  const details=await p.textContent('#benchDetails');
  console.log(details);
  assert.match(await p.textContent('#benchStatus'),/верно 10 из 10/);
  // 0.22.3: engines run one after another, Goose has its own warm-up — its process start is not timed as an answer
  assert.equal((details.match(/новый процесс/g)||[]).length,0);
  assert.equal((details.match(/повторное использование/g)||[]).length,5);
  assert.ok(details.indexOf('Goose №1')>details.lastIndexOf('Железяка №1'),'all Железяка tasks first, then Goose');
  assert.equal(posts.filter(a=>a[0]).length,9); // + Goose warm-up
  assert.equal(posts.filter(a=>!a[0]).length,9);
  if(process.env.BENCH_CAPTURE)await p.screenshot({path:process.env.BENCH_CAPTURE});
  await p.selectOption('#benchSuite','model');
  assert.ok(await p.isChecked('#benchPair'));
  await p.click('#benchStart');
  await p.waitForFunction(()=>!busy&&document.querySelector('#benchStatus').textContent.includes('Готово'),null,{timeout:110000});
  assert.equal(await p.locator('#benchSummary details tbody tr').count(),50,'two routes for 25 tasks');
  assert.match(await p.textContent('#benchSummary'),/Goose/);
  await p.selectOption('#benchSuite','engine');
  await p.uncheck('#benchPair');await p.uncheck('#benchTools');
  wrong=true;await p.click('#benchStart');await wait();
  assert.match(await p.textContent('#benchStatus'),/верно 0 из 3/);
  assert.match(await p.textContent('#benchDetails'),/не совпал/);
  paused=true;await p.click('#benchStart');await p.click('#benchStop');await wait();
  assert.match(await p.textContent('#benchStatus'),/Остановлено/);
  assert.equal(await p.inputValue('#input'),'БЕНЧ_ЛИЧНОЕ');
  assert.equal(await p.evaluate(()=>JSON.stringify(state.chats)),prev);
  assert.deepEqual(errors,[]);
  console.log('PASS isolated benchmark, real Goose fresh sessions, tool checks, wrong answers, cancel, native-only');
 }catch(e){if(p)console.log(errors,(await p.locator('body').innerText()).slice(-530));throw e}
 finally{app?.kill();if(b)await b.close();server.closeAllConnections();server.close();fs.rmSync(cache,{recursive:true,force:true});}
})().catch(e=>{console.error('FAIL',e);process.exit(1)});
