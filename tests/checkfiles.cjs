// 0.7 tool system: native tool calls, text-protocol fallback, permissions, files jail, undo, salvage.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process'),path=require('node:path');
let script=[];const posts=[];
const reply=n=>typeof n==='string'?{done:true,message:{content:n}}:n.error?n:{done:true,message:{content:n.text||'',tool_calls:n.calls.map(([name,args])=>({function:{name,arguments:args}}))}};
const server=http.createServer(async(req,res)=>{req.setEncoding('utf8');let raw='';for await(const c of req)raw+=c;const send=x=>res.end(JSON.stringify(x));const data=raw?JSON.parse(raw):{};
  if(req.url==='/api/tags')return send({models:[{name:'gemma4:12b'},{name:'plain'}]});
  if(req.url==='/api/show')return send({capabilities:data.model==='plain'?['completion']:['completion','tools','vision']});
  if(req.url==='/api/chat'){posts.push(data);return send(reply(script.shift()||'Готово.'))}
  res.writeHead(404);res.end();});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/tf-');const ws=fs.mkdtempSync(__dirname+'/ws-');fs.mkdirSync(ws+'/notes');fs.writeFileSync(ws+'/notes/old.txt','старый текст');
 const b=await chromium.launch();let app;
 try{await new Promise(ok=>server.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(15000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  const sendText=async t=>{await p.fill('#input',t);await p.click('#send');};
  const last=()=>p.locator('.assistant .content').last().textContent();
  const toolNames=()=>(posts.at(-1).tools||[]).map(t=>t.function.name);
  await p.goto('http://127.0.0.1:17541');await wait();
  // 1. no folder: file tools are not offered at all
  script=['Папка не выбрана.'];await sendText('создай файл план.md');await wait();
  assert.ok(toolNames().includes('calculator')&&!toolNames().includes('write_file'),'no file tools without folder');
  // 2. folder (drive root refused)
  await p.click('#settings');await p.click('#prefNav [data-pane=files]');
  await p.fill('#wsPath','/');await p.click('#wsSave');await p.waitForFunction(()=>/корень диска/.test(document.getElementById('wsError').textContent));
  await p.fill('#wsPath',ws);await p.click('#wsSave');await p.waitForFunction(()=>/Доступ к папке/.test(document.getElementById('wsRoot').textContent));
  await p.keyboard.press('Escape');
  // 3. native calls: list + read, then write
  script=[{calls:[['list_files',{path:''}],['read_file',{path:'notes/old.txt'}]]},{calls:[['write_file',{path:'notes/plan.md',content:'# План\n- пункт'}]]},'Создала notes/plan.md.'];
  await p.click('#new');await sendText('Прочитай заметки и создай файл с планом');await wait();
  assert.ok(toolNames().includes('write_file'));
  assert.equal(fs.readFileSync(ws+'/notes/plan.md','utf8'),'# План\n- пункт');
  const m3=posts.at(-1).messages;assert.ok(m3.some(m=>m.role==='tool'&&m.tool_name==='read_file'&&/старый текст/.test(m.content)),'tool result passed');
  assert.ok(m3.some(m=>m.role==='assistant'&&m.tool_calls),'assistant tool_calls kept');
  assert.match(await last(),/📄 Прочитала notes\/old.txt[\s\S]*💾 Создала notes\/plan.md[\s\S]*Создала notes\/plan.md/);
  // 4. escape attempt
  script=[{calls:[['write_file',{path:'../evil.txt',content:'x'}]]},'Не вышло.'];await sendText('запиши файл выше');await wait();
  assert.ok(!fs.existsSync(path.dirname(ws)+'/evil.txt'));assert.match(await last(),/вне рабочей папки/);
  // 5. overwrite asks
  script=[{calls:[['write_file',{path:'notes/plan.md',content:'новый'}]]},'Перезаписала.'];await sendText('перепиши план');
  await p.waitForSelector('#confirmFile[open]');assert.match(await p.textContent('#cfPreview'),/новый/);assert.match(await p.textContent('#cfText'),/Первое отличие[\s\S]*# План/);await p.click('#cfYes');await wait();
  assert.equal(fs.readFileSync(ws+'/notes/plan.md','utf8'),'новый');assert.equal(fs.readdirSync(ws+'/.Железяка-корзина').length,1);
  // 6. delete defaults to «ask» → refused
  script=[{calls:[['delete_file',{path:'notes/old.txt'}]]},'Ок, не удаляю.'];await sendText('удали old');
  await p.waitForSelector('#confirmFile[open]');await p.click('#cfNo');await wait();assert.ok(fs.existsSync(ws+'/notes/old.txt'));
  assert.ok(posts.at(-1).messages.some(m=>m.role==='tool'&&/запретил/.test(m.content)));
  // 7. undo overwrite from the journal
  await p.click('#log');await p.locator('#actionList .row',{hasText:'Перезаписала'}).locator('button').click();await wait();
  assert.equal(fs.readFileSync(ws+'/notes/plan.md','utf8'),'# План\n- пункт');await p.keyboard.press('Escape');
  // 8. scripts refused
  script=[{calls:[['write_file',{path:'run.bat',content:'echo hi'}]]},'ок'];await sendText('создай bat');await wait();assert.ok(!fs.existsSync(ws+'/run.bat'));
  // 9. malformed tool call inside an Ollama error → salvaged via the text protocol
  script=[{error:`error parsing tool call: raw='{"commands":["TOOL: write_file {\\"path\\": \\"game.html\\"}\\n\`\`\`\\n<p>игра</p>\\n\`\`\`"}', err=invalid character`},'Создала игру.'];
  await sendText('создай файл с игрой');await wait();assert.equal(fs.readFileSync(ws+'/game.html','utf8'),'<p>игра</p>');
  // 10. model without native tools → text protocol
  await p.selectOption('#model','plain');
  script=['TOOL: write_file {"path": "plain.txt"}\n<<<\nok\n>>>','Готово.'];await sendText('создай plain.txt');await wait();
  assert.ok(!posts.at(-2).tools&&/ИНСТРУМЕНТЫ/.test(posts.at(-2).messages[0].content));assert.equal(fs.readFileSync(ws+'/plain.txt','utf8'),'ok');
  assert.ok(!/TOOL:/.test(await last()),'protocol lines hidden');
  await p.selectOption('#model','gemma4:12b');
  // 11. «💾 В файл» under a code answer
  script=['Вот код:\n```js\nconsole.log(1)\n```\nГотово.'];await sendText('напиши пример кода');await wait();
  p.once('dialog',d=>d.accept('example.txt'));await p.locator('.assistant .tools button',{hasText:'В файл'}).last().click();
  await p.waitForFunction(()=>[...document.querySelectorAll('.tools button')].some(b=>/Создала example.txt/.test(b.textContent)));
  assert.equal(fs.readFileSync(ws+'/example.txt','utf8'),'console.log(1)\n');
  // 12. permission «off» removes the tool
  await p.click('#settings');await p.click('#prefNav [data-pane=tools]');await p.evaluate(()=>{document.querySelector('#permList select[data-tool="write_file"]').value='off'});await p.click('#apply');await wait();
  script=['ок'];await sendText('создай файл x.txt');await wait();assert.ok(!toolNames().includes('write_file')&&toolNames().includes('read_file'));
  // 13. repeated identical call stops the loop
  await p.click('#settings');await p.click('#prefNav [data-pane=tools]');await p.evaluate(()=>{document.querySelector('#permList select[data-tool="write_file"]').value='allow'});await p.click('#apply');await wait();
  script=[{calls:[['list_files',{path:''}]]},{calls:[['list_files',{path:''}]]},'не должно дойти'];await sendText('что в папке?');await wait();
  assert.match(await last(),/повторяет одно и то же/);
  // 14. long chat: older turns are summarized, not dropped
  await p.click('#new');
  for(let i=0;i<4;i++){script=['Ответ '+i+' '+'я'.repeat(6000)];await sendText('Длинное сообщение номер '+i+' '+'ж'.repeat(3000));await wait();}
  script=['- обсуждали длинные сообщения 0 и 1','Итог.'];await sendText('что было в начале?');await wait();
  const sumReq=posts.at(-2),mainReq=posts.at(-1);
  assert.match(sumReq.messages[0].content,/Сожми переписку/);assert.match(mainReq.messages[0].content,/Краткое содержание более ранней части[\s\S]*длинные сообщения 0 и 1/);
  // 15. Compaction is incremental, local, cancelable and does not advance on failure.
  script=[{error:'summary unavailable'},'Альфа, зелёный'];
  const history=await p.evaluate(async()=>{
    const oldFast=state.prefs.fast;
    state.prefs.fast='bot:gemini-fast';
    try {
      const chat={summary:{upto:2,text:'Проект Альфа'}};
      const dropped=['уже обобщено','старый ответ','выбрали зелёный','новый ответ'].map((content,i)=>({role:i%2?'assistant':'user',content}));
      const controller=new AbortController();
      const summarize=()=>summaryFor(chat,dropped,controller.signal,'gemma4:12b');
      const failed=await summarize(), cursor=chat.summary.upto;
      const success=await summarize(), again=await summarize();
      controller.abort();
      let error='';
      try { await summaryFor(chat,[...dropped,dropped[0]],controller.signal,'gemma4:12b'); }catch(e){error=e.name}
      return {failed,cursor,success,again,error};
    }finally{state.prefs.fast=oldFast}
  });
  assert.match(history.failed,/Проект Альфа[\s\S]*выбрали зелёный/);
  assert.equal(history.cursor,2); assert.equal(history.error,'AbortError');
  assert.equal(history.success,'Альфа, зелёный');assert.equal(history.again,history.success);
  const delta=posts.at(-1);assert.equal(delta.model,'gemma4:12b');
  assert.match(delta.messages[1].content,/Проект Альфа[\s\S]*выбрали зелёный/);
  assert.doesNotMatch(delta.messages[1].content,/уже обобщено/);
  // 16. Two large results get bounded as a batch. Keep native pairs on the newest step.
  await p.click('#new');
  fs.writeFileSync(ws+'/long.txt','НАЧАЛО'+'Ж'.repeat(27000)+'КОНЕЦ');
  script=[{calls:[['read_file',{path:'long.txt'}],['read_file',{path:'long.txt'}]]},
          {calls:[['calculator',{expression:'8*9'}]]},'Итог анализа.'];
  await sendText('Проанализируй текст и сделай расчёт');await wait();
  const first=posts.at(-2).messages,second=posts.at(-1).messages;
  const results=first.filter(m=>m.role==='tool');
  assert.equal(results.length,2);
  for (const m of results) {
    assert.equal(m.tool_name,'read_file');
    assert.equal(m.content.length,20000);
    assert.ok(!m.content.includes('\uFFFD'));
    assert.equal(m.content.slice(0,6),'НАЧАЛО');
    assert.equal(m.content.slice(-5),'КОНЕЦ');
  }
  assert.equal(second.filter(m=>m.role==='tool').length,1);
  assert.equal(second.at(-2).tool_calls[0].function.name,'calculator');
  assert.equal(second.at(-1).tool_name,'calculator');
  assert.ok(second.some(m=>m.role==='user'&&/НАЧАЛО[\s\S]*КОНЕЦ/.test(m.content)&&m.content.length<10500));
  // 17. Stop while a tool is pending. The next tool must not run.
  await p.evaluate(()=>defineTool({name:'hold',title:'Пауза',description:'test',run:()=>new Promise(resolve=>{
    window.finishHold=()=>resolve({result:'ok',note:'Первый шаг',silent:true});
  })}));
  script=[{calls:[['hold',{}],['write_file',{path:'after-stop.txt',content:'no'}]]}];
  await sendText('Выполни несколько действий');await p.waitForFunction(()=>!!window.finishHold);
  await p.click('#send');await p.evaluate(()=>window.finishHold());await wait();
  assert.ok(!fs.existsSync(ws+'/after-stop.txt'));assert.doesNotMatch(await last(),/⏳/);
  assert.match(await p.locator('.assistant .tools').last().textContent(),/Остановлено/);
  // 18. A native model that emits a text call must not generate an orphan tool message.
  script=['TOOL: calculator {"expression":"3*4"}','Двенадцать.'];
  await sendText('Воспользуйся вычислением');await wait();
  assert.equal(posts.at(-1).messages.at(-1).role,'user');
  assert.match(posts.at(-1).messages.at(-1).content,/3\*4 = 12/);
  // 19. A stale preflight lookup must not authorize an overwrite.
  await p.route('**/api/files',route=>route.request().postDataJSON().op==='find'
    ?route.fulfill({json:[]}):route.continue());
  script=[{calls:[['write_file',{path:'notes/old.txt',content:'замена'}]]},'Отмена.'];
  await sendText('Сохрани новый вариант');await p.waitForSelector('#confirmFile[open]');
  await p.click('#cfNo');await wait();assert.equal(fs.readFileSync(ws+'/notes/old.txt','utf8'),'старый текст');
  assert.deepEqual(errs,[]);console.log('PASS tools+files');
 }finally{app?.kill();await b.close();server.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
