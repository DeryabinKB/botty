// 0.14.0 subscriptions through signed-in CLIs: fake codex / agy / claude in BOTTI_TEST_CLI_DIR.
// Models appear, chats go through stdin (codex, claude) or -p (agy), sign-in state is shown.
const {chromium}=require('playwright'),assert=require('node:assert/strict'),http=require('node:http'),fs=require('node:fs'),cp=require('node:child_process');
const dir=fs.mkdtempSync(__dirname+'/tcl-bin-'),log=dir+'/calls.log';
const script=(name,body)=>{fs.writeFileSync(dir+'/'+name,'#!/bin/bash\necho "'+name+' $*" >> '+log+'\n'+body);fs.chmodSync(dir+'/'+name,0o755)};
script('codex',`if [ "$1" = login ]; then echo "Logged in using ChatGPT"; exit 0; fi
out=""; prev=""; for a in "$@"; do [ "$prev" = "-o" ] && out="$a"; prev="$a"; done
in=$(cat); echo "$in" > ${dir}/codex.stdin; echo "GPT по подписке: готово" > "$out"`);
script('claude',`if [ "$2" = /usage ]; then printf 'Warning: x\\n\\nCurrent session: 24%% used · resets Dec 19, 1:40pm (UTC)\\nCurrent week (all models): 89%% used · resets Dec 20, 9am (UTC)\\n'; exit 0; fi
if [ "$1" = auth ]; then echo '{"loggedIn": false}'; exit 1; fi
in=$(cat); echo "$in" > ${dir}/claude.stdin; echo "Claude по подписке"`);
script('agy',`if [ "$1" = models ]; then printf 'gemini-x-low\\tX Low\\ngemini-x-high\\tX High\\n'; exit 0; fi
if [ "$1" = usage ]; then printf 'Gemini Models\\tWeekly Limit Remaining\\t85%%\\tx\\nGemini Models\\tFive Hour Limit Remaining\\t98%%\\tx\\n'; exit 0; fi
echo "Gemini: длина $(echo -n "\${@: -1}" | wc -c)"`);
const ollama=http.createServer(async(req,res)=>{for await(const c of req);const send=x=>res.end(JSON.stringify(x));
  if(req.url==='/api/tags')return send({models:[{name:'qwen3.5:9b'}]});
  if(req.url==='/api/show')return send({capabilities:['completion','tools']});
  if(req.url==='/api/ps')return send({models:[]});
  if(req.url==='/api/chat')return send({done:true,message:{content:'локальная'}});res.writeHead(404);res.end();});
(async()=>{const cache=fs.mkdtempSync(__dirname+'/tcl-');fs.mkdirSync(cache+'/.codex');
 fs.mkdirSync(cache+'/.codex/sessions/2026/12/19',{recursive:true});
 fs.writeFileSync(cache+'/.codex/sessions/2026/12/19/r.jsonl','{"type":"x"}\n'+JSON.stringify({payload:{info:{rate_limits:{primary:{used_percent:12.0,window_minutes:300,resets_at:1797688306},secondary:{used_percent:39.0,window_minutes:10080,resets_at:1798203142}}}}})+'\n');
 fs.writeFileSync(cache+'/.codex/models_cache.json',JSON.stringify({models:[{slug:'gpt-test',visibility:'list',supported_reasoning_levels:[{effort:'low'},{effort:'high'},{effort:'ultra'}]},{slug:'hidden',visibility:'hide'}]}));const b=await chromium.launch();let app;
 try{await new Promise(ok=>ollama.listen(11434,'127.0.0.1',ok));
  app=cp.spawn(__dirname+'/app',{env:{...process.env,XDG_CACHE_HOME:cache,BOTTI_TEST_CLI_DIR:dir,HOME:cache},stdio:'ignore'});await new Promise(r=>setTimeout(r,800));
  const p=await b.newPage();await p.addInitScript(()=>{try{localStorage.zhView??='advanced'}catch{}});const errs=[];p.on('pageerror',e=>errs.push(e.message));p.setDefaultTimeout(30000);
  const wait=()=>p.waitForFunction(()=>state&&!connecting&&!saving&&!reading&&!busy);
  await p.goto('http://127.0.0.1:17541');await wait();
  const opts=await p.evaluate(()=>Object.fromEntries([...document.querySelectorAll('#model option')].map(o=>[o.value,o.textContent])));
  assert.equal(opts['cli:gpt'],'🔐 GPT · вход ChatGPT');assert.equal(opts['cli:gemini-fast'],'🔐 Gemini быстрый · вход Google');assert.equal(opts['cli:claude'],'🔐 Claude · вход Claude');
  await p.selectOption('#model','cli:gpt');
  await p.waitForFunction(()=>/⏳ осталось: 5 ч 88% · неделя 61%/.test(document.getElementById('limits').textContent));
  await p.fill('#input','Привет, GPT');await p.click('#send');await wait();
  assert.match(await p.locator('.assistant .content').last().textContent(),/GPT по подписке: готово/);
  const stdin=fs.readFileSync(dir+'/codex.stdin','utf8');assert.match(stdin,/### Пользователь\nПривет, GPT/);assert.match(stdin,/=== Задача ===/);
  assert.match(fs.readFileSync(log,'utf8'),/codex exec --skip-git-repo-check -s read-only .* -o .*last\.txt -/);
  await p.selectOption('#model','cli:claude');
  await p.fill('#input','Привет, Claude');await p.click('#send');await wait();
  assert.match(await p.locator('.assistant .content').last().textContent(),/Claude по подписке/);
  assert.match(fs.readFileSync(log,'utf8'),/claude -p --tools  --no-session-persistence --output-format text/);
  await p.selectOption('#model','cli:gemini-fast');
  await p.fill('#input','Привет, Gemini');await p.click('#send');await wait();
  assert.match(await p.locator('.assistant .content').last().textContent(),/Gemini: длина \d+/);
  assert.match(fs.readFileSync(log,'utf8'),/agy --model gemini-4-hydrogen-low --mode plan --settings/);
  // «Настроить ПК»: sign-in state per CLI
  await p.click('#setupOpen');
  await p.waitForFunction(()=>/GPT \(Codex CLI\) · ✓ вход выполнен/.test(document.getElementById('cliRows').textContent));
  const rows=await p.locator('#cliRows').textContent();
  assert.match(rows,/Claude \(Claude Code\) · установлен, вход не выполнен/);assert.match(rows,/Войти · Claude/);
  assert.match(rows,/Gemini \(Antigravity CLI\) · ✓ вход выполнен.*Five Hour: осталось 98%/);
  await p.click('#setupClose');
  // «Облачные модели»: model and level per subscription
  await p.click('#settings');await p.click('#prefNav [data-pane=models]');
  await p.waitForFunction(()=>[...document.querySelectorAll('#cloud_gpt option')].some(o=>o.value==='gpt-test'));
  assert.ok(!(await p.evaluate(()=>[...document.querySelectorAll('#cloud_gpt option')].some(o=>o.value==='hidden'))));
  await p.selectOption('#cloud_gpt','gpt-test');await wait();
  assert.deepEqual(await p.evaluate(()=>[...document.querySelectorAll('#cloud_gpt_effort option')].map(o=>o.value)),['','low','high'],'only the levels this model supports');
  await p.selectOption('#cloud_gpt_effort','low');await wait();
  await p.selectOption('#cloud_claude','opus');await wait();await p.selectOption('#cloud_claude_effort','high');await wait();
  await p.selectOption('#cloud_geminiFast','gemini-x-low');await wait();
  assert.deepEqual(JSON.parse(fs.readFileSync(cache+'/Botti/history.json','utf8')).prefs.cloud,{gpt:{model:'gpt-test',effort:'low'},claude:{model:'opus',effort:'high'},geminiFast:{model:'gemini-x-low',effort:''}});
  await p.keyboard.press('Escape');
  for(const [m,q] of [['cli:gpt','ещё GPT'],['cli:claude','ещё Claude'],['cli:gemini-fast','ещё Gemini']]){await p.selectOption('#model',m);await p.fill('#input',q);await p.click('#send');await wait();}
  const calls=fs.readFileSync(log,'utf8');
  assert.match(calls,/codex exec .* -m gpt-test -c model_reasoning_effort="low" -/);
  assert.match(calls,/claude -p .* --model opus --effort high/);
  assert.match(calls,/agy --model gemini-x-low --mode plan/);
  // a level alone (no model list yet on a fresh Codex): kept and sent without -m
  await p.selectOption('#model','cli:gpt');await p.waitForSelector('#quickEffort:not([hidden])');
  await p.selectOption('#quickPick','');await wait();await p.selectOption('#quickEffort','high');await wait();
  assert.deepEqual(JSON.parse(fs.readFileSync(cache+'/Botti/history.json','utf8')).prefs.cloud.gpt,{model:'',effort:'high'});
  assert.equal(await p.locator('#quickEffort').inputValue(),'high','the level does not jump back to default');
  await p.fill('#input','уровень без модели');await p.click('#send');await wait();
  assert.match(fs.readFileSync(log,'utf8').trim().split('\n').filter(l=>l.startsWith('codex exec')).at(-1),/-c model_reasoning_effort="high" -$/);
  await p.selectOption('#model','cli:gemini');await p.waitForFunction(()=>/⏳ осталось: неделя 85% · 5 ч 98%/.test(document.getElementById('limits').textContent));
  await p.selectOption('#model','cli:claude');await p.waitForFunction(()=>/⏳ осталось: 5 ч 76% · неделя 11%/.test(document.getElementById('limits').textContent));
  assert.match(fs.readFileSync(log,'utf8'),/claude -p \/usage --output-format text --strict-mcp-config --setting-sources project/);
  // quick switch at the top: shows the saved choice for the model in use and changes it
  assert.equal(await p.locator('#quickPick').inputValue(),'opus');assert.equal(await p.locator('#quickEffort').inputValue(),'high');
  await p.selectOption('#quickEffort','low');await wait();
  assert.deepEqual(JSON.parse(fs.readFileSync(cache+'/Botti/history.json','utf8')).prefs.cloud.claude,{model:'opus',effort:'low'});
  await p.evaluate(()=>{model.value='qwen3.5:9b'}); // changed without a «change» event (as «Авто» and refresh do)
  await p.waitForFunction(()=>document.getElementById('limits').hidden&&document.getElementById('quickPick').hidden&&document.getElementById('quickEffort').hidden);
  // debug log: runs and statuses are there, prompts are not
  const logs=fs.readdirSync(cache+'/Botti/logs').map(f=>fs.readFileSync(cache+'/Botti/logs/'+f,'utf8')).join('');
  assert.match(logs,/start Железяка/);assert.match(logs,/cli gpt: codex exec --skip-git-repo-check/);assert.match(logs,/cli status claude/);
  assert.ok(!logs.includes('Привет, GPT'),'no prompts in the log');
  assert.deepEqual(errs,[]);console.log('PASS clis');
 }finally{app?.kill();await b.close();ollama.close()}})().catch(e=>{console.error('FAIL',e);process.exit(1)});
