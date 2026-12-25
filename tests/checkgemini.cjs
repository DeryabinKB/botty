// 0.9 subscription bots on the server (via the relay): auto setup, text tool protocol, limit fallback.
// 0.14: the Gemini API-key part of this test went away together with the feature.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const TOKEN='remote-token-0123456789abcdef',KEY='AIzaTESTKEY0123456789abcdefghij';const llm=[];let mode='tool',serverKey=false,bots=false,botMode='ok';const botReqs=[];
const localRequests=[];
const ollama=http.createServer(async(req,res)=>{req.setEncoding('utf8');let raw='';for await(const c of req)raw+=c;
  if(req.url==='/api/chat')localRequests.push(JSON.parse(raw));const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:[{name:'gemma4:12b'}]});
  if(req.url==='/api/show')return send({capabilities:['completion','tools']});
  if(req.url==='/api/chat')return send({done:true,message:{content:'локальная'}});res.writeHead(404);res.end();});
const sse=(res,events)=>{res.writeHead(200,{'Content-Type':'text/event-stream'});for(const e of events)res.write('data: '+JSON.stringify(e)+'\n\n');res.end('data: [DONE]\n\n')};
const relay=http.createServer(async(req,res)=>{req.setEncoding('utf8');let raw='';for await(const c of req)raw+=c;const send=(c,x)=>{res.writeHead(c,{'Content-Type':'application/json'});res.end(JSON.stringify(x))};
  if(req.headers['x-token']!==TOKEN)return send(403,{error:'forbidden'});
  if(req.url==='/devices')return send(200,{pc:{online:true},laptop:{online:false},hub:{online:false}});
  if(req.url==='/llm/key')return send(200,{set:serverKey});
  if(req.url==='/llm/bot/models')return send(200,{models:bots?['gemini','gemini-fast','gpt']:[]});
  if(req.url==='/llm/bot/chat'){const d=JSON.parse(raw);botReqs.push(d);
    if(botMode==='limit')return send(502,{error:'лимит подписки исчерпан: usage limit'});
    const last=d.messages.at(-1).content;
    if(/Посчитай/.test(last)&&!d.messages.some(m=>m.role==='user'&&/Результаты инструментов/.test(m.content)))return send(200,{content:'TOOL: calculator {"expression": "15000-(700+1500+500)-2000"}',model:d.model});
    return send(200,{content:'Бот '+d.model+': готово, 10300.',model:d.model});}
  if(req.url.startsWith('/llm/')){
    if(!req.headers['x-gemini-key']&&serverKey)req.headers['x-gemini-key']=KEY;
    if(req.headers['x-gemini-key']!==KEY)return send(400,[{error:{message:'API key not valid'}}]);
    if(req.url==='/llm/models')return send(200,{data:['gemini-transcribe-1','gemini-robotics-er-2-preview','gemini-pro-latest','gemini-omni-1.2-flash','gemini-nano-banana-3','gemini-flash-lite-latest','gemini-flash-latest','gemini-decision-1','gemini-3-pro','gemini-3-flash','text-embedding-005'].map(id=>({id:'models/'+id}))});
    const body=JSON.parse(raw);llm.push(body);
    if(mode==='limit'||(mode==='after-tool'&&body.messages.some(m=>m.role==='tool')))return send(429,[{error:{message:'Resource has been exhausted'}}]);
    const hasTool=body.messages.some(m=>m.role==='tool');
    if(!hasTool)return sse(res,[{choices:[{delta:{tool_calls:[{index:0,function:{name:'calculator',arguments:'{"expres'}}]}}]},{choices:[{delta:{tool_calls:[{index:0,function:{arguments:'sion": "15000-(700+1500+500)-2000"}'}}]}}]}]);
    return sse(res,[{choices:[{delta:{content:'Останется '}}]},{choices:[{delta:{content:'10300 ₽.'}}]},{choices:[],usage:{completion_tokens:7}}]);
  }
  send(404,{});});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/tg-');const b=await chromium.launch();let app;
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));await new Promise(ok=>relay.listen(18443,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(30000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  await p.goto('http://127.0.0.1:17541');await wait();
  await p.evaluate(t=>home('set',{token:t,url:'http://127.0.0.1:18443'}),TOKEN);
  // subscription bots: listed, «Авто» only by the user's choice, answer through the text tool protocol, fall back to Gemma on limits
  bots=true;
  // bot list is cached for 10 min in the app: restart it to pick up the change
  app.kill();await new Promise(r=>setTimeout(r,500));app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,900));
  await p.reload();await wait();
  // 0.19.1: bots appearing must NOT move a local chat to the cloud by themselves
  await p.waitForFunction(()=>[...model.options].some(o=>o.value==='bot:gemini'));
  assert.equal(await p.evaluate(()=>model.value),'gemma4:12b');
  await p.fill('#input','локальный вопрос');await p.click('#send');await wait();
  assert.equal(botReqs.length,0,'no cloud request in a local chat');
  assert.match(await p.locator('.assistant .content').last().textContent(),/локальная/);
  // the user sets «Авто» with Gemini on purpose
  await p.click('#settings');await p.click('#prefNav [data-pane=models]');
  await p.selectOption('#fastModel','bot:gemini-fast');await p.selectOption('#smartModel','bot:gemini');await p.check('#autoModel');
  await p.click('#apply');await wait();
  await p.waitForFunction(()=>model.value==='__auto');
  assert.match(await p.evaluate(()=>model.selectedOptions[0].textContent),/Авто · Сбалансированный: ☁ Gemini быстрый \/ ☁ Gemini \(подписка\)/);
  await p.click('#new');await p.fill('#input','Посчитай бюджет: 15000 минус 700, 1500, 500 и 2000');await p.click('#send');await wait();
  assert.equal(botReqs[0].model,'gemini');assert.match(botReqs[0].messages[0].content,/ИНСТРУМЕНТЫ/);
  assert.match(await p.locator('.assistant .content').last().textContent(),/🧮 15000-\(700\+1500\+500\)-2000 = 10300[\s\S]*Бот gemini: готово/);
  assert.match(await p.locator('.assistant .tools').last().textContent(),/авто → bot:gemini/);
  await p.fill('#input','привет');await p.click('#send');await wait();assert.equal(botReqs.at(-1).model,'gemini-fast');
  botMode='limit';await p.fill('#input','ещё привет');await p.click('#send');await wait();
  assert.match(await p.locator('.assistant .content').last().textContent(),/☁ лимит Gemini исчерпан — отвечает локальная gemma4:12b/);
  assert.equal(await p.evaluate(()=>typeof geminiOp+document.querySelectorAll('#gemBlock,#provBlock').length),'undefined0','key settings are gone');
  assert.deepEqual(errs,[]);console.log('PASS gemini');
 }finally{app?.kill();await b.close();ollama.close();relay.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
