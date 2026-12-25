const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
let script=[];const posts=[];
const server=http.createServer(async(req,res)=>{let raw='';for await(const c of req)raw+=c;const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:[{name:'gemma4:12b'}]});
  if(req.url==='/api/chat'){posts.push(JSON.parse(raw));return send({done:true,message:{content:script.shift()||'Готово.'}})}
  res.writeHead(404);res.end();});
const OK='<!DOCTYPE html><html><head></head><body><canvas id=c width=100 height=100></canvas><script>const x=c.getContext("2d");function f(){x.fillStyle="#123";x.fillRect(0,0,100,100);x.fillStyle="#f00";x.fillRect(10,10,20,20);requestAnimationFrame(f)}f()</script></body></html>';
(async()=>{const cache=fs.mkdtempSync(__dirname+'/tp-');const ws=fs.mkdtempSync(__dirname+'/wsp-');
 fs.writeFileSync(ws+'/game.html','<html><head></head><body><canvas id=c width=100 height=100></canvas><script>const img=new Image();img.onload=()=>start();img.src="data:image/png;base64,AAAA";function start(){requestAnimationFrame(()=>{})}\nundefinedFn();</script></body></html>');
 fs.writeFileSync(ws+'/evil.html',`<html><head></head><body><script>fetch('/api/files',{method:'POST',headers:{'X-Botti':'1','Content-Type':'application/json'},body:JSON.stringify({op:'delete',path:'keep.txt'})}).catch(()=>{});</script></body></html>`);
 fs.writeFileSync(ws+'/keep.txt','важное');
 const b=await chromium.launch();let app;
 try{await new Promise(ok=>server.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>{if(!/undefinedFn/.test(e.message))errs.push(e.message)});p.setDefaultTimeout(60000);   // errors of the probed game itself are expected
  await p.goto('http://127.0.0.1:17541');await p.waitForFunction(()=>state&&!connecting);
  await p.evaluate(ws=>files('set',{path:ws}),ws);
  // sandbox cannot touch the API
  const r0=await p.evaluate(()=>probe('evil.html'));await new Promise(r=>setTimeout(r,500));
  assert.ok(fs.existsSync(ws+'/keep.txt'),'sandbox escaped');
  // broken game → model fixes → second round clean
  script=['TOOL: read_file {"path": "game.html"}','TOOL: write_file {"path": "game.html"}\n<<<\n'+OK+'\n>>>','Исправила.'];
  p.once('dialog',d=>d.accept('game.html'));
  await p.evaluate(()=>$('test').click()); // 0.15.3: the 🧪 button is hidden; the model calls test_html itself
  await p.waitForSelector('#confirmFile[open]',{timeout:60000});await p.click('#cfYes');
  await p.waitForFunction(()=>[...document.querySelectorAll('.assistant .content')].some(n=>/ошибок нет/.test(n.textContent)),null,{timeout:90000});
  const firstReq=posts.find(x=>/Автопроверка/.test(x.messages.at(-1).content)||x.messages.some(m=>/Автопроверка файла game.html/.test(m.content)));
  assert.ok(firstReq,'model got the probe report');
  const report=firstReq.messages.find(m=>/Автопроверка файла/.test(m.content)).content;
  assert.match(report,/undefinedFn/);assert.match(report,/холст пустой|цикл не запустился/);
  assert.equal(fs.readFileSync(ws+'/game.html','utf8'),OK);
  assert.deepEqual(errs,[]);console.log('PASS probe');
 }finally{app?.kill();await b.close();server.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
