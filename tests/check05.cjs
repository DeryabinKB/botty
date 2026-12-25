const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const root='http://127.0.0.1:17541',posts=[],errors=[];
const server=http.createServer(async(req,res)=>{
  let raw='';req.setEncoding('utf8');for await(const c of req)raw+=c;
  const data=raw?JSON.parse(raw):{};const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:[{name:'gemma4:12b'},{name:'gpt-oss:20b'}]});
  if(req.url==='/api/show')return send({capabilities:data.model==='gpt-oss:20b'?['completion']:['completion','vision']});
  if(req.url==='/api/chat'){posts.push(data);const sys=data.messages[0].content,lastC=data.messages.at(-1).content;
    if(/инструмента web_search/.test(sys)&&!/Результаты инструментов/.test(lastC))return send({done:true,message:{content:'TOOL: web_search {"query": "'+lastC.slice(0,40).replace(/"/g,'')+'"}'}});
    return send({done:true,message:{content:'Ответ модели '+data.model}});}
  res.writeHead(404);res.end();
});
(async()=>{
 const cache=fs.mkdtempSync(__dirname+'/t05-');const browser=await chromium.launch();let app;
 try{
  await new Promise((ok,fail)=>{server.once('error',fail);server.listen(11434,'127.0.0.1',ok)});
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'inherit'});
  await new Promise(r=>setTimeout(r,800));
  const p=await browser.newPage({viewport:{width:1160,height:800}});await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});p.setDefaultTimeout(30000);
  p.on('pageerror',e=>{errors.push(String(e));console.log('JS error',e.message)});
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  const sendText=async t=>{await p.fill('#input',t);await p.click('#send');await wait()};
  const last=()=>p.locator('.assistant .content').last().textContent();
  const rems=()=>p.evaluate(async()=>(await (await request('reminders')).json()).filter(r=>!r.fired));
  await p.goto(root);await wait();
  // reminders
  await sendText('Напомни через 40 минут выключить духовку');
  assert.match(await last(),/Напомню сегодня|Напомню завтра/);assert.match(await last(),/Выключить духовку/);
  assert.equal((await rems()).length,1);
  const r1=(await rems())[0];assert.ok(Math.abs(r1.at-(Date.now()+40*60000))<60000,'40 min');
  await sendText('напомни через 1 час 30 минут проверить чайник');
  assert.ok(Math.abs((await rems()).find(r=>r.text==='Проверить чайник').at-(Date.now()+90*60000))<60000);
  await sendText('Напомни завтра в 9 оплатить интернет');
  const t=(await rems()).find(r=>/интернет/.test(r.text));assert.equal(new Date(t.at).getHours(),9);
  await sendText('Напомни в 18:30 о том, что надо позвонить маме');
  assert.ok((await rems()).some(r=>r.text==='Надо позвонить маме'));
  await p.fill('#input','напомни как-нибудь потом');await p.click('#send');
  assert.match(await p.textContent('#error'),/Укажи, когда напомнить/);await p.fill('#input','');
  assert.equal(posts.length,0,'reminders are local');
  await p.click('#reminders');await p.waitForSelector('#reminderList .row');
  assert.equal(await p.locator('#reminderList .row').count(),4);await p.screenshot({path:'rem.png'});
  await p.locator('#reminderList .row button').first().click();await wait();
  await p.waitForFunction(()=>document.querySelectorAll('#reminderList .row').length===3);
  await p.keyboard.press('Escape');
  console.log('PASS reminders');
  // journal + undo
  await p.click('#log');assert.ok(await p.locator('#actionList .row').count()>=5);
  await p.locator('#actionList .row button').first().click();await wait(); // undo the reminder deletion
  assert.equal((await rems()).length,4);await p.screenshot({path:'log.png'});await p.keyboard.press('Escape');
  console.log('PASS journal undo');
  // models auto
  await p.click('#settings');await p.click('#prefNav [data-pane=models]');
  await p.selectOption('#fastModel','gemma4:12b');await p.selectOption('#smartModel','gpt-oss:20b');await p.check('#autoModel');
  await p.click('#apply');await wait();await p.waitForFunction(()=>model.value==='__auto');
  await p.click('#new');await sendText('Привет, как дела?');assert.equal(posts.at(-1).model,'gemma4:12b');
  await sendText('Объясни, почему небо синее');assert.equal(posts.at(-1).model,'gpt-oss:20b');
  assert.match(await p.locator('.assistant .tools').last().textContent(),/авто → gpt-oss:20b/);
  console.log('PASS auto model');
  // web search (real DuckDuckGo through the app)
  await p.route('**/api/search',r=>r.fulfill({contentType:'application/json',body:JSON.stringify([{title:'DNS RTX 5070',url:'https://www.dns-shop.ru/x',snippet:'от 59 999 ₽',text:'Цена 59 999 ₽'},{title:'Маркет',url:'https://market.yandex.ru/y',snippet:'от 61 000 ₽'}])}));
  // 0.15.3: no 🌐 button — search on request
  await sendText('найди в интернете цена видеокарты rtx 5070');
  console.log('ERR:',await p.textContent('#error'),'|',await p.textContent('#connection'),'|',(await last()).slice(0,200));
  const msgs=posts.at(-1).messages;assert.ok(msgs.some(m=>/### web_search[\s\S]*dns-shop/.test(m.content)),'search results given');
  assert.match(await last(),/Источники:\n\[1\]/);
  await sendText('найди в интернете курс доллара цб');assert.ok(posts.at(-1).messages.some(m=>/### web_search/.test(m.content)));
  console.log('PASS web search');
  // screenshot & voice on non-Windows
  await p.click('#shot');await p.waitForFunction(()=>document.getElementById('error').textContent.length>0);
  assert.match(await p.textContent('#error'),/Windows/);
  await p.click('#mic');await p.waitForSelector('#prefs[open]');assert.equal(await p.getAttribute('#voiceBlock','open'),'');
  await p.waitForFunction(()=>/Не установлено/.test(document.getElementById('voiceState').textContent));
  assert.equal(await p.isVisible('#installVoice'),true);await p.screenshot({path:'voice.png'});await p.keyboard.press('Escape');
  assert.ok(await p.locator('.assistant .tools button:has(use[href="#i-volume-2"])').count()>0);
  console.log('PASS screenshot/voice UI');
  // chat delete + undo via journal
  const n=await p.locator('#past .chat').count();
  await p.locator('#past .trash').first().click();await p.click('#confirmDelete');await wait();
  assert.equal(await p.locator('#past .chat').count(),n-1);
  await p.click('#log');await p.locator('#actionList .row button').first().click();await wait();
  assert.equal(await p.locator('#past .chat').count(),n);
  console.log('PASS chat undo');
  await p.screenshot({path:'main05.png'});
  assert.deepEqual(errors,[]);console.log('ALL OK');
 }finally{app?.kill();await browser.close();server.close();}
})().catch(e=>{console.error('FAIL',e);process.exit(1)});
