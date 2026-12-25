'use strict';
// In-memory model choice is device-specific. A sync never changes the recipient.
const branchModels=new WeakMap();
function selectBranchModel(previous,next) {
  if(previous && branchModels.has(previous) && model.value)branchModels.set(previous,model.value);
  const preferred=next && branchModels.get(next);
  if(preferred && [...model.options].some(o=>o.value===preferred))model.value=preferred;
}
function offerBranch(turn) {
  if(busy||reading||saving||connecting||!current)return;
  const source=current, end=source.turns.indexOf(turn);
  if(end<0)return;
  const modal=$('branchDialog'), create=$('branchCreate'), name=$('branchName'), target=$('branchModel');
  const prefix=source.turns.slice(0,end+1);
  const stem=source.title.replace(/^↳ (?:\d+ · )?/, '');
  const num=prefix.filter(t=>t.role==='assistant').length;
  name.value=('↳ '+num+' · '+stem).slice(0,80);
  target.replaceChildren(...[...model.options].map(o=>new Option(o.text,o.value)));
  target.value=model.value;
  $('branchDescription').textContent='Скопирую переписку до выбранного ответа включительно. Оригинал останется на месте. Никаких команд повторно не выполню.';
  $('branchFiles').hidden=!prefix.some(t=>t.files?.length);
  $('branchError').textContent='';
  create.disabled=false;
  $('branchCancel').onclick=()=>{if(!create.disabled)modal.close();};
  create.onclick=async()=>{
    if(busy||reading||saving||connecting||!modal.open||create.disabled)return;
    if(!name.value.trim()){$('branchError').textContent='Введи название новой ветки.';return;}
    if(source!==current || !state.chats.includes(source) || source.turns[end]!==turn){
      $('branchError').textContent='Чат изменился. Открой ветку ещё раз.';return;
    }
    const chosen=target.value;
    const branch={title:name.value.trim(),turns:structuredClone(prefix)};
    if(source.engine==='goose')branch.engine='goose';
    create.disabled=true;
    state.chats.unshift(branch);
    if(!await save()){
      const idx=state.chats.indexOf(branch);
      if(idx>=0)state.chats.splice(idx,1);
      create.disabled=false;
      $('branchError').textContent=$('storageError').textContent;
      return;
    }
    branchModels.set(source,model.value);
    branchModels.set(branch,chosen);
    modal.close();
    $('search').value='';
    select(branch);
  };
  modal.oncancel=e=>{if(create.disabled)e.preventDefault()};
  modal.showModal();
}
