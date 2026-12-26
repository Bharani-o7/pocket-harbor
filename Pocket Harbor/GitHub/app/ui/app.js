'use strict';
const $ = id => document.getElementById(id);
const THEMES = ['midnight', 'ember', 'forest', 'plum'];
const ON_HOME = 12, COLS = 5, ROWS = 3;
const ICONS = {
  search: '<circle cx="11" cy="11" r="6.500"/><path d="M16 16l5 5"/>',
  library: '<rect x="3.500" y="4" width="7" height="7" rx="1.500"/><rect x="13.500" y="4" width="7" height="7" rx="1.500"/><rect x="3.500" y="14" width="7" height="7" rx="1.500"/><rect x="13.500" y="14" width="7" height="7" rx="1.500"/>',
  settings: '<path d="M4 7h10M18 7h2M4 17h2M10 17h10"/><circle cx="16" cy="7" r="2.200"/><circle cx="8" cy="17" r="2.200"/>',
  back: '<path d="M15 5l-7 7 7 7"/>',
  exit: '<path d="M6 6l12 12M18 6L6 18"/>',
  shelf: '<path d="M12 4v11M7.500 10.500L12 15l4.500-4.500M4.500 19.500h15"/>',
  add: '<path d="M12 5v14M5 12h14"/>',
};
const MENU = [['search', 'Search'], ['library', 'All games'], ['settings', 'Settings'], ['exit', 'Exit']];

let state = null, view = 'home', inMenu = false, menuAt = 1, homeAt = 0, gridAt = 0, gridTop = 0, rowAt = 0;
let query = '', sheet = null, launching = '', wasRunning = '', shownError = '', pad = false, booting = true, shelfAt = 0, shelfError = '', backupError = '';

function el(tag, cls, text) {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text != null) e.textContent = text;
  return e;
}
function icon(name) {
  const t = document.createElement('template');
  t.innerHTML = `<svg viewBox="0 0 24 24">${ICONS[name]}</svg>`;
  return t.content.firstChild;
}

// ---- talking to the app
async function post(what, body = {}) {
  try {
    const j = await (await fetch('/api/' + what, { method: 'POST', body: JSON.stringify(body) })).json();
    if (j.error) toast(j.error);
    return !j.error;
  } catch { toast('Pocket Harbor stopped responding. Close it and open it again.'); return false; }
}
let misses = 0;
async function refresh() {
  let next;
  try { next = await (await fetch('/api/state')).json(); misses = 0; } catch {
    if (++misses === 4) { document.title = 'Pocket Harbor has stopped'; toast('Pocket Harbor has stopped. Close this window and open it again.'); window.close(); }
    return;
  }
  const changed = JSON.stringify(next) !== JSON.stringify(state);
  state = next;
  if (wasRunning && !state.running) { homeAt = 0; artGame = ''; held.clear(); arrive(); window.focus(); post('rescan'); }
  wasRunning = state.running;
  const err = state.lastError || state.engineError;
  if (err !== shownError) { shownError = err; if (err) toast(err); }
  if (state.shelfError !== shelfError) { shelfError = state.shelfError; if (shelfError) toast(shelfError); }
  if (state.backupError !== backupError) { backupError = state.backupError; if (backupError) toast(backupError); }
  if (changed) render();
}
async function set(key, value) { const ok = await post('set', { key, value }); await refresh(); return ok; }

let toastTimer;
function toast(t) {
  $('toast').textContent = t; $('toast').classList.add('on');
  clearTimeout(toastTimer); toastTimer = setTimeout(() => $('toast').classList.remove('on'), 4000);
}

// ---- sound
let audio;
function tone(freq, at, len, vol, type = 'sine') {
  const o = audio.createOscillator(), g = audio.createGain(), t = audio.currentTime + at;
  o.type = type; o.frequency.value = freq;
  g.gain.setValueAtTime(0, t); g.gain.linearRampToValueAtTime(vol, t + Math.min(.4, len * .2)); g.gain.exponentialRampToValueAtTime(.0001, t + len);
  o.connect(g).connect(audio.destination); o.start(t); o.stop(t + len);
}
function sound(name) {
  if (!state || !state.sound) return;
  try {
    audio = audio || new AudioContext();
    if (name === 'move') tone(740, 0, .07, .035);
    if (name === 'ok') { tone(587, 0, .16, .05); tone(880, .05, .22, .045); }
    if (name === 'launch') { tone(98, .1, 1.1, .12); [293.7, 440, 587.3, 880, 1174.7].forEach((f, i) => tone(f, .1 + i * .08, 1.2, .04)); }
    if (name === 'back') tone(440, 0, .12, .04);
    if (name === 'boot') {
      const at = Math.max(0, HIT - performance.now() + (t0 || 0)) / 1000;
      tone(65.4, at, 1.6, .16);
      [196, 293.7, 440, 587.3, 880].forEach((f, i) => tone(f, at + i * .13, 2.6 - i * .2, .045));
    }
  } catch { /* no sound device */ }
}

// ---- games
const fold = t => t.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();
function recentFirst() {
  return [...state.games].sort((a, b) => b.lastPlay - a.lastPlay).slice(0, ON_HOME);
}
function homeItems() {
  const items = recentFirst().map(g => ({ key: g.id, game: g }));
  if (state.games.length > ON_HOME) items.push({ key: 'library', icon: 'library', title: 'All games', sub: state.games.length + ' games', go: () => open('library') });
  items.push({ key: 'shelf', icon: 'shelf', title: 'Free homebrew', sub: 'Games by fans that are free and legal to download', go: () => open('shelf') });
  items.push({ key: 'add', icon: 'add', title: 'Add games', sub: 'Choose the folder where you keep your PSP, PS2 or PS3 games', go: () => pickFolder('addFolder') });
  return items;
}
function found() {
  const words = fold(query).split(' ').filter(Boolean);
  return state.games.filter(g => { const t = fold(g.title + ' ' + g.discId); return words.every(w => t.includes(w)); });
}
const label = g => [g.system === 'PSP' ? '' : g.system, g.resume ? 'Continue where you left off' : '', played(g)].filter(Boolean).join('  ·  ');
function time(seconds) {
  const m = Math.floor(seconds / 60), h = Math.floor(m / 60);
  return m < 1 ? 'under a minute' : h ? `${h} h ${m % 60} min` : `${m} min`;
}
function day(t) {
  const d = new Date(t * 1000), days = Math.round((new Date().setHours(0, 0, 0, 0) - new Date(d).setHours(0, 0, 0, 0)) / 864e5);
  return days < 1 ? 'today' : days === 1 ? 'yesterday' : days < 7 ? `${days} days ago` : d.toLocaleDateString('en', { day: 'numeric', month: 'long', year: 'numeric' });
}
const played = g => g.lastPlay ? `Played for ${time(g.seconds)}  ·  Last played ${day(g.lastPlay)}` : 'Not played yet';

// ---- drawing the screen
const cards = { home: new Map(), grid: new Map() };
function place(kind, box, items, layout) {
  const pool = cards[kind], keep = new Set(items.map(i => i.key));
  for (const [k, c] of pool) if (!keep.has(k)) { c.remove(); pool.delete(k); }
  items.forEach((it, i) => {
    let c = pool.get(it.key);
    const p = layout(i);
    if (!c) {
      c = el('button', 'card'); c.tabIndex = -1;
      if (it.icon) c.append(icon(it.icon));
      else if (it.pic) { const im = el('img'); im.src = it.pic; im.alt = ''; c.append(im, el('u')); }
      else if (it.game.hasIcon) { const im = el('img'); im.src = `/art/${it.game.id}/icon`; im.alt = ''; c.append(im); }
      else c.append(el('span', '', it.game.title));
      c.setAttribute('aria-label', it.title || it.game.title);
      pool.set(it.key, c); box.append(c);
    }
    c.onclick = () => it.click();
    c.oncontextmenu = () => { if (it.game) options(it.game); };
    // A card sliding under a resting mouse doesn't count as pointing at it.
    c.onmousemove = ev => { if ((ev.movementX || ev.movementY) && hover !== it.key && !booting) { hover = it.key; if (it.point) it.point(); render(); } };
    c.onmouseleave = () => { if (hover === it.key) { hover = null; render(); } };
    c.classList.toggle('hover', hover === it.key && !p.on);
    c.classList.toggle('on', p.on); c.classList.toggle('soft', p.on && inMenu);
    const u = v => `calc(${v}*var(--u))`;
    c.style.setProperty('--i', i);
    c.style.transform = `translate(${u(p.x)},${u(p.y)})`;
    c.style.width = u(p.w); c.style.height = u(p.h); c.style.opacity = p.o;
  });
}

// Pictures of the game you point at: a random one, then another every few seconds.
let artOn = -1, artGame = '', artTimer, hover = null;
function showArt(url, small) {
  const layers = document.querySelectorAll('.art');
  if (artOn >= 0) layers[artOn].classList.remove('on');
  artOn = url ? (artOn === 0 ? 1 : 0) : -1;
  if (url) {
    layers[artOn].style.backgroundImage = `url("${url}")`;
    layers[artOn].classList.toggle('small', !!small); layers[artOn].classList.add('on');
  }
  document.body.classList.toggle('art-on', !!url);
}
function setArt(g) {
  const id = g ? g.id : '';
  if (id === artGame) return;
  artGame = id; clearTimeout(artTimer);
  if (!g) return showArt('');
  artTimer = setTimeout(async () => {
    let list = [], last = '';
    try { list = await (await fetch('/api/pictures/' + id)).json(); } catch { /* the app is closing */ }
    if (artGame !== id) return;
    if (!list.length) return showArt(g.hasIcon ? `/art/${id}/icon` : '', true);
    const next = async () => {
      const others = list.filter(u => u !== last);
      if (!others.length) return;
      const url = others[Math.floor(Math.random() * others.length)], im = new Image();
      im.src = url;
      const ok = await im.decode().then(() => true, () => false);
      if (artGame !== id) return;
      if (ok) { last = url; showArt(url); } else list = list.filter(u => u !== url);
      artTimer = setTimeout(next, ok ? 4000 : 50);
    };
    next();
  }, 120);
}

function render() {
  if (!state) return;
  document.documentElement.dataset.theme = THEMES.includes(state.theme) ? state.theme : THEMES[0];
  const top = MENU.map(([k, name], i) => {
    const b = el('button', (inMenu ? i === menuAt : k === view) ? 'on' : '');
    b.tabIndex = -1; b.append(icon(k), el('span', '', name)); b.setAttribute('aria-label', name); b.title = name;
    b.onclick = () => { inMenu = false; openMenu(k); };
    return b;
  });
  $('exit').replaceChildren(top.pop());
  $('menu').replaceChildren(...top);
  $('home').classList.toggle('off', view !== 'home');
  $('page').classList.toggle('on', view !== 'home');
  $('back').classList.toggle('on', view !== 'home');
  document.body.classList.toggle('paged', view === 'settings');
  if (view === 'home') drawHome(); else if (view === 'library') drawLibrary(); else if (view === 'shelf') drawShelf(); else drawSettings();
  const cover = launching || state.running;
  document.body.classList.toggle('covered', !!cover);
  if (cover) {
    $('cover').children[0].textContent = cover;
    $('cover').children[1].textContent = /^(PCSX2|RPCS3)$/.test(state.running || launching) ? 'Close its window to come back' : (state.running || launching) === 'Emulator settings' ? 'Esc comes back' : playing('PS2') ? 'Esc opens the game menu. Close the game there to come back.' : playing('PS3') ? 'Press Alt+F4 to come back.' : pad ? 'Press the right stick for the game menu. Choose Exit to come back.' : 'Esc opens the game menu. Choose Exit to come back.';
  }
}

// The system of the game that is starting or running.
const playing = system => state.games.some(g => g.system === system && g.title === (state.running || launching));

function drawHome() {
  const items = homeItems();
  homeAt = Math.min(homeAt, items.length - 1);
  const W = 27, H = 15, w = 16.2, h = 9, gap = 1.8, left = 8, mid = 29.5;
  items.forEach((it, i) => { it.click = () => { inMenu = false; if (homeAt === i) act(); else { homeAt = i; sound('move'); render(); } }; });
  place('home', $('ribbon'), items, i => {
    const d = i - homeAt;
    if (!d) return { x: left, y: mid - H / 2, w: W, h: H, o: 1, on: true };
    const x = d < 0 ? left + d * (w + gap) : left + W + gap + (d - 1) * (w + gap);
    return { x, y: mid - h / 2, w, h, o: x < -w || x > 100 ? 0 : d < 0 ? .35 : .75, on: false };
  });
  const it = items.find(i => i.key === hover) || items[homeAt], g = it.game;
  $('info').children[0].textContent = g ? g.title : it.title;
  $('info').children[1].textContent = g ? label(g) : it.sub;
  setArt(g);
  hint(pad ? 'A  ' + (g ? 'Play     Y  Options' : 'Open') : 'Enter  ' + (g ? 'Play     Tab  Options' : 'Open'));
}

function drawLibrary() {
  const list = found(), n = list.length;
  gridAt = Math.max(0, Math.min(gridAt, n - 1));
  const row = Math.floor(gridAt / COLS);
  if (row < gridTop) gridTop = row;
  if (row > gridTop + ROWS - 1) gridTop = row - ROWS + 1;
  let page = $('page');
  if (page.dataset.kind !== 'library') {
    page.dataset.kind = 'library'; cards.grid.clear();
    page.replaceChildren(el('h2'), el('div', 'sub'), el('div', 'grid'));
  }
  const g = list[gridAt];
  setArt(g);
  page.children[0].textContent = g ? g.title : 'No games found';
  page.children[1].textContent = query ? `Search: ${query}  ·  ${n} ${n === 1 ? 'game' : 'games'}` : g ? label(g) : '';
  const from = gridTop * COLS, items = list.slice(from, from + COLS * ROWS).map((game, k) => ({
    key: game.id, game,
    point: () => { if (!sheet) { inMenu = false; gridAt = from + k; } },
    click: () => { inMenu = false; if (gridAt === from + k) act(); else { gridAt = from + k; sound('move'); render(); } },
  }));
  const w = 15.660, h = 8.700, gap = 1.420;
  place('grid', page.children[2], items, i => ({ x: i % COLS * (w + gap), y: Math.floor(i / COLS) * (h + gap + .4), w, h, o: from + i === gridAt ? 1 : .7, on: from + i === gridAt }));
  hint(pad ? 'X  Search     Y  Options     B  Back' : 'Type to search     Tab  Options     Esc  Back');
}

// Games by fans under free licenses, downloaded from their authors' pages.
function drawShelf() {
  const list = state.shelf, page = $('page');
  shelfAt = Math.min(shelfAt, list.length - 1);
  if (page.dataset.kind !== 'shelf') {
    page.dataset.kind = 'shelf'; cards.grid.clear();
    page.replaceChildren(el('h2'), el('div', 'sub'), el('div', 'grid'), el('div', 'note'));
  }
  const s = list[shelfAt];
  setArt(null);
  page.children[0].textContent = s.title;
  page.children[1].textContent = s.about;
  page.children[3].textContent = [`By ${s.author}`, s.license, s.done >= 0 ? `Downloading, ${s.done}%` : s.game ? 'In your library' : `${Math.max(1, Math.round(s.size / 1e6))} MB`].join('  ·  ');
  const w = 20, h = 11.250, gap = 1.330;
  place('grid', page.children[2], list.map((g, i) => ({
    key: g.id, pic: '/shelf/' + g.id, title: g.title,
    point: () => { if (!sheet) { inMenu = false; shelfAt = i; } },
    click: () => { inMenu = false; if (shelfAt === i) act(); else { shelfAt = i; sound('move'); render(); } },
  })), i => ({ x: i % 4 * (w + gap), y: Math.floor(i / 4) * (h + gap), w, h, o: i === shelfAt ? 1 : .7, on: i === shelfAt }));
  list.forEach(g => { const u = cards.grid.get(g.id).querySelector('u'); u.style.width = g.done < 0 ? 0 : g.done + '%'; });
  const what = s.done >= 0 ? '' : s.game ? 'Play' : 'Download';
  hint(pad ? (what && `A  ${what}     `) + 'B  Back' : (what && `Enter  ${what}     `) + 'Esc  Back');
}
let polling = 0;
async function download(s) {
  if (s.done >= 0) return;
  sound('ok');
  if (!await post('download', { id: s.id })) return;
  if (polling++) return;
  do { await new Promise(r => setTimeout(r, 400)); await refresh(); } while (state.shelf.some(g => g.done >= 0));
  polling = 0;
  if (!shelfError) toast('Added to your games');
}

// What else can be done with one game.
function options(g) {
  const items = [];
  const play = (name, value) => items.push({ name, go: () => { closeSheet(); launch(g, value); } });
  play(g.resume ? 'Continue' : 'Play');
  if (g.resume) play('Start from the beginning', 'fresh');
  if (g.ownControls) items.push({ name: 'Use the usual controls again', go: async () => { closeSheet(); if (await post('usualControls', { id: g.id })) toast('This game uses the usual controls again'); refresh(); } });
  items.push({ name: 'Open its folder', go: () => { closeSheet(); post('openFolder', { value: g.path.replace(/[\\/][^\\/]*$/, '') }); } });
  sound('ok');
  sheet = { title: g.title, sub: played(g), items, sel: 0 };
  drawPicker();
}

function playTimes() {
  const list = state.games.filter(g => g.lastPlay).sort((a, b) => b.seconds - a.seconds);
  showList('Play time', list.length ? 'All games together: ' + time(list.reduce((t, g) => t + g.seconds, 0)) : 'Games show up here once you have played them',
    list.map(g => [g.title, time(g.seconds), 'Last played ' + day(g.lastPlay)]));
}

async function saveBackup() {
  const at = sheet = { title: 'Save backup', sub: 'Looking for backups', items: [], sel: 0 };
  drawPicker();
  let list = [];
  try { list = await (await fetch('/api/backups')).json(); } catch { /* the app is closing */ }
  if (sheet !== at) return;
  const dir = state.backupDir;
  at.sub = dir ? 'Copies your saves after each game and keeps the newest 5' : 'Copies your saves after each game. Another drive or OneDrive is best.';
  at.items = [{ name: dir ? 'Change the folder' : 'Choose a folder', val: dir, go: () => pickFolder('backupDir') }];
  if (dir) at.items.push(
    { name: 'Back up now', go: async () => { if (await post('backup')) toast('Your saves are copied'); await refresh(); if (sheet === at) saveBackup(); } },
    { name: 'Open the backup folder', go: () => { closeSheet(); post('openFolder', { value: dir }); } },
    { name: 'Turn backup off', val: 'Copies made so far stay there', go: async () => { await set('backupDir', ''); closeSheet(); } });
  for (const b of list) at.items.push({ name: b.undo ? 'Undo a restore' : 'Restore', val: new Date(b.time * 1000).toLocaleString('en', { dateStyle: 'medium', timeStyle: 'short' }), go: () => confirmRestore(b) });
  drawPicker();
}
function confirmRestore(b) {
  sheet = { title: 'Put these saves back?', sub: 'They replace your present saves, which are copied first so you can undo this', sel: 0, back: saveBackup, items: [
    { name: 'Cancel', go: saveBackup },
    { name: 'Restore', val: new Date(b.time * 1000).toLocaleString('en', { dateStyle: 'medium', timeStyle: 'short' }), go: async () => { const ok = await post('restore', { value: b.path }); await refresh(); if (ok) { closeSheet(); toast('Your saves are back'); } } }] };
  drawPicker();
}

function settings() {
  const next = (list, now, d) => list[(list.indexOf(now) + d + list.length) % list.length];
  return [
    { name: 'Add games folder', go: () => pickFolder('addFolder') },
    ...state.folders.map(f => ({ name: 'Remove folder', val: f, about: 'Your game files stay on the PC', go: () => set('removeFolder', f) })),
    { name: 'Picture', val: state.scale === 8 ? 'Maximum (4K)' : state.scale === 1 ? 'Original' : state.scale + '× sharper', about: 'Lower this if a game runs slowly', turn: d => set('scale', String(next([1, 2, 3, 4, 5, 6, 8], state.scale, d))) },
    { name: 'Resume games', val: state.resume ? 'Where you left off' : 'From the beginning', about: 'Exit saves your spot, and the next start continues there', turn: () => set('resume', String(!state.resume)) },
    { name: 'Rewind', val: state.rewind ? 'On' : 'Off', about: 'Hold B in a game to go back in time. Turn it off if games stutter.', turn: () => set('rewind', String(!state.rewind)) },
    { name: 'Save backup', val: state.backupDir || 'Off', about: 'Keep copies of your saves in another folder', go: saveBackup },
    { name: 'Play time', val: time(state.games.reduce((t, g) => t + g.seconds, 0)), about: 'How long you have played each game', go: playTimes },
    { name: 'Free homebrew', about: 'Games by fans that are free and legal to download', go: () => open('shelf') },
    { name: 'Color', val: cap(THEMES.includes(state.theme) ? state.theme : THEMES[0]), turn: d => set('theme', next(THEMES, THEMES.includes(state.theme) ? state.theme : THEMES[0], d)) },
    { name: 'Menu sounds', val: state.sound ? 'On' : 'Off', turn: () => set('sound', String(!state.sound)) },
    { name: 'Saves', val: state.saveDir || 'Pocket Harbor', about: state.saveDir ? 'Select to go back to Pocket Harbor’s own saves' : 'To use saves you already have, choose the folder that contains their PSP folder', go: () => state.saveDir ? set('saveDir', '') : pickFolder('saveDir') },
    ...Object.keys(EMULATORS).map(k => ({ name: k + ' games', val: state.consoles && state.consoles[k] ? EMULATORS[k][0] + ' is ready' : 'Set up', about: `Played with ${EMULATORS[k][0]}, a separate program`, go: () => showConsole(k) })),
    { name: 'Controls', about: 'To change the keys of one game, press Esc while playing and choose Controls', go: () => showList('Controls', 'To change them, press Esc in a game and choose Controls', CONTROLS) },
    { name: 'GTA controls', about: 'Keyboard and mouse in Vice City Stories, Liberty City Stories and Chinatown Wars', go: () => showList('GTA controls', 'Chinatown Wars can\u2019t tell when you drive: there, Shift is gas and Space is brake', GTA) },
    { name: 'GTA keyboard style', val: state.plainGTA ? 'PSP buttons' : 'Like the PC games', about: 'PSP buttons uses the same keys as every other game', turn: () => set('plainGTA', String(!state.plainGTA)) },
    { name: 'Emulator settings', about: 'Change the controls, picture and sound in detail', go: () => start('engine', 'Emulator settings') },
    { name: 'About', go: () => showList('Pocket Harbor', 'The emulator is a modified version of PPSSPP', ABOUT) },
  ];
}
// PS2 and PS3 games need PCSX2 and RPCS3, which people install themselves.
const EMULATORS = { PS2: ['PCSX2', 'pcsx2.net', 'It asks for a BIOS, which you copy from your own PS2'], PS3: ['RPCS3', 'rpcs3.net', 'Needs a powerful PC and the PS3 firmware from playstation.com'] };
function showConsole(k) {
  const [name, site, about] = EMULATORS[k], ready = state.consoles && state.consoles[k];
  const items = [
    { name: `Get ${name}`, val: site, go: () => { closeSheet(); post('getConsole', { id: k }); } },
    { name: 'Choose its folder', val: ready ? 'Found' : '', go: () => pickFolder('emulator' + k) },
  ];
  if (ready) items.unshift({ name: `Open ${name}`, val: 'Controls, picture and set-up', go: () => { closeSheet(); start('console', name, { id: k }); } });
  sheet = { title: `${k} games`, sub: about, items, sel: 0 };
  drawPicker();
}
const cap = s => s[0].toUpperCase() + s.slice(1);

function drawSettings() {
  const rows = settings(), page = $('page');
  rowAt = Math.min(rowAt, rows.length - 1);
  page.dataset.kind = 'settings'; cards.grid.clear();
  const box = rowList(rows.map(r => [r.name, r.val]), rowAt, i => { inMenu = false; rowAt = i; sound('ok'); render(); (rows[i].go || rows[i].turn)(1); });
  page.replaceChildren(el('h2', '', 'Settings'), el('div', 'sub', rows[rowAt].about || ''), box);
  center(box);
  hint(pad ? 'B  Back' : 'Esc  Back');
}
function rowList(rows, sel, click) {
  const box = el('div', 'rows');
  rows.forEach(([name, val, pad], i) => {
    const b = el('button', 'row' + (i === sel && !inMenu ? ' on' : ''));
    b.tabIndex = -1; b.append(el('span', '', name));
    if (val) b.append(el('span', 'val', val));
    if (pad) { b.classList.add('two'); b.append(el('span', 'val', pad)); }
    b.onclick = () => click(i);
    b.style.setProperty('--i', i);
    box.append(b);
  });
  return box;
}
function center(box) {
  const on = box.querySelector('.on');
  if (on) box.scrollTop = on.offsetTop - box.offsetTop - box.clientHeight / 2 + on.clientHeight / 2;
}
function hint(t) { $('hint').textContent = t; $('hint').style.whiteSpace = 'pre'; }

// ---- moving around
function open(v) {
  if (v === 'library' && view !== 'library') { query = ''; gridAt = gridTop = 0; }
  if (view !== v) entering();
  view = v; inMenu = false; hover = null; render();
}
// New pages bring their cards and rows in one after another. Settings redraws
// all its rows on every change, so the class only stays while they arrive.
let enterTimer;
function entering() {
  $('page').classList.remove('enter'); void $('page').offsetWidth; $('page').classList.add('enter');
  clearTimeout(enterTimer); enterTimer = setTimeout(() => $('page').classList.remove('enter'), 900);
}
addEventListener('pointerdown', ev => {
  if (booting || still || !ev.target.closest('button')) return;
  const r = el('i', 'ripple');
  r.style.left = ev.clientX + 'px'; r.style.top = ev.clientY + 'px';
  r.onanimationend = () => r.remove();
  document.body.append(r);
});
// The chosen card grows to fill the screen, with rings of light, then fades to black.
async function openUp(card) {
  const box = $('launch'), pic = box.children[0], from = card.getBoundingClientRect(), w = innerWidth, h = innerHeight;
  const art = document.querySelector('.art.on'), img = card.querySelector('img');
  pic.style.backgroundImage = art ? art.style.backgroundImage : img ? `url("${img.src}")` : '';
  const small = !art || art.classList.contains('small');
  const start = `translate(${from.left}px,${from.top}px) scale(${from.width / w},${from.height / h})`;
  card.classList.add('press');
  await new Promise(r => setTimeout(r, 110));
  card.classList.remove('press');
  const ease = 'cubic-bezier(.6,0,.15,1)';
  box.animate([{ opacity: 0 }, { opacity: 1, offset: .12 }, { opacity: 1, offset: .72 }, { opacity: 0 }], { duration: 1250 });
  const blur = small ? ` blur(${w / 40}px)` : '';
  pic.animate([{ transform: start, borderRadius: '6%', filter: 'brightness(1.5)' + blur }, { transform: 'none', borderRadius: '0', filter: 'brightness(1)' + blur, offset: .55, easing: 'linear' }, { transform: `translate(${-w * .04}px,${-h * .04}px) scale(1.08)`, filter: 'brightness(.15)' + blur }], { duration: 1250, easing: ease });
  [1, 2].forEach(i => box.children[i].animate([{ opacity: 0, transform: 'scale(.2)' }, { opacity: .9, offset: .2 }, { opacity: 0, transform: 'scale(4.2)' }], { duration: 850, delay: 230 + i * 130, easing: 'ease-out' }));
  await new Promise(r => setTimeout(r, 850)); // the black cover comes in behind the last part
}
function openMenu(k) {
  if (k === 'exit') return leave();
  sound('ok');
  if (k === 'search') { open('library'); openSearch(); } else open(k === view ? 'home' : k);
}
async function leave() {
  sound('back');
  document.body.classList.add('leaving');
  await new Promise(r => setTimeout(r, 300));
  await post('quit');
  window.close();
}
async function start(what, label, body) {
  if (launching || state.running) return;
  if (!state.ready && what !== 'console') return toast(state.engineError || 'Getting the emulator ready. Try again in a moment.');
  const card = what === 'launch' && !still && document.querySelector(view === 'home' ? '#ribbon .card.on' : '#page .card.on');
  sound(card ? 'launch' : 'ok');
  launching = label; // stops input at once
  if (card) await openUp(card);
  render();
  if (!card) await new Promise(r => setTimeout(r, 450));
  await post(what, body);
  await refresh();
  launching = ''; view = 'home'; render();
}
const launch = (g, value) => EMULATORS[g.system] && !(state.consoles && state.consoles[g.system]) ? showConsole(g.system) : start('launch', g.title, { id: g.id, value });
function act() {
  if (view === 'shelf') { const s = state.shelf[shelfAt], g = state.games.find(g => g.id === s.game); return g ? launch(g) : download(s); }
  if (view === 'settings') { const r = settings()[rowAt]; sound('ok'); return (r.go || r.turn)(1); }
  const g = view === 'home' ? homeItems()[homeAt].game : found()[gridAt];
  if (g) return launch(g);
  if (view === 'home') { sound('ok'); homeItems()[homeAt].go(); }
}

// Lists that are only for reading.
const CONTROLS = [
  ['', 'Keyboard and mouse', 'Xbox controller'],
  ['Move', 'W A S D', 'Left stick'], ['D-pad', 'Arrow keys or wheel', 'D-pad or right stick'],
  ['Cross', 'Left click or Space', 'A'], ['Circle', 'Right click or C', 'B'], ['Square', 'F', 'X'], ['Triangle', 'Middle click or R', 'Y'],
  ['L', 'Q', 'LB or LT'], ['R', 'E', 'RB or RT'], ['Start', 'Enter', 'Menu'], ['Select', 'V', 'View'],
  ['Game menu', 'Esc', 'Press the right stick'], ['Fast forward', 'Hold Tab', 'Hold the left stick in'], ['Rewind', 'Hold B', 'Game menu, Go back 10 seconds'],
];
const GTA = [
  ['', 'On foot', 'In a vehicle'],
  ['W A S D', 'Walk', 'Gas, steer and brake'], ['Shift', 'Run', 'Lean forward'], ['Space', 'Jump', 'Handbrake'],
  ['F', 'Get in', 'Get out'], ['Left click', 'Attack', 'Attack'], ['Right click', 'Aim', '\u2013'],
  ['Middle click', 'Free aim, while aiming', 'Horn (or H)'], ['Wheel', 'Change weapon', 'Change radio station'],
  ['Q and E', 'Previous and next weapon', 'Look left and right'], ['C', 'Look behind', 'Look behind'],
  ['Mouse', 'Look around, standing still', '\u2013'], ['T', 'Special mission', 'Taxi, police and other jobs'],
  ['V', 'Camera', 'Camera'], ['P', 'Game\u2019s own menu', 'Game\u2019s own menu'], ['Arrows, Enter', 'Move and choose in menus', 'Backspace goes back'],
];
const ABOUT = [
  ['PPSSPP', 'Henrik Rydgård and contributors'], ['License', 'GPL 2.0 or later, in the System folder'],
  ["Source code", "System\\SOURCE.txt"], ["PSP is a trademark of Sony", "Not affiliated with Sony or PPSSPP"],
];
function showList(title, sub, rows) { sheet = { title, sub, items: rows.map(([name, val, pad]) => ({ name, val, pad, go() {} })), sel: 0 }; drawPicker(); }

// Search works by typing, or by picking letters with a controller.
const LETTERS = [...'ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789', 'Space', 'Delete', 'Clear', 'Done'];
function openSearch() { sheet = { search: true, sel: 0 }; drawSearch(); }
function type(c) {
  if (c === 'Done') return closeSheet();
  if (c === 'Clear') query = '';
  else if (c === 'Delete') query = query.slice(0, -1);
  else if (query.length < 40) query += c === 'Space' ? ' ' : c.toLowerCase();
  gridAt = gridTop = 0; render(); drawSearch();
}
function drawSearch() {
  const p = el('div', 'panel'), keys = el('div', 'keys'), n = found().length;
  LETTERS.forEach((c, i) => {
    const b = el('button', i === sheet.sel ? 'on' : '', c);
    b.tabIndex = -1; b.onclick = () => { sheet.sel = i; type(c); }; keys.append(b);
  });
  p.append(backButton(), el('h2', '', query || 'Search'), el('div', 'sub', n + (n === 1 ? ' game' : ' games')), keys);
  $('sheet').replaceChildren(p); $('sheet').classList.add('on');
}

// The folder picker. Back returns to the list you came from.
async function pickFolder(key) { sheet = { key, path: '', trail: [], items: [], sel: 0 }; await openPath(''); }
async function openPath(p, back) {
  const at = sheet;
  let r;
  try { r = await (await fetch('/api/browse?path=' + encodeURIComponent(p))).json(); } catch { return; }
  if (!sheet || sheet !== at) return;
  if (r.error) return toast(r.error);
  if (!back && sheet.items.length) sheet.trail.push({ path: sheet.path, sel: sheet.sel });
  sheet.path = r.path;
  sheet.items = r.items.map(i => ({ name: i.name, go: () => openPath(i.path) }));
  if (r.path) {
    sheet.items.unshift({ name: 'Use this folder', go: useFolder });
    if (sheet.key === 'addFolder') (r.files || []).forEach(f => sheet.items.push({ name: f.name, val: f.what, go: () => f.what.endsWith(' game') ? useFolder() : toast(WHY[f.what] || f.what) }));
  } else if (sheet.key === 'addFolder') sheet.items.unshift({ name: 'Find games on this PC', go: findGames });
  sheet.sel = back ? Math.min(back.sel, sheet.items.length - 1) : 0;
  drawPicker();
}
const WHY = {
  'Not a game': 'That disc image isn\u2019t a PSP, PS2 or PS3 game',
  'Extract it first': 'Right-click that file in Windows, choose Extract, then add the folder',
  'Only in OneDrive': 'Right-click that file in Windows and choose \u201cAlways keep on this device\u201d first',
};
function sheetBack() {
  sound('back');
  const last = sheet.trail && sheet.trail.pop();
  if (last) openPath(last.path, last); else if (sheet.back) sheet.back(); else if (sheet.key === 'backupDir') saveBackup(); else if (sheet.again) pickFolder('addFolder'); else closeSheet();
}
async function findGames() {
  const at = sheet = { title: 'Looking for games', sub: 'This can take up to a minute', items: [], sel: 0, again: true };
  drawPicker();
  let r;
  try { r = await (await fetch('/api/search')).json(); } catch { if (sheet === at) closeSheet(); return; }
  if (sheet !== at) return; // closed while it was looking
  const n = r.folders.reduce((t, f) => t + f.titles.length, 0);
  at.items = r.folders.map(f => ({ name: f.titles.slice(0, 3).join(', ') + (f.titles.length > 3 ? ` and ${f.titles.length - 3} more` : ''), val: f.path, go: () => addFolder(f.path) }));
  if (r.folders.length > 1) at.items.unshift({ name: 'Add all of them', go: () => addFolder(...r.folders.map(f => f.path)) });
  for (const z of r.zips) at.items.push({ name: z.split(/[\\/]/).pop(), val: 'Extract it first', go: () => { toast(WHY['Extract it first']); post('openFolder', { value: z.replace(/[\\/][^\\/]*$/, '') }); } });
  at.title = n ? n + (n === 1 ? ' game found' : ' games found') : r.zips.length ? 'Games found in zip files' : 'No new games on this PC';
  at.sub = r.partial ? 'There wasn\u2019t time to look everywhere. You can also choose a folder yourself.' : n ? 'Choose what to add' : r.zips.length ? 'Extract them first' : GAME_FILES;
  if (!n) at.items.push(...noGames());
  at.sel = 0;
  drawPicker();
}
const GAME_FILES = 'PSP games are .iso, .cso or .chd files, or folders with EBOOT.PBP';
const noGames = () => [
  { name: 'Open the Games folder', val: 'Put your game files here', go: () => { closeSheet(); post('openFolder'); } },
  { name: 'Choose another folder', go: () => pickFolder('addFolder') },
];
function drawPicker() {
  const p = el('div', 'panel');
  const box = rowList(sheet.items.map(i => [i.name, i.val, i.pad]), sheet.sel, i => { sheet.sel = i; sheet.items[i].go(); });
  p.append(backButton(), el('h2', '', sheet.title || (sheet.key === 'backupDir' ? 'Choose where to keep backups' : sheet.key === 'saveDir' ? 'Choose your saves folder' : sheet.key.startsWith('emulator') ? `Choose the ${EMULATORS[sheet.key.slice(8)][0]} folder` : 'Choose your games folder')), el('div', 'sub', sheet.sub || sheet.path || 'This PC'), box);
  $('sheet').replaceChildren(p); $('sheet').classList.add('on');
  center(box);
}
async function useFolder() {
  const { key, path } = sheet;
  if (key === 'addFolder') return addFolder(path);
  if (await set(key, path)) { closeSheet(); if (key === 'backupDir') toast('Your saves are copied there after each game'); }
}
async function addFolder(...paths) {
  const before = state.games.length, listed = state.folders;
  for (const p of paths) if (!await set('addFolder', p)) return;
  const n = state.games.length - before;
  if (n > 0) {
    closeSheet(); homeAt = 0; open(state.games.length > ON_HOME ? 'library' : 'home');
    return toast(n + (n === 1 ? ' game added' : ' games added'));
  }
  const inside = p => state.games.some(g => g.path.startsWith(p));
  if (paths.some(inside)) { closeSheet(); return toast('Those games are already in Pocket Harbor'); }
  for (const p of paths) if (!listed.includes(p)) await set('removeFolder', p); // nothing to watch there
  sheet = { title: 'No games in that folder', sub: GAME_FILES, items: [{ name: 'Find games on this PC', go: findGames }, ...noGames()], sel: 0, again: true };
  drawPicker();
}
function backButton() {
  const b = el('button', 'back');
  b.tabIndex = -1; b.append(icon('back'), el('span', '', 'Back')); b.onclick = () => sheet ? (sheet.search ? closeSheet() : sheetBack()) : input('back');
  return b;
}
$('back').replaceWith(Object.assign(backButton(), { id: 'back' }));
$('sheet').addEventListener('click', ev => { if (ev.target === $('sheet')) { sound('back'); closeSheet(); } });
function closeSheet() { sheet = null; $('sheet').classList.remove('on'); render(); }

function input(k) {
  hover = null;
  if (booting) return endBoot();
  if (!state || state.running || launching) return;
  if (sheet) return inputSheet(k);
  if (inMenu) {
    if (k === 'left' || k === 'right') { menuAt = Math.max(0, Math.min(MENU.length - 1, menuAt + (k === 'left' ? -1 : 1))); sound('move'); render(); }
    else if (k === 'ok') { inMenu = false; openMenu(MENU[menuAt][0]); }
    else if (k === 'down' || k === 'back') { inMenu = false; sound('move'); render(); }
    return;
  }
  if (k === 'ok') return act();
  if (k === 'options') { const g = view === 'home' ? homeItems()[homeAt].game : view === 'library' ? found()[gridAt] : null; if (g) options(g); return; }
  if (k === 'find') { sound('ok'); open('library'); return openSearch(); }
  if (k === 'back') {
    if (view === 'home') return;
    sound('back');
    if (view === 'library' && query) { query = ''; gridAt = gridTop = 0; return render(); }
    return open('home');
  }
  const toMenu = () => { inMenu = true; sound('move'); render(); };
  const go = (now, to, n) => { to = Math.max(0, Math.min(n - 1, to)); if (to !== now) sound('move'); return to; };
  if (view === 'home') {
    if (k === 'up') return toMenu();
    if (k === 'left' || k === 'right') homeAt = go(homeAt, homeAt + (k === 'left' ? -1 : 1), homeItems().length);
  } else if (view === 'shelf') {
    if (k === 'up' && shelfAt < 4) return toMenu();
    shelfAt = go(shelfAt, shelfAt + { left: -1, right: 1, up: -4, down: 4 }[k], state.shelf.length);
  } else if (view === 'library') {
    if (k === 'up' && gridAt < COLS) return toMenu();
    gridAt = go(gridAt, gridAt + { left: -1, right: 1, up: -COLS, down: COLS }[k], found().length);
  } else {
    if (k === 'up' && !rowAt) return toMenu();
    if (k === 'up' || k === 'down') rowAt = go(rowAt, rowAt + (k === 'up' ? -1 : 1), settings().length);
    else { const r = settings()[rowAt]; if (r.turn) { sound('move'); r.turn(k === 'left' ? -1 : 1); } }
  }
  render();
}
function inputSheet(k) {
  const n = sheet.search ? LETTERS.length : sheet.items.length;
  const step = (sheet.search ? { left: -1, right: 1, up: -10, down: 10 } : { up: -1, down: 1 })[k];
  if (step && n) { sheet.sel = (sheet.sel + step + n) % n; sound('move'); return sheet.search ? drawSearch() : drawPicker(); }
  if (k === 'ok') { sound('ok'); return sheet.search ? type(LETTERS[sheet.sel]) : sheet.items[sheet.sel] && sheet.items[sheet.sel].go(); }
  if (k === 'back' || k === 'left') { return sheet.search ? closeSheet() : sheetBack(); }
}

const KEYS = { ArrowUp: 'up', ArrowDown: 'down', ArrowLeft: 'left', ArrowRight: 'right', Enter: 'ok', Escape: 'back', Backspace: 'back', Tab: 'options' };
addEventListener('keydown', ev => {
  if (ev.ctrlKey || ev.altKey || ev.metaKey) return;
  if (pad) { pad = false; render(); }
  const letter = ev.key.length === 1, k = KEYS[ev.key];
  if (!booting && state && !state.running && !launching) {
    if (sheet && sheet.search && (letter || ev.key === 'Backspace' || ev.key === 'Enter')) {
      ev.preventDefault(); return type(ev.key === 'Backspace' ? 'Delete' : ev.key === 'Enter' ? 'Done' : ev.key);
    }
    if (!sheet && letter && ev.key !== ' ' && view !== 'settings') { ev.preventDefault(); open('library'); openSearch(); return type(ev.key); }
  }
  const key = k || (ev.key === ' ' ? 'ok' : booting && letter ? 'ok' : '');
  if (!key) return;
  ev.preventDefault();
  if (ev.repeat && !/up|down|left|right/.test(key)) return;
  input(key);
});
let wheelAt = 0;
addEventListener('wheel', ev => {
  const now = performance.now();
  if (now - wheelAt < 70 || inMenu) return;
  wheelAt = now;
  const down = ev.deltaY > 0;
  if (view === 'home' && !sheet) input(down ? 'right' : 'left');
  else if (sheet ? !sheet.search : down || (view === 'library' ? gridAt >= COLS : view === 'shelf' ? shelfAt > 3 : rowAt > 0)) input(down ? 'down' : 'up');
}, { passive: true });
addEventListener('contextmenu', ev => ev.preventDefault());
let idle;
const awake = () => { document.body.classList.remove('idle'); clearTimeout(idle); idle = setTimeout(() => document.body.classList.add('idle'), 2500); };
addEventListener('mousemove', awake); awake();
addEventListener('focus', () => { if (state && !state.running) post('rescan').then(refresh); });

// Fill the screen on the first key or click if the window didn't open that way.
function fill() {
  removeEventListener('keydown', fill); removeEventListener('click', fill);
  if (innerHeight >= screen.height - 2) return;
  document.documentElement.requestFullscreen().then(() => navigator.keyboard && navigator.keyboard.lock(['Escape'])).catch(() => {});
}
addEventListener('keydown', fill); addEventListener('click', fill);

// ---- controllers
const BUTTONS = { 0: 'ok', 1: 'back', 2: 'find', 3: 'options', 12: 'up', 13: 'down', 14: 'left', 15: 'right' };
const held = new Map();
function pollPads(now) {
  const down = new Set();
  for (const p of navigator.getGamepads()) {
    if (!p) continue;
    for (const i in BUTTONS) if (p.buttons[i] && p.buttons[i].pressed) down.add(BUTTONS[i]);
    if (p.axes[0] < -.6) down.add('left'); if (p.axes[0] > .6) down.add('right');
    if (p.axes[1] < -.6) down.add('up'); if (p.axes[1] > .6) down.add('down');
  }
  for (const k of held.keys()) if (!down.has(k)) held.delete(k);
  for (const k of down) {
    const first = !held.has(k);
    if (!first && (now < held.get(k) || !/up|down|left|right/.test(k))) continue;
    held.set(k, now + (first ? 380 : 100));
    if (first && !pad) { pad = true; render(); }
    if (document.hasFocus()) input(k);
  }
}

// ---- background: light creeping over a dark horizon
const cv = $('sky'), cx = cv.getContext('2d');
const still = matchMedia('(prefers-reduced-motion:reduce)').matches;
function sky(t) {
  const w = cv.width = Math.ceil(innerWidth / 2), h = cv.height = Math.ceil(innerHeight / 2), css = getComputedStyle(document.documentElement);
  const [a, b, light] = ['--sky', '--sky2', '--light'].map(v => css.getPropertyValue(v).trim());
  let g = cx.createLinearGradient(0, 0, 0, h);
  g.addColorStop(0, a); g.addColorStop(.85, b); g.addColorStop(1, b);
  cx.fillStyle = g; cx.fillRect(0, 0, w, h);
  const dawn = still ? 1 : 1 - Math.pow(1 - Math.min(1, Math.max(0, t - HIT) / 1900), 3);
  const R = w * 1.5, cy = h * (1.04 - .16 * dawn) + R, sun = w * (.5 + .28 * Math.sin(t / 14000));
  cx.globalCompositeOperation = 'lighter';
  for (const [r, o] of [[.55, .20], [.28, .22], [.1, .35]]) {
    const y = cy - Math.sqrt(R * R - (sun - w / 2) ** 2);
    g = cx.createRadialGradient(sun, y, 0, sun, y, w * r);
    g.addColorStop(0, light); g.addColorStop(1, 'transparent');
    cx.globalAlpha = o * dawn * (1 + .12 * Math.sin(t / 3100 + r * 9)); cx.fillStyle = g; cx.fillRect(0, 0, w, h);
  }
  cx.globalCompositeOperation = 'source-over'; cx.globalAlpha = 1;
  cx.beginPath(); cx.arc(w / 2, cy, R, 0, 7); cx.fillStyle = a; cx.fill();
  g = cx.createLinearGradient(sun - w * .5, 0, sun + w * .5, 0);
  g.addColorStop(0, 'transparent'); g.addColorStop(.5, light); g.addColorStop(1, 'transparent');
  cx.strokeStyle = g; cx.lineWidth = h / 330; cx.globalAlpha = .9 * dawn; cx.stroke(); cx.globalAlpha = 1;
}

// ---- launch animation: a star falls into the harbor, lights the horizon and rises over the name
const HIT = 850, BOOT = 3500;
const bv = document.querySelector('#boot canvas'), bx = bv.getContext('2d');
const sparks = Array.from({ length: 90 }, () => {
  const a = Math.PI * (1.08 + .84 * Math.random()), v = .15 + .6 * Math.random() ** 2;
  return { x: Math.cos(a) * v * 1.3, y: Math.sin(a) * v, r: .6 + 1.5 * Math.random(), life: 900 + 1300 * Math.random() };
});
const out = v => 1 - Math.pow(1 - Math.max(0, Math.min(1, v)), 3);
function glow(x, y, r, o, light) {
  if (r <= 0 || o <= 0) return;
  const g = bx.createRadialGradient(x, y, 0, x, y, r);
  g.addColorStop(0, '#fff'); g.addColorStop(.12, light); g.addColorStop(1, 'transparent');
  bx.globalAlpha = Math.min(1, o); bx.fillStyle = g; bx.fillRect(x - r, y - r, 2 * r, 2 * r);
}
function intro(t) {
  const w = innerWidth, h = innerHeight, u = Math.min(w / 100, h / 56.25), x = w / 2, sea = h * .9;
  if (bv.width !== w || bv.height !== h) { bv.width = w; bv.height = h; }
  const light = getComputedStyle(document.documentElement).getPropertyValue('--light').trim();
  bx.globalCompositeOperation = 'source-over'; bx.globalAlpha = 1; bx.clearRect(0, 0, w, h);
  bx.globalCompositeOperation = 'lighter';
  const path = p => [x - 62 * u * (1 - p), sea * p * p * .55 + sea * p * .45 - 3 * u * (1 - p)];
  if (t < HIT + 260) {
    const p = Math.min(1, t / HIT), tail = Math.max(0, (t - 260) / HIT);
    for (let i = 0; i < 46; i++) {
      const q = p - (p - tail) * i / 46, [a, b] = path(q);
      glow(a, b, u * 1.5 * (1 - i / 46), .5 * (1 - i / 46), light);
    }
    if (p < 1) glow(...path(p), u * 5, 1, light);
  }
  const s = t - HIT;
  if (s > 0) {
    glow(x, sea, u * (20 + 40 * out(s / 500)), .95 * (1 - out(s / 1000)), light);
    for (const d of [0, 170, 340]) {
      const k = out((s - d) / 1500);
      if (k <= 0 || k >= 1) continue;
      bx.globalAlpha = .75 * (1 - k); bx.strokeStyle = light; bx.lineWidth = u * .28 * (1 - k * .6);
      bx.beginPath(); bx.ellipse(x, sea, 58 * u * k, 7 * u * k, 0, 0, 7); bx.stroke();
    }
    bx.fillStyle = light;
    for (const p of sparks) {
      const k = s / p.life;
      if (k >= 1) continue;
      const f = 55 * u * out(k);
      bx.globalAlpha = 1 - k; bx.beginPath();
      bx.arc(x + p.x * f, sea + p.y * f + 9 * u * k * k, u * .13 * p.r, 0, 7); bx.fill();
    }
    const up = out((s - 150) / 1300);
    if (up > 0) glow(x, sea + (h / 2 - 9 * u - sea) * up, u * (6 + .5 * Math.sin(t / 180)), up, light);
  }
}
[...'Pocket Harbor'].forEach((c, i) => {
  const e = el('span', '', c === ' ' ? '\u00a0' : c);
  e.style.animationDelay = `${HIT + 450 + i * 45}ms,${HIT + 1500 + i * 45}ms`;
  document.querySelector('#boot b').append(e);
});

let painted = -99, t0 = null;
function frame(t) {
  if (t0 === null) t0 = t;
  if (!(state && state.running)) {
    pollPads(t);
    if (still ? painted < 0 : t - painted > (booting ? 15 : 40)) { painted = t; sky(t - t0); }
    if (booting && !still) intro(t - t0);
  }
  requestAnimationFrame(frame);
}
addEventListener('resize', () => sky(performance.now() - (t0 || 0)));

// ---- starting up
function endBoot() {
  if (!booting) return;
  booting = false;
  document.body.classList.remove('booting');
  arrive();
}
function arrive() {
  document.body.classList.add('arriving');
  let i = 0;
  for (const c of cards.home.values()) c.style.animationDelay = i++ * 70 + 'ms';
  setTimeout(() => document.body.classList.remove('arriving'), 1900);
}
document.body.classList.add('booting');
const tick = () => { $('clock').textContent = new Date().toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' }); };
tick(); setInterval(tick, 5000);
requestAnimationFrame(frame);
new EventSource('/api/alive'); // tells the app this window is open
refresh().then(() => sound('boot'));
setInterval(refresh, 1000);
setTimeout(endBoot, still ? 0 : BOOT);
