// 0.20.0 simple view (UX_PLAN.md, stage 1): a new profile opens simple, an updated one keeps its view and is offered
// the simple one once; the conditions line tells where the data goes; examples never wipe a draft; attach, send and stop
// work; switching the view keeps the model, mode, engine, hybrid, draft and attachment; hints work by mouse and keyboard;
// a narrow window at 150 % does not overflow.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
let slow=false;const chats=[];
const ollama=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:[{name:'qwen3.5:9b'},{name:'gpt-oss:120b-cloud'}]});
  if(req.url==='/api/show')return send({capabilities:['completion','tools']});
  if(req.url==='/api/ps')return send({models:[]});
  if(req.url==='/api/chat'){const b=JSON.parse(raw);chats.push(b);
    if(slow){res.writeHead(200,{'Content-Type':'application/x-ndjson'});
      for(let i=0;i<60&&!res.destroyed;i++){res.write(JSON.stringify({message:{content:'слово '}})+'\n');await new Promise(r=>setTimeout(r,100))}
      return res.end(JSON.stringify({done:true,message:{content:''}})+'\n');}
    return send({done:true,message:{content:'ок'}});}
  res.writeHead(404);res.end();});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/tsimple-');const b=await chromium.launch();let app;
 const start=()=>{app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});return new Promise(r=>setTimeout(r,800))};
 const hist=()=>JSON.parse(fs.readFileSync(cache+'/Botti/history.json','utf8'));
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));await start();
  let p=await b.newPage({viewport:{width:1100,height:760}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(20000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  await p.goto('http://127.0.0.1:17541');await wait();
  // ---- a new profile opens in the simple view
  await p.waitForFunction(()=>document.documentElement.classList.contains('simple'));
  await p.waitForFunction(()=>!saving);
  assert.equal(hist().prefs.view,'simple');
  // 0.21: the first-start wizard opens on a new simple profile; skip it (tests/checkwizard.cjs covers it)
  await p.waitForSelector('#wizard:not([hidden]) .wizSkip');await p.click('#wizard .wizSkip');await wait();
  // 0.22: a new user starts on «Авто» (tests/checkplan.cjs); this test works with an explicit model
  assert.equal(await p.evaluate(()=>model.value),'__auto');
  await p.evaluate(()=>{model.value='qwen3.5:9b';model.dispatchEvent(new Event('change'))});
  assert.ok(await p.locator('#conds').isVisible());
  for(const id of ['#modeBar','#model','#shot','#mic','#toSimple'])assert.ok(!(await p.locator(id).isVisible()),id+' hidden');
  for(const id of ['#input','#attach','#send'])assert.ok(await p.locator(id).isVisible(),id+' visible');
  assert.match(await p.locator('#conds').textContent(),/На этом ПК|на этом ПК · qwen3\.5:9b · действия — по настройкам/);
  assert.equal(await p.locator('#welcome .examples.simpleOnly button').count(),3);
  assert.ok(!(await p.locator('#welcome .examples.advOnly').isVisible()));
  // ---- examples fill an editable draft and never wipe one
  await p.click('text=Проверить код');assert.match(await p.inputValue('#input'),/^Проверь код:/);
  await p.fill('#input','мой черновик');await p.click('text=Помочь с ПК');
  const v=await p.inputValue('#input');assert.match(v,/^Помоги с компьютером/);assert.match(v,/\nмой черновик$/);
  // ---- the line opens details and the usual controls; Esc closes
  await p.click('#conds');assert.ok(await p.locator('#condPanel').isVisible());
  assert.match(await p.locator('#condPanel').textContent(),/Где обрабатываются данные\. Запрос и вложения обрабатывает qwen3\.5:9b на этом ПК/);
  assert.ok(await p.locator('#modeBar').isVisible());assert.ok(await p.locator('#model').isVisible());
  assert.equal(await p.locator('#conds').getAttribute('aria-expanded'),'true');
  await p.keyboard.press('Escape');assert.ok(!(await p.locator('#condPanel').isVisible()));assert.ok(!(await p.locator('#modeBar').isVisible()));
  // ---- cloud model: marked before sending
  await p.click('#conds');await p.selectOption('#model','ollama-cloud:gpt-oss:120b-cloud');
  assert.match(await p.locator('#conds').textContent(),/в облаке/);assert.ok(await p.locator('#conds.cloud').count());
  // hybrid: the cloud plans, the local model works — also marked
  await p.selectOption('#model','qwen3.5:9b');await p.selectOption('#hybridCloud','ollama-cloud:gpt-oss:120b-cloud');await wait();
  assert.match(await p.locator('#conds').textContent(),/гибрид/);assert.ok(await p.locator('#conds.cloud').count());
  await p.selectOption('#hybridCloud','');await wait();
  assert.doesNotMatch(await p.locator('#conds').textContent(),/гибрид|облак/);
  await p.keyboard.press('Escape');
  // ---- attach, send, stop
  await p.fill('#input','');
  await p.setInputFiles('#filePicker',{name:'заметка.txt',mimeType:'text/plain',buffer:Buffer.from('Ключ должен состоять из 16 цифр.')});
  await p.waitForFunction(()=>activeFiles().length===1);
  slow=true;await p.fill('#input','Что в файле?');await p.click('#send');
  await p.waitForFunction(()=>$('send').textContent==='■');
  // 0.22.1: the pending reply shows what is going on
  await p.waitForSelector('.turn.assistant .activity',{state:'attached'});
  await p.waitForTimeout(400);
  await p.click('#send');await wait();slow=false;
  assert.equal(await p.locator('.activity').count(),0,'indicator removed');
  assert.match(await p.locator('.assistant .tools').last().textContent(),/Остановлено/);
  assert.match(JSON.stringify(chats.at(-1).messages),/16 цифр/);
  // ---- switching the view keeps everything: model, mode, engine, hybrid, draft, attachment
  await p.fill('#input','черновик до смены вида');
  await p.setInputFiles('#filePicker',{name:'второй.txt',mimeType:'text/plain',buffer:Buffer.from('ещё текст')});
  await p.waitForFunction(()=>batch().length===1);
  const before=await p.evaluate(()=>({model:model.value,mode:actionMode(),engine:$('chatEngine').value,hybrid:state.prefs.hybrid||'',chats:state.chats.length,files:batch().map(f=>f.name),consent:$('gooseCloud').checked}));
  await p.click('#conds');await p.click('#condPanel >> text=Расширенный вид');await wait();
  assert.ok(!(await p.evaluate(()=>document.documentElement.classList.contains('simple'))));
  assert.ok(await p.locator('#modeBar').isVisible());assert.ok(await p.locator('#toSimple').isVisible());assert.ok(!(await p.locator('#conds').isVisible()));
  const after=await p.evaluate(()=>({model:model.value,mode:actionMode(),engine:$('chatEngine').value,hybrid:state.prefs.hybrid||'',chats:state.chats.length,files:batch().map(f=>f.name),consent:$('gooseCloud').checked}));
  assert.deepEqual(after,before);assert.equal(await p.inputValue('#input'),'черновик до смены вида');
  assert.equal(hist().prefs.view,'advanced');
  await p.click('#toSimple');await wait();
  assert.ok(await p.evaluate(()=>document.documentElement.classList.contains('simple')));
  assert.deepEqual(await p.evaluate(()=>({model:model.value,mode:actionMode(),engine:$('chatEngine').value,hybrid:state.prefs.hybrid||'',chats:state.chats.length,files:batch().map(f=>f.name),consent:$('gooseCloud').checked})),before);
  assert.equal(await p.inputValue('#input'),'черновик до смены вида');
  // settings → «Основное» has the same switch
  await p.click('#settings');assert.equal(await p.inputValue('#viewMode'),'simple');
  // ---- hints: keyboard focus, Esc, mouse
  assert.ok(await p.locator('#prefs .hintBtn').count()>=20,'hints in settings');
  await p.locator('label[for=viewMode] .hintBtn').focus();
  assert.ok(await p.locator('#hintPop').isVisible());assert.match(await p.locator('#hintPop').textContent(),/Модель, права и история/);
  await p.keyboard.press('Escape');assert.ok(!(await p.locator('#hintPop').isVisible()));assert.ok(await p.evaluate(()=>$('prefs').open),'Esc on a hint keeps settings open');
  await p.click('#prefNav [data-pane=tools]');await p.hover('#autoApprove ~ .hintBtn, label:has(#autoApprove) .hintBtn');
  assert.match(await p.locator('#hintPop').textContent(),/без окна подтверждения/);
  const checked=await p.isChecked('#autoApprove');await p.click('label:has(#autoApprove) .hintBtn');
  assert.equal(await p.isChecked('#autoApprove'),checked,'a click on the hint does not toggle the checkbox');
  await p.keyboard.press('Escape');await p.keyboard.press('Escape');await wait();
  // ---- narrow window at 150 %
  const narrow=await b.newPage({viewport:{width:560,height:700},deviceScaleFactor:1.5});narrow.on('pageerror',e=>errs.push(e.message));
  await narrow.goto('http://127.0.0.1:17541');await narrow.waitForFunction(()=>state&&!connecting&&document.documentElement.classList.contains('simple'));
  assert.ok(await narrow.locator('#conds').isVisible());
  assert.ok(await narrow.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),'no horizontal overflow');
  const cb=await narrow.locator('#conds').boundingBox();assert.ok(cb.x>=0&&cb.x+cb.width<=560+1);
  await narrow.click('#conds');assert.ok(await narrow.evaluate(()=>document.documentElement.scrollWidth<=innerWidth+1),'open panel fits');
  await narrow.close();
  // ---- an updated profile: keeps the advanced view, the offer shows once
  await p.close();app.kill();await new Promise(r=>setTimeout(r,500));
  const h=hist();delete h.prefs.view;delete h.prefs.viewOffered;fs.writeFileSync(cache+'/Botti/history.json',JSON.stringify(h));
  await start();
  p=await b.newPage();p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(20000);
  await p.goto('http://127.0.0.1:17541');await p.waitForFunction(()=>state&&!connecting);
  await p.waitForSelector('#viewOffer:not([hidden])');
  assert.ok(!(await p.evaluate(()=>document.documentElement.classList.contains('simple'))),'an update keeps the view');
  await p.click('#viewOffer >> text=Не сейчас');await p.waitForFunction(()=>!saving);
  assert.equal(hist().prefs.viewOffered,true);assert.equal(hist().prefs.view,'advanced');
  await p.reload();await p.waitForFunction(()=>state&&!connecting);await p.waitForTimeout(500);
  assert.ok(await p.locator('#viewOffer').isHidden(),'offered only once');
  assert.deepEqual(errs,[]);console.log('PASS simple view');
 }finally{app?.kill();await b.close();ollama.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
