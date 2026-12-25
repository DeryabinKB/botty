// 0.13.0 hybrid: the cloud bot writes the brief, the local model works with tools, the cloud reviews,
// the local model fixes once. The cloud must never see the system prompt, notes or tool outputs.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const TOKEN='remote-token-0123456789abcdef';const cloud=[],local=[];
const ollama=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:[{name:'qwen3:8b'}]});
  if(req.url==='/api/show')return send({capabilities:['completion','tools']});
  if(req.url==='/api/chat'){const b=JSON.parse(raw);local.push(b);const last=b.messages.at(-1);
    if(last.role==='user'&&/замечания/.test(last.content))return send({done:true,message:{content:'Итог: 2+2*2 = 6, порядок действий учтён.'}});
    if(!b.messages.some(m=>m.role==='tool'))return send({done:true,message:{content:'',tool_calls:[{function:{name:'calculator',arguments:{expression:'2+2*2'}}}]}});
    return send({done:true,message:{content:'Получилось 6.'}});}
  res.writeHead(404);res.end();});
const relay=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;const send=(c,x)=>{res.writeHead(c,{'Content-Type':'application/json'});res.end(JSON.stringify(x))};
  if(req.headers['x-token']!==TOKEN)return send(403,{error:'forbidden'});
  if(req.url==='/llm/bot/models')return send(200,{models:['gemini-fast']});
  if(req.url==='/llm/bot/chat'){const b=JSON.parse(raw);cloud.push(b);const sys=b.messages[0].content;
    if(/планировщик/.test(sys))return send(200,{content:'1. Вызови calculator с 2+2*2.\n2. Объясни порядок действий.'});
    if(/проверяющий/.test(sys))return send(200,{content:'ИСПРАВИТЬ:\n- не объяснён порядок действий'});}
  send(404,{});});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/thy-');fs.mkdirSync(cache+'/Botti');fs.writeFileSync(cache+'/Botti/home.json',JSON.stringify({token:TOKEN,url:'http://127.0.0.1:18443'}));
 const b=await chromium.launch();let app;
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));await new Promise(ok=>relay.listen(18443,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(30000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  await p.goto('http://127.0.0.1:17541');await wait();
  await p.evaluate(()=>{state.notes=['секретная заметка про кота']});
  await p.waitForSelector('#hybridCloud:not([hidden])');
  await p.selectOption('#hybridCloud','bot:gemini-fast');await wait();
  assert.equal(JSON.parse(fs.readFileSync(cache+'/Botti/history.json','utf8')).prefs.hybrid,'bot:gemini-fast');
  // small talk: no cloud call at all
  await p.fill('#input','Привет!');await p.click('#send');await wait();
  assert.equal(cloud.length,0,'small talk stays local');
  assert.match(await p.locator('.assistant .tools').last().textContent(),/🤝 qwen3:8b · простая просьба/);
  // real task: brief → local tools → review → fix
  await p.fill('#input','Посчитай 2+2*2 и объясни');await p.click('#send');await wait();
  assert.equal(cloud.length,2,'brief + review');
  for(const c of cloud){const all=JSON.stringify(c);assert.ok(!all.includes('секретная заметка'),'notes never reach the cloud');assert.ok(!all.includes('Результаты инструментов'),'raw tool results never reach the cloud');}
  assert.match(cloud[0].messages[1].content,/Просьба:\nПосчитай 2\+2\*2/);assert.equal(cloud[0].messages.length,2);
  assert.match(cloud[1].messages[1].content,/Вызванные инструменты: calculator/);
  const withBrief=local.find(x=>/Техзадание от облачной модели[\s\S]*Вызови calculator/.test(x.messages[0].content));
  assert.ok(withBrief,'local model got the brief');assert.ok(local.every(x=>x.model==='qwen3:8b'));
  const text=await p.locator('.assistant .content').last().textContent();
  assert.match(text,/Итог: 2\+2\*2 = 6/);
  assert.match(await p.locator('.assistant .tools').last().textContent(),/план .*исправлено по замечаниям/);
  assert.deepEqual(errs,[]);console.log('PASS hybrid');
 }finally{app?.kill();await b.close();ollama.close();relay.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
