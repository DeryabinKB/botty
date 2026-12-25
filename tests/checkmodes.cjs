// Device-local action policy. Both native calls and subscription text go through runTool.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const posts=[],bots=[];
let script=[];
const server=http.createServer(async(req,res)=>{
  req.setEncoding('utf8');let raw='';for await(const chunk of req)raw+=chunk;
  const data=raw?JSON.parse(raw):{};
  const send=(x,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(x));};
  if(req.url==='/api/tags')return send({models:[{name:'tiny'}]});
  if(req.url==='/api/show')return send({capabilities:['tools','completion']});
  if(req.url==='/api/chat'){
    posts.push(data);
    const step=script.shift()||'Ответ';
    const message=typeof step==='string'?{content:step}:{content:'',tool_calls:step.map(([name,args])=>({function:{name,arguments:args}}))};
    return send({done:true,message});
  }
  if(req.url==='/llm/bot/models')return send({models:['gpt']});
  if(req.url==='/llm/bot/chat'){bots.push(data);return send({content:script.shift()||'Ответ',model:data.model});}
  send({},404);
});
(async()=>{
 const cache=fs.mkdtempSync(__dirname+'/modes-'),ws=fs.mkdtempSync(__dirname+'/ws-');
 fs.mkdirSync(cache+'/Botti');fs.writeFileSync(cache+'/Botti/home.json',JSON.stringify({token:'test-only-1234567890123456789',url:'http://127.0.0.1:11434'}));
 const b=await chromium.launch();let app;
 try{
  await new Promise(ok=>server.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage({viewport:{width:1024,height:690}});await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});
  const errors=[];p.on('pageerror',e=>errors.push(e.message));p.setDefaultTimeout(20000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  const mode=async m=>{await p.selectOption('#actionMode',m);await wait()};
  const send=async text=>{await p.fill('#input',text);await p.click('#send');};
  const turn=async text=>{await send(text);await wait();};
  let launches=0;
  await p.route('**/api/launch',r=>{launches++;return r.fulfill({json:{}})});
  await p.goto('http://127.0.0.1:17541');await wait();
  await p.evaluate(async ws=>{await files('set',{path:ws});wsRoot=ws},ws);
  assert.equal(await p.inputValue('#actionMode'),'normal');
  await mode('chat');await p.reload();await wait();
  assert.equal(await p.inputValue('#actionMode'),'chat');
  assert.ok(await p.isDisabled('#apps')&&await p.isDisabled('#web'));
  for(const text of ['Открой Steam','Запомни, что я знаю пароль','Напомни через час про чай']){
    await turn(text);assert.equal(await p.inputValue('#input'),text);assert.match(await p.textContent('#error'),/Режим/);
  }
  assert.equal(launches,0);assert.equal(posts.length,0);
  script=[[['remember',{fact:'не записывать'}]]];
  await turn('У меня синяя машина');
  assert.equal(posts.length,1);assert.equal(posts[0].tools,undefined);
  assert.deepEqual(await p.evaluate(()=>state.notes),[]);
  await p.selectOption('#model','bot:gpt');
  script=['TOOL: open_app {"app":"steam"}'];await turn('Покажи пример TOOL');
  assert.equal(launches,0);assert.equal(bots.length,1);assert.doesNotMatch(bots[0].messages[0].content,/ИНСТРУМЕНТЫ\./);
  await mode('read');
  script=['TOOL: open_app {"app":"steam"}','Доступ запрещён'];await turn('Пример запуска приложения');
  assert.equal(launches,0);assert.match(bots.at(-1).messages.at(-1).content,/Только чтение/);
  await p.selectOption('#model','tiny');await p.evaluate(ws=>{wsRoot=ws},ws);
  const write=['write_file',{path:'blocked.txt',content:'no'}];
  script=[[write],'Готово'];await turn('Проверь файлы');
  assert.ok(!fs.existsSync(ws+'/blocked.txt'));
  const available=posts.at(-1).tools.map(t=>t.function.name);
  assert.ok(available.includes('read_file')&&available.includes('calculator'));
  assert.ok(!available.includes('write_file')&&!available.includes('read_clipboard')&&!available.includes('open_app'));
  await mode('ask');
  await send('Открой Steam');await p.waitForSelector('#confirmFile[open]');
  assert.equal(launches,0);await p.click('#cfNo');await wait();assert.equal(launches,0);
  assert.equal(await p.inputValue('#input'),'Открой Steam');
  await p.selectOption('#model','bot:gpt');
  script=['TOOL: calculator {"expression":"21*2"}','42'];await send('Умножь двадцать один на два');
  await p.waitForSelector('#confirmFile[open]');assert.match(await p.textContent('#cfText'),/GPT/);
  assert.match(await p.textContent('#cfPreview'),/21\*2/);await p.click('#cfYes');await wait();
  assert.match(bots.at(-1).messages.at(-1).content,/42/);
  await mode('normal');await p.selectOption('#model','tiny');await p.click('#new');
  const appCall=['open_app',{app:'steam',title:'x'}],otherOrder=['open_app',{title:'x',app:'steam'}];
  script=[[appCall,otherOrder],[['calculator',{expression:'1+1'}]],[otherOrder],'Финиш'];
  await turn('Выполни план');
  assert.equal(launches,1);assert.match(posts.at(-1).messages.at(-1).content,/Повторно не выполнялась/);
  script=[[appCall],'Финиш'];await turn('Повтори по моей просьбе');assert.equal(launches,2);
  const a=[['calculator',{expression:'2+2'}]],c=[['calculator',{expression:'3+3'}]];
  script=[a,c,a,c,'лишнее'];await turn('Проведи проверки');
  assert.equal(script.length,1);assert.match(await p.locator('.assistant .content').last().textContent(),/повторяет/);
  // Fork the first answer and continue through a different provider. No replay or later messages.
  script=[];
  const old=await p.evaluate(()=>{
    current.turns[0].files=['source.txt'];
    current.summary={text:'ПОЗДНЯЯ СВОДКА',upto:6};
    chatFiles.set(current,[{name:'source.txt',text:'ОРИГИНАЛ ФАЙЛА'}]);
    return {id:current.id,title:current.title,turns:current.turns.length};
  });
  const n=bots.length;
  await p.fill('#input','оставь в оригинале');await p.locator('.branch').first().click();
  assert.ok(await p.isVisible('#branchFiles'));await p.fill('#branchName','Вариант Б');
  await p.selectOption('#branchModel','bot:gpt');await p.click('#branchCreate');await wait();
  assert.equal(await p.inputValue('#model'),'bot:gpt');assert.equal(await p.inputValue('#input'),'');
  assert.equal(bots.length,n);assert.equal(launches,2);
  assert.deepEqual(await p.evaluate(()=>[current.title,current.turns.length,activeFiles().length,!!current.summary]),['Вариант Б',2,0,false]);
  assert.notEqual(await p.evaluate(()=>current.id),old.id);
  await turn('Продолжение для GPT');assert.equal(bots.length,n+1);
  assert.doesNotMatch(JSON.stringify(bots.at(-1)),/Повтори по моей просьбе|Проведи проверки|ПОЗДНЯЯ СВОДКА|ОРИГИНАЛ ФАЙЛА/);
  assert.match(JSON.stringify(bots.at(-1)),/Выполни план/);
  await p.locator('#past .openChat',{hasText:old.title}).first().click();
  assert.equal(await p.inputValue('#input'),'оставь в оригинале');assert.equal(await p.inputValue('#model'),'tiny');
  assert.deepEqual(await p.evaluate(()=>[current.id,current.turns.length,activeFiles().length]),[old.id,old.turns,1]);
  await p.locator('.branch').first().click();await p.click('#branchCancel');assert.equal(await p.evaluate(()=>current.id),old.id);
  // Windows integration through a simulated desktop. Explicit UI calls never send a chat message.
  const changes=[],windows=[{id:'one',title:'Steam — Библиотека'},{id:'two',title:'Steam — Друзья'},{id:'three',title:'<b>Документ</b> — Блокнот'}];
  const count=posts.length+bots.length;
  await p.route('**/api/pc',r=>{
    const {op,id}=r.request().postDataJSON();
    if(op==='list')return r.fulfill({json:windows});
    if(op==='status')return r.fulfill({json:{text:'Диск C — свободно 15 ГиБ'}});
    changes.push({op,id});return r.fulfill({json:{ok:true}});
  });
  await p.click('#apps');await p.click('#pcStatus');await p.waitForFunction(()=>$('pcInfo').textContent.includes('15 ГиБ'));
  await p.click('#pcList');await p.waitForSelector('#pcWindows .row');
  assert.equal(await p.locator('#pcWindows b').count(),0);
  await p.locator('#pcWindows .row').last().getByText('Перейти').click();
  await p.waitForSelector('#confirmFile[open]');
  assert.match(await p.textContent('#cfText'),/Блокнот/);await p.click('#cfNo');
  await p.waitForFunction(()=>!$('programs').dataset.loading);
  assert.equal(changes.length,0);
  await p.locator('#pcWindows .row').first().getByText('Свернуть').click();
  await p.click('#cfYes');await p.waitForFunction(()=>!$('programs').dataset.loading);
  assert.deepEqual(changes,[{op:'minimize',id:'one'}]);assert.equal(posts.length+bots.length,count);
  await p.keyboard.press('Escape');
  const denied=await p.evaluate(()=>runTool('manage_window',{action:'focus',window:'Steam'}));
  assert.match(denied.text,/несколько окон/);
  await p.click('#new');await p.selectOption('#model','bot:gpt');
  script=['TOOL: manage_window {"action":"focus","window":"Блокнот"}','Готово'];
  await send('Переключись на Блокнот');await p.waitForSelector('#confirmFile[open]');
  assert.match(await p.textContent('#cfText'),/Блокнот.*GPT/);await p.click('#cfYes');await wait();
  assert.equal(changes.at(-1).id,'three');assert.doesNotMatch(JSON.stringify(bots.at(-1)),/Документ|Друзья|Библиотека/);
  await mode('read');assert.equal(await p.evaluate(()=>effectivePerm('manage_window')),'off');
  assert.equal(await p.evaluate(()=>effectivePerm('list_windows')),'ask');
  await p.click('#apps');await p.click('#pcList');await p.waitForSelector('#pcWindows .row');
  assert.equal(await p.locator('#pcWindows button').count(),0);
  await p.keyboard.press('Escape');
  assert.equal(changes.length,2);
  console.log('PASS PC status, window list, approval, read-only, ambiguous and remote targets');
  assert.deepEqual(errors,[]);console.log('PASS branch isolation, modes, local shortcuts, cloud text tools, duplicate actions, alternating calls');
 }finally{app?.kill();await b.close();server.close()}
})().catch(e=>{console.error('FAIL',e);process.exit(1)});
