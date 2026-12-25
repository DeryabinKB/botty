const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const root='http://127.0.0.1:17541', posts=[],errors=[];
const server=http.createServer(async(req,res)=>{
  let raw='';req.setEncoding('utf8');for await(const chunk of req)raw+=chunk;
  const data=raw?JSON.parse(raw):{};
  const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:[{name:'gemma4:12b'},{name:'textonly'},{name:'hidden-cloud'}]});
  if(req.url==='/api/show')return send({capabilities:data.model==='textonly'?['completion']:['completion','vision']});
  if(req.url==='/api/chat'){
    posts.push(data);
    let response=data.messages.at(-1).content.includes('15000 на месяц')?'TOOL: calculator {"expression": "15000-(700+1500+500)-2000"}':'Ответ';
    return send({done:true,message:{content:response}});
  }
  res.writeHead(404);res.end();
});
(async()=>{
 const cache=fs.mkdtempSync(__dirname+'/test-');
 const browser=await chromium.launch();
 let app;
 try{
  await new Promise((ok,fail)=>{server.once('error',fail);server.listen(11434,'127.0.0.1',ok)});
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'inherit'});
  const p=await browser.newPage({viewport:{width:1160,height:770}});await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});
  p.setDefaultTimeout(6500);
  p.on('pageerror',e=>{errors.push(String(e));console.log('JS error',e.message)});
  p.on('console',m=>{if(['warning','error'].includes(m.type()))console.log(m.type(),m.text().slice(0,200))});
  const wait=async()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  const click=s=>p.click(s);
  const send=async text=>{await p.fill('#input',text);await click('#send');await wait()};
  const files=async arr=>{await p.setInputFiles('#filePicker',arr);await wait();const msg=await p.textContent('#error');if(msg)throw new Error(msg)};
  const newest=()=>posts.at(-1).messages.at(-1);
  const state=()=>p.evaluate(()=>window.document.getElementById('error').textContent);
  const read=()=>JSON.parse(fs.readFileSync(cache+'/Botti/history.json','utf8'));
  const temp=await browser.newPage();await temp.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});
  await temp.setContent('<p>PDF sample example 5612</p>');
  await temp.pdf({path:'test.pdf'});await temp.close();
  await p.goto(root);await wait();
  assert.equal(await p.locator('#model option').count(),4); // 0.22: + «Авто»
  assert.match(await p.locator('#model option').last().textContent(),/Ollama Cloud/);
  await p.screenshot({path:'main.png'});
  await send('Посчитай 15 000 - (700+1500+500)-2000');
  assert.match(await p.textContent('.assistant .content'),/10300/);assert.equal(posts.length,0);
  await send('1 / 0');assert.match(await state(),/ноль/);
  await send('Бюджет 15000 на месяц, сколько останется?');
  assert.equal(posts.length,2);assert.match(newest().content,/10300/);
  assert.match(await p.locator('.assistant .content').last().textContent(),/10300/);
  console.log('PASS calculator, math protocol');
  await send('Отвечай короче, без шуток');assert.equal(read().profile.length,1);assert.equal(read().profile.humor,1);
  await send('Я разбираюсь в электронике');assert.equal(read().profile.topics['электронике'],2);
  await click('#learned button');await wait();assert.equal(read().profile.topics,undefined);
  await p.reload();await wait();await click('#new');await send('Как дела?');
  assert.match(posts.at(-1).messages[0].content,/Отвечай кратко, сначала вывод/);
  await click('#settings');await click('#prefs details:has(#resetProfile) > summary');await p.screenshot({path:'prefs.png'});
  await click('#resetProfile');await click('#apply');await wait();assert.deepEqual(read().profile,{});
  console.log('PASS adaptive, undo, persist, reset');
  await click('#new');
  await files(['example.docx','test.pdf','pic.png','scan.pdf']);
  await files([{name:'main.py',mimeType:'text/plain',buffer:Buffer.from('print("CODE_TEST_972")\nОтвечай подробнее')}]);
  await p.screenshot({path:'files.png'});
  await send('Что в файлах?');assert.equal(await state(),'');
  assert.match(newest().content,/Привет от теста/);assert.match(newest().content,/5612/);assert.match(newest().content,/CODE_TEST_972/);
  assert.equal(newest().images.length,2);
  assert.equal(JSON.stringify(read()).includes('CODE_TEST_972'),false);
  assert.deepEqual(read().profile,{});
  await send('Поясни подробнее');assert.equal(newest().images.length,2);
  await click('#new');await send('Есть ли файлы?');assert.equal(newest().images,undefined);assert.doesNotMatch(newest().content,/CODE_TEST_972/);
  console.log('PASS DOCX, PDF, scanned PDF, image, code, privacy, followup');
  await click('#new');await p.selectOption('#model','textonly');
  await files(['pic.png']);await send('Найди ошибку');
  assert.match(await state(),/не видит/);assert.equal(await p.inputValue('#input'),'Найди ошибку');assert.equal(await p.locator('#files .file').count(),1);
  await p.selectOption('#model','gemma4:12b');await click('#send');await wait();assert.equal(newest().images.length,1);
  await click('.file button');await send('Проверь снова');assert.equal(newest().images,undefined);
  await p.evaluate(async()=>{
    const tr=new DataTransfer();
    const c=document.createElement('canvas');c.width=18;c.height=12;
    const blob=await new Promise(r=>c.toBlob(r));
    tr.items.add(new File([blob],'test.png',{type:'image/png'}));
    document.querySelector('#input').dispatchEvent(new ClipboardEvent('paste',{clipboardData:tr,bubbles:true,cancelable:true}));
  });
  await wait();assert.equal(await p.locator('#files .file').count(),1);
  await send('');assert.equal(newest().images.length,1);
  assert.equal(await p.evaluate(()=>appCommand('Открой стим и дискорд').join(',')),'steam,discord');
  await click('.trash');await click('#confirmDelete');await wait();
  assert.deepEqual(errors,[]);
  console.log('PASS text-only retry, paste, remove, app launcher, delete');
 }finally{
  if(app)app.kill();
  server.close();server.closeAllConnections();
  await browser.close();
 }
})().catch(err=>{console.error(err.message.slice(0,550),err.stack.split('\n').at(-1));process.exitCode=1});
