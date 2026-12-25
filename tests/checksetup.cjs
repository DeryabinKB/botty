// 0.13.0 «Настроить ПК»: no models → the button shows; pull a model with progress, it gets selected.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
let have=[];const pulls=[],deleted=[];
const ollama=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:have.map(name=>({name}))});
  if(req.url==='/api/delete'){const m=JSON.parse(raw).model;deleted.push(m);have=have.filter(x=>x!==m);return send({});}
  if(req.url==='/api/ps')return send({models:have.includes('qwen3.5:0.8b')?[{name:'qwen3.5:0.8b',size:1300,size_vram:1300}]:[]});
  if(req.url==='/api/show')return send({capabilities:['completion','tools']});
  if(req.url==='/api/pull'){const b=JSON.parse(raw);pulls.push(b.model);res.writeHead(200,{'Content-Type':'application/x-ndjson'});
    for(const n of [0,300,700,1000]){res.write(JSON.stringify({status:'pulling',total:1000,completed:n})+'\n');await new Promise(r=>setTimeout(r,250));}
    have.push(b.model);return res.end(JSON.stringify({status:'success'})+'\n');}
  if(req.url==='/api/chat'){const b=JSON.parse(raw);if(b.model==='qwen3.5:0.8b'){assert.equal(b.think,false);return send({done:true,message:{content:'море '.repeat(200)},eval_count:200,eval_duration:2e9});}return send({done:true,message:{content:'ок'}});}
  res.writeHead(404);res.end();});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/tsu-');const b=await chromium.launch();let app;
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(30000);
  await p.goto('http://127.0.0.1:17541');await p.waitForFunction(()=>state&&!connecting);
  await p.waitForSelector('#setupQuick:not([hidden])');await p.click('#setupQuick');
  await p.waitForFunction(()=>/Ollama · на связи/.test(document.getElementById('setupService').textContent));
  assert.equal(await p.locator('#setupModels .row').count(),5);
  let sawProgress=false;const watch=setInterval(async()=>{try{if(/Загрузка модели · \d+%/.test(await p.locator('#setupStatus').textContent()))sawProgress=true}catch{}},100);
  await p.locator('#setupModels .row',{hasText:'qwen3.5:4b'}).locator('button').click();
  await p.waitForFunction(()=>!document.getElementById('pcSetup').open);clearInterval(watch);
  assert.deepEqual(pulls,['qwen3.5:4b']);assert.ok(sawProgress,'progress shown');
  assert.equal(await p.evaluate(()=>model.value),'qwen3.5:4b');
  assert.ok(await p.locator('#setupQuick').isHidden());
  assert.equal(JSON.parse(fs.readFileSync(cache+'/Botti/history.json','utf8')).model,'qwen3.5:4b');
  // speed test: tiny probe model, then estimates for the whole list
  await p.click('#setupOpen');await p.waitForFunction(()=>!document.getElementById('setupMeasure').disabled);
  await p.click('#setupMeasure');
  await p.waitForFunction(()=>/Тестовая модель: 100\.0 ток\/с, целиком на видеокарте\. Рекомендую [\w.:]+\. Тестовую модель удалила/.test(document.getElementById('setupStatus').textContent));
  assert.deepEqual(pulls,['qwen3.5:4b','qwen3.5:0.8b']);
  assert.deepEqual(deleted,['qwen3.5:0.8b'],'the probe goes away after the test');assert.ok(!have.includes('qwen3.5:0.8b'));
  assert.equal(await p.locator('#setupModels small:text("Ожидается")').count(),5);
  assert.match(await p.locator('#setupHint').textContent(),/По замеру скорости лучше всего подходит [\w.:]+\./);
  assert.deepEqual(errs,[]);console.log('PASS setup');
 }finally{app?.kill();await b.close();ollama.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
