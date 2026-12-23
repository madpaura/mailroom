// The calendar and the task list.
import { h, icon, btn, $, api, num, whenLong, toast, oops, menu, dialog, fill, debounce } from './util.js';
import { S, goTo, drawNav, pane } from './app.js';

const loc = navigator.language, DAY = 864e5;
const f = o => { const x = new Intl.DateTimeFormat(loc, o); return d => x.format(d); };
const fTime = f({ hour: '2-digit', minute: '2-digit' }), fHour = f({ hour: 'numeric' }), fDay = f({ weekday: 'long', day: 'numeric', month: 'long' }), fDayY = f({ weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' }), fWk = f({ weekday: 'short' }), fMonth = f({ month: 'long', year: 'numeric' }), fShort = f({ day: 'numeric', month: 'short' });
const info = (() => { try { const l = new Intl.Locale(loc); return l.getWeekInfo?.() || l.weekInfo; } catch { return null; } })();
const FIRST = (info?.firstDay ?? 1) % 7; // 0 is Sunday
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
const day0 = d => new Date(d.getFullYear(), d.getMonth(), d.getDate());
const plus = (d, n) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + n, d.getHours(), d.getMinutes());
const weekOf = d => plus(day0(d), -((d.getDay() - FIRST + 7) % 7));
const iso = d => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
const hm = d => String(d.getHours()).padStart(2, '0') + ':' + String(d.getMinutes()).padStart(2, '0');
const sec = d => Math.floor(d / 1000);
// All-day events are dates, kept as midnight UTC; here they become midnight of the same date on this device.
const utcDay = s => { const d = new Date(s * 1000); return new Date(d.getUTCFullYear(), d.getUTCMonth(), d.getUTCDate()); };
const dayUTC = d => Date.UTC(d.getFullYear(), d.getMonth(), d.getDate()) / 1000;
const span = e => e.allDay ? [utcDay(e.start), utcDay(e.end)] : [new Date(e.start * 1000), new Date(e.end * 1000)];
const colour = e => S.boot.labels.find(l => (e.labels || []).some(n => n.toLowerCase() === l.name.toLowerCase()))?.color;
const phone = matchMedia('(max-width: 759px)');

const VIEWS = [['month', 'Month'], ['week', 'Week'], ['day', 'Day'], ['list', 'Agenda']];
let el, view = localStorage.getItem('calview') || (phone.matches ? 'list' : 'month'), cur = new Date(), rows = [], req = 0, find = '', listDays = 42, scrolled = null;

export function planner(box, kind, rest) {
  const fresh = el !== box || box.dataset.kind !== kind; el = box; box.dataset.kind = kind;
  if (kind === 'tasks') return tasks(fresh);
  if (fresh) { find = ''; scrolled = null; }
  const [what, id, at] = rest.split('/');
  if (/^\d{4}-\d\d-\d\d$/.test(what)) cur = new Date(what + 'T00:00');
  if (what === 'event') { history.replaceState(null, '', '#/calendar'); S.last = '#/calendar'; if (+at) cur = new Date(+at * 1000); show(+id, +at); }
  draw();
}
export const plannerChanged = debounce(() => { if (!el || el.hidden) return; el.dataset.kind === 'tasks' ? tasks() : draw(true); }, 200);

function range() {
  if (view === 'month') { const a = weekOf(new Date(cur.getFullYear(), cur.getMonth(), 1)), end = new Date(cur.getFullYear(), cur.getMonth() + 1, 1); let b = a; while (b < end) b = plus(b, 7); return [a, b]; }
  if (view === 'week') { const a = weekOf(cur); return [a, plus(a, 7)]; }
  if (view === 'day') return [day0(cur), plus(day0(cur), 1)];
  return [day0(cur), plus(day0(cur), listDays)];
}
const heading = ([a, b]) => { if (view === 'month') return fMonth(cur); if (view === 'day') return fDay(a) + (a.getFullYear() !== new Date().getFullYear() ? ' ' + a.getFullYear() : ''); const z = plus(b, -1); return view === 'week' ? fShort(a) + ' – ' + fShort(z) + (z.getFullYear() !== new Date().getFullYear() ? ' ' + z.getFullYear() : '') : 'From ' + fShort(a); };
const move = n => { cur = view === 'month' ? new Date(cur.getFullYear(), cur.getMonth() + n, 1) : plus(cur, n * (view === 'week' ? 7 : view === 'day' ? 1 : 14)); draw(); };
const setView = (v, d) => { view = v; localStorage.setItem('calview', v); if (d) cur = d; scrolled = null; draw(); };

async function load([a, b]) {
  const l = find ? await api('calendar?q=' + encodeURIComponent(find)) : await api(`calendar?from=${sec(plus(a, -1))}&to=${sec(plus(b, 1))}&zone=${encodeURIComponent(zone)}`);
  return l.map(e => { [e.a, e.b] = span(e); return e; }).filter(e => find || e.a < b && (e.b > a || +e.a === +e.b && e.a >= a)).sort((x, y) => x.a - y.a || y.b - x.b);
}
async function draw(quiet) {
  const id = ++req, r = range(), was = el.dataset.kind;
  let l; try { l = await load(r); } catch (e) { return oops(e); }
  if (id !== req || el.dataset.kind !== was || was !== 'calendar') return;
  if (quiet && $('.tg.dragging', el)) return;
  rows = l;
  const old = $('.tgs', el); if (old) scrolled = old.scrollTop;
  const had = document.activeElement === $('.calfind', el), q = h('input.calfind', { type: 'search', value: find, placeholder: 'Search calendar', 'aria-label': 'Search calendar', oninput: debounce(() => { find = q.value.trim(); draw(); }, 200) });
  const keep = had ? $('.calfind', el) : q;
  const bar = h('div.bar.calbar', {}, h('button.btn', { type: 'button', onclick: () => { cur = new Date(); scrolled = null; find = ''; draw(); } }, 'Today'), btn('down', 'Earlier', () => move(-1), 'prev'), btn('down', 'Later', () => move(1), 'next'),
    h('h1', {}, find ? `${num(rows.length)} found` : heading(r)), h('span.grow'), keep,
    h('div.seg', { role: 'group', 'aria-label': 'View' }, VIEWS.map(([k, n]) => h('button' + (view === k ? '.on' : ''), { type: 'button', 'aria-pressed': String(view === k), onclick: () => { find = ''; setView(k); } }, n))),
    h('button.btn.primary.newev', { type: 'button', onclick: () => edit(at9()) }, icon('plus', 18), h('span', {}, 'New event')), btn('more', 'More', e => more(e.currentTarget), 'calmore'));
  const body = pane(find || view === 'list' ? agenda(r) : view === 'month' ? month(r) : hours(r));
  el.dataset.days = view === 'week' ? 7 : 1;
  el.replaceChildren(bar, body);
  if (had) keep.focus();
  if (view === 'month' && !find) fitMonth();
  const g = $('.tgs', el); if (g) { if (scrolled == null) { const first = Math.min(8, ...rows.filter(e => !e.allDay).map(e => e.a.getHours())); scrolled = Math.max(0, first * HOUR - 12); } g.scrollTop = scrolled; }
}
const at9 = () => { const n = new Date(), d = day0(cur); if (+d === +day0(n)) d.setHours(n.getHours() + 1); else d.setHours(9); return d; };
function more(at) {
  menu(at, [{ text: 'Import a calendar file (.ics)', icon: 'upload', run: importICS }, { text: 'Export everything (.ics)', icon: 'dl', run: () => { location.href = 'api/calendar.ics'; } }, { text: 'Import from Outlook files', icon: 'calendar', run: () => goTo('#/settings/import') }]);
}
function importICS() {
  const i = h('input', { type: 'file', accept: '.ics,text/calendar', multiple: true, onchange: async () => {
    let n = 0, had = 0;
    for (const x of i.files) try { const r = await api('calendar/import', undefined, { method: 'POST', headers: { 'X-Mailroom': '1' }, body: x }); n += r.added; had += r.had; } catch (e) { oops(new Error(x.name + ': ' + e.message)); return; }
    toast(`${num(n)} added` + (had ? `, ${num(had)} were already here.` : '.'));
  } }); i.click();
}

const cls = e => (e.mine === 'needs' ? '.ask' : e.mine === 'tentative' || e.busy === 'tentative' ? '.maybe' : '') + (e.cancelled || e.mine === 'declined' ? '.off' : '') + (e.busy === 'free' && !e.allDay ? '.free' : '');
const tip = e => e.title + '\n' + times(e) + (e.where ? '\n' + e.where : '');
function chip(e, extra = '') {
  const c = colour(e);
  return h('button.ev' + cls(e) + extra, { type: 'button', title: tip(e), style: c ? { '--c': c } : {}, onclick: x => { x.stopPropagation(); show(e.id, e.at); } }, !e.allDay && e.b - e.a < DAY && h('i', {}, fTime(e.a)), h('span', {}, e.title));
}
function times(e) {
  const [a, b] = e.a ? [e.a, e.b] : span(e);
  if (e.allDay) { const z = plus(b, -1); return +z <= +a ? fDayY(a) : fDayY(a) + ' – ' + fDayY(z); }
  return fDayY(a) + ', ' + fTime(a) + ' – ' + (+day0(a) === +day0(b) || +a === +b ? '' : fDayY(b) + ', ') + fTime(b);
}

// ---- month ----
const last = e => +e.b > +e.a ? day0(new Date(e.b - 1)) : day0(e.a);
const daysBetween = (a, b) => Math.round((day0(b) - day0(a)) / DAY);
function month([a, b]) {
  const weeks = [], today = +day0(new Date());
  for (let w = a; w < b; w = plus(w, 7)) {
    const z = plus(w, 7), lanes = [], here = rows.filter(e => e.a < z && last(e) >= w).map(e => ({ e, i: Math.max(0, daysBetween(w, e.a)), j: Math.min(6, daysBetween(w, last(e))) })).sort((x, y) => (y.j - y.i) - (x.j - x.i) || y.e.allDay - x.e.allDay || x.e.a - y.e.a);
    for (const x of here) { let n = 0; while (lanes[n]?.some(o => o.i <= x.j && o.j >= x.i)) n++; (lanes[n] ||= []).push(x); x.n = n; }
    weeks.push(h('div.mw', {}, [0, 1, 2, 3, 4, 5, 6].map(i => { const d = plus(w, i); return h('div.md' + (d.getMonth() !== cur.getMonth() ? '.other' : '') + (+d === today ? '.today' : ''), { style: { 'grid-column': i + 1 }, onclick: x => { if (x.target === x.currentTarget) phone.matches ? setView('day', d) : edit(new Date(+d), true); } }, h('button.dn', { type: 'button', 'aria-label': fDay(d), onclick: () => setView('day', d) }, d.getDate() === 1 ? fShort(d) : d.getDate())); }),
      here.map(x => { const c = chip(x.e, (x.e.allDay || x.j > x.i ? '.bar' : '')); c.style.gridColumn = `${x.i + 1} / ${x.j + 2}`; c.style.gridRow = x.n + 2; c.dataset.n = x.n; c.dataset.i = x.i; c.dataset.j = x.j; return c; })));
  }
  return h('div.month', {}, h('div.mh7', {}, [0, 1, 2, 3, 4, 5, 6].map(i => h('span', {}, fWk(plus(a, i))))), weeks);
}
// Days with more events than fit show how many are left.
function fitMonth() {
  for (const w of el.querySelectorAll('.mw')) {
    w.querySelectorAll('.mm').forEach(m => m.remove());
    const fits = Math.max(1, Math.floor((w.clientHeight - 30) / 23)), ev = [...w.querySelectorAll('.ev')], most = Math.max(-1, ...ev.map(e => +e.dataset.n)) + 1, max = most > fits ? fits - 1 : fits, hid = Array(7).fill(0);
    for (const e of ev) { e.hidden = +e.dataset.n >= max; if (e.hidden) for (let i = +e.dataset.i; i <= +e.dataset.j; i++) hid[i]++; }
    hid.forEach((n, i) => { if (n) w.append(h('button.mm', { type: 'button', style: { 'grid-column': i + 1, 'grid-row': max + 2 }, onclick: () => w.querySelectorAll('.dn')[i].click() }, phone.matches ? '+' + n : `${n} more`)); });
  }
}
addEventListener('resize', debounce(() => { if (el && !el.hidden && $('.month', el)) fitMonth(); }, 100));

// ---- week and day ----
const HOUR = 48;
function hours([a, b]) {
  const days = []; for (let d = a; d < b; d = plus(d, 1)) days.push(d);
  const now = new Date(), long = e => e.allDay || e.b - e.a >= DAY, n = days.length, cols = { '--n': n };
  const top = rows.filter(long).map(e => ({ e, i: Math.max(0, daysBetween(a, e.a)), j: Math.min(n - 1, daysBetween(a, last(e))) })), lanes = [];
  for (const x of top) { let k = 0; while (lanes[k]?.some(o => o.i <= x.j && o.j >= x.i)) k++; (lanes[k] ||= []).push(x); x.n = k; }
  const col = d => {
    const z = plus(d, 1), min = t => (Math.max(+d, Math.min(+z, +t)) - d) / 6e4;
    const list = rows.filter(e => !long(e) && e.a < z && (e.b > d || +e.a >= +d)).map(e => ({ e, s: min(e.a), t: Math.max(min(e.b), min(e.a) + 25) }));
    let group = [], end = -1; const done = () => { const w = Math.max(1, ...group.map(x => x.k + 1)); group.forEach(x => x.w = w); group = []; };
    for (const x of list) { if (x.s >= end) { done(); end = -1; } const used = new Set(group.filter(o => o.t > x.s).map(o => o.k)); x.k = 0; while (used.has(x.k)) x.k++; group.push(x); end = Math.max(end, x.t); }
    done();
    const c = h('div.tc' + (+d === +day0(now) ? '.today' : ''), { 'data-d': iso(d) }, list.map(x => { const b = chip(x.e, x.t - x.s < 45 ? '.short' : ''); Object.assign(b.style, { top: x.s / 60 * HOUR + 'px', height: (x.t - x.s) / 60 * HOUR - 2 + 'px', left: `${x.k / x.w * 100}%`, width: `calc(${100 / x.w}% - 3px)` }); if (x.e.where) b.append(h('small', {}, x.e.where)); if (!x.e.mine) b.addEventListener('pointerdown', p => drag(p, b, x.e)); return b; }), +d === +day0(now) && h('div.nowl', { style: { top: (now.getHours() + now.getMinutes() / 60) * HOUR + 'px' } }));
    c.addEventListener('pointerdown', p => draft(p, c, d));
    return c;
  };
  return h('div.tg', { style: cols }, h('div.th', {}, h('span'), days.map(d => h('button' + (+d === +day0(now) ? '.today' : ''), { type: 'button', onclick: () => setView('day', d) }, fWk(d) + ' ', h('b', {}, d.getDate())))),
    h('div.ta', {}, h('span', {}, 'all day'), h('div.tal', { onclick: x => { if (x.target === x.currentTarget) { const r = x.currentTarget.getBoundingClientRect(); edit(new Date(+days[Math.floor((x.clientX - r.left) / r.width * n)]), true); } } }, top.map(x => { const c = chip(x.e, '.bar'); c.style.gridColumn = `${x.i + 1} / ${x.j + 2}`; c.style.gridRow = x.n + 1; return c; }))),
    h('div.tgs', {}, h('div.tb', { style: { height: 24 * HOUR + 'px' } }, h('div.hl', {}, Array.from({ length: 23 }, (_, i) => h('span', { style: { top: (i + 1) * HOUR + 'px' } }, fHour(new Date(2024, 0, 1, i + 1))))), days.map(col))));
}
const snap = y => Math.max(0, Math.min(1440, Math.round(y / HOUR * 4) * 15));
const at = (d, min) => new Date(d.getFullYear(), d.getMonth(), d.getDate(), 0, min);
// draft makes a new event: a tap for one hour, a drag with the mouse for its length.
function draft(p, c, d) {
  if (p.target !== c || p.button) return;
  const y = v => v - c.getBoundingClientRect().top, y0 = Math.floor(y(p.clientY) / HOUR * 2) * 30;
  if (p.pointerType !== 'mouse') { const go = new AbortController(); c.addEventListener('click', () => { go.abort(); edit(at(d, y0)); }, { signal: go.signal }); c.addEventListener('pointercancel', () => go.abort(), { signal: go.signal }); return; }
  let to = 0; const box = h('div.ev.mk1', {}); c.append(box); $('.tg', el).classList.add('dragging');
  const paint = () => { const s = to ? Math.min(y0, to) : y0, t = to ? Math.max(y0, to) : y0 + 60; box.style.top = s / 60 * HOUR + 'px'; box.style.height = (t - s) / 60 * HOUR + 'px'; box.textContent = fTime(at(d, s)) + ' – ' + fTime(at(d, t)); return [s, t]; };
  paint(); c.setPointerCapture(p.pointerId);
  const mv = e => { if (to || Math.abs(e.clientY - p.clientY) > 6) { to = snap(y(e.clientY)); if (to === y0) to = y0 + 15; paint(); } };
  c.addEventListener('pointermove', mv);
  c.addEventListener('pointerup', () => { c.removeEventListener('pointermove', mv); const [s, t] = paint(); box.remove(); $('.tg', el)?.classList.remove('dragging'); edit(at(d, s), false, at(d, t)); }, { once: true });
}
// drag moves an event to another time or day; from its lower edge it changes the length.
function drag(p, b, e) {
  if (p.button || p.pointerType !== 'mouse') return;
  const r = b.getBoundingClientRect(), size = p.clientY > r.bottom - 7, len = (e.b - e.a) / 6e4; let a, z, moved;
  b.setPointerCapture(p.pointerId);
  const mv = m => {
    if (!moved && Math.hypot(m.clientX - p.clientX, m.clientY - p.clientY) < 5) return;
    if (!moved) { moved = true; $('.tg', el).classList.add('dragging'); b.classList.add('lift'); }
    if (size) { const c = b.parentElement, d = new Date(c.dataset.d + 'T00:00'); a = e.a; z = at(d, snap(m.clientY - c.getBoundingClientRect().top)); if (z - a < 9e5) z = new Date(+a + 9e5); b.style.height = (z - a) / 36e5 * HOUR + 'px'; } else {
      const c = [...el.querySelectorAll('.tc')].find(c => { const q = c.getBoundingClientRect(); return m.clientX >= q.left && m.clientX < q.right; }) || b.parentElement;
      if (c !== b.parentElement) { b.releasePointerCapture?.(p.pointerId); c.append(b); b.setPointerCapture(p.pointerId); }
      const s = Math.min(1425, snap(m.clientY - (p.clientY - r.top) - c.getBoundingClientRect().top)), d = new Date(c.dataset.d + 'T00:00');
      a = at(d, s); z = new Date(+a + len * 6e4); b.style.top = s / 60 * HOUR + 'px'; b.style.left = 0; b.style.width = '100%';
    }
    b.firstChild.textContent = fTime(a) + ' – ' + fTime(z);
  };
  const up = async () => {
    b.removeEventListener('pointermove', mv); $('.tg', el)?.classList.remove('dragging'); if (!moved) return;
    b.addEventListener('click', x => { x.stopImmediatePropagation(); }, { capture: true, once: true }); setTimeout(() => b.replaceWith(b.cloneNode(true)), 0);
    if (+a === +e.a && +z === +e.b) return draw();
    try { const { ev, o } = await one(e.id, e.at); await store({ ...ev, ...o, start: sec(a), end: sec(z), rule: ev.rule && turn(ev.rule, e.a, a) }, ev, e.at); } catch (x) { oops(x); }
    draw();
  };
  b.addEventListener('pointermove', mv); b.addEventListener('pointerup', up, { once: true });
}

// ---- agenda ----
function agenda([a, b]) {
  const out = [], today = +day0(new Date()), by = new Map();
  for (const e of rows) for (let d = find || e.a >= a ? day0(e.a) : a; d <= last(e) && (find || d < b); d = plus(d, 1)) { by.has(+d) || by.set(+d, []); by.get(+d).push(e); if (find) break; }
  for (const [k, l] of [...by].sort((x, y) => x[0] - y[0])) { const d = new Date(k); out.push(h('div.ad' + (k === today ? '.today' : ''), {}, h('button.dt', { type: 'button', onclick: () => { find = ''; setView('day', d); } }, h('b', {}, d.getDate()), h('span', {}, k === today ? 'Today' : fWk(d), h('small', {}, f({ month: 'short', ...(d.getFullYear() !== new Date().getFullYear() && { year: 'numeric' }) })(d)))),
    h('div.grow', {}, l.map(e => { const c = colour(e); return h('button.ar' + cls(e), { type: 'button', style: c ? { '--c': c } : {}, onclick: () => show(e.id, e.at) }, h('time', {}, e.allDay ? 'All day' : fTime(e.a) + ' – ' + fTime(e.b)), h('span.grow', {}, h('b', {}, e.title), e.where && h('small', {}, e.where)), e.repeats && icon('sync', 15), e.guests > 0 && icon('user', 15), e.mine === 'needs' && h('span.fo.wait', {}, 'Not answered')); })))); }
  return h('div.agenda', {}, !out.length && h('div.none', {}, h('p', {}, find ? 'No event matches this search.' : `Nothing in the next ${listDays / 7} weeks.`)), out, !find && h('button.link.moredays', { type: 'button', onclick: () => { listDays += 56; draw(); } }, 'Show later dates'));
}

// ---- one event ----
async function one(id, at) {
  const ev = await api('event/' + id), c = ev.changes?.find(c => c.at === at), o = {};
  if (ev.rule && at) { o.start = c ? c.start : at; o.end = c ? c.end : at + ev.end - ev.start; if (c) for (const k of ['title', 'where', 'notes']) if (c[k]) o[k] = c[k]; }
  return { ev, o };
}
const links = t => t.split(/(https?:\/\/[^\s<>"]+)/).map((x, i) => i % 2 ? h('a', { href: x, target: '_blank', rel: 'noopener noreferrer' }, x) : x);
const SAID = { accepted: 'accepted', tentative: 'maybe', declined: 'declined', needs: 'no answer yet' };
const remindText = m => m < 0 ? '' : m === 0 ? 'When it starts' : m % 10080 === 0 ? plural(m / 10080, 'week') + ' before' : m % 1440 === 0 ? plural(m / 1440, 'day') + ' before' : m % 60 === 0 ? plural(m / 60, 'hour') + ' before' : plural(m, 'minute') + ' before';
const plural = (n, w) => `${num(n)} ${w}${n === 1 ? '' : 's'}`;
async function show(id, at) {
  let x; try { x = await one(id, at); } catch (e) { return oops(e); }
  const e = { ...x.ev, ...x.o }, mineEv = !e.mine;
  const line = (ic, ...t) => h('div.el', {}, icon(ic, 18), h('div.grow', {}, ...t));
  const answer = async a => { await api('invite', { event: e.id, answer: a }); toast('Your answer is on its way.'); d.close(); };
  const d = dialog(e.title, h('div.evd', {}, e.cancelled && h('div.banner.bad', {}, 'The organizer has cancelled this meeting.'),
    line('clock', h('b', {}, times(e)), e.rule && h('small', {}, ruleText(e.rule, x.ev))), e.where && line('pin', links(e.where)), e.remind >= 0 && line('bell', remindText(e.remind)),
    (e.organizer || e.guests?.length > 0) && line('user', e.organizer && h('div', {}, (e.organizer.name || e.organizer.email) + ' ', h('small', {}, 'organizer')), (e.guests || []).filter(g => g.email.toLowerCase() !== e.organizer?.email.toLowerCase()).slice(0, 50).map(g => h('div', { title: g.email }, (g.name || g.email) + ' ', h('small.' + (g.status || 'needs'), {}, SAID[g.status || 'needs'])))),
    e.notes && line('pen', h('div.evn', {}, links(e.notes)))),
    [{ text: 'Delete', danger: true, run: () => remove(x.ev, at) }, { text: mineEv ? 'Edit' : 'Reminder', primary: mineEv, run: () => { setTimeout(() => form({ ...e }, x.ev, at)); } }], 'small');
  if (!mineEv && !e.cancelled) d.querySelector('.dbody').append(h('div.row2.ans', {}, [['accepted', 'Accept'], ['tentative', 'Maybe'], ['declined', 'Decline']].map(([k, t]) => h('button.btn' + (e.mine === k ? '.primary' : ''), { type: 'button', 'aria-pressed': String(e.mine === k), onclick: b => { b.currentTarget.disabled = true; answer(k).catch(y => { oops(y); d.close(); }); } }, t))));
}
// which asks what part of a repeating event is meant.
const which = (ev, at, what) => new Promise(res => {
  if (!ev.rule) return res('all');
  let v = null; const r = [['one', 'Only this one'], ...(at > ev.start ? [['following', 'This and all later ones']] : []), ['all', 'All of them']];
  const d = dialog(what, h('div.pickone', {}, r.map(([k, t]) => h('button.btn', { type: 'button', onclick: () => { v = k; d.close(); } }, t))), [], 'small'); d.addEventListener('close', () => res(v));
});
async function remove(ev, at) {
  const scope = await which(ev, at, 'Delete which ones?'); if (!scope) return false;
  const guests = !ev.mine && (ev.guests || []).length > 0; let tell = false;
  if (guests || !ev.rule) { const r = await yesno('Delete this event?', guests ? 'Your guests can get a message that it is cancelled.' : ev.mine ? 'The organizer is not told. To say that you are not coming, decline instead.' : '', guests ? 'Delete and tell guests' : 'Delete', guests && 'Delete quietly'); if (!r) return false; tell = guests && r === 1; }
  await api('event', { do: 'delete', event: { id: ev.id }, scope, at, tell }); toast('Deleted.');
}
const yesno = (title, text, a, b) => new Promise(res => { let v = 0; dialog(title, h('p', {}, text || 'This cannot be undone.'), [{ text: 'Cancel' }, b && { text: b, run: () => { v = 2; } }, { text: a, primary: true, run: () => { v = 1; } }].filter(Boolean), 'small').addEventListener('close', () => res(v)); });
async function store(e, ev, at, tell) {
  const repeat = ev?.rule ? await which(ev, at, 'Change which ones?') : 'all'; if (!repeat) return false;
  if (tell === undefined && ev && (ev.guests || []).length) { const r = await yesno('Tell your guests?', 'They can get the new time by e-mail.', 'Send update', 'Save quietly'); if (!r) return false; tell = r === 1; }
  const { a, b, ...x } = e, c = ev?.changes?.find(c => c.at === at);
  // The form of a moved occurrence shows its own time; unless that was changed, the others keep theirs.
  if (c && repeat !== 'one' && x.start === c.start && x.end === c.end) { x.start = at; x.end = at + ev.end - ev.start; }
  await api('event', { event: x, scope: repeat, at: at || 0, tell: !!tell }); return true;
}

// ---- repeating ----
// turn follows a rule's weekday or day of the month when its event is dragged to another day.
function turn(r, a, b) {
  const n = daysBetween(a, b); if (!n) return r;
  return r.replace(/BYDAY=([A-Z,]+)/, (_, l) => 'BYDAY=' + l.split(',').map(x => DAYS[(DAYS.indexOf(x) + n % 7 + 7) % 7]).join()).replace(/BYDAY=-?\d[A-Z]{2}/, x => /-/.test(x) ? `BYDAY=-1${DAYS[b.getDay()]}` : `BYDAY=${Math.ceil(b.getDate() / 7)}${DAYS[b.getDay()]}`).replace(/BYMONTHDAY=\d+/, 'BYMONTHDAY=' + b.getDate());
}
const DAYS = ['SU', 'MO', 'TU', 'WE', 'TH', 'FR', 'SA'], ORD = ['', 'first', 'second', 'third', 'fourth', 'fifth'], ord = n => n === -1 ? 'last' : ORD[n];
const parts = r => Object.fromEntries((r || '').split(';').filter(Boolean).map(x => x.split('=')));
const dayName = c => f({ weekday: 'long' })(new Date(2023, 0, 1 + DAYS.indexOf(c))), untilDate = u => new Date(+u.slice(0, 4), u.slice(4, 6) - 1, +u.slice(6, 8));
export function ruleText(r) {
  const p = parts(r), n = +(p.INTERVAL || 1), u = { DAILY: 'day', WEEKLY: 'week', MONTHLY: 'month', YEARLY: 'year' }[p.FREQ];
  let t = n === 1 ? 'Every ' + u : `Every ${n} ${u}s`; const by = (p.BYDAY || '').split(',').filter(Boolean);
  if (by.join() === 'MO,TU,WE,TH,FR' && n === 1 && p.FREQ !== 'MONTHLY') t = 'Every weekday'; else if (by.length) { const m = by[0].match(/^(-?\d+)?(\w\w)$/), pos = +(m?.[1] || p.BYSETPOS || 0); t += pos ? ` on the ${ord(pos) || pos + '.'} ${by.length === 1 ? dayName(m[2]) : by.length === 7 ? 'day' : 'weekday'}` : ' on ' + by.map(x => dayName(x.slice(-2))).join(', '); }
  if (p.BYMONTHDAY) t += p.BYMONTHDAY === '-1' ? ' on the last day' : ' on day ' + p.BYMONTHDAY;
  return t + (p.COUNT ? `, ${p.COUNT} times` : p.UNTIL ? ', until ' + fDayY(untilDate(p.UNTIL)) : '');
}
// repeat is the control for a rule; get returns it for a start day.
function repeat(rule, start) {
  const p = parts(rule), d = start(), body = h('div.rep'), known = !rule || !p.BYSETPOS && !p.BYMONTH || p.FREQ === 'YEARLY' && !p.BYDAY; let mode, get;
  const nth = d => Math.ceil(d.getDate() / 7), wd = d => DAYS[d.getDay()];
  const kind = h('select', { 'aria-label': 'Repeats', onchange: () => paint() }), freq = p.FREQ || '';
  const opts = [['', 'Does not repeat'], ['DAILY', 'Daily'], ['WD', 'Every weekday'], ['WEEKLY', 'Weekly'], ['MONTHLY', 'Monthly'], ['YEARLY', 'Yearly']];
  if (!known) opts.push(['KEEP', ruleText(rule)]);
  mode = !known ? 'KEEP' : freq === 'WEEKLY' && p.BYDAY === 'MO,TU,WE,TH,FR' && !(p.INTERVAL > 1) ? 'WD' : freq;
  fill(kind, ...opts.map(([k, t]) => h('option', { value: k, selected: k === mode }, t)));
  const every = h('input', { type: 'number', min: 1, max: 99, value: p.INTERVAL || '1', 'aria-label': 'Interval' }), unit = h('span'), on = new Set((p.BYDAY || wd(d)).split(',').map(x => x.slice(-2)));
  const how = h('select', { 'aria-label': 'Which day' }), ends = h('select', { 'aria-label': 'Ends', onchange: () => paint() }, [['', 'Never ends'], ['UNTIL', 'Ends on'], ['COUNT', 'Ends after']].map(([k, t]) => h('option', { value: k, selected: !!p[k] || !k }, t)));
  const until = h('input', { type: 'date', 'aria-label': 'Last day', value: iso(p.UNTIL ? untilDate(p.UNTIL) : plus(d, 90)) }), count = h('input', { type: 'number', min: 1, max: 999, value: p.COUNT || '10', 'aria-label': 'How often' });
  let first = p.BYDAY && freq === 'MONTHLY' ? (/^-1/.test(p.BYDAY) ? 'last' : 'nth') : p.BYMONTHDAY === '-1' ? 'end' : 'day';
  how.onchange = () => { first = how.value; };
  const paint = () => {
    const k = kind.value, d = start(); if (!k || k === 'KEEP') return fill(body);
    unit.textContent = { DAILY: 'days', WEEKLY: 'weeks', MONTHLY: 'months', YEARLY: 'years' }[k] || '';
    const last = new Date(d.getFullYear(), d.getMonth() + 1, 0).getDate();
    fill(how, ...[['day', `On day ${d.getDate()}`], nth(d) < 5 && ['nth', `On the ${ORD[nth(d)]} ${dayName(wd(d))}`], (d.getDate() > last - 7 || first === 'last') && ['last', `On the last ${dayName(wd(d))}`], (d.getDate() === last || first === 'end') && ['end', 'On the last day']].filter(Boolean).map(([v, t]) => h('option', { value: v, selected: v === first }, t)));
    fill(body, k !== 'WD' && h('div.row2', {}, 'Every', every, unit), k === 'WEEKLY' && h('div.wds', {}, [0, 1, 2, 3, 4, 5, 6].map(i => { const c = DAYS[(i + FIRST) % 7]; return h('button.chip' + (on.has(c) ? '.on' : ''), { type: 'button', 'aria-pressed': String(on.has(c)), 'aria-label': dayName(c), onclick: () => { on.has(c) ? on.size > 1 && on.delete(c) : on.add(c); paint(); } }, dayName(c).slice(0, 2)); })), k === 'MONTHLY' && how,
      h('div.row2', {}, ends, ends.value === 'UNTIL' && until, ends.value === 'COUNT' && [count, 'times']));
  };
  get = allDay => {
    const k = kind.value, d = start(); if (!k) return ''; if (k === 'KEEP') return rule;
    const r = [k === 'WD' ? 'FREQ=WEEKLY' : 'FREQ=' + k]; if (k !== 'WD' && +every.value > 1) r.push('INTERVAL=' + Math.floor(+every.value));
    if (k === 'WD') r.push('BYDAY=MO,TU,WE,TH,FR'); if (k === 'WEEKLY') r.push('BYDAY=' + DAYS.filter(x => on.has(x)).join());
    if (k === 'MONTHLY') r.push(how.value === 'nth' ? `BYDAY=${nth(d)}${wd(d)}` : how.value === 'last' ? `BYDAY=-1${wd(d)}` : how.value === 'end' ? 'BYMONTHDAY=-1' : 'BYMONTHDAY=' + d.getDate());
    if (ends.value === 'COUNT') r.push('COUNT=' + Math.max(1, Math.floor(+count.value || 1)));
    if (ends.value === 'UNTIL' && until.value) r.push('UNTIL=' + (allDay ? until.value.replace(/-/g, '') : new Date(until.value + 'T23:59:59').toISOString().replace(/[-:]|\.\d+/g, '')));
    return r.join(';');
  };
  paint();
  return { el: h('div.grow.repb', {}, kind, body), get, paint, moved: old => { if (on.size === 1 && on.has(wd(old))) { on.clear(); on.add(wd(start())); } paint(); } };
}

// ---- the form ----
export function edit(a, allDay = false, b) {
  const e = allDay ? { start: dayUTC(a), end: dayUTC(plus(a, 1)) } : { start: sec(a), end: sec(b || new Date(+a + 36e5)) };
  form({ id: 0, title: '', where: '', notes: '', busy: allDay ? 'free' : 'busy', remind: allDay ? -1 : 15, zone, allDay, guests: [], ...e });
}
export const editWith = p => { const d = new Date(); d.setHours(d.getHours() + 1, 0, 0, 0); form({ id: 0, title: '', where: '', notes: '', busy: 'busy', remind: 15, zone, allDay: false, guests: [], start: sec(d), end: sec(d) + 3600, ...p }); };
function form(e, ev, at) {
  const [s, t] = span(e), mine = !e.mine, i = (o) => h('input', o), lab = (n, ...c) => h('div.fld', {}, h('span', {}, n), ...c);
  const title = i({ value: e.title, placeholder: 'Add a title', 'aria-label': 'Title', maxlength: 500 }), sd = i({ type: 'date', value: iso(s), 'aria-label': 'First day' }), st = i({ type: 'time', value: hm(s), 'aria-label': 'Start time' }), ed = i({ type: 'date', value: iso(e.allDay ? plus(t, -1) : t), 'aria-label': 'Last day' }), et = i({ type: 'time', value: hm(t), 'aria-label': 'End time' }), all = i({ type: 'checkbox', checked: e.allDay });
  const where = i({ value: e.where, 'aria-label': 'Place', maxlength: 1000 }), notes = h('textarea', { rows: 4, 'aria-label': 'Notes' }); notes.value = e.notes;
  const from = () => new Date(sd.value + 'T' + (all.checked ? '00:00' : st.value || '00:00')), to = () => new Date(ed.value + 'T' + (all.checked ? '00:00' : et.value || '00:00'));
  let a0 = from(), len = to() - from();
  const rep = repeat(e.rule, () => isNaN(from()) ? s : from());
  // Moving the start moves the end along.
  const shift = () => { const a = from(); if (isNaN(a)) return; const z = new Date(+a + Math.max(0, len)); ed.value = iso(z); et.value = hm(z); const o = a0; a0 = a; rep.moved(o); };
  sd.onchange = st.onchange = shift; ed.onchange = et.onchange = () => { len = to() - from(); };
  const times_ = () => { st.hidden = et.hidden = all.checked; if (all.checked) { len = Math.round(len / DAY) * DAY; } else if (st.value === et.value && sd.value === ed.value) { st.value = '09:00'; et.value = '10:00'; } a0 = from(); len = to() - from(); }; all.onchange = () => { times_(); remind.value = all.checked ? '-1' : '15'; };
  const REM = [-1, 0, 5, 10, 15, 30, 60, 120, 1440, 2880, 10080]; if (!REM.includes(e.remind)) REM.push(e.remind); REM.sort((a, b) => a - b);
  const remind = h('select', { 'aria-label': 'Reminder' }, REM.map(m => h('option', { value: m, selected: m === e.remind }, m < 0 ? 'No reminder' : remindText(m)))), busy = h('select', { 'aria-label': 'Show as' }, [['busy', 'Busy'], ['free', 'Free'], ['tentative', 'Tentative'], ['away', 'Out of office']].map(([k, n]) => h('option', { value: k, selected: e.busy === k }, n))), priv = i({ type: 'checkbox', checked: !!e.private });
  const g = guests([...(e.guests || [])]), tell = i({ type: 'checkbox', checked: true }), tellRow = h('div.fld', {}, h('span'), h('label.cb', {}, tell, 'Send guests an invitation by e-mail')); g.changed = () => { tellRow.hidden = !g.list.length && !(ev?.guests?.length); }; g.changed();
  times_();
  const d = dialog(!mine ? e.title : e.id ? 'Edit event' : 'New event', h('div.form.evf', {}, mine && [title, h('div.fld', {}, h('span', {}, 'When'), h('div.grow.whenb', {}, sd, st, h('span', {}, 'to'), ed, et, h('label.cb', {}, all, 'All day'))), h('div.fld.tops', {}, h('span', {}, 'Repeats'), rep.el), lab('Where', where), S.boot.accounts.length > 0 && [h('div.fld.tops', {}, h('span', {}, 'Guests'), g.el), tellRow]],
    lab('Reminder', remind), lab('Show as', busy), mine && [h('div.fld.tops', {}, h('span', {}, 'Notes'), notes), h('div.fld', {}, h('span'), h('label.cb', {}, priv, 'Private'))]),
    [{ text: 'Cancel' }, { text: 'Save', primary: true, run: async () => {
      if (!mine) { await api('event', { event: { ...ev, busy: busy.value, remind: +remind.value }, scope: 'all', at: 0 }); return; }
      const a = from(), z = to(); if (isNaN(a) || isNaN(z)) { toast('Fill in the dates and times.'); return false; } if (z < a) { toast('The end is before the start.'); return false; }
      if (!g.commit()) return false;
      const n = { ...e, title: title.value, where: where.value.trim(), notes: notes.value, allDay: all.checked, start: all.checked ? dayUTC(a) : sec(a), end: all.checked ? dayUTC(plus(z, 1)) : sec(z), rule: rep.get(all.checked), remind: +remind.value, busy: busy.value, private: priv.checked, guests: g.list, zone: e.zone || zone };
      if (await store(n, ev, at, !tellRow.hidden && tell.checked) === false) return false; toast(!tellRow.hidden && tell.checked ? 'Saved. The invitation is on its way.' : 'Saved.');
    } }]);
  title.focus(); title.addEventListener('keydown', k => { if (k.key === 'Enter') d.querySelector('footer .primary').click(); });
}
function guests(list) {
  const inp = h('input', { placeholder: 'Name or e-mail address', 'aria-label': 'Add a guest', autocomplete: 'off' }), sug = h('div.sug', { hidden: true }), box = h('div.chips'), o = { list, changed() { } };
  const draw = () => { box.replaceChildren(...list.map((p, i) => h('span.pc', { title: p.email }, p.name || p.email, h('button', { type: 'button', 'aria-label': 'Remove ' + (p.name || p.email), onclick: () => { list.splice(i, 1); draw(); } }, icon('x', 12)))), inp); o.changed(); };
  const add = p => { if (!list.some(x => x.email.toLowerCase() === p.email.toLowerCase())) list.push({ name: p.name || '', email: p.email, status: 'needs' }); inp.value = ''; sug.hidden = true; draw(); inp.focus(); };
  o.commit = () => { for (const x of inp.value.split(/[,;\s]+/).filter(Boolean)) { if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(x)) { toast(`"${x}" is not an e-mail address.`); return false; } add({ email: x }); } return true; };
  inp.addEventListener('input', debounce(async () => { const q = inp.value.trim(); if (q.length < 1) { sug.hidden = true; return; } const l = await api('contacts?q=' + encodeURIComponent(q)).catch(() => []); if (inp.value.trim() !== q) return; sug.hidden = !l.length; fill(sug, ...l.slice(0, 5).map(p => h('button', { type: 'button', onclick: () => add(p) }, h('b', {}, p.name || p.email), h('small', {}, p.email)))); }, 80));
  inp.addEventListener('keydown', e => { if ((e.key === 'Enter' || e.key === ',' || e.key === ';') && inp.value.trim()) { e.preventDefault(); const b = sug.hidden || inp.value.includes('@') && !sug.firstChild ? null : sug.firstChild; if (/@.+\./.test(inp.value)) o.commit(); else b ? b.click() : o.commit(); } if (e.key === 'Backspace' && !inp.value && list.length) { list.pop(); draw(); inp.focus(); } });
  draw(); o.el = h('div.grow.guests', {}, box, sug); return o;
}

// ---- tasks ----
let done = false;
const today = () => iso(new Date());
async function tasks() {
  let l, old = []; try { [l, old] = await Promise.all([api('tasks'), done ? api('tasks?done=1') : []]); } catch (e) { return oops(e); }
  if (el.dataset.kind !== 'tasks') return;
  const t = today(), tm = iso(plus(new Date(), 1)), wk = iso(plus(new Date(), 7)), G = [['Overdue', x => x.due && x.due < t], ['Today', x => x.due === t], ['Tomorrow', x => x.due === tm], ['Next 7 days', x => x.due > tm && x.due <= wk], ['Later', x => x.due > wk], ['No date', x => !x.due]];
  const typing = $('.addt input', el), text = typing?.value || '', had = document.activeElement === typing;
  const name = h('input', { value: text, placeholder: 'Add a task and press Enter', 'aria-label': 'New task' }), due = h('input', { type: 'date', 'aria-label': 'Due date', value: $('.addt input[type=date]', el)?.value || '' });
  const add = h('form.addt', { onsubmit: async e => { e.preventDefault(); if (!name.value.trim()) return; try { await api('task', { task: { title: name.value, due: due.value } }); name.value = ''; tasks(); } catch (x) { oops(x); } } }, icon('plus'), name, due, h('button.btn', { type: 'submit' }, 'Add'));
  el.replaceChildren(h('div.bar.calbar', {}, h('h1', {}, 'Tasks'), h('span.cnt', {}, l.length ? num(l.length) + ' open' : ''), h('span.grow'), h('button.chip' + (done ? '.on' : ''), { type: 'button', 'aria-pressed': String(done), onclick: () => { done = !done; tasks(); } }, 'Show finished')),
    pane(h('div.tasks', {}, add, G.map(([n, is]) => { const x = l.filter(is); return x.length > 0 && [h('h3' + (n === 'Overdue' ? '.bad' : ''), {}, n), x.map(task)]; }), !l.length && h('p.note', {}, 'Nothing to do. You can also turn a message into a task from its menu.'), done && [h('h3', {}, 'Finished'), old.length ? old.map(task) : h('p.note', {}, 'Nothing yet.')])));
  if (had) name.focus();
}
function task(t) {
  const c = h('input', { type: 'checkbox', checked: t.done > 0, 'aria-label': (t.done ? 'Reopen ' : 'Finish ') + t.title, onclick: async () => {
    try { const r = await api('task', { task: { ...t, done: t.done ? 0 : sec(Date.now()) } }); if (!t.done) toast(t.rule && !r.done ? 'Done. The next one is due ' + fShort(new Date(r.due + 'T00:00')) + '.' : 'Task finished.', 'Undo', () => api('task', { task: t }).then(tasks).catch(oops)); tasks(); } catch (e) { oops(e); }
  } });
  return h('div.task' + (t.done ? '.done' : ''), {}, h('label.ck', {}, c), h('button.grow', { type: 'button', onclick: () => editTask(t) }, h('b', {}, t.high && h('span.imp', { title: 'High importance' }, '!'), t.title), h('small', {}, [t.due && fDay(new Date(t.due + 'T00:00')), t.rule && ruleText(t.rule), t.remind > 0 && !t.done && 'reminder ' + whenLong(t.remind), t.notes?.split('\n')[0]].filter(Boolean).join(' · '))), t.mail > 0 && btn('mail', 'Open the message', () => goTo('#/m/' + t.mail)));
}
export function editTask(t) {
  const title = h('input', { value: t.title, placeholder: 'What needs doing?', 'aria-label': 'Task' }), due = h('input', { type: 'date', value: t.due || '', 'aria-label': 'Due date' }), rem = h('input', { type: 'datetime-local', 'aria-label': 'Reminder', value: t.remind ? iso(new Date(t.remind * 1000)) + 'T' + hm(new Date(t.remind * 1000)) : '' }), high = h('input', { type: 'checkbox', checked: !!t.high }), notes = h('textarea', { rows: 5, 'aria-label': 'Notes' }); notes.value = t.notes || '';
  const start = () => due.value ? new Date(due.value + 'T00:00') : new Date(), rep = repeat(t.rule, start); due.onchange = () => rep.paint();
  dialog(t.id ? 'Edit task' : 'New task', h('div.form.evf', {}, title, h('div.fld', {}, h('span', {}, 'Due'), due), h('div.fld', {}, h('span', {}, 'Remind me'), rem), h('div.fld.tops', {}, h('span', {}, 'Repeats'), rep.el), h('div.fld.tops', {}, h('span', {}, 'Notes'), notes), h('div.fld', {}, h('span'), h('label.cb', {}, high, 'Important'))),
    [t.id && { text: 'Delete', danger: true, run: async () => { await api('task', { do: 'delete', task: { id: t.id } }); toast('Task deleted.', 'Undo', () => api('task', { task: { ...t, id: 0 } }).catch(oops)); } }, { text: 'Cancel' }, { text: 'Save', primary: true, run: async () => { const rule = rep.get(true); if (rule && !due.value) { toast('A repeating task needs a due date.'); return false; } await api('task', { task: { ...t, title: title.value, due: due.value, remind: rem.value ? sec(new Date(rem.value)) : 0, rule, high: high.checked, notes: notes.value } }); toast('Saved.', el?.dataset.kind === 'tasks' && !el.hidden ? null : 'Show', () => goTo('#/tasks')); } }].filter(Boolean));
  title.focus();
}

// ---- the card above an invitation ----
export function inviteCard(v, msg, again) {
  const e = v.event, a = new Date(e.start * 1000), box = h('div.inv');
  const send = (answer, quiet) => async () => { try { await api('invite', { msg, answer, note: note?.value || '', quiet }); toast(answer === 'add' ? 'Added to your calendar.' : quiet ? 'Saved in your calendar.' : 'Your answer is on its way.', 'Show', () => goTo('#/calendar/' + iso(e.allDay ? utcDay(e.start) : a))); again(); } catch (x) { oops(x); } };
  const said = { accepted: 'You accepted.', tentative: 'You said maybe.', declined: 'You declined.' }[v.mine], g = e.guests?.[0];
  const head = v.method === 'CANCEL' ? 'This meeting has been cancelled.' : v.method === 'REPLY' ? `${g?.name || g?.email || 'A guest'} ${{ accepted: 'is coming.', tentative: 'may come.', declined: 'is not coming.' }[g?.status] || 'has answered.'}` : v.state === 'old' ? 'There is a newer version of this invitation in your calendar.' : v.state === 'over' ? 'This is in the past.' : v.state === 'mine' ? 'This is your own meeting.' : said || '';
  let note; const ask = v.method === 'REQUEST' && ['new', 'known'].includes(v.state), can = ask && e.organizer;
  const btns = can ? [['accepted', 'Accept', 'check'], ['tentative', 'Maybe', ''], ['declined', 'Decline', 'x']].map(([k, t, ic]) => h('button.btn' + (v.mine === k ? '.primary' : ''), { type: 'button', 'aria-pressed': String(v.mine === k), onclick: send(k) }, ic && icon(ic, 16), t)) : (v.method === 'PUBLISH' || ask) && v.state !== 'known' ? [h('button.btn.primary', { type: 'button', onclick: send('add') }, icon('calendar', 16), v.more ? `Add ${v.more + 1} events to calendar` : 'Add to calendar')] : [];
  fill(box, h('div.cald', {}, h('small', {}, f({ month: 'short' })(e.allDay ? utcDay(e.start) : a)), h('b', {}, e.allDay ? utcDay(e.start).getDate() : a.getDate())),
    h('div.grow', {}, h('b', {}, e.title), h('p', {}, times(e), e.rule && ' · ' + ruleText(e.rule)), e.where && h('p', {}, links(e.where)), head && h('p.hd' + (v.method === 'CANCEL' ? '.bad' : ''), {}, head),
      v.conflicts?.length > 0 && ask && h('p.bad', {}, 'At the same time: ' + v.conflicts.slice(0, 3).map(c => `${c.title} (${fTime(new Date(c.start * 1000))})`).join(', ') + (v.conflicts.length > 3 ? ` and ${v.conflicts.length - 3} more` : '')),
      (btns.length > 0 || v.known > 0) && h('div.row2', {}, btns, can && h('button.link', { type: 'button', onclick: x => { note = h('input', { placeholder: 'Message to the organizer', 'aria-label': 'Message to the organizer' }); x.currentTarget.replaceWith(note); note.focus(); } }, 'Add a message'), h('button.link', { type: 'button', onclick: () => { const d = e.allDay ? utcDay(e.start) : a; localStorage.setItem('calview', view = 'day'); goTo('#/calendar/' + iso(d)); } }, 'Show in calendar'))));
  return box;
}

export function plannerKey(k) {
  if (el.dataset.kind === 'tasks') { if (k === 'n') { $('.addt input', el)?.focus(); return true; } return false; }
  const r = { t: () => { cur = new Date(); scrolled = null; draw(); }, ArrowLeft: () => move(-1), ArrowRight: () => move(1), k: () => move(-1), j: () => move(1), m: () => setView('month'), w: () => setView('week'), d: () => setView('day'), a: () => setView('list'), n: () => edit(at9()) }[k];
  r?.(); return !!r;
}
