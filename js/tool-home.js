'use strict';
// «Дом»: hub, PC/laptop helpers and the 3D printer via the relay (home.go). Token never reaches the model.
let homeOn = false;
async function home(op, args = {}) {
  const res = await fetch('/api/home', {method: 'POST', headers: {'X-Botti': '1', 'Content-Type': 'application/json'}, body: JSON.stringify({op, ...args})});
  const text = await res.text();
  if (!res.ok) { let m = text; try { m = JSON.parse(text).error || text; } catch {} throw new Error(m.trim()); }
  return text ? JSON.parse(text) : {};
}
const homeHint = 'не подключён — пользователь вставляет токен пульта в Настройки → «Дом»';
const DEV = {pc: 'ПК', laptop: 'ноут', hub: 'хаб'};
function ago(s) { return s == null ? '' : s < 90 ? s + ' с назад' : Math.round(s / 60) + ' мин назад'; }
function summarizeDevices(d) {
  const lines = [];
  for (const k of ['pc', 'laptop']) if (d[k]) lines.push(DEV[k] + ': ' + (d[k].online ? 'включён' : 'не на связи' + (d[k].ago != null ? ' (был ' + ago(d[k].ago) + ')' : '')) +
    (d[k].metrics ? ' · метрики ' + ago(d[k].metrics_ago) + ': ' + JSON.stringify(d[k].metrics).slice(0, 900) : ''));
  if (d.hub) lines.push('хаб: ' + (d.hub.online ? 'на связи' : 'не на связи' + (d.hub.ago != null ? ' (был ' + ago(d.hub.ago) + ')' : '')) +
    (d.hub.info ? ' · данные ' + ago(d.hub.info_ago) + ': ' + JSON.stringify(d.hub.info).slice(0, 1500) : ''));
  return lines.join('\n');
}
defineTool({
  name: 'home_status', title: 'Дом: статус', icon: '🏠', available: () => homeOn, unavailableHint: homeHint,
  description: 'Состояние дома: включены ли ПК и ноут (загрузка, температуры, память, диски), хаб (заряд, температура), 3D-принтер (печать, прогресс).',
  async run() {
    const d = await home('devices');
    const s = summarizeDevices(d);
    return {result: s, note: '🏠 ' + ['pc', 'laptop', 'hub'].map(k => DEV[k] + (d[k]?.online ? ' ✓' : ' ✗')).join(', '), silent: true};
  },
});
const POWER = new Set(['shutdown', 'restart', 'sleep', 'hibernate']);
defineTool({
  name: 'home_command', title: 'Дом: команда', icon: '🏠', available: () => homeOn, unavailableHint: homeHint,
  description: 'Команда устройству дома. target pc|laptop: lock, shutdown/restart (minutes 0..240), cancel_shutdown, sleep, hibernate, ' +
    'keep_awake (hours 1..12, display), cancel_keep_awake; только laptop: media (key vol_up|vol_down|mute|play_pause|next|prev). ' +
    'target pc|laptop + action wake — включить по сети (через хаб). target printer: printer_cmd light_on|light_off|pause|resume|cancel. ' +
    'Железяка работает на ПК: выключение/сон ПК выключит и её.',
  params: {
    target: {type: 'string', enum: ['pc', 'laptop', 'printer'], description: 'устройство'},
    action: {type: 'string', enum: ['lock', 'shutdown', 'restart', 'cancel_shutdown', 'sleep', 'hibernate', 'keep_awake', 'cancel_keep_awake', 'media', 'wake', 'printer'], description: 'действие'},
    minutes: {type: 'number', description: 'через сколько минут (shutdown/restart/sleep/hibernate), 0 — сразу'},
    hours: {type: 'number', description: 'keep_awake: часов 1..12'},
    display: {type: 'boolean', description: 'keep_awake: не гасить и экран'},
    key: {type: 'string', enum: ['vol_up', 'vol_down', 'mute', 'play_pause', 'next', 'prev'], description: 'media: клавиша'},
    printer_cmd: {type: 'string', enum: ['light_on', 'light_off', 'pause', 'resume', 'cancel'], description: 'команда принтеру'},
  },
  required: ['target', 'action'],
  critical: a => POWER.has(a.action) || (a.target === 'printer' && a.printer_cmd === 'cancel'), // asked even in «Без спроса»
  async mustAsk(a) {
    if (POWER.has(a.action)) return ({shutdown: 'Выключить', restart: 'Перезагрузить', sleep: 'Усыпить', hibernate: 'Отправить в гибернацию'})[a.action] + ' ' +
      (DEV[a.target] || a.target) + (a.minutes ? ' через ' + a.minutes + ' мин' : ' сейчас') + '?' + (a.target === 'pc' ? ' Железяка работает на этом ПК и тоже закроется.' : '');
    if (a.target === 'printer' && a.printer_cmd === 'cancel') return 'Отменить печать на принтере? Продолжить её будет нельзя.';
    return '';
  },
  async run(a) {
    let target = a.target, action = a.action, args = {};
    if (action === 'wake') { args = {target: a.target}; target = 'hub'; action = 'wol'; }
    else if (target === 'printer' || action === 'printer') { target = 'hub'; action = 'printer'; args = {cmd: a.printer_cmd}; }
    else if (POWER.has(action)) args = {minutes: Math.round(a.minutes || 0), force: false};
    else if (action === 'keep_awake') args = {hours: Math.round(a.hours || 1), display: !!a.display};
    else if (action === 'media') args = {key: a.key};
    const {id} = await home('cmd', {target, action, args});
    let r = {state: 'pending'};
    for (let i = 0; i < 25 && r.state === 'pending'; i++) { await new Promise(ok => setTimeout(ok, 1000)); r = await home('result', {id}).catch(() => r); }
    const what = (DEV[a.target] || 'принтер') + ': ' + a.action + (a.printer_cmd ? ' ' + a.printer_cmd : '') + (a.key ? ' ' + a.key : '');
    if (r.state === 'pending') return {result: 'Команда отправлена, но устройство пока не ответило (выключено или нет связи). ' + what, note: '🏠 Отправила: ' + what + ' — ответа нет'};
    const ok = r.ok !== false;
    return {result: (ok ? 'Выполнено: ' : 'Не выполнено: ') + what + (r.msg ? ' (' + r.msg + ')' : '') + (r.data ? ' ' + JSON.stringify(r.data).slice(0, 600) : ''),
      note: (ok ? '🏠 ' : '⚠️ ') + what + (ok ? '' : ' — ' + (r.msg === 'render' ? 'идёт рендер, не выключаю' : r.msg || 'отказ'))};
  },
});
async function drawHome() {
  try { const c = await home('config'); homeOn = c.connected;
    $('homeState').textContent = c.connected ? 'Подключено' + (c.auto ? ' автоматически — ключ помощника «Дома» на этом компьютере' : '') + (c.via ? ' (' + (c.via.includes('workers.dev') ? 'через Cloudflare' : 'напрямую') + ')' : '') + '.' :
      'Не подключено: на этом компьютере нет помощника «Дома». Вставь токен пульта вручную.';
    if (c.connected && !c.relay) $('homeState').textContent += ' Адрес посредника не найден — вставь его ниже.'; }
  catch (e) { $('homeState').textContent = e.message; }
  $('homeOff').hidden = !homeOn; $('homeError').textContent = '';
}
function bindHome() {
  $('homeSave').onclick = async () => {
    $('homeError').textContent = 'Проверяю…';
    try { const d = await home('set', {token: $('homeToken').value.trim(), relay: $('homeRelay').value.trim()}); $('homeToken').value = ''; $('homeRelay').value = ''; logAction('home_status', 'Дом подключён'); await save(); await drawHome();
      $('homeError').textContent = summarizeDevices(d) || 'Подключено.'; }
    catch (e) { $('homeError').textContent = e.message; homeOn = false; }
  };
  $('homeOff').onclick = async () => { await home('set', {token: ''}); await drawHome(); };
}
home('config').then(c => { homeOn = c.connected; }).catch(() => {});
bindHome();
