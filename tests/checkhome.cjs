// 0.8 «Дом»: relay mock, token never reaches the model, power actions confirmed, wake → hub wol.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const TOKEN='remote-token-0123456789abcdef';let script=[];const posts=[],relayLog=[];
const reply=n=>typeof n==='string'?{done:true,message:{content:n}}:{done:true,message:{content:'',tool_calls:n.calls.map(([name,args])=>({function:{name,arguments:args}}))}};
const ollama=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;const send=x=>res.end(JSON.stringify(x));const data=raw?JSON.parse(raw):{};
  if(req.url==='/api/tags')return send({models:[{name:'gemma4:12b'}]});
  if(req.url==='/api/show')return send({capabilities:['completion','tools']});
  if(req.url==='/api/chat'){posts.push(data);return send(reply(script.shift()||'Готово.'))}
  res.writeHead(404);res.end();});
const results={};
const relay=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;
  relayLog.push({url:req.url,ua:req.headers['user-agent'],body:raw});
  const send=(c,x)=>{res.writeHead(c,{'Content-Type':'application/json'});res.end(JSON.stringify(x))};
  if(req.headers['x-token']!==TOKEN)return send(403,{error:'forbidden'});
  if(req.url==='/devices')return send(200,{pc:{online:true,ago:5,metrics:{cpu:12,gpu_temp:48},metrics_ago:20},laptop:{online:false,ago:3600},hub:{online:true,ago:3,info:{battery_info:{percent:77,temp_c:31},printer:{state:'printing',progress:42}},info_ago:10}});
  if(req.url==='/cmd'){const d=JSON.parse(raw);const id='ab'+Object.keys(results).length.toString(16).padStart(2,'0');results[id]={state:'done',ok:true,target:d.target,action:d.action};return send(200,{id})}
  if(req.url.startsWith('/result'))return send(200,results[new URL(req.url,'http://x').searchParams.get('id')]||{state:'pending'});
  send(404,{error:'?'});});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/th-');const b=await chromium.launch();let app;
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));await new Promise(ok=>relay.listen(18443,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(40000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  const sendText=async t=>{await p.fill('#input',t);await p.click('#send');};
  const last=()=>p.locator('.assistant .content').last().textContent();
  await p.goto('http://127.0.0.1:17541');await wait();
  // not connected → no home tools
  script=['ок'];await sendText('что с компом?');await wait();assert.ok(!(posts.at(-1).tools||[]).some(t=>/home/.test(t.function.name)));
  // wrong token refused, right one connects (settings UI)
  assert.equal(await p.evaluate(()=>home('set',{token:'wrong-token-000000000000',url:'http://127.0.0.1:18443'}).then(()=>'ok',e=>e.message)).then(m=>/не принял токен/.test(m)),true);
  await p.click('#settings');await p.click('#prefNav [data-pane=home]');
  await p.evaluate(t=>home('set',{token:t,url:'http://127.0.0.1:18443'}),TOKEN);await p.evaluate(()=>drawHome());
  await p.waitForFunction(()=>/Подключено/.test(document.getElementById('homeState').textContent));await p.keyboard.press('Escape');
  // status
  script=[{calls:[['home_status',{}]]},'ПК включён, ноут нет, хаб 77%.'];await sendText('что с компами и хабом?');await wait();
  const tr=posts.at(-1).messages.find(m=>m.role==='tool');assert.match(tr.content,/ПК: включён[\s\S]*ноут: не на связи[\s\S]*хаб: на связи[\s\S]*printing/);
  assert.match(await last(),/🏠 ПК ✓, ноут ✗, хаб ✓/);
  // wake laptop → hub wol
  script=[{calls:[['home_command',{target:'laptop',action:'wake'}]]},'Включаю ноут.'];await sendText('включи ноут');await wait();
  const wol=relayLog.filter(x=>x.url==='/cmd').map(x=>JSON.parse(x.body)).at(-1);assert.deepEqual(wol,{target:'hub',action:'wol',args:{target:'laptop'}});
  // power action needs confirmation; refused → no command sent
  const before=relayLog.filter(x=>x.url==='/cmd').length;
  script=[{calls:[['home_command',{target:'pc',action:'shutdown',minutes:0}]]},'Не выключаю.'];await sendText('выключи комп');
  await p.waitForSelector('#confirmFile[open]');assert.match(await p.textContent('#cfText'),/Железяка работает на этом ПК/);await p.click('#cfNo');await wait();
  assert.equal(relayLog.filter(x=>x.url==='/cmd').length,before);
  // confirmed restart in 30 min with proper args
  script=[{calls:[['home_command',{target:'laptop',action:'restart',minutes:'30'}]]},'Перезагружу.'];await sendText('перезагрузи ноут через полчаса');
  await p.waitForSelector('#confirmFile[open]');await p.click('#cfYes');await wait();
  assert.deepEqual(relayLog.filter(x=>x.url==='/cmd').map(x=>JSON.parse(x.body)).at(-1),{target:'laptop',action:'restart',args:{minutes:30,force:false}});
  // printer light
  script=[{calls:[['home_command',{target:'printer',action:'printer',printer_cmd:'light_on'}]]},'Свет включён.'];await sendText('включи свет на принтере');await wait();
  assert.deepEqual(relayLog.filter(x=>x.url==='/cmd').map(x=>JSON.parse(x.body)).at(-1),{target:'hub',action:'printer',args:{cmd:'light_on'}});
  // token never in anything sent to the model; UA set
  assert.ok(!JSON.stringify(posts).includes(TOKEN),'token leaked to model');
  assert.ok(relayLog.every(x=>/^zhelezyaka\//.test(x.ua)));
  // automatic: the home helper's own token from %LOCALAPPDATA%\\home-hub\\config.json (with BOM)
  app.kill();await new Promise(r=>setTimeout(r,500));
  const la=fs.mkdtempSync(__dirname+'/la-');fs.mkdirSync(la+'/home-hub');fs.writeFileSync(la+'/home-hub/config.json','\ufeff'+JSON.stringify({device:'pc',token:TOKEN,hub:'x'}));
  fs.writeFileSync(cache+'/Botti/home.json',JSON.stringify({token:'',url:'http://127.0.0.1:18443'}));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache,LOCALAPPDATA:la},stdio:'ignore'});await new Promise(r=>setTimeout(r,1000));
  await p.reload();await wait();
  const cfg=await p.evaluate(()=>home('config'));assert.ok(cfg.connected&&cfg.auto,'auto token');
  assert.match(JSON.stringify(await p.evaluate(()=>home('devices'))),/printing/);
  assert.deepEqual(errs,[]);console.log('PASS home');
 }finally{app?.kill();await b.close();ollama.close();relay.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
