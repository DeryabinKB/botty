// 0.22.0 «Авто» plan (UX_PLAN.md, stage 3): one plan for the conditions line and the real call; quality profiles;
// the cloud boundary (zero cloud requests while local, even with cloud models present); a photo gets a model with vision;
// an explicit choice wins; a short question makes no helpers; a divisible task goes to the background with its files.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const chats=[];
const caps={'qwen3.5:2b':['completion','tools','thinking'],'qwen3.5:9b':['completion','tools'],'gemma4:12b':['completion','tools','vision'],'gpt-oss:120b-cloud':['completion','tools']};
const ollama=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:Object.keys(caps).map(name=>({name}))});
  if(req.url==='/api/show')return send({capabilities:caps[JSON.parse(raw).model]||['completion']});
  if(req.url==='/api/ps')return send({models:[]});
  if(req.url==='/api/chat'){const b=JSON.parse(raw);chats.push(b);return send({done:true,message:{content:'ответ '+b.model}})}
  res.writeHead(404);res.end();});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/tplan-');const b=await chromium.launch();let app;
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage({viewport:{width:1200,height:800}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(20000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  await p.goto('http://127.0.0.1:17541');await wait();
  await p.waitForSelector('#wizard:not([hidden]) .wizSkip');await p.click('#wizard .wizSkip');await wait();
  // a new user: «Авто», balanced, this PC only
  await p.waitForFunction(()=>model.value==='__auto');
  assert.match(await p.evaluate(()=>model.selectedOptions[0].textContent),/Авто · Сбалансированный/);
  const cloudCalls=()=>chats.filter(c=>/cloud/.test(c.model)).length;
  const ask=async(text,expected)=>{
   await p.fill('#input',text);
   await p.waitForFunction(m=>$('conds').textContent.includes(m),expected.replace(/^ollama-cloud:/,''));   // shown before sending…
   const n=chats.length;await p.click('#send');await wait();
   assert.equal(chats.length,n+1,'one call, no helpers: '+text);
   assert.equal(chats.at(-1).model,expected.replace(/^ollama-cloud:/,''),'…and the same model runs: '+text);
  };
  await ask('привет','qwen3.5:2b');
  // 0.22.6: thinking «auto» is switched off only for small talk; a tool hint leaves the model default (no flag)
  assert.equal(chats.at(-1).think,false,'small talk: think off');
  await ask('прочитай файл notes.txt','qwen3.5:2b');
  assert.equal(chats.at(-1).think,undefined,'tool hint: the model decides');
  await ask('объясни, почему небо синее','gemma4:12b');
  // 0.22.1: a model that does not fit this PC's memory is never picked by «Авто» (it crashed Ollama)
  await p.route('**/api/fit',r=>r.fulfill({json:{'gemma4:12b':{gb:8,fits:false,inVRAM:false},'qwen3.5:9b':{gb:6.6,fits:true,inVRAM:true},'qwen3.5:2b':{gb:2.7,fits:true,inVRAM:true}}}));
  await p.evaluate(()=>resetFit());await ask('объясни, почему трава зелёная','qwen3.5:9b');
  await p.unroute('**/api/fit');await p.evaluate(()=>resetFit());
  // a photo → the model with vision
  await p.setInputFiles('#filePicker','pic.png');await p.waitForFunction(()=>batch().length===1);
  await ask('что на картинке?','gemma4:12b');
  await p.click('#new');await wait(); // the photo stays with that chat; go on in a fresh one
  // max quality while local: still zero cloud requests
  await p.click('#conds');await p.selectOption('#quality','max');await wait();
  await ask('составь план переезда','gemma4:12b');
  assert.equal(cloudCalls(),0,'local boundary: no cloud requests');
  // eco: one fast local model for everything
  await p.selectOption('#quality','eco');await wait();
  assert.ok(await p.locator('#cloudAllow').isDisabled());
  await ask('объясни теорию относительности подробно','qwen3.5:2b');
  // allowing the cloud waits for consent; «Нет» keeps the boundary
  await p.selectOption('#quality','max');await wait();
  await p.selectOption('#cloudAllow','cloud');await p.waitForSelector('#confirmFile[open]');await p.click('#cfNo');await wait();
  assert.equal(await p.evaluate(()=>state.prefs.cloudAllow===true),false);assert.equal(await p.inputValue('#cloudAllow'),'local');
  await p.selectOption('#cloudAllow','cloud');await p.waitForSelector('#confirmFile[open]');await p.click('#cfYes');await wait();
  await ask('сравни два подхода к тестированию','ollama-cloud:gpt-oss:120b-cloud');
  assert.equal(cloudCalls(),1);
  // an explicit choice wins over «Авто»
  await p.selectOption('#model','qwen3.5:9b');await ask('объясни, почему небо синее','qwen3.5:9b');
  // an explicit model without vision + a photo: explained, with a compatible replacement, nothing sent
  await p.setInputFiles('#filePicker','pic.png');await p.waitForFunction(()=>batch().length===1);
  const n=chats.length;await p.fill('#input','что тут?');await p.click('#send');await wait();
  assert.equal(chats.length,n);assert.match(await p.locator('#error').textContent(),/не видит изображения\. Подойдёт gemma4:12b/);
  await p.evaluate(()=>{pendingFiles.delete(current);drawFiles()});
  // back to «Авто», local only: a divisible task → background, with the draft and file, plan shown first
  await p.selectOption('#model','__auto');await p.selectOption('#cloudAllow','local');await wait();
  await p.setInputFiles('#filePicker',{name:'требования.txt',mimeType:'text/plain',buffer:Buffer.from('Ключ должен состоять из 16 цифр. Ключ может содержать буквы.')});
  await p.waitForFunction(()=>batch().length===1);
  await p.fill('#input','Составь чек-лист и отдельно найди противоречия');
  const before=chats.length;
  await p.click('#bgRun');await p.waitForSelector('#team[open]');
  assert.equal(chats.length,before,'nothing runs before the user starts it');
  assert.equal(await p.inputValue('#teamPrompt'),'Составь чек-лист и отдельно найди противоречия');
  assert.match(await p.locator('#teamDocs').textContent(),/требования\.txt/);
  assert.ok(await p.isChecked('#teamDelegate'),'helpers offered');assert.ok(await p.isChecked('#agentGate'),'plan approval on');
  assert.match(await p.locator('#teamError').textContent(),/План: Авто · Максимум качества/);
  assert.match(await p.locator('#teamPrivacy').textContent(),/Только локальные модели/);
  await p.keyboard.press('Escape');
  assert.equal(cloudCalls(),1,'no cloud request after the boundary went back to local');
  assert.deepEqual(errs,[]);console.log('PASS plan');
 }finally{app?.kill();await b.close();ollama.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
