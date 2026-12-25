'use strict';
// Templates only create a user turn. They never change the model or permissions.
(() => {
  const builtins = [
    {name:'Сводка на день',body:'Узнай погоду через weather и мои напоминания через list_reminders. Составь короткий план на сегодня по времени. Скажи, какие данные недоступны.'},
    {name:'Разбор документа',body:'Проанализируй вложение. Выдели главное, сроки, суммы и спорные места. Укажи, где в тексте это сказано. Если документа нет, попроси его прикрепить.'},
    {name:'Проверка кода',body:'Проверь код из вложения или сообщения. Найди ошибки, объясни, как они проявляются, предложи минимальные исправления и тесты. Не изменяй файлы.\n{{текст}}'},
    {name:'Сравнить варианты',body:'Сравни {{варианты}} по одним и тем же критериям. Для меня важно {{критерии}}. Отдели факты от предположений и объясни свой выбор.'}
  ];
  const choice=$('recipeChoice'), title=$('recipeName'), body=$('recipeBody'), fields=$('recipeFields');
  const error=$('recipeError'), modal=$('recipes');
  const pattern=/\{\{\s*([\p{L}\d_ -]{1,48}?)\s*\}\}/gu;
  const values=()=>new Map([...fields.querySelectorAll('textarea')].map(f=>[f.name,f.value]));
  const customIndex=()=>Number(choice.value)-builtins.length;
  const list=()=>[...builtins,...(state.recipes||[])];
  // Expand before substituting parameters so field values cannot introduce includes.
  function expanded(graph=null){
    const items=list().slice();
    const edited={name:title.value.trim(),body:body.value};
    if(customIndex()>=0)items[+choice.value]=edited;
    else if(+choice.value<0&&edited.name)items.push(edited);
    let count=0,total=0;
    function visit(raw,path,deps=[]){
      if(++count>40||path.length>8)throw Error('Слишком много вложений. Максимум 8 уровней и 40 шаблонов.');
      total+=raw.length;
      if(total>80000)throw Error('Слишком большой сценарий.');
      return raw.replace(/\{\{>\s*([^{}\n]+?)\s*\}\}/gu,(_,key)=>{
        const matches=items.filter(r=>r.name===key);
        if(matches.length!==1)throw Error((matches.length?'Повторяется название':'Не найден сценарий')+' «'+key+'».');
        if(path.includes(key))throw Error('Цикл вложений — '+[...path,key].join(' → '));
        if(!graph)return visit(matches[0].body,[...path,key]);
        const children=[];
        const template=visit(matches[0].body,[...path,key],children);
        const task=template.replace(pattern,(_,k)=>graph.data.get(k)?.trim()||'').trim();
        if(!task||task.length>16000||graph.parts.length>=8)throw Error('До восьми вложенных этапов по 16 000 знаков.');
        const id=graph.parts.push({title:key,task,deps:children})-1;
        deps.push(id);
        return '[Результат этапа '+(id+1)+' «'+key+'»]';
      });
    }
    const value=visit(body.value,[],graph?.roots);
    if(value.includes('{{>'))throw Error('Проверь ссылку на вложенный сценарий.');
    return value;
  }
  function invalid(e){
    $('recipeStages').hidden=true;
    $('recipePreview').textContent='';
    $('recipeInsert').disabled=$('recipeRun').disabled=$('recipeQueue').disabled=true;
    error.textContent=e.message; return '';
  }
  function render() {
    const data=values();
    let raw;try{raw=expanded()}catch(e){return invalid(e)}
    let size=raw.length;
    const resultParts=raw.replace(pattern,(token,k)=>{
      const v=data.get(k)?.trim()||'';
      size+=v.length-token.length;
      return size>80000?'':v;
    });
    let result=resultParts.trim();
    if(size>80000)return invalid(Error('Слишком большой запрос.'));
    if (!data.has('текст') && input.value.trim()) result+='\n\n'+input.value.trim();
    $('recipePreview').textContent=result;
    const missing=[...data].some(([k,v])=>!v.trim() && !(k==='текст' && batch().length));
    error.textContent=result.length>input.maxLength?'Сократи запрос. Максимум 40 000 символов.':'';
    $('recipeRun').disabled=$('recipeInsert').disabled=missing || !body.value.trim() || !result || !!error.textContent;
    $('recipeQueue').disabled=$('recipeRun').disabled||!!batch().length;
    $('recipeStages').hidden=!body.value.includes('{{>');
    $('recipeStages').disabled=$('recipeQueue').disabled;
    return result;
  }
  function parameters() {
    const old=values();
    fields.replaceChildren();
    let raw;try{raw=expanded()}catch(e){return invalid(e)}
    const keys=new Set([...raw.matchAll(pattern)].map(m=>m[1]));
    if(keys.size>60)return invalid(Error('Больше 60 полей. Раздели сценарий.'));
    for(const k of keys){
      const f=element('textarea','');
      f.rows=2; f.name=k; f.maxLength=input.maxLength;
      f.value=old.get(k)??(k==='текст'?input.value:'');
      const label=element('label',k);
      label.append(f); fields.append(label);
    }
    render();
  }
  function selectRecipe() {
    const item=list()[+choice.value];
    title.value=item?.name||''; body.value=item?.body||'';
    $('recipeDelete').hidden=customIndex()<0;
    $('recipeSave').textContent=item && customIndex()<0?'Сохранить копию':'Сохранить';
    const nested=$('nestedChoice');
    nested.replaceChildren(...list().filter((r,i)=>i!==+choice.value&&!/[{}]/.test(r.name)).map(r=>new Option(r.name,r.name)));
    $('addNested').disabled=!nested.options.length;
    fields.replaceChildren(); parameters();
  }
  function reload(n) {
    choice.replaceChildren(...list().map((r,i)=>new Option(r.name,String(i))),new Option('＋ Новый сценарий','-1'));
    choice.value=String(n); selectRecipe();
  }
  async function persist(remove) {
    if(saving) return;
    const old=state.recipes||[], items=old.slice(), i=customIndex();
    if(remove){
      if(i<0 || !await confirmAction('Удалить сценарий?',items[i].name)) return;
      items.splice(i,1);
    }else{
      const item={name:title.value.trim(),body:body.value.trim()};
      if(!item.name||!item.body){error.textContent='Укажи название и текст шаблона.';return;}
      if(/[{}]/.test(item.name)||list().some((r,j)=>r.name===item.name&&j!==i+builtins.length)){
        error.textContent='Выбери уникальное название без фигурных скобок.';return;
      }
      try{expanded()}catch(e){invalid(e);return}
      if(i<0) items.push(item); else items[i]=item;
    }
    state.recipes=items;
    if(!await save()){state.recipes=old;error.textContent=$('storageError').textContent;return;}
    if(remove) reload(0);
    else {
      const data=values();
      reload(builtins.length+(i<0?items.length-1:i));
      for(const f of fields.querySelectorAll('textarea')) f.value=data.get(f.name)??f.value;
      render(); error.textContent='Шаблон сохранён на этом ПК.';
    }
  }
  $('showRecipes').onclick=()=>{
    $('sidebar').classList.remove('open');
    $('recipeTarget').textContent='Модель — '+(model.selectedOptions[0]?.text||'не выбрана')+' · '+$('actionMode').selectedOptions[0].text+' · Вложений — '+batch().length;
    $('automsg').textContent='';drawAutomation();
    reload(0); modal.showModal();
  };
  $('scheduleRecipe').onclick=()=>{const text=render();if(!$('recipeRun').disabled)scheduleRecipe(title.value.trim(),text);else $('automsg').textContent='Заполни поля сценария.';};
  $('addNested').onclick=()=>{
    const ref='{{>'+$('nestedChoice').value+'}}';
    if(body.value.length+ref.length>body.maxLength)return invalid(Error('Шаблон слишком длинный.'));
    body.setRangeText(ref,body.selectionStart,body.selectionEnd,'end'); parameters();body.focus();
  };
  $('recipeStages').onclick=()=>{
    render();
    if($('recipeStages').disabled||$('recipeStages').hidden)return;
    try{
      const data=values(),graph={parts:[],roots:[],data};
      let prompt=expanded(graph).replace(pattern,(_,k)=>data.get(k)?.trim()||'').trim();
      if(!data.has('текст')&&input.value.trim())prompt+='\n\n'+input.value.trim();
      if(prompt.length>16000)throw Error('Сократи запрос до 16 000 знаков.');
      modal.close();openTasks(prompt,{parts:graph.parts,roots:graph.roots});
    }catch(e){error.textContent=e.message}
  };
  $('recipeQueue').onclick=()=>{
    const text=render();
    if(!$('recipeQueue').disabled){modal.close();openTasks(text)}
  };
  title.oninput=parameters;
  choice.onchange=selectRecipe; body.oninput=parameters; fields.oninput=render;
  $('recipeSave').onclick=()=>persist(false); $('recipeDelete').onclick=()=>persist(true);
  for (const id of ['recipeRun','recipeInsert']) $(id).onclick=()=>{
    if(busy||saving||reading||controller) return;
    const result=render();
    if($(id).disabled)return;
    input.value=result; modal.close(); resize(); input.focus();
    if(id==='recipeRun') send();
  };
})();
