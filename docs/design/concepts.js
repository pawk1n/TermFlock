// Static illustrations only: no connections, account data or external resources.
const glyphs = {
  plus:'M12 5v14M5 12h14', minus:'M5 12h14', down:'M6 9l6 6 6-6',
  right:'M9 6l6 6-6 6', left:'M15 6l-6 6 6 6', up:'M5 14l7-7 7 7',
  close:'M6 6l12 12M6 18L18 6', maximize:'M5 5h14v14H5z',
  magnifier:'M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0M15 15l6 6',
  console:'M5 5l7 7-7 7M13 19h7',
  shell:'M3 4h18v16H3zM7 9l3 3-3 3M13 15h4',
  folder:'M2.5 6a2 2 0 0 1 2-2H10l2.4 3H20a1.6 1.6 0 0 1 1.6 1.6V18a2 2 0 0 1-2 2H4.5a2 2 0 0 1-2-2z',
  folders:'M2.5 6h6l2 2h8v11h-16zM6 3h5l2 2h8.5v11',
  file:'M6 2h8l5 5v15H6zM14 2v6h5M9 12h7M9 16h5',
  code:'M8 8l-5 4 5 4M16 8l5 4-5 4M14 4l-4 16',
  star:'M12 2l3 6.5 7 1-5 5 .9 7-5.9-3.4L6 21.5l1-7-5-5 7-1z',
  time:'M4 9a8.5 8.5 0 1 1 1.5 9M4 3v6h5M12 7v5l3 2',
  clock:'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M12 7v5l3 2',
  server:'M4 3h16v7H4zM4 14h16v7H4zM7 6.5h.3M7 17.5h.3M14 6.5h3M14 17.5h3',
  monitor:'M3 4h18v12H3zM9 20h6M12 16v4',
  db:'M4 6a8 3 0 1 1 16 0 8 3 0 1 1-16 0v12a8 3 0 1 0 16 0V6M4 12a8 3 0 1 0 16 0',
  box:'M3 7l9-5 9 5v10l-9 5-9-5zM3 7l9 5 9-5M12 12v10M8 4.5l9 5',
  cloud:'M6 18a4.5 4.5 0 0 1-.4-9A6.5 6.5 0 0 1 18 8a5 5 0 1 1 .5 10z',
  network:'M9 2h6v6H9zM2 16h6v6H2zM16 16h6v6h-6zM12 8v4M5 16v-4h14v4',
  panels:'M3 4h18v16H3zM9 4v16', split:'M3 4h18v16H3zM12 4v16',
  layout:'M3 4h18v16H3zM3 14h18M9 4v10',
  connect:'M4 8h16l-4-4M20 16H4l4 4', arrow:'M4 12h16M14 6l6 6-6 6',
  bolt:'M14 2L4 14h7l-1 8 10-12h-7z',
  pen:'M15 5l4 4M4 20l4-.7L21 6l-4-4L4 15z',
  key:'M14 13a6 6 0 1 0-3-3l-8 8v3h4v-3h3v-2zM17 7h.1',
  copy:'M8 8h13v13H8zM4 16H3V3h13v1',
  check:'M4 12l5 5L20 6',
  refresh:'M20 11a8 8 0 1 0-2 7M20 5v6h-6',
  upload:'M12 16V3M7 8l5-5 5 5M4 15v5h16v-5',
  download:'M12 3v13M7 11l5 5 5-5M4 15v5h16v-5',
  lock:'M5 10h14v11H5zM8 10V7a4 4 0 1 1 8 0v3M12 14v3',
  shield:'M12 2l8 3v6c0 5-4 9-8 11-4-2-8-6-8-11V5zM8.5 12l2.5 2.5 5-5',
  signal:'M4 19v-3M9 19v-7M14 19V8M19 19V4',
  grid:'M3 3h7v7H3zM14 3h7v7h-7zM3 14h7v7H3zM14 14h7v7h-7z',
  menu:'M3 6h18M3 12h18M3 18h18',
  settings:'M10 2h4l.6 2.7 2.3 1.4 2.7-.8 2 3.4-2 2v2.6l2 2-2 3.4-2.7-.8-2.3 1.4L14 22h-4l-.6-2.7-2.3-1.4-2.7.8-2-3.4 2-2v-2.6l-2-2 2-3.4 2.7.8 2.3-1.4zM15.5 12a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0',
  filter:'M3 6h18M6 12h12M10 18h4',
  dots:'M5 12h.1M12 12h.1M19 12h.1',
  tag:'M3 3h9l10 10-9 9L3 12zM8 8h.1',
  expand:'M4 10V4h6M14 4h6v6M4 14v6h6M14 20h6v-6',
  newfolder:'M2 18V5h7l2 3h10v5M2 18h10M18 14v8M14 18h8',
  cpu:'M5 5h14v14H5zM9 9h6v6H9zM9 2v3M15 2v3M9 19v3M15 19v3M2 9h3M2 15h3M19 9h3M19 15h3',
  exit:'M10 4H4v16h6M10 12h11l-5-5M21 12l-5 5',
};
function icon(key,s=17,c='') {
  return `<svg class="i ${c} ${key}" width="${s}" height="${s}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${key==='dots'?3.4:1.7}" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="${glyphs[key]}"/></svg>`;
}
const icons=(names,s)=>names.split(' ').map(k=>icon(k,s)).join('');
const logo=`<svg class="logo" viewBox="0 0 34 28" fill="currentColor"><path d="M0 3l13 5 5-6 7 1-10 12-8-4Z"/><path d="M2 15l10 4 10-10h7L14 25l-7-3Z" opacity=".76"/><path d="M20 22h13v3H18Z"/></svg>`;
const wordmark=`<strong class="word">${logo}TermFlock</strong>`;
const win=`<div class="win">${icons('minus maximize close',17)}</div>`;
const dot=(c='')=>`<i class="dot ${c}"></i>`;
const spacer='<i class="gap"></i>', rule='<i class="rule"></i>';
const prod='<b class="prod">PROD</b>';
const tabNames=['web-01','db-01','docker-dev'];
function tabs() {
  return `<div class="tabs">${tabNames.map((n,i)=>`<div class="tab ${i===0?'on':''}">${dot()}${n}${i===0?prod:''}${icon('close',14)}</div>`).join('')}${icon('plus',19)}${spacer}${icons('split down',17)}</div>`;
}
const host='ops@web-01', ip='10.20.0.11';
function prompt(command='',args='') {
  return `<div class="line prompt"><strong>${host}</strong><em>:</em><b>~/stack</b><em>$</em> ${command?`<i>${command}</i> ${args}`:'<span class="cursor"></span>'}</div>`;
}
function terminal(mode) {
  const data=[
    ['web-nginx','nginx:1.27','nginx','Up 12 days','80, 443'],
    ['web-api','api:2.14.0','api','Up 3 hours','8080'],
    ['web-worker','worker:2.14.0','worker','Up 3 hours','—'],
    ['web-redis','redis:7.4','cache','Up 12 days','6379']
  ];
  const lines=[
    ['32','GET','/v1/health','200','2'],
    ['34','GET','/v1/accounts','200','18'],
    ['35','POST','/v1/events','201','12'],
    ['37','GET','/v1/metrics','200','5'],
    ['40','GET','/v1/health','200','1'],
    ['42','POST','/v1/events','201','9']
  ];
  const compact=mode==='c';
  const table=`<div class="ps"><div class="line cols head"><span>NAME</span><span>IMAGE</span><span>SERVICE</span><span>STATUS</span><span>PORTS</span></div>${data.map(r=>`<div class="line cols"><span>${r[0]}</span><span>${r[1]}</span><span>${r[2]}</span><strong>${r[3]}</strong><span>${r[4]}</span></div>`).join('')}</div>`;
  const logs=lines.slice(compact?2:0).map(([s,m,p,code,t])=>`<div class="line"><b>api-1</b>   <em>│  14:08:${s}</em>   <strong>INFO</strong>   <i>${m.padEnd(5)}</i>  ${p.padEnd(19)}<strong>${code}</strong>     <em>${t.padStart(2)} ms</em></div>`).join('');
  return `<div class="terminal">
    <div class="line welcome">Welcome to <span>Ubuntu 24.04.2 LTS</span> <em>(GNU/Linux 6.8.0-60-generic x86_64)</em></div>
    <div class="line"><em>Last login: Wed Dec 16 13:52:07 2026 from 10.20.0.5</em></div>
    <div class="blank"></div>
    ${compact?'':`${prompt('uptime')}<div class="line"> 14:08:26 up 12 days,  3:41,  2 users,  load average: 0.14, 0.18, 0.12</div><div class="blank"></div>`}
    ${prompt('docker','compose ps')}${table}
    <div class="blank"></div>${prompt('docker',`compose logs <span class="flag">--tail=${compact?4:6}</span> api`)}
    ${logs}<div class="blank"></div>${prompt()}
  </div>`;
}
const groups=[
  ['Production',[['web-01','server','10.20.0.11'],['web-02','server','10.20.0.12'],['db-01','db','10.20.0.21'],['redis-01','box','10.20.0.22']]],
  ['Staging',[['web-stage','server','10.30.0.11'],['db-stage','db','10.30.0.21']]],
  ['Development',[['docker-dev','box','10.40.0.12'],['gitlab','server','10.40.0.14']]],
  ['HomeLab',[]],['Network',[]]
];
function tree(classic=false){
  return groups.map(([name,items],index)=>`<div class="group group-${index}"><div class="gtitle">${icon(items.length?'down':'right',14)}${icon('folder',17)}${name}${spacer}${classic?'':`<small>${items.length||3}</small>`}</div>
  <div class="hosts">${items.map(([n,k,addr],j)=>`<div class="host ${n==='web-01'?'on':''}">${icon(classic?'monitor':k,16)}${n}${spacer}${classic?`<small>${addr}</small>`:(tabNames.includes(n)?dot():(j===1&&index===0?icon('star',13):''))}</div>`).join('')}</div></div>`).join('');
}
function status(mode) {
  return `<div class="status"><span>${icon('lock',14)}SSH</span>${host} · ${ip}:22 ${rule}${icon('signal',15)}12 мс${spacer}${mode==='a'?'SSH-2'+rule:''}xterm-256color${rule}UTF-8${rule}${mode==='a'?'136 × 31':'126 × 19'}${rule}${icon('clock',14)}00:16:35</div>`;
}
function classic() {
  const tools=[['plus','Новая сессия'],['connect','Подключиться'],['exit','Отключить'],[],['folder','SFTP'],['network','Туннели'],['key','Ключи'],[],['split','Разделить'],['settings','Настройки']];
  const details=[['Адрес',ip],['Пользователь','ops'],['Порт','22'],['Протокол','SSH-2']];
  return `<div class="titlebar">${logo}web-01 — TermFlock${spacer}${win}</div>
  <div class="menubar">Файл<span>Правка</span><span>Вид</span><span>Сессия</span><span>Инструменты</span><span>Окно</span><span>Справка</span></div>
  <div class="tools">${tools.map(([k,t])=>k?`<span>${icon(k,19)}${t}</span>`:rule).join('')}${spacer}<div class="quick">${icon('bolt',16)}Быстрое подключение${spacer}${icon('arrow',16)}</div></div>
  <div class="workspace"><aside>
    <div class="sidehead">Сессии${spacer}${icons('newfolder pen refresh',16)}</div>
    <div class="search">${icon('magnifier',15)}Поиск сессий</div>
    <div class="fav">${icon('star',16)}Избранное</div><div class="fav">${icon('time',16)}Недавние</div>
    <div class="tree">${tree(true)}</div>${spacer}
    <div class="props"><div class="sidehead">Свойства: web-01${spacer}${icon('pen',15)}</div>${details.map(([k,v])=>`<div><span>${k}</span>${v}</div>`).join('')}</div>
  </aside><main>${tabs()}${terminal('a')}</main></div>${status('a')}`;
}
function minimal() {
  const cards=[['web-01','server','10.20.0.11'],['db-01','db','10.20.0.21'],['docker-dev','box','10.40.0.12'],['web-02','server','10.20.0.12'],['gitlab','code','10.40.0.14']];
  return `<div class="b-top">${wordmark}<div class="b-search">${icon('magnifier',17)}Найти сервер или действие${spacer}<span>Ctrl K</span></div>${spacer}${win}</div>
  <div class="workspace"><div class="rail">${['grid','console','folder','key'].map(k=>icon(k,21)).join('')}${spacer}${icon('settings',21)}</div>
  <aside><div class="b-heading">Серверы${spacer}<span>${icon('plus',22)}</span></div>
  <div class="b-links"><b>Недавние</b> Избранное${spacer}${icon('filter',18)}</div>
  ${cards.map(([name,k,addr],i)=>`<div class="card card-${i}"><div class="tile">${icon(k,22)}${i<3?dot():''}</div><div><b>${name}</b><small>${addr}</small></div>${spacer}${i===0?icon('star',16):icon('dots',19)}</div>`).join('')}
  <div class="all">Все серверы ${icon('right',14)}</div>
  ${spacer}<div class="b-quick">${icon('bolt',18)}Быстрое подключение</div></aside>
  <main>${tabs()}<div class="b-terminal"><div class="identity">${icon('lock',17)}<b>${host}</b>${ip}${prod}${spacer}${icons('magnifier expand dots',18)}</div>
  ${terminal('b')}<div class="b-foot">${dot()}Подключено<span>12 мс</span>${spacer}UTF-8<span>00:16:35</span></div></div></main></div>`;
}
function files(){
  const rows=[
    ['folder','config','—','14 дек, 18:30','drwxr-xr-x'],
    ['folder','logs','—','Сегодня, 14:08','drwxr-xr-x'],
    ['code','compose.yaml','2,4 КБ','Сегодня, 11:14','-rw-r--r--'],
    ['file','README.md','1,8 КБ','12 дек, 09:30','-rw-r--r--']
  ];
  return `<div class="files">
    <div class="f-nav"><b>${icon('folder',16)}Файлы SFTP</b>${rule}${icons('up refresh',16)}
      <span class="path">/ ${icon('right',13)} home ${icon('right',13)} ops ${icon('right',13)} <strong>stack</strong></span>
      ${spacer}${icon('upload',16)}Загрузить${rule}${icons('maximize close',16)}</div>
    <div class="file-row fhead"><span>Имя ${icon('up',12)}</span><span>Размер</span><span>Изменён</span><span>Права</span><span>Владелец</span></div>
    ${rows.map(([k,n,s,d,m])=>`<div class="file-row"><span>${icon(k,16)}${n}</span><span>${s}</span><span>${d}</span><code>${m}</code><span>ops</span></div>`).join('')}
  </div>`;
}
function professional(){
  return `<div class="c-top">${wordmark}${icon('panels',17)}<div class="quick">${icon('bolt',16)}Быстрое подключение${spacer}<kbd>Ctrl K</kbd></div>${spacer}${icons('layout dots',18)}${win}</div>
  <div class="workspace"><div class="rail">${['server','star','time','folder','network','key'].map(k=>icon(k,21)).join('')}${spacer}${icon('settings',21)}</div>
  <aside><div class="sidehead">Серверы${spacer}${icons('newfolder plus',18)}</div>
  <div class="search">${icon('magnifier',16)}Поиск по серверам${spacer}${icon('filter',15)}</div>
  <div class="tree">${tree()}</div>${spacer}
  <div class="c-bottom">${dot()}<b>3</b> активных сеанса${spacer}${icon('up',14)}</div></aside>
  <main>${tabs()}<div class="identity">${icon('shield',17)}<b>${host}</b>${ip}:22${prod}${spacer}${icons('magnifier copy',16)}${rule}${icon('exit',16)}Отключиться</div>
  ${terminal('c')}${files()}</main></div>${status('c')}`;
}
const modes={a:classic,b:minimal,c:professional};
const descriptions={a:'A · Классический — команды на панели, дерево с адресами и свойства сервера.',b:'B · Минималистичный — карточки недавних серверов и крупный терминал.',c:'C · Профессиональный — дерево серверов, вкладки и SFTP в одном окне.'};
const screenEl=document.querySelector('#screen');
const capture=new URLSearchParams(location.search).has('capture');
document.body.classList.toggle('capture',capture);
function resize(){
  const scale=Math.min((innerWidth-(capture?0:44))/1440,(innerHeight-(capture?0:114))/900);
  screenEl.style.transform=`scale(${scale})`;
  Object.assign(document.querySelector('#frame').style,{width:`${1440*scale}px`,height:`${900*scale}px`});
}
function show(){
  const mode=Object.hasOwn(modes,location.hash.slice(1))?location.hash.slice(1):'c';
  screenEl.className=mode;
  screenEl.innerHTML=modes[mode]();
  document.querySelector('#description').textContent=descriptions[mode];
  document.querySelector('#image').href=`TermFlock-${mode.toUpperCase()}.png`;
  document.querySelectorAll('button').forEach(b=>b.setAttribute('aria-pressed',String(mode===b.dataset.mode)));
  resize();
}
document.querySelectorAll('button').forEach(b=>b.onclick=()=>location.hash=b.dataset.mode);
window.onkeydown=e=>{
  if(e.ctrlKey||e.metaKey||e.altKey) return;
  const index='abc'.indexOf(screenEl.className);
  if(e.key==='ArrowRight'||e.key==='ArrowLeft')location.hash='abc'[(index+(e.key==='ArrowRight'?1:2))%3];
  else if(['KeyA','KeyB','KeyC'].includes(e.code))location.hash=e.code[3].toLowerCase();
};
window.onhashchange=show;
window.onresize=resize;
show();
