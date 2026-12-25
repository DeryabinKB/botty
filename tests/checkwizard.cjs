// 0.21.0 first-start wizard (UX_PLAN.md, stage 2): opens by itself only on a new profile, does not block the chat,
// recommends one model with its size and free space, downloads with progress, cancel and retry after an error,
// finishes with the 16-digit trial and the tour; skip and reopen through «Помощь»; an installed model is not downloaded
// again; the cloud is never switched on by itself.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
let models=[],pullMode='fail';const pulls=[],chats=[];
const ollama=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:models.map(name=>({name}))});
  if(req.url==='/api/show')return send({capabilities:['completion','tools']});
  if(req.url==='/api/ps')return send({models:[]});
  if(req.url==='/api/pull'){const b=JSON.parse(raw);pulls.push(b.model);
    if(pullMode==='fail'){res.writeHead(500);return res.end('{"error":"no network"}')}
    res.writeHead(200,{'Content-Type':'application/x-ndjson'});
    const steps=pullMode==='slow'?40:4;
    for(let i=1;i<=steps&&!res.destroyed;i++){res.write(JSON.stringify({status:'pulling',total:1000,completed:i*1000/steps})+'\n');await new Promise(r=>setTimeout(r,pullMode==='slow'?150:30))}
    if(res.destroyed)return;
    models=[b.model];return res.end(JSON.stringify({status:'success'})+'\n');}
  if(req.url==='/api/chat'){chats.push(JSON.parse(raw));return send({done:true,message:{content:'1. 15 цифр — ошибка'}})}
  res.writeHead(404);res.end();});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/twiz-');const b=await chromium.launch();let app;
 const start=()=>{app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});return new Promise(r=>setTimeout(r,800))};
 const hist=()=>JSON.parse(fs.readFileSync(cache+'/Botti/history.json','utf8'));
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));await start();
  const p=await b.newPage({viewport:{width:1100,height:760}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(20000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  await p.goto('http://127.0.0.1:17541');await wait();
  // ---- a new profile: the wizard opens by itself, the chat is not blocked
  await p.waitForSelector('#wizard:not([hidden])');
  assert.ok(!(await p.evaluate(()=>!!document.querySelector('dialog[open]'))),'not a modal');
  assert.ok(await p.locator('#input').isEditable());
  await p.waitForSelector('#wizard >> text=Где обрабатывать данные?');
  // the cloud choice only explains: nothing is switched on
  await p.click('#wizard >> text=☁ В облаке');
  assert.match(await p.locator('#wizard').textContent(),/Облако включается только твоим выбором/);
  assert.ok(!(await p.evaluate(()=>isCloudModel(model.value)||state.prefs.autoModel)));
  await p.click('#wizard >> text=Назад');await p.click('#wizard >> text=💻 На этом ПК');
  // one recommended model with size and free space; others on request
  await p.waitForSelector('#wizard >> text=Модель для этого ПК');
  const txt=await p.locator('#wizard').textContent();
  assert.match(txt,/Рекомендую \S+ \([\d,]+ ГБ для скачивания\)/);
  assert.match(txt,/Свободно для моделей|проверить не удалось/);
  assert.ok(!(await p.locator('#wizard details').evaluate(d=>d.open)),'other variants collapsed');
  const best=await p.locator('#wizard .row button.primary').first();
  // no network → an error with retry
  await best.click();await p.waitForSelector('#wizard >> text=Не получилось скачать');
  // retry, then cancel in the middle
  pullMode='slow';await p.click('#wizard >> text=Повторить');await p.waitForSelector('#wizard progress');
  await p.waitForFunction(()=>$('wizard').querySelector('progress')?.value>0);
  await p.click('#wizard >> text=Отменить');await p.waitForSelector('#wizard >> text=Загрузка отменена');
  // retry to the end
  pullMode='ok';await p.click('#wizard >> text=Повторить');
  await p.waitForSelector('#wizard >> text=Пробный запрос');
  assert.equal(pulls.length,3);const got=pulls.at(-1);
  await p.waitForFunction(m=>model.value===m,got);
  // the trial: made-up requirement, sent to the local model, then the tour
  await p.click('#wizard >> text=Вставить и отправить');
  await p.waitForSelector('#tour:not([hidden])');
  await wait();
  assert.match(JSON.stringify(chats.at(-1).messages),/16 цифр/);assert.equal(chats.at(-1).model,got);
  assert.match(await p.locator('#tour').textContent(),/Скрепка/);
  for(let i=0;i<10&&await p.locator('#tour:not([hidden])').count();i++)await p.click('#tour button.primary');
  assert.ok(await p.locator('#tour').isHidden());
  await p.waitForFunction(()=>!saving);assert.equal(hist().prefs.wizard,'done');
  // ---- not shown again after a reload (or an update)
  await p.reload();await wait();await p.waitForTimeout(800);
  assert.ok(await p.locator('#wizard').isHidden());
  // ---- «Помощь» reopens it; with a model installed nothing is downloaded again; skip closes it
  await p.click('#helpOpen');await p.waitForSelector('#wizard >> text=Всё готово');
  assert.match(await p.locator('#wizard').textContent(),new RegExp(got.replace(/[.]/g,'\\.')));
  await p.click('#wizard >> text=Пропустить');assert.ok(await p.locator('#wizard').isHidden());
  assert.equal(pulls.length,3,'no second download');
  assert.deepEqual(errs,[]);console.log('PASS wizard');
 }finally{app?.kill();await b.close();ollama.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
