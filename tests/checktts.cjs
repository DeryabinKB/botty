const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const server=http.createServer(async(req,res)=>{for await(const c of req);const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:[{name:'gemma4:12b'}]});res.writeHead(404);res.end();});
function wav(){const n=1600,b=Buffer.alloc(44+n*2);b.write('RIFF',0);b.writeUInt32LE(36+n*2,4);b.write('WAVEfmt ',8);b.writeUInt32LE(16,16);b.writeUInt16LE(1,20);b.writeUInt16LE(1,22);b.writeUInt32LE(16000,24);b.writeUInt32LE(32000,28);b.writeUInt16LE(2,32);b.writeUInt16LE(16,34);b.write('data',36);b.writeUInt32LE(n*2,40);return b}
(async()=>{const cache=fs.mkdtempSync(__dirname+'/ttt-');const b=await chromium.launch({args:['--autoplay-policy=no-user-gesture-required']});let app;
 try{await new Promise(ok=>server.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));const reqs=[];
  await p.route('**/api/tts',async r=>{reqs.push(JSON.parse(r.request().postData()));await r.fulfill({contentType:'audio/wav',body:wav()})});
  await p.goto('http://127.0.0.1:17541');await p.waitForFunction(()=>state&&!connecting);
  await p.evaluate(()=>speak('Привет! **Это** тест 🙂 https://x.ru [1]. '+'Второе предложение подлиннее. '.repeat(20)));
  assert.ok(reqs.length>=2,'chunked');assert.equal(reqs[0].voice,3);assert.ok(!/https|\*\*|🙂|\[1\]/.test(reqs[0].text),reqs[0].text);
  await p.click('#settings');await p.click('#prefNav [data-pane=voice]');await p.waitForFunction(()=>/скачать ~165/.test(document.getElementById('ttsState').textContent));
  assert.equal(await p.isVisible('#installTTS'),true);await p.screenshot({path:'tts.png'});
  assert.deepEqual(errs,[]);console.log('PASS tts');
 }finally{app?.kill();await b.close();server.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
