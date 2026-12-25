'use strict';
// 0.22.3 (Claude): one icon set instead of mixed emoji and symbols (☷ ▤ ⚙ ↓ ⏰ 📷 🎤 …), which also looked different on
// every PC because they came from the system fonts. Lucide icons (ISC licence) live in the sprite at the top of <body>;
// this swaps the old glyphs for them. Labels, ids, titles and aria-labels stay as they were.
(()=>{
 const swapFirst=(id,name)=>{ // a button whose first child or first text is the old glyph
  const b=$(id);if(!b)return;
  const first=b.querySelector(':scope>span[aria-hidden],:scope>span.ico,:scope>span:first-child');
  if(first&&first.textContent.trim().length<=2){first.replaceWith(icon(name));return}
  const t=[...b.childNodes].find(n=>n.nodeType===3&&n.textContent.trim());
  if(t){t.textContent=t.textContent.replace(/^\s*\S+\s*/,' ');b.prepend(icon(name))}
 };
 const swapOnly=(id,name)=>{const b=$(id);if(b)b.replaceChildren(icon(name))}; // icon-only buttons
 for(const [id,n] of [['new','plus'],['teamOpen','list-checks'],['showRecipes','scroll-text'],['apps','layout-grid'],['reminders','alarm-clock'],
   ['log','history'],['memory','notebook-pen'],['setupOpen','monitor-cog'],['helpOpen','circle-help'],['settings','settings']])swapFirst(id,n);
 for(const [id,n] of [['menu','menu'],['refresh','refresh-cw'],['shot','camera'],['mic','mic'],['web','globe'],['test','flask-conical'],['bgRun','layers']])swapOnly(id,n);
 const pane={general:'sliders-horizontal',models:'cpu',tools:'wrench',voice:'mic',files:'folder',home:'house',daily:'sun',updates:'refresh-cw'};
 for(const b of document.querySelectorAll('#prefNav button[data-pane]'))b.querySelector('.ico')?.replaceWith(icon(pane[b.dataset.pane]||'settings'));
})();
