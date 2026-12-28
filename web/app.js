// The shell: navigation, message list, search, shortcuts and live updates.
import { desktop, h, icon, btn, $, api, when, whenLong, num, avatar, toast, oops, menu, closeMenu, dialog, ask, sure, debounce, mark, fill } from './util.js';
import { showConv, clearReader, forget, prefetch, readerKey, refreshConv } from './reader.js';
import { compose, composeFrom, composeWith } from './composer.js';
import { start as startAlerts, showNote, badge } from './alerts.js';
import { pickTime, soon, soonIn } from './later.js';
import { planner, plannerChanged, plannerKey, editTask, editWith } from './calendar.js';
import { wear, openThemes } from './skins.js';
import { assistant, tell, ready, restore, modelsChanged } from './assistant.js';
import { openSettings, jobsChanged, backupChanged, filesChanged } from './settings.js';

export const S = { boot: null, view: '1', filter: '', q: '', rows: [], next: 0, terms: [], sel: new Set(), all: false, cur: 0, open: 0, focus: -1, set: {} };
const DEF = { group: true, files: true, pane: 'right', density: 'cozy', theme: 'auto', images: 'ask', undo: 10, trusted: [], closed: [], searches: [], font: 'Plus Jakarta Sans', bg: '', glass: 25, soften: 0, skin: '', was: {} };
export const PICTURES = { mist: 'Misty hills', aurora: 'Aurora', dunes: 'Dunes', dusk: 'Dusk', pines: 'Pines', silk: 'Silk' };
export const BLENDS = { dawn: 'linear-gradient(135deg,#ffd9c0,#f4b6d2 45%,#a9c1f5)', lagoon: 'linear-gradient(135deg,#b8f0e0,#7cc4ea 55%,#7f8fe8)', meadow: 'linear-gradient(135deg,#f3f7c6,#a8dcae 55%,#5fb3a4)', plum: 'linear-gradient(135deg,#33206b,#8a3f8f 55%,#f08a7c)', night: 'linear-gradient(135deg,#0c1330,#23386e 55%,#3f7f96)', slate: 'linear-gradient(135deg,#dfe5ec,#aab7c6)' };
// backdrop turns the saved choice into CSS: a colour, blend:name, pic:name, or own:version for an uploaded picture.
export function backdrop(v) {
  const [kind, name] = (v || '').split(':');
  return kind === 'pic' && PICTURES[name] ? `url("bg/${name}.webp")` : kind === 'own' ? `url("api/background?v=${encodeURIComponent(name)}")` : kind === 'blend' && BLENDS[name] || (/^#[0-9a-f]{6}$/i.test(kind) ? `linear-gradient(${kind},${kind})` : '');
}
const VIRTUAL = { starred: ['Starred', 'star'], unread: ['Unread', 'mail'], all: ['All mail', 'all'] };
const PLAN = { calendar: ['Calendar', 'calendar'], tasks: ['Tasks', 'check'] };
export const planning = () => !!PLAN[S.view] && !S.q;
const KIND = { inbox: 'inbox', sent: 'send', drafts: 'drafts', outbox: 'outbox', archive: 'archive', spam: 'spam', trash: 'trash', snoozed: 'clock' };
const wide = matchMedia('(min-width: 1000px)');
const split = () => S.set.pane !== 'off' && wide.matches;
export const folder = id => S.boot.folders.find(f => f.id == id);
const el = {};

// ---- start-up ----
async function load() {
  S.boot = await api('boot');
  S.set = { ...DEF, ...S.boot.settings };
  look(); keepLook();
}
const keepLook = () => { const { theme, density, font, bg, glass, soften, pane, skin } = S.set; localStorage.setItem('look', JSON.stringify({ theme, density, font, bg, glass, soften, pane, skin })); };
// Segoe UI is on Windows only. Elsewhere Selawik, which Microsoft made to the same measure, stands in (see fonts.css).
export const fontStack = f => f === 'system' ? 'system-ui' : f === 'Segoe UI' ? 'Segoe' : `"${f}"`;
export function look() {
  const dark = S.set.theme === 'dark' || (S.set.theme === 'auto' && matchMedia('(prefers-color-scheme: dark)').matches);
  document.documentElement.dataset.theme = dark ? 'dark' : 'light';
  document.documentElement.dataset.density = S.set.density;
  const st = document.documentElement.style, pic = backdrop(S.set.bg);
  st.setProperty('--font', fontStack(S.set.font));
  document.documentElement.classList.toggle('glass', !!pic);
  wear(S.set.skin, dark, !!pic);
  // The thinner the panels, the more the picture is toned down, so text stays readable on anything.
  let bg = $('#bg'); if (!bg) { bg = h('div', { 'aria-hidden': 'true' }); bg.id = 'bg'; document.body.prepend(bg); }
  bake(bg, pic, dark);
  document.body.classList.toggle('split', split());
}
// bake draws the backdrop once, at window size, with its blur and toning, and once more as seen through
// the panels. The panels then show their part of that second picture and are really opaque, so scrolling
// and typing cost the browser the same as without a background.
let baked = '', baking = 0, bakedURLs = [];
async function bake(el, pic, dark) {
  const solid = 1 - S.set.glass / 100, veil = Math.max(0, ((dark ? .785 : .75) - solid) / (1 - solid || 1));
  const w = innerWidth, hh = innerHeight, k = Math.min(devicePixelRatio || 1, 2560 / Math.max(w, hh), 2), soft = S.set.soften;
  const want = [pic, veil.toFixed(3), soft, dark, w, hh, k].join('|');
  if (!pic || want === baked) return;
  baked = want; const id = ++baking, tone = dark ? '#14171c' : '#f3f6fb';
  el.style.backgroundColor = tone;
  const c = h('canvas', { width: Math.round(w * k), height: Math.round(hh * k) }), g = c.getContext('2d', { alpha: false });
  const src = pic.match(/^url\("(.+)"\)$/)?.[1];
  if (src) {
    const img = new Image(); img.src = src;
    try { await img.decode(); } catch { baked = ''; return; }
    if (id !== baking) return;
    const m = soft * 2 * k, s = Math.max((c.width + 2 * m) / img.width, (c.height + 2 * m) / img.height);
    if (soft) g.filter = `blur(${soft * k}px)`;
    g.drawImage(img, (c.width - img.width * s) / 2, (c.height - img.height * s) / 2, img.width * s, img.height * s);
    g.filter = 'none';
  } else {
    const p = [...pic.matchAll(/(#[0-9a-f]{6})(?: (\d+)%)?/gi)], r = (c.width + c.height) / 4;
    const f = g.createLinearGradient(c.width / 2 - r, c.height / 2 - r, c.width / 2 + r, c.height / 2 + r);
    p.forEach((x, i) => f.addColorStop(x[2] ? x[2] / 100 : i / (p.length - 1), x[1]));
    g.fillStyle = f; g.fillRect(0, 0, c.width, c.height);
  }
  const urls = [];
  for (const [alpha, colour] of [[veil, tone], [solid, dark ? '#1c2026' : '#ffffff']]) {
    g.globalAlpha = alpha; g.fillStyle = colour; g.fillRect(0, 0, c.width, c.height);
    const blob = await new Promise(r => c.toBlob(r, 'image/jpeg', .92));
    if (!blob) return;
    const url = URL.createObjectURL(blob), next = new Image(); next.src = url; urls.push(url); await next.decode().catch(() => { });
  }
  if (id !== baking) return urls.forEach(u => URL.revokeObjectURL(u));
  const st = document.documentElement.style;
  st.setProperty('--behind', `url("${urls[0]}")`); st.setProperty('--through', `url("${urls[1]}")`); st.setProperty('--vw', w + 'px'); st.setProperty('--vh', hh + 'px');
  bakedURLs.forEach(u => URL.revokeObjectURL(u)); bakedURLs = urls;
}
// Each panel shows the part of the picture that is behind it.
const panes = new Set(), align = () => panes.forEach(p => { const r = p.getBoundingClientRect(); p.style.setProperty('--x', -r.left - p.clientLeft + 'px'); p.style.setProperty('--y', -r.top - p.clientTop + 'px'); });
const watch = new ResizeObserver(align);
export const pane = e => { panes.forEach(p => { if (!p.isConnected && p !== e) { panes.delete(p); watch.unobserve(p); } }); e.classList.add('pane'); panes.add(e); watch.observe(e); return e; };
addEventListener('resize', debounce(look, 200));
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', look);
wide.addEventListener('change', () => { look(); measure(); });
export async function saveSettings(p) {
  Object.assign(S.set, p); look(); keepLook();
  await api('setting', S.set).catch(oops);
}

function shell() {
  el.q = h('input', { type: 'search', placeholder: 'Search mail', 'aria-label': 'Search mail', autocomplete: 'off', spellcheck: 'false' });
  el.q.id = 'q';
  el.quick = h('div.quick', { hidden: true });
  el.nav = h('nav.side', { 'aria-label': 'Folders' });
  el.rail = h('nav.rail', { 'aria-label': 'Mail, calendar and tasks' });
  el.bar = h('div.bar');
  el.scroll = h('div.scroll', { tabindex: '-1' });
  el.space = h('div.space', { role: 'list' });
  el.scroll.append(el.space);
  el.reader = h('section.reader', { 'aria-label': 'Message' });
  el.list = h('section.list', { 'aria-label': 'Messages' }, el.bar, el.scroll);
  el.plan = h('section.plan', { 'aria-label': 'Calendar', hidden: true });
  el.grip = h('div.grip', { 'aria-hidden': 'true' });
  el.sync = btn('sync', 'Check for new mail', () => { api('account', { do: 'sync', account: {} }).catch(oops); if (!S.boot.accounts.some(a => a.receive)) openSettings('accounts'); });
  $('#app').replaceChildren(
    h('header.top', {}, btn('menu', 'Folders', () => document.body.classList.toggle(innerWidth < 760 ? 'nav-open' : 'nav-min')),
      h('a.brand', { href: '#/f/1' }, h('img', { src: 'icon.svg', width: '30', height: '30', alt: '' }), h('span', {}, 'Mailroom')),
      h('form.find', { role: 'search', onsubmit: e => { e.preventDefault(); runSearch(); } }, icon('search'), el.q, btn('x', 'Clear search', clearSearch, 'clr'), btn('tune', 'Search options', advanced), el.quick),
      h('div.right', {}, el.sync, btn('ai', 'Assistant (i)', () => assistant()), btn('theme', 'Themes', openThemes), btn('gear', 'Settings', () => openSettings()))),
    h('div.body', {}, el.rail, el.nav, h('div.shade', { onclick: () => document.body.classList.remove('nav-open') }), h('main', {}, el.list, el.grip, el.reader, el.plan)));
  const w = localStorage.getItem('listw'); if (w) el.list.style.setProperty('--listw', w);
  el.grip.addEventListener('pointerdown', e => {
    el.grip.setPointerCapture(e.pointerId); document.body.classList.add('drag');
    const x0 = el.list.getBoundingClientRect().left;
    const mv = e => { el.list.style.setProperty('--listw', Math.max(300, Math.min(e.clientX - x0, innerWidth * .6)) + 'px'); };
    el.grip.addEventListener('pointermove', mv);
    el.grip.addEventListener('pointerup', () => { el.grip.removeEventListener('pointermove', mv); document.body.classList.remove('drag'); localStorage.setItem('listw', el.list.style.getPropertyValue('--listw')); }, { once: true });
  });
  el.scroll.addEventListener('scroll', paint, { passive: true });
  new ResizeObserver(measure).observe(el.scroll);
  [$('.top'), el.nav, $('main'), el.reader, el.plan, el.scroll].forEach(pane);
  searchBox();
}

// ---- folders ----
export function drawNav() {
  const b = S.boot, kids = {}, off = new Set(S.set.closed);
  for (const f of b.folders) (kids[f.parent] ||= []).push(f);
  const drop = (n, id) => {
    n.addEventListener('dragover', e => { if (e.dataTransfer.types.includes('x-mail')) { e.preventDefault(); n.classList.add('drop'); } });
    n.addEventListener('dragleave', () => n.classList.remove('drop'));
    n.addEventListener('drop', e => { e.preventDefault(); n.classList.remove('drop'); act('move', String(id), JSON.parse(e.dataTransfer.getData('x-mail'))); });
    return n;
  };
  const item = (f, d) => {
    const ks = kids[f.id] || [], shut = off.has(f.id);
    const n = f.kind === 'drafts' || f.kind === 'outbox' || f.kind === 'snoozed' ? f.total : f.kind === 'trash' || f.kind === 'sent' ? 0 : f.unread;
    const a = drop(h('a.nv', { href: '#/f/' + f.id, 'data-v': String(f.id), style: { '--d': d }, title: f.name + ' · ' + num(f.total) + ' messages', oncontextmenu: e => { e.preventDefault(); folderMenu({ x: e.clientX, y: e.clientY }, f); } },
      ks.length ? h('button.tw' + (shut ? '' : '.open'), { type: 'button', 'aria-label': (shut ? 'Expand ' : 'Collapse ') + f.name, onclick: e => { e.preventDefault(); e.stopPropagation(); shut ? off.delete(f.id) : off.add(f.id); saveSettings({ closed: [...off] }); drawNav(); } }, icon('right', 14)) : h('span.tw'),
      icon(KIND[f.kind] || 'folder'), h('span.grow', {}, f.name), n > 0 && h('b', {}, num(n)), btn('more', 'Options for ' + f.name, e => { e.preventDefault(); e.stopPropagation(); folderMenu(e.currentTarget, f); })), f.id);
    if (n > 0 && f.kind !== 'drafts' && f.kind !== 'snoozed') a.classList.add('has');
    return [a, shut ? [] : ks.map(k => item(k, d + 1))];
  };
  const by = k => b.folders.find(f => f.kind === k);
  const virt = v => h('a.nv', { href: '#/' + v, 'data-v': v }, h('span.tw'), icon(VIRTUAL[v][1]), h('span.grow', {}, VIRTUAL[v][0]));
  const custom = (kids[0] || []).filter(f => !f.kind);
  const top = el.nav.scrollTop;
  fill(el.nav, 
    h('button.new', { type: 'button', onclick: () => compose() }, icon('pen'), h('span', {}, 'Compose')),
    ...[item(by('inbox'), 0), virt('starred'), by('snoozed').total ? item(by('snoozed'), 0) : [], virt('unread'), item(by('drafts'), 0), item(by('sent'), 0), by('outbox').total ? item(by('outbox'), 0) : [], item(by('archive'), 0), virt('all'), item(by('spam'), 0), item(by('trash'), 0)].flat(9),
    S.set.searches.length > 0 && [h('div.nh', {}, h('span.grow', {}, 'Favourites')), S.set.searches.map(f => h('a.nv', { href: '#/search/' + encodeURIComponent(f.q), 'data-v': 'fav:' + f.q, title: f.q, oncontextmenu: e => { e.preventDefault(); favMenu({ x: e.clientX, y: e.clientY }, f); } },
      h('span.tw'), icon('search'), h('span.grow', {}, f.name), btn('more', 'Options for ' + f.name, e => { e.preventDefault(); e.stopPropagation(); favMenu(e.currentTarget, f); })))].flat(),
    h('div.nh.planner', {}, h('span.grow', {}, 'Planner')), ...Object.keys(PLAN).map(v => h('a.nv.planner' + (v === 'tasks' && b.tasksDue ? '.has' : ''), { href: '#/' + v, 'data-v': v }, h('span.tw'), icon(PLAN[v][1]), h('span.grow', {}, PLAN[v][0]), v === 'tasks' && b.tasksDue > 0 && h('b', { title: 'Due today or overdue' }, num(b.tasksDue)))),
    h('div.nh', {}, h('span.grow', {}, 'Folders'), btn('plus', 'New folder', () => newFolder(0))),
    ...custom.map(f => item(f, 0)).flat(9), !custom.length && h('p.nn', {}, 'Create folders to organize your mail.'),
    h('div.nh', {}, h('span.grow', {}, 'Labels'), btn('plus', 'New label', () => openSettings('labels'))),
    ...b.labels.map(l => h('a.nv', { href: '#/label/' + l.id, 'data-v': 'label:' + l.id }, h('span.tw'), h('span.dot', { style: { background: l.color } }), h('span.grow', {}, l.name))));
  el.nav.scrollTop = top;
  fill(el.rail, [['mail', 'Mail', '#/f/1', 'mail'], ...Object.keys(PLAN).map(v => [v, PLAN[v][0], '#/' + v, PLAN[v][1]])].map(([v, name, href, ic]) => h('a', { href, title: name, 'aria-label': name, 'data-v': v }, icon(ic, 22), v === 'tasks' && b.tasksDue > 0 && h('b', { title: 'Due today or overdue' }, num(b.tasksDue)))));
  markNav();
  const job = b.jobs.find(j => j.state === 'running');
  if (job) el.nav.append(h('button.job', { type: 'button', onclick: () => openSettings('import') }, h('span', {}, 'Importing ' + job.name), h('progress', { max: job.total || 1, value: job.done }), h('small', {}, `${num(job.done)} of ${num(job.total)}`)));
  if (b.backup.on && b.backup.error) el.nav.append(h('button.job.bad', { type: 'button', onclick: () => openSettings('backup') }, h('span', {}, 'Backup failed'), h('small', {}, b.backup.error)));
  if (b.away) el.nav.append(h('button.job', { type: 'button', onclick: () => openSettings('away') }, h('span', {}, 'Out-of-office reply is on'), h('small', {}, 'Change or turn off')));
  const syncing = b.accounts.some(a => a.syncing), bad = b.accounts.find(a => a.lastError);
  el.sync.classList.toggle('spin', syncing); el.sync.classList.toggle('bad', !!bad);
  el.sync.title = bad ? bad.email + ': ' + bad.lastError : syncing ? 'Checking for new mail' : 'Check for new mail';
  const un = by('inbox').unread;
  document.title = (un ? `(${num(un)}) ` : '') + title() + ' · Mailroom';
}
const markNav = () => { el.rail.querySelectorAll('a').forEach(a => a.classList.toggle('on', a.dataset.v === (planning() ? S.view : 'mail'))); el.nav.querySelectorAll('.nv').forEach(a => { const on = a.dataset.v === (S.q ? 'fav:' + S.q : S.view); a.classList.toggle('on', on); on ? a.setAttribute('aria-current', 'page') : a.removeAttribute('aria-current'); }); };
export const title = () => S.q ? fav(S.q)?.name || 'Search results' : (VIRTUAL[S.view] || PLAN[S.view])?.[0] || (S.view.startsWith('label:') ? S.boot.labels.find(l => 'label:' + l.id === S.view)?.name : folder(S.view)?.name) || 'Mail';
// Favourites are searches kept in the menu.
const fav = q => S.set.searches.find(f => f.q === q);
const setFavs = async l => { await saveSettings({ searches: l }); drawNav(); drawBar(); };
async function pin(q) {
  if (fav(q)) { const was = S.set.searches; await setFavs(was.filter(f => f.q !== q)); return toast('Removed from favourites.', 'Undo', () => setFavs(was)); }
  const name = await ask('Name this favourite', q, 'Pin'); if (!name) return;
  await setFavs([...S.set.searches, { name, q }]); toast('Pinned in the menu on the left.');
}
function favMenu(at, f) {
  const l = S.set.searches, i = l.indexOf(f), swap = d => { const n = [...l]; n[i] = l[i + d]; n[i + d] = f; setFavs(n); };
  menu(at, [{ text: 'Rename', icon: 'pen', run: async () => { const name = await ask('Rename favourite', f.name); if (name) setFavs(S.set.searches.map(x => x.q === f.q ? { ...x, name } : x)); } },
    i > 0 && { text: 'Move up', icon: 'up', run: () => swap(-1) }, i < l.length - 1 && { text: 'Move down', icon: 'down', run: () => swap(1) },
    { text: 'Create a rule from this…', icon: 'rule', run: () => ruleFrom(f.q) }, { text: 'Remove from favourites', icon: 'x', run: () => pin(f.q) }]);
}
export async function newFolder(parent) {
  const name = await ask(parent ? 'New folder in ' + folder(parent).name : 'New folder', '', 'Create');
  if (name) try { const r = await api('folder', { do: 'create', parent, name }); await refresh(); return r.id; } catch (e) { oops(e); }
}
function folderMenu(at, f) {
  const run = o => api('folder', { id: f.id, ...o }).then(refresh).catch(oops);
  menu(at, [
    { text: 'Mark all as read', icon: 'mailopen', run: () => api('act', { all: true, view: String(f.id), filter: 'unread', do: 'read' }).then(r => { toast(num(r.count) + ' marked as read.'); refresh(true); }).catch(oops) },
    f.kind !== 'outbox' && { text: 'New folder inside', icon: 'plus', run: () => newFolder(f.id) },
    !f.kind && { text: 'Rename', icon: 'pen', run: async () => { const name = await ask('Rename folder', f.name); if (name) run({ do: 'rename', name }); } },
    !f.kind && { text: 'Move to…', icon: 'folder', run: () => pickFolder(at, p => run({ do: 'move', parent: +p }), true) },
    !f.kind && { text: 'Delete folder', icon: 'trash', run: async () => { if (await sure('Delete "' + f.name + '"?', 'Everything in it, including subfolders, moves to Trash.', 'Delete folder')) { await run({ do: 'delete' }); if (S.view == f.id) location.hash = '#/f/1'; } } },
    { text: 'Export to PST', icon: 'dl', run: () => exportMail({ folder: f.id }) },
    (f.kind === 'trash' || f.kind === 'spam') && { text: 'Empty ' + f.name.toLowerCase(), icon: 'trash', run: () => empty(f) },
  ]);
}
async function empty(f) {
  if (await sure(`Empty ${f.name}?`, `${num(f.total)} messages will be deleted for good.`, 'Delete for good')) api('folder', { do: 'empty', id: f.id }).then(() => refresh(true)).catch(oops);
}
export function folderPath(f) { const p = [f.name]; while (f.parent && (f = folder(f.parent))) p.unshift(f.name); return p.join(' / '); }
export function pickFolder(at, run, root) {
  menu(at, [root && { text: '(top level)', icon: 'folder', run: () => run('0') }, ...S.boot.folders.filter(f => f.kind !== 'outbox' && f.kind !== 'snoozed').map(f => ({ text: folderPath(f), icon: KIND[f.kind] || 'folder', run: () => run(String(f.id)) })),
    !root && { text: 'New folder…', icon: 'plus', run: async () => { const id = await newFolder(0); if (id) run(String(id)); } }], { find: 'Move to folder' });
}
export function pickLabel(at, has, run) {
  menu(at, [...S.boot.labels.map(l => ({ text: l.name, color: l.color, checked: has.includes(l.id), run: () => run(l.name, !has.includes(l.id)) })),
    { text: 'New label…', icon: 'plus', run: async () => { const n = await ask('New label', '', 'Create'); if (n) run(n, true); } }], { find: 'Label as' });
}

// ---- message list ----
let rowH = 40, req = 0, busy = false;
const pool = new Map(), tail = h('div.more', { hidden: true }, 'Loading more…');
// Later pages are big and asked for long before the end, so fast scrolling does not run into it.
const AHEAD = 120;
const query = c => S.q ? `search?q=${encodeURIComponent(S.q)}&cursor=${c}` : `list?view=${S.view}&filter=${S.filter}&cursor=${c}`;
async function fetchList(keep) {
  if (planning()) return;
  const id = ++req;
  if (!keep) { S.rows = []; S.next = 0; S.sel.clear(); S.all = false; S.focus = -1; el.scroll.scrollTop = 0; el.list.classList.add('wait'); paint(); drawBar(); }
  try {
    const r = await api(query(0));
    if (id !== req) return;
    if (keep && S.rows.length > r.rows.length && r.next) {
      const by = x => S.set.group ? x.conv : x.id, ids = new Set(r.rows.map(by)), last = r.next;
      S.rows = [...r.rows, ...S.rows.filter(x => x.id < last && !ids.has(by(x)))];
    } else { S.rows = r.rows; S.next = r.next; }
    S.terms = r.terms || []; S.ms = r.ms;
  } catch (e) { if (id === req) oops(e); }
  if (id !== req) return;
  el.list.classList.remove('wait');
  if (S.cur) S.focus = S.rows.findIndex(r => r.id === S.cur);
  drawBar(); paint(true);
}
async function more() {
  if (busy || !S.next || el.list.classList.contains('wait')) return;
  busy = true; const id = req; let failed = false;
  try {
    const r = await api(query(S.next));
    if (id === req) { const seen = new Set(S.rows.map(x => S.set.group ? x.conv : x.id)); S.rows.push(...r.rows.filter(x => !seen.has(S.set.group ? x.conv : x.id))); S.next = r.next; drawBar(); }
  } catch (e) { oops(e); failed = true; }
  busy = false;
  // Painting asks for the next page if this one did not reach far enough, or if the list changed meanwhile.
  if (failed) setTimeout(paint, 5000); else paint();
}
function measure() {
  const three = el.scroll.clientWidth < 720;
  el.list.classList.toggle('stack', three);
  rowH = three ? { compact: 62, cozy: 76, roomy: 88 }[S.set.density] : { compact: 30, cozy: 40, roomy: 50 }[S.set.density];
  el.space.style.setProperty('--rh', rowH + 'px');
  paint(true);
}
export { measure };
// paint draws only the rows on screen, so a folder of any size scrolls smoothly.
function paint(fresh) {
  if (!S.boot || planning()) return;
  const n = S.rows.length;
  if (fresh === true) { pool.forEach(e => e.remove()); pool.clear(); }
  el.space.style.height = (n * rowH + (S.next ? 60 : 0)) + 'px';
  $('.none', el.scroll)?.remove();
  if (!n && !el.list.classList.contains('wait')) el.scroll.append(nothing());
  const a = Math.max(0, Math.floor(el.scroll.scrollTop / rowH) - 6), z = Math.min(n, Math.ceil((el.scroll.scrollTop + el.scroll.clientHeight) / rowH) + 6);
  const want = new Set();
  for (let i = a; i < z; i++) want.add(S.rows[i].id);
  for (const [id, e] of pool) if (!want.has(id)) { e.remove(); pool.delete(id); }
  for (let i = a; i < z; i++) {
    const r = S.rows[i]; let e = pool.get(r.id);
    if (!e) { e = row(r); pool.set(r.id, e); el.space.append(e); }
    e.style.transform = `translateY(${i * rowH}px)`;
    e.classList.toggle('sel', S.sel.has(r.id)); e.classList.toggle('open', r.conv === S.open); e.classList.toggle('foc', i === S.focus);
  }
  tail.style.transform = `translateY(${n * rowH}px)`; tail.hidden = !S.next || !n; if (tail.parentNode !== el.space) el.space.append(tail);
  if (S.next && z > n - AHEAD) more();
}
function nothing() {
  const total = S.boot.folders.reduce((a, f) => a + f.total, 0);
  if (!total && !S.q) return h('div.none.hello', {}, h('h2', {}, 'Welcome to Mailroom'), h('p', {}, 'Bring in your Outlook files, then add the account you want to send and receive with.'),
    h('div', {}, h('button.btn.primary', { type: 'button', onclick: () => openSettings('import') }, 'Import Outlook files'), h('button.btn', { type: 'button', onclick: () => openSettings('accounts') }, 'Add an account')));
  return h('div.none', {}, h('p', {}, S.q ? 'No mail matches this search.' : S.filter ? 'Nothing here matches the filter.' : 'Nothing in ' + title() + '.'),
    S.q && !/in:(anywhere|trash|spam)/.test(S.q) && h('button.btn', { type: 'button', onclick: () => { el.q.value = S.q + ' in:anywhere'; runSearch(); } }, 'Include Trash and Spam'),
    S.q && ready() && h('button.btn', { type: 'button', onclick: () => tell('Find mail for this: ' + S.q) }, icon('ai', 18), 'Ask the assistant'));
}
// writers names everyone in a conversation, whoever wrote this message first.
function writers(r) {
  const own = new Set(S.boot.accounts.map(a => a.email.toLowerCase()));
  const short = p => own.has(p.email.toLowerCase()) ? 'me' : !p.name || p.name.includes('@') ? p.email.split('@')[0] : (p.name.includes(',') ? p.name.split(',')[1] : p.name).trim().split(/\s+/)[0] || p.name;
  const l = [{ name: r.fromName, email: r.fromEmail }, ...r.people.filter(p => p.email.toLowerCase() !== r.fromEmail.toLowerCase())];
  return [...new Set(l.map(short))].join(', ');
}
function row(r) {
  const sent = r.folder === 3 || r.folder === 2 || r.folder === 4;
  const who = sent ? 'To: ' + (r.to || '(no recipient)') : r.people?.length > 1 ? writers(r) : r.fromName || r.fromEmail || '(unknown)';
  const labels = (r.labels || []).map(id => S.boot.labels.find(l => l.id === id)).filter(Boolean);
  const stop = f => e => { e.stopPropagation(); f(e); };
  const e = h('div.row' + (r.unread ? '.un' : ''), { role: 'listitem', draggable: true },
    h('label.ck', { onclick: e => e.stopPropagation() }, avatar(...(sent ? [r.to, ''] : [r.fromName, r.fromEmail]), 32, true), h('input', { type: 'checkbox', checked: S.sel.has(r.id), 'aria-label': 'Select ' + r.subject, onclick: e => { pick(r, e.shiftKey, e.target.checked); } })),
    h('button.st' + (r.starred ? '.on' : ''), { type: 'button', 'aria-label': r.starred ? 'Remove star' : 'Add star', onclick: stop(() => act('star', r.starred ? '0' : '1', [r.id])) }, icon('star', 18)),
    h('span.who', {}, ...mark(who, S.terms), r.count > 1 && h('i', {}, ' ' + r.count)),
    h('span.txt', {}, waiting(r), r.error && h('span.err', {}, 'Not sent'), r.importance === 2 && h('span.imp', { title: 'High importance' }, '!'),
      labels.map(l => h('span.lb', { style: { '--c': l.color } }, l.name)),
      S.q && r.folder !== 1 && folder(r.folder) && h('span.fo', {}, folder(r.folder).name),
      r.inFile && h('span.fo.inf', { title: 'Found in ' + r.inFile }, icon('clip', 13), r.inFile),
      h('span.sub', {}, ...mark(r.subject || '(no subject)', S.terms)), h('span.sn', {}, ...mark(r.error || r.snippet, S.terms))),
    h('span.mk', {}, r.replied && icon('reply', 15), r.forwarded && icon('forward', 15), r.files > 0 && icon('clip', 16)),
    h('time', { title: r.pin ? 'Written ' + whenLong(r.date) : null }, when(r.pin ? r.at : r.date)),
    h('span.quickbar', {}, btn('archive', 'Archive', stop(() => act('move', '5', [r.id]))), CANSNOOZE(r) && btn('clock', r.folder === 8 ? 'Change the time (b)' : 'Snooze (b)', stop(e => snoozeMenu(e.currentTarget || e.target.closest('button'), [r.id], r))), btn('trash', 'Delete', stop(() => del([r.id]))), btn(r.unread ? 'mailopen' : 'mail', r.unread ? 'Mark as read' : 'Mark as unread', stop(() => act(r.unread ? 'read' : 'unread', '', [r.id])))));
  e.addEventListener('click', ev => {
    if (ev.ctrlKey || ev.metaKey) return pick(r, false, !S.sel.has(r.id));
    if (ev.shiftKey) { getSelection()?.removeAllRanges(); return pick(r, true, true); }
    open(r);
  });
  let t;
  e.addEventListener('pointerenter', () => { t = setTimeout(() => r.folder !== 2 && prefetch(r), 60); });
  e.addEventListener('pointerleave', () => clearTimeout(t));
  e.addEventListener('contextmenu', ev => { ev.preventDefault(); rowMenu({ x: ev.clientX, y: ev.clientY }, r); });
  e.addEventListener('dragstart', ev => {
    const ids = S.sel.has(r.id) ? [...S.sel] : [r.id];
    ev.dataTransfer.setData('x-mail', JSON.stringify(ids)); ev.dataTransfer.effectAllowed = 'move';
    const g = h('div.ghost', {}, num(ids.length) + (ids.length === 1 ? ' conversation' : ' conversations')); document.body.append(g);
    ev.dataTransfer.setDragImage(g, -8, -8); setTimeout(() => g.remove());
  });
  return e;
}
let anchor = -1;
function pick(r, range, on) {
  const i = S.rows.indexOf(r); S.all = false;
  if (range && anchor >= 0) for (let k = Math.min(i, anchor); k <= Math.max(i, anchor); k++) S.sel.add(S.rows[k].id);
  else on ? S.sel.add(r.id) : S.sel.delete(r.id);
  anchor = i; S.focus = i; drawBar(); paint(true);
}
// waiting tells why a message is where it is, or when something will happen to it.
function waiting(r) {
  if (r.pin === 'noreply') return h('span.fo.wait', {}, icon('clock', 13), 'No reply yet');
  if (r.pin) return h('span.fo.wait', {}, icon('clock', 13), 'Snoozed');
  if (!r.at) return null;
  const d = new Date(r.at * 1000);
  return h('span.fo.wait', {}, icon('clock', 13), r.folder === 4 ? 'Goes out ' + soonIn(d) : r.folder === 3 ? 'Reminder ' + soonIn(d) : soon(d));
}
const CANSNOOZE = r => ![2, 3, 4].includes(r.folder) || r.pin === 'noreply';
export function snoozeMenu(at, ids, r) {
  if (r?.pin === 'noreply') return pickTime(at, 'Remind me again', t => remind(ids[0], t), { ok: 'Remind me', more: [{ text: 'Stop waiting for a reply', icon: 'x', run: () => remind(ids[0], 0) }] });
  pickTime(at, 'Snooze until', t => act('snooze', String(t), ids), { first: [r?.folder === 8 && { text: 'Bring back now', icon: 'inbox', run: () => act('unsnooze', '', ids) }] });
}
export async function remind(id, at) {
  try { await api('act', { ids: [id], do: 'remind', value: String(at) }); toast(at ? 'You will hear about it if nobody replies by ' + soonIn(new Date(at * 1000)) + '.' : 'No longer waiting for a reply.'); refresh(true); } catch (e) { oops(e); }
}
function rowMenu(at, r) {
  const ids = S.sel.has(r.id) ? [...S.sel] : [r.id], one = ids.length === 1;
  menu(at, [
    one && r.folder !== 2 && { text: 'Reply', icon: 'reply', run: () => composeFrom('reply', r.id) }, one && r.folder !== 2 && { text: 'Reply all', icon: 'replyall', run: () => composeFrom('all', r.id) }, one && r.folder !== 2 && { text: 'Forward', icon: 'forward', run: () => composeFrom('forward', r.id) },
    one && { sep: 1 },
    { text: r.unread ? 'Mark as read' : 'Mark as unread', icon: r.unread ? 'mailopen' : 'mail', run: () => act(r.unread ? 'read' : 'unread', '', ids) },
    { text: 'Move to…', icon: 'folder', run: () => pickFolder(at, f => act('move', f, ids)) }, { text: 'Label as…', icon: 'label', run: () => pickLabel(at, r.labels || [], (n, on) => act(on ? 'label' : 'unlabel', n, ids)) },
    one && { text: 'Make a task…', icon: 'check', run: () => fromMail(r.id, 'task') }, one && { text: 'Make an event…', icon: 'calendar', run: () => fromMail(r.id, 'event') },
    { text: 'Archive', icon: 'archive', run: () => act('move', '5', ids) }, CANSNOOZE(r) && { text: r.pin === 'noreply' ? 'Reply reminder…' : 'Snooze…', icon: 'clock', run: () => snoozeMenu(at, ids, r) }, { text: 'Delete', icon: 'trash', run: () => del(ids) }, { text: 'Export to PST', icon: 'dl', run: () => exportMail(chosen(ids)) }, { sep: 1 },
    one && r.fromEmail && { text: 'Find mail from ' + (r.fromName || r.fromEmail), icon: 'search', run: () => { el.q.value = 'from:' + r.fromEmail + ' '; runSearch(); } },
    one && r.fromEmail && { text: 'Create a rule from this…', icon: 'rule', run: () => openSettings('rules', { from: r.fromEmail, name: r.fromName }) },
  ]);
}
function drawBar() {
  if (planning()) return;
  const n = S.sel.size, f = folder(S.view), some = n > 0;
  const box = h('input', { type: 'checkbox', 'aria-label': 'Select all', checked: some && n === S.rows.length, onclick: () => { some ? S.sel.clear() : S.rows.forEach(r => S.sel.add(r.id)); S.all = false; drawBar(); paint(true); } });
  box.indeterminate = some && n < S.rows.length;
  const ids = () => [...S.sel], sel = S.rows.filter(r => S.sel.has(r.id)), unread = sel.some(r => r.unread);
  const has = sel.length ? (sel[0].labels || []).filter(l => sel.every(r => r.labels?.includes(l))) : [];
  const total = S.q || !f ? '' : S.filter ? '' : num(f.total) + (f.total === 1 ? ' message' : ' messages');
  el.bar.replaceChildren(...[h('label.ck', {}, box), ...(some ? [
    h('span.cnt', {}, S.all ? 'All selected' : num(n) + ' selected'),
    btn('archive', 'Archive', () => act('move', '5', ids())), btn('trash', S.view === '7' ? 'Delete for good' : 'Delete', () => del(ids())), btn('spam', S.view === '6' ? 'Not spam' : 'Report spam', () => act('move', S.view === '6' ? '1' : '6', ids())),
    btn(unread ? 'mailopen' : 'mail', unread ? 'Mark as read' : 'Mark as unread', () => act(unread ? 'read' : 'unread', '', ids())), sel.some(CANSNOOZE) && btn('clock', 'Snooze (b)', e => snoozeMenu(e.currentTarget, ids(), sel[0])), btn('folder', 'Move to', e => pickFolder(e.currentTarget, v => act('move', v, ids()))), btn('label', 'Label', e => pickLabel(e.currentTarget, has, (l, on) => act(on ? 'label' : 'unlabel', l, ids()))), btn('dl', 'Export to PST', () => exportMail(chosen(ids()))),
  ] : [h('h1', {}, title()), h('span.cnt' + (S.q ? '' : '.tot'), {}, S.q ? (S.ms != null ? `${S.rows.length}${S.next ? '+' : ''} found in ${S.ms < 10 ? S.ms.toFixed(1) : Math.round(S.ms)} ms${S.boot.filesLeft > 20 ? ' · attachments still being read' : ''}` : '') : total), h('span.grow'), S.q && h('button.chip.mkrule' + (fav(S.q) ? '.on' : ''), { type: 'button', 'aria-pressed': String(!!fav(S.q)), title: fav(S.q) ? 'Remove from favourites' : 'Keep this search in the menu', onclick: () => pin(S.q) }, icon('star', 16), h('span', {}, fav(S.q) ? 'Pinned' : 'Pin')), S.q && h('button.chip.mkrule', { type: 'button', title: 'Do this automatically with new mail like this', onclick: () => ruleFrom(S.q) }, icon('rule', 16), h('span', {}, 'Create rule')),
    S.q && S.rows.length > 0 && btn('dl', 'Export everything found to PST', () => exportMail({ all: true, q: S.q })),
    (S.view === '7' || S.view === '6') && !S.q && f.total > 0 && h('button.link', { type: 'button', onclick: () => empty(f) }, 'Empty ' + f.name),
    !S.q && ['', 'unread', 'files'].map(v => h('button.chip' + (S.filter === v ? '.on' : ''), { type: 'button', 'aria-pressed': String(S.filter === v), onclick: () => { S.filter = v; fetchList(); } }, { '': 'All', unread: 'Unread', files: 'Attachments' }[v]))])].flat().filter(Boolean));
  $('.allbar', el.list)?.remove();
  if (some && n === S.rows.length && S.next) el.bar.after(h('div.allbar', {}, S.all ? 'Every message here is selected. ' : `The ${num(n)} loaded conversations are selected. `, h('button.link', { type: 'button', onclick: () => { S.all = !S.all; if (!S.all) S.sel.clear(); drawBar(); paint(true); } }, S.all ? 'Clear selection' : S.q ? 'Select everything that matches' : 'Select everything in ' + title())));
}

// ---- actions ----
let lastUndo;
const LEAVES = v => !(S.q || VIRTUAL[S.view] && v !== '7' && v !== '6' || S.view.startsWith('label:') && v !== '7');
// chosen says which messages are meant by the selected rows, the way the server wants to hear it.
const chosen = (ids, all = S.all && ids.length === S.sel.size) => all ? { all: true, q: S.q, view: S.view, filter: S.filter } : { ids, conv: S.set.group, view: S.q || VIRTUAL[S.view] || S.view.startsWith('label:') ? '' : S.view };
export async function exportMail(what) {
  try { S.boot.exports = await api('export', what); toast('Export started. You can keep working.', 'Show', () => openSettings('import')); } catch (e) { oops(e); }
}
export async function act(what, value, ids, quiet) {
  if (!ids.length) return;
  const all = S.all && ids.length === S.sel.size, set = new Set(ids);
  if (all && !await sure('Apply to everything?', 'This changes every message in ' + title() + ', including those not loaded yet.', 'Apply')) return;
  // Show the result at once; the server catches up behind.
  const gone = (what === 'move' && value !== S.view && LEAVES(value)) || what === 'delete' || (what === 'snooze' && S.view !== '8' && LEAVES('8')) || (what === 'unsnooze' && S.view === '8');
  const at = S.rows.findIndex(r => set.has(r.id));
  const openGone = gone && S.rows.some(r => set.has(r.id) && r.conv === S.open);
  for (const r of S.rows) if (set.has(r.id)) {
    if (what === 'read') r.unread = false; if (what === 'unread') r.unread = true; if (what === 'star') r.starred = value === '1';
    if (what === 'move' && !gone) r.folder = +value; if (what === 'snooze') { r.at = +value; if (!gone) r.folder = 8; }
    if (what === 'label' || what === 'unlabel') { const l = S.boot.labels.find(l => l.name === value); if (l) r.labels = what === 'label' ? [...new Set([...(r.labels || []), l.id])] : (r.labels || []).filter(x => x !== l.id); }
    forget(r.conv);
  }
  if (gone) { S.rows = S.rows.filter(r => !set.has(r.id)); S.sel.clear(); S.all = false; }
  paint(true); drawBar();
  if (openGone) { const n = S.rows[Math.min(at, S.rows.length - 1)]; split() && n && S.set.advance !== false ? open(n) : closeConv(); }
  try {
    const r = await api('act', { ...chosen(ids, all), do: what, value: value || '' });
    if (what === 'label') await refresh(); else counts();
    if (all) fetchList();
    lastUndo = r.undo?.length ? r.undo : null;
    if (!quiet && (gone || what === 'move' || what === 'snooze' || all)) {
      const f = what === 'move' && folder(value), k = ids.length === 1 ? 'Conversation' : num(all ? r.count : ids.length) + ' conversations';
      if (what === 'snooze' && !r.count) { toast('Only received mail can be snoozed.'); return fetchList(true); }
      toast(what === 'delete' ? k + ' deleted for good.' : what === 'snooze' ? `${k} snoozed until ${soonIn(new Date(value * 1000))}.` : what === 'unsnooze' ? k + ' moved back.' : f ? `${k} moved to ${f.name}.` : num(r.count) + ' messages updated.', lastUndo && 'Undo', undo);
    }
  } catch (e) { oops(e); fetchList(true); }
}
async function undo() {
  if (!lastUndo) return;
  const u = lastUndo; lastUndo = null;
  try { await api('undo', u); toast('Undone.'); refresh(true); } catch (e) { oops(e); }
}
export async function del(ids) {
  if (S.view === '7' || S.view === '6' || S.view === '2') {
    if (S.view !== '2' && !await sure('Delete for good?', `${ids.length === 1 ? 'This conversation' : num(ids.length) + ' conversations'} cannot be recovered afterwards.`, 'Delete for good')) return;
    return S.view === '2' ? act('move', '7', ids) : act('delete', '', ids);
  }
  act('move', '7', ids);
}
const counts = debounce(async () => { try { await load(); badge(); drawNav(); drawBar(); modelsChanged(); } catch { } }, 150);
export async function refresh(list) { await load(); badge(); drawNav(); if (list) { forget(); await fetchList(true); } }
const mailChanged = debounce(() => { forget(); refresh(true).then(() => refreshConv(el.reader, S.view)).catch(() => { }); }, 250);

// ---- opening ----
export async function open(r) {
  S.focus = S.rows.indexOf(r);
  if (r.folder === 2) { composeFrom('draft', r.id); paint(); return; }
  const back = !S.open;
  S.cur = r.id; S.open = r.conv;
  document.body.classList.add('reading');
  if (!split() && back) history.pushState({ conv: 1 }, '');
  paint();
  const was = r.unread;
  await showConv(el.reader, r, S.view);
  if (was && S.open === r.conv) act('read', '', [r.id], true);
  const n = S.rows[S.focus + 1]; if (n && n.folder !== 2) prefetch(n);
}
export function closeConv(pop) {
  if (!S.open) return;
  S.open = 0; S.cur = 0; document.body.classList.remove('reading'); clearReader(el.reader); paint();
  if (!split() && !pop && history.state?.conv) history.back();
}
addEventListener('popstate', () => { if (S.open && !split()) closeConv(true); });
export function step(d) {
  const i = Math.max(0, Math.min(S.rows.length - 1, S.focus + d)), r = S.rows[i];
  if (!r) return;
  S.focus = i;
  const y = i * rowH;
  if (y < el.scroll.scrollTop) el.scroll.scrollTop = y; else if (y + rowH > el.scroll.scrollTop + el.scroll.clientHeight) el.scroll.scrollTop = y + rowH - el.scroll.clientHeight;
  if ((split() || S.open) && r.folder !== 2) openSoon(r); paint();
}
const openSoon = debounce(r => open(r), 40);

// ---- search ----
function searchBox() {
  let pickd = -1, seq = 0;
  const show = debounce(async () => {
    const q = el.q.value, id = ++seq;
    if (q.trim().length < 2) { el.quick.hidden = true; return; }
    let r; try { r = await api('search?quick=1&q=' + encodeURIComponent(q)); } catch { return; }
    if (id !== seq || document.activeElement !== el.q) return;
    pickd = -1; el.quick.hidden = false;
    fill(el.quick, ...r.rows.map(x => h('button.qr', { type: 'button', onclick: () => { hideQuick(); quickOpen(x, q); } }, avatar(x.fromName, x.fromEmail, 30),
      h('span.grow', {}, h('b', {}, ...mark(x.subject || '(no subject)', r.terms)), h('small', {}, ...mark((x.fromName || x.fromEmail) + ' · ' + x.snippet, r.terms))), x.files > 0 && icon('clip', 15), h('time', {}, when(x.date)))),
      ready() && q.trim().includes(' ') && h('button.qr', { type: 'button', onclick: () => askInstead(q) }, icon('ai', 18), h('span.grow', {}, 'Ask the assistant')),
      h('button.qr.all', { type: 'submit' }, icon('search', 18), r.rows.length ? `All results for "${q.trim()}"` : 'No matches so far', h('time', {}, r.ms < 10 ? r.ms.toFixed(1) + ' ms' : Math.round(r.ms) + ' ms')));
  }, 50);
  el.q.addEventListener('input', () => { el.q.form.classList.toggle('has', !!el.q.value); show(); });
  el.q.addEventListener('focus', () => el.q.value && el.q.value !== S.q && show());
  el.q.addEventListener('keydown', e => {
    e.stopPropagation();
    const bs = [...el.quick.querySelectorAll('.qr')];
    if (e.key === 'Escape') { if (!el.quick.hidden) hideQuick(); else { clearSearch(); el.q.blur(); } }
    else if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && !el.quick.hidden) { e.preventDefault(); bs[pickd]?.classList.remove('on'); pickd = (pickd + (e.key === 'ArrowDown' ? 1 : -1) + bs.length) % bs.length; bs[pickd].classList.add('on'); }
    else if (e.key === 'Enter' && !el.quick.hidden && pickd >= 0) { e.preventDefault(); bs[pickd].click(); }
  });
  document.addEventListener('pointerdown', e => { if (!el.q.form.contains(e.target)) hideQuick(); });
  function hideQuick() { seq++; el.quick.hidden = true; }
  S.hideQuick = hideQuick;
}
const askInstead = q => { S.hideQuick(); if (!S.q) clearSearch(); else el.q.value = S.q; tell(q.trim()); };
async function quickOpen(x, q) { S.skip = x; location.hash = '#/search/' + encodeURIComponent(q.trim()); }
function runSearch() { S.hideQuick(); const q = el.q.value.trim(); el.q.blur(); if (!q) return clearSearch(); const t = '#/search/' + encodeURIComponent(q); if (location.hash === t) fetchList(); else location.hash = t; }
function clearSearch() { el.q.value = ''; el.q.form.classList.remove('has'); S.hideQuick(); if (S.q) location.hash = S.last || '#/f/1'; }
// ruleFrom opens the rule editor with the search turned into conditions.
async function ruleFrom(q) {
  try { const r = await api('rule/from?q=' + encodeURIComponent(q)); openSettings('rules', { search: q, ...r }); } catch (e) { oops(e); }
}
function advanced() {
  S.hideQuick();
  const f = {};
  const inp = (k, label, p = {}) => h('label.fld', {}, h('span', {}, label), f[k] = h('input', p));
  const sel = (k, label, o) => h('label.fld', {}, h('span', {}, label), f[k] = h('select', {}, o.map(([v, t]) => h('option', { value: v }, t))));
  const val = v => /[\s;]/.test(v) ? `"${v}"` : v, vals = v => v.split(';').map(x => val(x.trim())).filter(Boolean).join(';'), who = { placeholder: 'Separate people with ;' };
  dialog('Search options', h('div.form', {}, inp('from', 'From', who), inp('to', 'To', who), inp('subject', 'Subject'), inp('has', 'Has the words'), inp('not', "Doesn't have"),
    sel('in', 'Folder', [['', 'Everywhere except Trash and Spam'], ['anywhere', 'Everywhere'], ...S.boot.folders.map(x => [x.name, folderPath(x)])]), sel('label', 'Label', [['', 'Any'], ...S.boot.labels.map(l => [l.name, l.name])]),
    inp('after', 'From date', { type: 'date' }), inp('before', 'Before date', { type: 'date' }), inp('larger', 'Larger than (MB)', { type: 'number', min: '0' }),
    h('div.fld', {}, h('span'), h('span', {}, h('label.cb', {}, f.att = h('input', { type: 'checkbox' }), 'Has attachment'), h('label.cb', {}, f.un = h('input', { type: 'checkbox' }), 'Unread only')))),
    [{ text: 'Create rule', run: () => { const q = text(); if (!q) { toast('Fill in what the rule should look for.'); return false; } setTimeout(() => ruleFrom(q)); } }, { text: 'Cancel' }, { text: 'Search', primary: true, run: () => { el.q.value = text(); el.q.form.classList.add('has'); runSearch(); } }]);
  function text() {
    const o = []; for (const k of ['from', 'to', 'subject', 'in', 'label', 'after', 'before']) { const v = f[k].value.trim(), t = k === 'from' || k === 'to' ? vals(v) : v && val(v); if (t) o.push(k + ':' + t); }
    if (f.larger.value) o.push('larger:' + f.larger.value + 'M'); if (f.att.checked) o.push('has:attachment'); if (f.un.checked) o.push('is:unread');
    for (const w of f.not.value.split(/\s+/).filter(Boolean)) o.push('-' + w); if (f.has.value.trim()) o.push(f.has.value.trim());
    return o.join(' ');
  }
}

// ---- routes ----
function goTo(hash) { if (location.hash === hash) route(); else location.hash = hash; }
export { goTo };
// fromMail turns a message into a task or an event.
export async function fromMail(id, what) {
  try { const m = await api('msg/' + id), title = (m.subject || '').replace(/^((re|fw|fwd|aw|wg)\s*:\s*)+/i, ''); what === 'task' ? editTask({ id: 0, title, due: '', notes: '', mail: id }) : editWith({ title, guests: [] }); } catch (e) { oops(e); }
}
// arrive handles what brought the user here from outside: a mailto link, something shared, the app's shortcuts.
function arrive() {
  const p = new URLSearchParams(location.search);
  if (![...p].length) return;
  history.replaceState(null, '', location.pathname + location.hash);
  bring(p);
}
function bring(p) {
  const text = t => t.split(/\r?\n/).map(l => `<div>${l.replace(/[&<>]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' })[c]) || '<br>'}</div>`).join('');
  const people = v => (v || '').split(/[,;]/).map(x => ({ name: '', email: x.trim() })).filter(x => x.email);
  if (p.get('mailto')) {
    const [, to, q] = p.get('mailto').match(/^mailto:([^?]*)\??(.*)$/i) || [], a = new URLSearchParams((q || '').replace(/\+/g, '%2B')), get = k => [...a].find(([n]) => n.toLowerCase() === k)?.[1] || '';
    let who = to || ''; try { who = decodeURIComponent(who); } catch { }
    composeWith({ to: [...people(who), ...people(get('to')), ...people(get('cc')).map(x => ({ ...x, type: 'cc' })), ...people(get('bcc')).map(x => ({ ...x, type: 'bcc' }))].map(x => ({ type: 'to', ...x })), subject: get('subject') }, text(get('body')));
  } else if (p.get('text') || p.get('link') || p.get('title')) composeWith({ subject: p.get('title') || '' }, text([p.get('text'), p.get('link')].filter(Boolean).join('\n')));
  else if (p.get('compose')) compose();
}
// The desktop app hands over links and clicks on its notifications.
function fromDesktop() {
  desktop?.onOpen(o => o.go ? goTo(o.go) : bring(new URLSearchParams(o)));
  desktop?.ready();
}
function route() {
  const [, a, ...b] = location.hash.split('/'), rest = b.join('/');
  document.body.classList.remove('nav-open'); closeMenu();
  if (a === 'settings') { history.replaceState(null, '', S.last || '#/f/1'); if (!S.rows.length && !planning()) route(); openSettings(b[0] || 'general'); return; }
  if (a === 'm') { // one message, from an alert
    history.replaceState(null, '', S.last || '#/f/1');
    api('row/' + b[0]).then(r => { S.skip = r; const to = '#/f/' + r.folder; if (S.view === String(r.folder) && !S.q && S.rows.length) { S.skip = null; open(S.rows.find(x => x.conv === r.conv) || r); } else goTo(to); }).catch(() => { toast('This message is no longer here.'); route(); });
    return;
  }
  const old = S.view + '\n' + S.q;
  if (a === 'search' && rest) { S.q = decodeURIComponent(rest); el.q.value = S.q; el.q.form.classList.add('has'); S.view = 'all'; }
  else { S.q = ''; el.q.value = ''; el.q.form.classList.remove('has'); S.view = a === 'f' && folder(b[0]) ? b[0] : a === 'label' ? 'label:' + b[0] : VIRTUAL[a] || PLAN[a] ? a : '1'; S.last = location.hash; }
  const plan = planning(); document.body.classList.toggle('planning', plan); el.plan.hidden = !plan;
  if (plan) { closeConv(true); S.sel.clear(); S.rows = []; S.focus = -1; paint(true); planner(el.plan, S.view, rest); markNav(); document.title = title() + ' · Mailroom'; return; }
  if (old !== S.view + '\n' + S.q || !S.rows.length) { S.filter = ''; closeConv(true); fetchList().then(() => { if (S.skip) { const x = S.rows.find(r => r.conv === S.skip.conv) || S.skip; S.skip = null; open(x); } }); }
  markNav(); document.title = title() + ' · Mailroom';
}
addEventListener('hashchange', route);

// ---- keyboard ----
export const KEYS = [['c', 'Compose'], ['/', 'Search'], ['j or ↓', 'Next conversation'], ['k or ↑', 'Previous conversation'], ['Enter or o', 'Open'], ['u or Esc', 'Back to list'], ['r', 'Reply'], ['a', 'Reply all'], ['f', 'Forward'], ['e', 'Archive'], ['b', 'Snooze'], ['# or Delete', 'Delete'], ['!', 'Report spam'], ['s', 'Star'], ['x', 'Select'], ['Shift+U', 'Mark as unread'], ['Shift+I', 'Mark as read'], ['v', 'Move to folder'], ['l', 'Label'], ['z', 'Undo'], ['i', 'Assistant'], ['g then i, s, d, t, a', 'Inbox, starred, drafts, sent, all mail'], ['g then c, k', 'Calendar, tasks'], ['m, w, d, a, t, n', 'In the calendar: month, week, day, agenda, today, new event'], ['Ctrl+Enter', 'Send'], ['?', 'Show shortcuts']];
let g = 0;
export function key(e) {
  if (e.ctrlKey || e.metaKey || e.altKey || document.querySelector('dialog[open]')) return;
  const t = e.target; if (t?.closest?.('input,textarea,select,[contenteditable=true]') && t.type !== 'checkbox') return;
  if (planning() && Date.now() - g > 900 && plannerKey(e.key)) { e.preventDefault(); return; }
  const r = S.rows[S.focus], ids = S.sel.size ? [...S.sel] : r ? [r.id] : [], at = S.open ? $('.rbar') || el.bar : el.bar;
  const k = e.key;
  if (Date.now() - g < 900) { g = 0; const to = { i: 'f/1', s: 'starred', d: 'f/2', t: 'f/3', a: 'all', c: 'calendar', k: 'tasks' }[k]; if (to) { location.hash = '#/' + to; e.preventDefault(); } return; }
  const run = { c: () => compose(), '/': () => { el.q.focus(); el.q.select(); }, j: () => step(1), k: () => step(-1), ArrowDown: () => step(1), ArrowUp: () => step(-1), Enter: () => r && open(r), o: () => r && open(r), u: () => closeConv(), Escape: () => S.sel.size ? (S.sel.clear(), drawBar(), paint(true)) : closeConv(),
    e: () => act('move', '5', ids), '#': () => ids.length && del(ids), Delete: () => ids.length && del(ids), '!': () => act('move', '6', ids), s: () => r && act('star', r.starred ? '0' : '1', [r.id]), x: () => r && pick(r, false, !S.sel.has(r.id)), U: () => act('unread', '', ids), I: () => act('read', '', ids),
    b: () => ids.length && r && CANSNOOZE(r) && snoozeMenu(at, ids, r), v: () => ids.length && pickFolder(at, f => act('move', f, ids)), l: () => ids.length && pickLabel(at, r?.labels || [], (n, on) => act(on ? 'label' : 'unlabel', n, ids)), z: undo, i: () => assistant(true), g: () => { g = Date.now(); }, '?': () => openSettings('keys'),
    r: () => readerKey('reply'), a: () => readerKey('all'), f: () => readerKey('forward') }[k];
  if (run) { if (t?.closest?.('button,a') && k === 'Enter') return; e.preventDefault(); run(); }
}
document.addEventListener('keydown', key);

// ---- live updates ----
function live() {
  const es = new EventSource('api/events');
  let lost = false;
  es.onopen = () => { if (lost) { lost = false; mailChanged(); } };
  es.onerror = () => { lost = true; };
  es.onmessage = m => {
    const { kind, data } = JSON.parse(m.data);
    if (kind === 'mail') { mailChanged(); if (data?.new) toast(data.new === 1 ? 'New message.' : num(data.new) + ' new messages.'); }
    else if (kind === 'folders' || kind === 'accounts') counts();
    else if (kind === 'calendar') { plannerChanged(); counts(); }
    else if (kind === 'note') showNote(data);
    else if (kind === 'filetext') { S.boot.filesLeft = data; filesChanged(); }
    else if (kind === 'backup') { S.boot.backup = data; backupChanged(); drawNav(); }
    else if (kind === 'export') {
      const was = S.boot.exports?.job?.state, now = data.job?.state; S.boot.exports = data; jobsChanged();
      if (was === 'running' && now === 'done') toast('Your Outlook export is ready.', 'Show', () => openSettings('import'), 15000);
      if (was === 'running' && now === 'failed') toast('The export stopped: ' + data.job.error, null, null, 15000);
    }
    else if (kind === 'jobs') { S.boot.jobs = data; drawNav(); jobsChanged(data); if (data.some(j => j.state === 'running') && S.rows.length < 60) mailChanged(); }
    else if (kind === 'notice') toast(data, null, null, 12000);
    else if (kind === 'sent') toast('Message sent.');
    else if (kind === 'sendfail') toast((data.retry ? 'Sending failed, will try again. ' : 'Not sent. ') + data.error, 'Open outbox', () => { location.hash = '#/f/4'; }, 15000);
  };
}

// Start with the look of the last visit, so nothing changes under the eyes while mail loads.
try { S.set = { ...DEF, ...JSON.parse(localStorage.getItem('look')) }; look(); } catch { }
load().then(() => { shell(); look(); drawNav(); measure(); route(); live(); arrive(); fromDesktop(); startAlerts(); restore(); }).catch(e => { if (e.message !== 'signed out') $('#app').replaceChildren(h('div.boot', {}, 'Mailroom could not start: ' + e.message)); });
