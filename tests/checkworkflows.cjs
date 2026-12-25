const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const posts=[],bots=[],calls=[];
let alias='',native=false;
const server=http.createServer(async(req,res)=>{
  req.setEncoding('utf8');let raw='';for await(const chunk of req)raw+=chunk;
  const data=raw?JSON.parse(raw):{};
  const send=(x,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(x));};
  if(req.url==='/api/tags')return send({models:[{name:'remote:large',remote_model:'remote'},{name:'tiny'}]});
  if(req.url==='/api/show')return send({capabilities:['tools','completion'],model_info:{'general.architecture':'abc','abc.context_length':16384,'vision.context_length':512}});
  if(req.url==='/api/chat'){
    posts.push(data);
    if(native && !data.messages.some(m=>m.role==='tool'))return send({done:true,message:{content:'',tool_calls:[{function:{name:alias,arguments:{x:12}}}]}});
    return send({done:true,message:{content:'ОК'}});
  }
  if(req.url==='/llm/bot/models')return send({models:['gpt','gemini-fast']});
  if(req.url==='/llm/bot/chat'){
    bots.push(data);
    const next=data.messages.some(m=>m.content.startsWith('Результаты инструментов'));
    return send({content:next?'Итого 42':'TOOL: '+alias+' {"x":21}',model:data.model});
  }
  if(req.url==='/mcp'){
    assert.equal(req.headers['x-token'],undefined);
    const result=result=>send({jsonrpc:'2.0',id:data.id,result});
    if(data.method==='initialize')return result({protocolVersion:data.params.protocolVersion,serverInfo:{name:'demo',version:'1'},capabilities:{tools:{}}});
    if(data.method==='notifications/initialized'){res.writeHead(202);return res.end();}
    if(data.method==='tools/list')return result({tools:[{name:'times2',description:'demo <b>double</b>',inputSchema:{type:'object',properties:{x:{type:'number'}},required:['x']}}]});
    if(data.method==='tools/call'){
      calls.push(data.params);
      return result({content:[{type:'text',text:'result='+data.params.arguments.x*2}]});
    }
  }
  send({},404);
});
(async()=>{
 const cache=fs.mkdtempSync(__dirname+'/tw-');fs.mkdirSync(cache+'/Botti');
 fs.writeFileSync(cache+'/Botti/home.json',JSON.stringify({token:'test-only-1234567890123456789',url:'http://127.0.0.1:11434'}));
 const b=await chromium.launch();let app;
 try{
  await new Promise(ok=>server.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errors=[];p.on('pageerror',e=>errors.push(e.message));p.setDefaultTimeout(15000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  await p.goto('http://127.0.0.1:17541');await wait();
  await p.fill('#input','черновик');await p.click('#showRecipes');await p.selectOption('#recipeChoice','-1');
  await p.fill('#recipeName','Сравнение');await p.fill('#recipeBody','Проверь {{город}} и {{город}}');
  assert.equal(await p.locator('#recipeFields textarea').count(),1);
  assert.ok(await p.isDisabled('#recipeRun'));await p.fill('#recipeFields textarea','Казань');
  await p.click('#recipeSave');await wait();await p.click('#recipeRun');await wait();
  assert.equal(posts.at(-1).messages.at(-1).content,'Проверь Казань и Казань\n\nчерновик');
  assert.equal(await p.evaluate(()=>windowFor('tiny').tokens),16384);
  await p.click('#settings');await p.click('#prefNav [data-pane=models]');await p.selectOption('#contextModel','tiny');await p.fill('#contextSize','6144');
  await p.selectOption('#contextModel','bot:gpt');await p.fill('#contextSize','48000');
  await p.click('#prefNav [data-pane=tools]');
  const connect=async u=>{await p.fill('#mcpUrl',u);await p.click('#mcpConnect');await p.waitForFunction(()=>!extensionBusy);};
  await connect('http://example.invalid/mcp');assert.match(await p.textContent('#mcpError'),/HTTPS/);
  await connect('http://127.0.0.1:11434/mcp');
  assert.equal(await p.textContent('#mcpError'),'');assert.equal(await p.locator('#mcpList b').count(),0);
  alias=await p.getAttribute('#mcpList select','data-tool');assert.match(alias,/^mcp_times2_/);
  assert.equal(await p.inputValue('#mcpList select'),'off');
  assert.ok(!await p.evaluate(()=>activeTools().some(t=>t.external)));
  await p.selectOption('#mcpList select','ask');await p.click('#apply');await wait();
  await p.reload();await wait();await p.evaluate(()=>mcpReady);
  assert.deepEqual(await p.evaluate(()=>[state.recipes.length,windowFor('tiny').tokens,windowFor('bot:gpt').tokens]),[1,6144,48000]);
  await p.selectOption('#model','bot:gpt');await wait();
  await p.click('#showRecipes');await p.selectOption('#recipeChoice','4');await p.fill('#recipeFields textarea','Москва');await p.click('#recipeRun');
  await p.waitForSelector('#confirmFile[open]');
  assert.match(await p.textContent('#cfText'),/127\.0\.0\.1.*GPT/);assert.match(await p.textContent('#cfPreview'),/21/);
  assert.equal(calls.length,0);await p.click('#cfYes');await wait();
  assert.equal(calls.length,1);assert.equal(calls[0].name,'times2');assert.equal(calls[0].arguments.x,21);
  assert.ok(bots[0].messages[0].content.includes(alias));assert.match(bots.at(-1).messages.at(-1).content,/result=42/);
  await p.selectOption('#model','tiny');await wait();native=true;
  await p.fill('#input','Ещё раз');await p.click('#send');await p.waitForSelector('#confirmFile[open]');await p.click('#cfNo');await wait();
  assert.equal(calls.length,1);assert.equal(posts.at(-1).options.num_ctx,6144);
  assert.match(posts.at(-1).messages.at(-1).content,/запретил/);
  assert.ok(posts.at(-1).tools.some(t=>t.function.name===alias));
  assert.equal(await p.evaluate(()=>localFallback('bot:gpt')),'tiny');
  native=false;await p.selectOption('#model','ollama-cloud:remote:large');await wait();
  await p.fill('#input','Проверка облака Ollama');await p.click('#send');await wait();
  assert.equal(posts.at(-1).model,'remote:large');assert.equal(posts.at(-1).options,undefined);
  const size=await p.evaluate(()=>{
    const question={role:'user',content:'Сохрани вопрос'};
    withFiles(question,[{name:'файл',text:'Ж'.repeat(80000)}]);
    const original=question.content;
    const r=fitRequest('bot:gpt',[{role:'system',content:'данные'},question],null);
    const content=r.body.messages.at(-1).content;
    return [new TextEncoder().encode(content).length,content.endsWith('Сохрани вопрос'),content.includes('сокращено'),original===question.content];
  });
  assert.ok(size[0]<119500);assert.deepEqual(size.slice(1),[true,true,true]);
  await p.click('#settings');await p.click('#prefNav [data-pane=tools]');await p.locator('#mcpList button').last().click();
  await p.waitForFunction(()=>!extensionBusy&&!activeTools().some(t=>t.external));
  assert.deepEqual(errors,[]);console.log('PASS recipes, MCP approval, subscription, local context, UTF-8 limits');
 }finally{app?.kill();await b.close();server.close()}
})().catch(e=>{console.error('FAIL',e);process.exit(1)});
