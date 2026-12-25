// 0.9.2 sync: two app instances (PC and laptop) share chats + memory through a relay mock with ETag/If-Match.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process'),crypto=require('node:crypto');
const TOKEN='remote-token-0123456789abcdef';
const ollama=http.createServer(async(req,res)=>{for await(const c of req);const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:[{name:'gemma4:12b'}]});
  if(req.url==='/api/show')return send({capabilities:['completion']});
  if(req.url==='/api/chat')return send({done:true,message:{content:'Ответ'}});res.writeHead(404);res.end();});
let blob='',puts=0;const tag=()=>blob?'"'+crypto.createHash('sha256').update(blob).digest('hex').slice(0,16)+'"':'"none"';
const relay=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;
  if(req.headers['x-token']!==TOKEN){res.writeHead(403);return res.end('{}')}
  if(req.url==='/zh/state'&&req.method==='GET'){if(req.headers['if-none-match']===tag()){res.writeHead(304,{ETag:tag()});return res.end()}res.writeHead(200,{ETag:tag(),'Content-Type':'application/json'});return res.end(blob||'{}')}
  if(req.url==='/zh/state'&&req.method==='PUT'){if(req.headers['if-match']!==tag()){res.writeHead(412,{'Content-Type':'application/json'});return res.end(JSON.stringify({error:'changed',etag:tag()}))}
    blob=raw;puts++;res.writeHead(200,{'Content-Type':'application/json'});return res.end(JSON.stringify({etag:tag()}))}
  if(req.url==='/devices'){res.writeHead(200);return res.end('{}')}
  if(req.url.startsWith('/llm/')){res.writeHead(400);return res.end('{"error":"no key"}')}
  res.writeHead(404);res.end('{}');});
async function startApp(port,dir){
  // the app listens on 17541; run the two «devices» one after another, each with its own profile
  const app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:dir},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));return app;}
(async()=>{const pc=fs.mkdtempSync(__dirname+'/spc-'),lap=fs.mkdtempSync(__dirname+'/slap-');
 for(const d of [pc,lap]){fs.mkdirSync(d+'/Botti');fs.writeFileSync(d+'/Botti/home.json',JSON.stringify({token:TOKEN,url:'http://127.0.0.1:18443'}))}
 const b=await chromium.launch();let app;
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));await new Promise(ok=>relay.listen(18443,'127.0.0.1',ok));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(30000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  const sendText=async t=>{await p.fill('#input',t);await p.click('#send');await wait()};
  const synced=()=>p.evaluate(()=>syncNow().then(()=>syncDirty));
  // PC: two chats + a note
  app=await startApp(0,pc);await p.goto('http://127.0.0.1:17541');await wait();
  await sendText('Чат с ПК один');await p.click('#new');await sendText('Чат с ПК два');await sendText('Запомни, что у меня RTX 5070');
  await synced();assert.ok(puts>=1);let shared=JSON.parse(blob);assert.equal(shared.chats.length,2);assert.ok(shared.notesAt['у меня RTX 5070']);
  app.kill();await new Promise(r=>setTimeout(r,400));
  // Laptop: gets them, adds its own chat, deletes «один», removes the note
  app=await startApp(0,lap);await p.goto('http://127.0.0.1:17541');await wait();await synced();
  assert.deepEqual((await p.evaluate(()=>state.chats.map(c=>c.title))).sort(),['Чат с ПК два','Чат с ПК один']);
  assert.deepEqual(await p.evaluate(()=>state.notes),['у меня RTX 5070']);
  await p.click('#new');await sendText('Чат с ноута');
  await p.locator('#past .chat',{hasText:'Чат с ПК один'}).locator('.trash').click();await p.click('#confirmDelete');await wait();
  await p.evaluate(()=>removeNotes(['у меня RTX 5070']));await wait();
  await synced();app.kill();await new Promise(r=>setTimeout(r,400));
  // Meanwhile the PC (offline since) had appended to «Чат с ПК два»; on start it merges both ways
  app=await startApp(0,pc);await p.goto('http://127.0.0.1:17541');await wait();
  await p.locator('#past .chat',{hasText:'Чат с ПК два'}).locator('.openChat').click();await sendText('продолжение на ПК');
  await synced();
  const titles=(await p.evaluate(()=>state.chats.map(c=>c.title))).sort();
  assert.deepEqual(titles,['Чат с ПК два','Чат с ноута']);
  assert.deepEqual(await p.evaluate(()=>state.notes),[]);
  shared=JSON.parse(blob);assert.equal(shared.chats.find(c=>c.title==='Чат с ПК два').turns.length,6);
  // conflict: someone else wrote meanwhile → 412 → pull, merge, retry
  const other=JSON.parse(blob);other.chats.push({id:'zzz',title:'С телефона',turns:[{role:'user',content:'привет'}],updated:Date.now()});blob=JSON.stringify(other);
  await sendText('ещё одно');await synced();
  assert.ok((await p.evaluate(()=>state.chats.map(c=>c.title))).includes('С телефона'));assert.ok(JSON.parse(blob).chats.some(c=>c.id==='zzz'));
  // A note saved during PUT must survive the earlier acknowledgement.
  let resume,started;
  const paused=new Promise(r=>resume=r),sent=new Promise(r=>started=r);
  await p.route('**/api/sync',async route=>{
    if(route.request().method()==='PUT'){started();await paused;}
    await route.continue();
  });
  await p.evaluate(async()=>{state.notes.push('до отправки');await save();window.pendingSync=syncNow();});
  await sent;
  await p.evaluate(async()=>{state.notes.push('во время отправки');await save()});
  resume();await p.evaluate(()=>window.pendingSync);await synced();
  assert.ok(JSON.parse(blob).notesAt['во время отправки']);
  assert.deepEqual(errs,[]);console.log('PASS sync');
 }finally{app?.kill();await b.close();ollama.close();relay.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
