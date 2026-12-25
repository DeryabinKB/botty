// 0.15.0 interface: themes persist, dialogs close on a background click (not after a text selection), settings sections and search.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const ollama=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;if(req.url==='/api/chat')global.lastBody=JSON.parse(raw);const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:[{name:'qwen3.5:9b'}]});if(req.url==='/api/show')return send({capabilities:['completion','tools']});
  if(req.url==='/api/ps')return send({models:[]});if(req.url==='/api/chat'){let raw='';const b=global.lastBody;const last=b?.messages?.at(-1);if(last?.role==='user'&&/скриншот/.test(last.content))return send({done:true,message:{content:'',tool_calls:[{function:{name:'screenshot',arguments:{}}}]}});return send({done:true,message:{content:'ок'}});}res.writeHead(404);res.end();});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/tui-');const b=await chromium.launch();let app;
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage({viewport:{width:1280,height:800}});await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(20000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  await p.goto('http://127.0.0.1:17541');await wait();
  // 0.19.1: two saves at once must both succeed (no 409 from a stale If-Match)
  assert.deepEqual(await p.evaluate(()=>Promise.all([save(),save(),save()])),[true,true,true]);
  // settings: sections, one visible at a time
  await p.click('#settings');
  assert.equal(await p.locator('#prefNav button').count(),8);
  assert.ok(await p.locator('#tone').isVisible());assert.ok(!(await p.locator('#ttsVoice').isVisible()));
  await p.fill('#prefSearch','голос железяки');
  assert.ok(await p.locator('#ttsVoice').isVisible(),'search jumps to «Голос»');
  assert.equal(await p.locator('#prefNav button.on').getAttribute('data-pane'),'voice');
  await p.fill('#prefSearch','');await p.click('#prefNav [data-pane=general]');
  // theme: instant, saved, survives a reload
  await p.click('.swatch[data-theme=orange]');await wait();
  assert.equal(await p.evaluate(()=>document.documentElement.dataset.theme),'orange');
  await p.waitForTimeout(400); // buttons animate their background
  assert.equal(await p.evaluate(()=>getComputedStyle($('new')).backgroundColor),'rgb(255, 152, 56)');
  assert.equal(JSON.parse(fs.readFileSync(cache+'/Botti/history.json','utf8')).prefs.theme,'orange');
  // a text selection that ends outside must not close the dialog
  const box=await p.locator('#prefs .paneTitle').first().boundingBox();
  await p.mouse.move(box.x+5,box.y+5);await p.mouse.down();await p.mouse.move(5,5);await p.mouse.up();
  assert.ok(await p.evaluate(()=>$('prefs').open),'drag-select keeps it open');
  await p.mouse.click(5,5);
  assert.ok(!(await p.evaluate(()=>$('prefs').open)),'background click closes');
  // other dialogs too; the busy setup dialog still refuses through its cancel handler
  await p.click('#memory');assert.ok(await p.evaluate(()=>$('notebook').open));
  await p.mouse.click(5,5);assert.ok(!(await p.evaluate(()=>$('notebook').open)));
  // old code paths that opened a block now open its section
  await p.evaluate(()=>showPrefsPane('voiceBlock'));assert.ok(await p.locator('#ttsVoice').isVisible());
  await p.keyboard.press('Escape');
  await p.reload();await wait();
  assert.equal(await p.evaluate(()=>document.documentElement.dataset.theme),'orange','theme before paint');
  assert.equal(await p.locator('#toolRow button').count(),5);
  assert.equal(await p.locator('#reminders').getAttribute('title'),'Напоминания');
  // «Без спроса»: the screenshot tool (ask by default) runs without the confirmation window
  await p.fill('#input','сделай скриншот');await p.click('#send');
  await p.waitForSelector('#confirmFile[open]');await p.click('#cfNo');await wait();
  await p.click('#settings');await p.click('#prefNav [data-pane=tools]');await p.check('#autoApprove');await wait();
  assert.equal(await p.locator('#actionMode').inputValue(),'auto');await p.keyboard.press('Escape');
  await p.fill('#input','сделай скриншот ещё раз');await p.click('#send');await wait();
  assert.ok(!(await p.evaluate(()=>$('confirmFile').open)),'no confirmation in «Без спроса»');
  assert.match(await p.locator('.assistant .content').last().textContent(),/Скриншоты доступны в Windows|скриншот/i);
  assert.equal(JSON.parse(fs.readFileSync(cache+'/Botti/history.json','utf8')).prefs.actionMode,'auto');
  // 0.22.2 UI pass: no horizontal overflow in a narrow window at 150 % (main view and every dialog);
  // secondary buttons in a row share one height; the mode bar has one «?» instead of one per control
  assert.equal(await p.locator('#modeBar .hintBtn').count(),1);
  const nb=await b.newPage({viewport:{width:560,height:700},deviceScaleFactor:1.5});await nb.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});
  await nb.goto('http://127.0.0.1:17541');await nb.waitForFunction(()=>state&&!connecting);
  const fits=()=>nb.evaluate(()=>{const d=document.querySelector('dialog[open]');return document.documentElement.scrollWidth<=innerWidth+1&&(!d||d.scrollWidth<=d.clientWidth+1)});
  assert.ok(await fits(),'main view');
  for(const id of ['prefs','pcSetup','team','recipes','journal','notebook','reminderDialog','programs','bench']){
   await nb.evaluate(i=>$(i).showModal(),id);assert.ok(await fits(),'dialog '+id);await nb.evaluate(i=>$(i).close(),id);
  }
  await nb.evaluate(()=>$('team').showModal());
  const hs=await nb.evaluate(()=>[...$('teamDraft').parentElement.children].map(x=>Math.round(x.getBoundingClientRect().height)));
  assert.equal(new Set(hs).size,1,'buttons in a row share a height: '+hs);
  await nb.close();
  assert.deepEqual(errs,[]);console.log('PASS ui');
 }finally{app?.kill();await b.close();ollama.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
