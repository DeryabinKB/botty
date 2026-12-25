'use strict';
let extensionCatalog={};
async function mcpRequest(op, data={}, signal) {
  return (await request('mcp',{method:'POST',signal,body:JSON.stringify({op,...data})})).json();
}
function drawExtensions(draft={}) {
  const list=$('mcpList');
  list.replaceChildren();
  for(const server of Object.values(extensionCatalog)) {
    const header=element('div','','row');
    header.append(element('span',server.url));
    for(const [op,title] of [['connect','Обновить'],['remove','Отключить']]){
      const button=element('button',title);
      button.onclick=()=>loadExtensions(op,server.url);
      header.append(button);
    }
    list.append(header);
    for(const tool of server.tools) {
      const row=element('div','','row'), sel=element('select','','small perm');
      sel.dataset.tool=tool.alias; sel.setAttribute('aria-label',tool.name);
      sel.append(new Option('Выключено','off'),new Option('Спрашивать','ask'));
      sel.value=(draft[tool.alias]??permOf(tool.alias))==='ask'?'ask':'off';
      row.append(element('span',tool.name),sel); list.append(row,element('p',tool.description));
    }
  }
}
function validateExtensionSize() {
  const selected=[...document.querySelectorAll('#mcpList select')].filter(s=>s.value==='ask');
  const schemas=selected.map(s=>toolSchema(TOOLS.get(s.dataset.tool)));
  if(new TextEncoder().encode(JSON.stringify(schemas)).length<=36000 && selected.length<=32)return true;
  $('prefError').textContent='Включено слишком много инструментов MCP. Отключи часть в настройках расширений.';
  return false;
}
let extensionBusy=false;
async function loadExtensions(op,url){
  if(extensionBusy)return;
  extensionBusy=true; $('mcpConnect').disabled=true;
  const status=$('mcpError');
  status.textContent=op==='list'?'':'Подключаюсь…';
  try {
    const catalog=await mcpRequest(op,{url});
    const draft=Object.fromEntries([...document.querySelectorAll('#mcpList select')].map(s=>[s.dataset.tool,s.value]));
    for(const t of TOOLS.values()) if(t.external) TOOLS.delete(t.name);
    extensionCatalog=catalog;
    for(const server of Object.values(catalog)) for(const tool of server.tools) {
      const schema=tool.schema;
      defineTool({
        external:true, name:tool.alias, title:'MCP · '+tool.name, icon:'🔌',
        description:tool.description, schema, params:schema.properties||{},
        required:Array.isArray(schema.required)?schema.required:[], defaultPerm:'off',
        mustAsk:()=> 'Передать эти параметры на '+server.url+'? Результат получит '+modelLabel(currentModel||model.value)+'.',
        async run(args,{signal}){
          const {text}=await mcpRequest('call',{alias:tool.alias,args},signal);
          return {result:text,note:'🔌 MCP · '+tool.name};
        }
      });
    }
    if(state) drawExtensions(draft);
    status.textContent='';
    if(op==='connect') $('mcpUrl').value='';
  } catch(e){status.textContent=e.message;}
  finally {extensionBusy=false; $('mcpConnect').disabled=false;}
}
$('mcpConnect').onclick=()=>loadExtensions('connect',$('mcpUrl').value.trim());
const mcpReady=loadExtensions('list');
