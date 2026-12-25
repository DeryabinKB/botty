// 0.14.0 other engines: a running LiteRT-LM (OpenAI API on 9379) joins the model list, chats with tools,
// shows up in «Настроить ПК», and the benchmark compares it with an Ollama model.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const answer=q=>/ВЕСНА/.test(q)?'ВЕСНА':/ТЕСТ/.test(q)?'ТЕСТ':/Север 2049/.test(q)?'Север 2049':/второе по величине/.test(q)?'604':'';
const litertReqs=[];
const ollama=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:[{name:'qwen3.5:9b'}]});
  if(req.url==='/api/ps')return send({models:[]});
  if(req.url==='/api/show')return send({capabilities:['completion','tools']});
  if(req.url==='/api/chat'){const b=JSON.parse(raw);return send({done:true,message:{content:answer(b.messages.at(-1).content)||'олл'}});}
  res.writeHead(404);res.end();});
const sse=(res,ev)=>{res.writeHead(200,{'Content-Type':'text/event-stream'});for(const e of ev)res.write('data: '+JSON.stringify(e)+'\n\n');res.end('data: [DONE]\n\n')};
const litert=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;
  if(req.url==='/v1/models'){res.setHeader('Content-Type','application/json');return res.end(JSON.stringify({data:[{id:'gemma4-12b'},{id:'embeddinggemma-300m'}]}))}
  if(req.url==='/v1/chat/completions'){const b=JSON.parse(raw);litertReqs.push(b);const q=b.messages.filter(m=>m.role==='user').at(-1).content;
    const a=answer(q);if(a)return sse(res,[{choices:[{delta:{content:a}}]}]);
    if(!b.messages.some(m=>m.role==='tool'))return sse(res,[{choices:[{delta:{tool_calls:[{index:0,id:'c1',function:{name:'calculator',arguments:'{"expression":"6*7"}'}}]}}]}]);
    return sse(res,[{choices:[{delta:{content:'Это 42.'}}]}]);}
  res.writeHead(404);res.end();});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/ten-');const b=await chromium.launch();let app;
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));await new Promise(ok=>litert.listen(9379,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(60000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  await p.goto('http://127.0.0.1:17541');await wait();
  const opts=await p.evaluate(()=>[...document.querySelectorAll('#model option')].map(o=>[o.value,o.textContent]));
  assert.ok(opts.some(([v,t])=>v==='e:litert:gemma4-12b'&&t==='⚡ gemma4-12b · LiteRT'),JSON.stringify(opts));
  assert.ok(!opts.some(([v])=>/embedding/.test(v)),'embedding models are not chat models');
  // chat with tools through the engine
  await p.selectOption('#model','e:litert:gemma4-12b');
  await p.fill('#input','Сколько будет 6*7? Посчитай');await p.click('#send');await wait();
  assert.equal(litertReqs[0].model,'gemma4-12b');assert.ok(litertReqs[0].tools.length>3);
  assert.match(await p.locator('.assistant .content').last().textContent(),/6\*7 = 42[\s\S]*Это 42\./);
  // «Настроить ПК» shows it as running; installs are Windows-only
  await p.click('#setupOpen');
  await p.waitForFunction(()=>/LiteRT-LM \(Google\) · работает · моделей: 1/.test(document.getElementById('engineRows').textContent));
  assert.match(await p.locator('#engineRows').textContent(),/Lemonade \(AMD\) · не установлен[\s\S]*только для Windows/);
  assert.equal(await p.locator('#engineRows button:text("Установить")').count(),0);
  await p.click('#setupClose');
  // benchmark: Ollama model vs LiteRT model
  await p.evaluate(()=>$('benchOpen').click());
  await p.selectOption('#benchSuite','engine');await p.selectOption('#benchModel','qwen3.5:9b');await p.selectOption('#benchModel2','e:litert:gemma4-12b');
  assert.ok(await p.locator('#benchPair').isDisabled(),'Goose pairing off while comparing models');
  await p.selectOption('#benchRounds','1');await p.uncheck('#benchTools');
  await p.click('#benchStart');await p.waitForFunction(()=>/^Готово/.test(document.getElementById('benchStatus').textContent),null,{timeout:90000});
  const table=await p.locator('#benchSummary').textContent();
  assert.match(table,/qwen3\.5:9b/);assert.match(table,/⚡ gemma4-12b · LiteRT/);
  assert.match(await p.locator('#benchStatus').textContent(),/верно 6 из 6/);
  assert.deepEqual(errs,[]);console.log('PASS engines');
 }finally{app?.kill();await b.close();ollama.close();litert.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
