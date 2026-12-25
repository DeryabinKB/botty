// 0.16.0 «Подобрать модели»: catalog (mock ollama.com + registry) → 2–3 cards with roles; download + «Сделать быстрой».
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
let have=[];const pulls=[];
const block=(name,caps,tags,pulls,date)=>`<li><a href="/library/${name}"><p class="d">${name} is a general model for chat and tools.</p>${caps.map(c=>`<span>${c}</span>`).join('')}${tags.map(t=>`<span>${t}</span>`).join('')}<span>${pulls}</span> &nbsp;Pulls <span title="${date} 1:00 PM UTC">ago</span></a></li>`;
const LIB=block('qwen3.5',['vision','tools','thinking'],['2b','4b','9b','27b'],'20.1M','Oct 10, 2026')+block('medgemma2',['vision','tools'],['e4b'],'1M','Dec 1, 2026')+block('llama2',['tools'],['7b'],'5M','Jan 1, 2024')+block('nomic-embed-text',['embedding'],[],'40M','Oct 1, 2026');
const SIZES={'qwen3.5:2b':2.7,'qwen3.5:4b':3.3,'qwen3.5:9b':6.6,'qwen3.5:27b':17.5,'medgemma2:e4b':6.6,'llama2:7b':3.8};
// 0.23: Hugging Face GGUF (mock HF API on the same port)
const HF=[{id:'unsloth/Gemma-4-12b-it-GGUF',lastModified:'2026-11-20T00:00:00Z',downloads:3e6,tags:['image-text-to-text'],gguf:{total:11.9e9,chat_template:'{% if tools %}'}}];
const HFTREE=[{type:'file',path:'Gemma-4-12b-it-Q4_K_M.gguf',size:7.1e9},{type:'file',path:'Gemma-4-12b-it-Q8_0.gguf',size:12.7e9},{type:'file',path:'mtp-Gemma-Q8_0.gguf',size:1e9}];
const cat=http.createServer((req,res)=>{
  if(req.url.startsWith('/api/models?'))return res.end(JSON.stringify(new URL(req.url,'http://x').searchParams.get('author')==='unsloth'?HF:[]));
  if(req.url==='/api/models/unsloth/Gemma-4-12b-it-GGUF/tree/main')return res.end(JSON.stringify(HFTREE));
  if(req.url==='/library'||req.url.startsWith('/search'))return res.end(LIB);
  const m=/^\/v2\/library\/([^/]+)\/manifests\/(.+)$/.exec(req.url);
  if(m&&SIZES[m[1]+':'+m[2]])return res.end(JSON.stringify({layers:[{mediaType:'model',size:SIZES[m[1]+':'+m[2]]*1e9}]}));
  res.writeHead(404);res.end();});
const ollama=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:have.map(name=>({name}))});
  if(req.url==='/api/ps')return send({models:[]});
  if(req.url==='/api/show')return send({capabilities:['completion','tools']});
  if(req.url==='/api/pull'){const b=JSON.parse(raw);pulls.push(b.model);res.writeHead(200,{'Content-Type':'application/x-ndjson'});res.write(JSON.stringify({status:'pulling',total:10,completed:5})+'\n');have.push(b.model);return res.end(JSON.stringify({status:'success'})+'\n');}
  if(req.url==='/api/chat')return send({done:true,message:{content:'ок'}});
  res.writeHead(404);res.end();});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/tad-');fs.mkdirSync(cache+'/Botti');
 fs.writeFileSync(cache+'/Botti/probe.json',JSON.stringify({TPS:110.6,OnGPU:1}));
 const b=await chromium.launch();let app;
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));await new Promise(ok=>cat.listen(18555,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache,BOTTI_TEST_CATALOG:'http://127.0.0.1:18555',BOTTI_TEST_HF:'http://127.0.0.1:18555'},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(30000);
  await p.goto('http://127.0.0.1:17541');await p.waitForFunction(()=>state&&!connecting);
  await p.click('#setupQuick');await p.click('#adviseBtn');
  await p.waitForSelector('#advice .adviceCard');
  const text=await p.locator('#advice').textContent();
  assert.doesNotMatch(text,/medgemma|llama2|nomic/,'specialists, old and embedding models are skipped');
  const cards=await p.$$eval('#advice > .adviceCard b',bs=>bs.map(b=>b.textContent));
  assert.ok(cards.length>=2&&cards.length<=3,cards.join());
  assert.ok(cards.includes('Быстрая: ')&&cards.includes('Основная: '),cards.join());
  assert.match(text,/👁 видит картинки · 🛠 инструменты · 💭 размышляет/);
  assert.match(text,/~\d+ ток\/с/);
  // 0.23: context memory and the window that stays in video memory; Hugging Face in «Ещё варианты»
  assert.equal(await p.inputValue('#adviseCtx'),'16384');
  await p.click('#adviseCtxHelp summary');
  assert.match(await p.locator('#adviseCtxHelp').textContent(),/рабочая память модели[\s\S]*в основном болтаешь — 8K/);
  assert.match(text,/ГБ на контекст/);
  assert.match(text,/Влезает в видеопамять с контекстом до \d+K|не влезает в видеопамять/);
  assert.match(text,/Ещё варианты \(\d+\)/);
  assert.match(text,/🤗 Hugging Face → Ollama/,'HF builds are offered');
  assert.doesNotMatch(text,/mtp-/,'speculative heads are not models');
  const kv16=Number(/\+ ([\d,]+) ГБ на контекст/.exec(text)[1].replace(',','.'));
  await p.selectOption('#adviseCtx','24576');await p.click('#adviseBtn');
  await p.waitForFunction(()=>!document.getElementById('adviseBtn').disabled&&document.querySelector('#advice .adviceCard'));
  const text24=await p.locator('#advice').textContent();
  const kv24=Number(/\+ ([\d,]+) ГБ на контекст/.exec(text24)[1].replace(',','.'));
  assert.ok(kv24>kv16,`bigger window costs more memory: ${kv16} → ${kv24}`);
  await p.selectOption('#adviseCtx','16384');await p.click('#adviseBtn');
  await p.waitForFunction(()=>!document.getElementById('adviseBtn').disabled&&document.querySelector('#advice .adviceCard'));
  // download the fast one and make it the fast model for «Авто»
  const fast=p.locator('#advice .adviceCard',{hasText:'Быстрая:'});
  const label=(await fast.locator('span').first().textContent()).trim();
  await fast.locator('button').click();
  await p.waitForFunction(()=>/✓ Готово: быстрая модель/.test(document.getElementById('advice').textContent));
  assert.equal(pulls.length,1);const name=pulls[0];
  assert.ok(name===label||name.startsWith('hf.co/')&&name.endsWith(':'+label.split(' · ')[1]),`pulled ${name} for «${label}»`);
  assert.equal(JSON.parse(fs.readFileSync(cache+'/Botti/history.json','utf8')).prefs.fast,name);
  assert.ok(fs.existsSync(cache+'/Botti/catalog.json'),'catalog cached for a day');
  assert.ok(fs.existsSync(cache+'/Botti/hf-catalog.json'),'HF catalog cached for a day');
  assert.deepEqual(errs,[]);console.log('PASS advisor');
 }finally{app?.kill();await b.close();ollama.close();cat.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
