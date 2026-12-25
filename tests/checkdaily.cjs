// 0.9.2 everyday: weather tool (live Open-Meteo), semantic document search (embeddings mocked), repair journal,
// morning summary, clipboard (non-Windows error path).
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
let script=[];const posts=[];
// toy embedding: bag of key words → vector, enough to rank «геймпад» docs above others
const VOC=['геймпад','ds4','замер','вольт','принтер','пластик','рецепт','курица'];
const vec=t=>{t=t.toLowerCase();return VOC.map(w=>t.split(w).length-1+0.01)};
const reply=n=>typeof n==='string'?{done:true,message:{content:n}}:{done:true,message:{content:'',tool_calls:n.calls.map(([name,args])=>({function:{name,arguments:args}}))}};
const ollama=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;const send=x=>res.end(JSON.stringify(x));const d=raw?JSON.parse(raw):{};
  if(req.url==='/api/tags')return send({models:[{name:'gemma4:12b'},{name:'embeddinggemma'}]});
  if(req.url==='/api/show')return send({capabilities:['completion','tools']});
  if(req.url==='/api/embed')return send({embeddings:d.input.map(vec)});
  if(req.url==='/api/chat'){posts.push(d);return send(reply(script.shift()||'Готово.'))}
  res.writeHead(404);res.end();});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/td-');const ws=fs.mkdtempSync(__dirname+'/wsd-');
 fs.writeFileSync(ws+'/рецепты.md','Курица с рисом: рецепт на ужин.');fs.mkdirSync(ws+'/ремонт');
 fs.writeFileSync(ws+'/ремонт/геймпад.txt','DS4: замер на пине 3 — 1.8 вольт, геймпад не заряжается.');fs.writeFileSync(ws+'/принтер.txt','Пластик PETG для принтера.');
 const b=await chromium.launch();let app;
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(30000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  const sendText=async t=>{await p.fill('#input',t);await p.click('#send');await wait()};
  const last=()=>p.locator('.assistant .content').last().textContent();
  await p.goto('http://127.0.0.1:17541');await wait();
  await p.evaluate(ws=>files('set',{path:ws}).then(r=>{wsRoot=r.root}),ws);
  // weather (real Open-Meteo through the app)
  // no built-in city: the tool asks for one
  script=[{calls:[['weather',{}]]},'Какой город?'];await sendText('какая погода?');
  assert.match(posts.at(-1).messages.find(m=>m.role==='tool').content,/Город для погоды не задан/);
  // explicit city argument (geocoded)
  script=[{calls:[['weather',{city:'Казань'}]]},'Тепло.'];await sendText('погода в Казани?');
  assert.match(posts.at(-1).messages.find(m=>m.role==='tool').content,/Казань сейчас: [−+]?\d+°[\s\S]*сегодня: /);
  // own city from Settings → Повседневное
  await p.click('#settings');await p.click('#prefNav [data-pane=daily]');await p.fill('#weatherCity','Новосибирск');await p.click('#apply');await wait();
  assert.equal(await p.evaluate(()=>state.prefs.city),'Новосибирск');
  script=[{calls:[['weather',{}]]},'Холодно.'];await sendText('какая погода?');
  assert.match(posts.at(-1).messages.find(m=>m.role==='tool').content,/Новосибирск сейчас: [−+]?\d+°[\s\S]*сегодня: /);
  // semantic index + search
  await p.click('#settings');await p.click('#prefNav [data-pane=files]');await p.waitForFunction(()=>document.getElementById('embedModel').value==='embeddinggemma');
  await p.click('#docsIndex');await p.waitForFunction(()=>/Готово: 3 файлов/.test(document.getElementById('docsState').textContent));await p.keyboard.press('Escape');
  script=[{calls:[['search_documents',{query:'замеры геймпада DS4'}]]},'Нашла в ремонт/геймпад.txt'];await sendText('где я записывал замеры DS4?');
  const hit=posts.at(-1).messages.find(m=>m.role==='tool').content;assert.match(hit,/^\[1\] ремонт\/геймпад\.txt/);
  // repair journal: add, show, survives reload
  script=[{calls:[['repair_log',{device:'DualShock 4',entry:'пин 3 — 1.8 В'}]]},'Записала.'];await sendText('запиши в журнал DS4: пин 3 — 1.8 В');
  script=[{calls:[['repair_log',{device:'dualshock 4'}]]},'Последний шаг — замер пина 3.'];await sendText('на каком я шаге с DS4?');
  assert.match(posts.at(-1).messages.find(m=>m.role==='tool').content,/— пин 3 — 1\.8 В/);
  // morning summary (forced)
  await p.evaluate(()=>request('reminders',{method:'POST',body:JSON.stringify({at:Date.now()+3600e3,text:'Позвонить маме'})}));
  await p.evaluate(()=>morningSummary(true));await wait();
  const chat=await p.evaluate(()=>state.chats.find(c=>c.title==='Утренние сводки').turns.at(-1).content);
  assert.match(chat,/Доброе утро[\s\S]*Новосибирск сейчас[\s\S]*Позвонить маме[\s\S]*Ремонт в процессе:\n- DualShock 4: пин 3/);
  // morning only once a day when automatic
  await p.evaluate(()=>{state.prefs.morning=true;state.prefs.morningAt='00:00'});await p.evaluate(()=>morningSummary(false));
  assert.equal(await p.evaluate(()=>state.chats.find(c=>c.title==='Утренние сводки').turns.length),1);
  // clipboard: off Windows → readable error, no crash
  await p.evaluate(()=>onClipboard());assert.match(await p.textContent('#error'),/Windows/);
  assert.deepEqual(errs,[]);console.log('PASS daily');
 }finally{app?.kill();await b.close();ollama.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
