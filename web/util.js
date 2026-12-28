// Small helpers shared by every part of the interface.
import { FLUENT } from './fluent.js';
export const desktop = window.desktop; // only there in the desktop app
// The folder this page is served from: / or a sub-path such as /mail/.
export const BASE = new URL('.', location.href).pathname;
const P = {
  theme: 'M12 4a8 8 0 1 0 0 16c1.500 0 2-1 1.500-2-.6-1.400.2-2.500 1.700-2.500H17a3 3 0 0 0 3-3C20 7.500 16.500 4 12 4zM8 12v.1M10 8.500v.1M14.500 8.500v.1',
  up: 'M7 14l5-5 5 5',
  ai: 'M10 4l1.700 4.800L16.500 10.500l-4.800 1.700L10 17l-1.700-4.800L3.500 10.500l4.800-1.700zM18 15v5M15.500 17.500h5', stop: 'M7 7h10v10H7z',
  pin: 'M12 21c-4-5-7-8-7-11.500a7 7 0 0 1 14 0c0 3.500-3 6.500-7 11.500zM12 7.500v4M10 9.500h4',
  bell: 'M6 17V11a6 6 0 0 1 12 0v6l2 2H4zM10 21h4', clock: 'M12 4a8 8 0 1 0 0 16 8 8 0 0 0 0-16zM12 8v4.500l3 2', calendar: 'M4 6h16v14H4zM4 10h16M8 3v4M16 3v4', phone: 'M7 3h10v18H7zM11 18h2',
  menu: 'M4 6h16M4 12h16M4 18h16', search: 'M11 4a7 7 0 1 0 0 14 7 7 0 0 0 0-14zM20 20l-4-4', tune: 'M4 7h10M18 7h2M4 17h2M10 17h10M16 5v4M8 15v4',
  pen: 'M4 20h4L19 9l-4-4L4 16zM13.5 6.5l4 4', inbox: 'M4 13l3-8h10l3 8v6H4zM4 13h5a3 3 0 0 0 6 0h5', star: 'M12 4l2.5 5.2 5.5.8-4 4 1 5.8-5-2.8-5 2.8 1-5.8-4-4 5.5-.8z',
  send: 'M4 12L20 4l-5 16-4-7zM11 13l9-9', drafts: 'M6 3h8l4 4v14H6zM14 3v4h4M9 13h6M9 17h4', outbox: 'M4 13v6h16v-6M12 15V4M8 8l4-4 4 4', archive: 'M4 5h16v4H4zM6 9v10h12V9M10 13h4',
  spam: 'M8 3h8l5 5v8l-5 5H8l-5-5V8zM12 8v5M12 16v.5', trash: 'M5 7h14M10 7V4h4v3M7 7l1 13h8l1-13M10 11v5M14 11v5', all: 'M4 7l8-4 8 4v10l-8 4-8-4zM4 7l8 5 8-5M12 12v9',
  folder: 'M4 6h6l2 2h8v11H4z', label: 'M4 6h10l6 6-6 6H4z', plus: 'M12 5v14M5 12h14', gear: 'M12 9a3 3 0 1 0 0 6 3 3 0 0 0 0-6zM19 12l2-1.5-2-3.5-2.4 1a7 7 0 0 0-1.7-1L14.500 4h-5l-.4 3a7 7 0 0 0-1.700 1L5 7 3 10.500 5 12l-2 1.500L5 17l2.400-1a7 7 0 0 0 1.700 1l.4 3h5l.4-3a7 7 0 0 0 1.700-1l2.400 1 2-3.500z',
  sync: 'M20 12a8 8 0 0 1-14 5.300M4 12A8 8 0 0 1 18 6.700M18 3v4h-4M6 21v-4h4', moon: 'M20 14A8 8 0 1 1 10 4a6.500 6.500 0 0 0 10 10z', sun: 'M12 8a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.500 1.500M17.500 17.500L19 19M19 5l-1.500 1.500M6.500 17.500L5 19',
  x: 'M6 6l12 12M18 6L6 18', check: 'M5 12l5 5 9-10', down: 'M7 10l5 5 5-5', right: 'M10 7l5 5-5 5', back: 'M19 12H5M11 6l-6 6 6 6', more: 'M12 5v.1M12 12v.1M12 19v.1', clip: 'M19 11l-7.500 7.500a4.500 4.500 0 0 1-6.400-6.400L13 4.200a3 3 0 0 1 4.300 4.300l-7.800 7.700a1.500 1.500 0 0 1-2.100-2.100L14 7.500',
  reply: 'M10 7L4 12l6 5v-3c5 0 8 1 10 5 0-6-3-9-10-9z', replyall: 'M8 7l-6 5 6 5M13 7l-6 5 6 5v-3c4 0 6 1 8 5 0-6-2-9-8-9z', forward: 'M14 7l6 5-6 5v-3c-5 0-8 1-10 5 0-6 3-9 10-9z',
  mail: 'M4 6h16v12H4zM4 7l8 6 8-6', mailopen: 'M4 10l8-6 8 6v9H4zM4 10l8 5 8-5', print: 'M7 8V4h10v4M5 8h14v8h-3M8 16H5V8M8 13h8v7H8z', dl: 'M12 4v11M7 11l5 5 5-5M5 20h14', image: 'M4 5h16v14H4zM8 11a1.500 1.500 0 1 0 0-3 1.500 1.500 0 0 0 0 3zM4 17l5-4 3 2 4-4 4 4',
  min: 'M6 18h12', max: 'M9 4H4v5M15 20h5v-5M4 4l6 6M20 20l-6-6', bold: 'M7 5h6a3.500 3.500 0 0 1 0 7H7zM7 12h7a3.500 3.500 0 0 1 0 7H7z', italic: 'M10 5h7M7 19h7M14 5l-4 14', underline: 'M7 4v7a5 5 0 0 0 10 0V4M6 20h12', strike: 'M5 12h14M16 7c-1-2-7-3-8 0-.5 2 1 3 4 4M8 16c1 3 8 3 8.500 0',
  ul: 'M9 6h11M9 12h11M9 18h11M5 6v.1M5 12v.1M5 18v.1', ol: 'M10 6h10M10 12h10M10 18h10M4 5l1-1v4M4 11h2l-2 3h2M4 16h2l-1 1.500 1 1.500H4', left: 'M4 6h16M4 10h10M4 14h16M4 18h10', center: 'M4 6h16M7 10h10M4 14h16M7 18h10', ralign: 'M4 6h16M10 10h10M4 14h16M10 18h10',
  link: 'M10 14a4 4 0 0 0 6 0l3-3a4 4 0 0 0-6-6l-1 1M14 10a4 4 0 0 0-6 0l-3 3a4 4 0 0 0 6 6l1-1', table: 'M4 5h16v14H4zM4 10h16M4 14.500h16M10 5v14M15 5v14', quote: 'M6 8h4v5a4 4 0 0 1-3 4M14 8h4v5a4 4 0 0 1-3 4', clear: 'M7 5h12M13 5l-3 14M4 4l16 16', color: 'M6 17l6-13 6 13M8.500 12h7M4 21h16', hilite: 'M5 15l9-9 4 4-9 9H5zM4 21h16', indent: 'M4 6h16M11 10h9M11 14h9M4 18h16M4 10l3 2-3 2', important: 'M12 4v10M12 19v.1', rule: 'M4 5h16l-6 8v6l-4-2v-4z', upload: 'M12 16V5M7 10l5-5 5 5M5 20h14', user: 'M12 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8zM4 20c1-4 4-6 8-6s7 2 8 6', out: 'M10 4H5v16h5M14 8l4 4-4 4M18 12H9', key: 'M4 7h16v10H4zM7 10v.1M11 10v.1M15 10v.1M8 14h8',
};
export function icon(name, size = 20) {
  const s = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
  s.setAttribute('viewBox', '0 0 24 24'); s.setAttribute('width', size); s.setAttribute('height', size);
  s.setAttribute('class', 'i i-' + name); s.setAttribute('aria-hidden', 'true');
  const p = document.createElementNS('http://www.w3.org/2000/svg', 'path');
  p.setAttribute('d', P[name] || ''); s.append(p);
  // Both drawings are there; the look decides in CSS which one shows.
  const f = p.cloneNode(); f.setAttribute('d', FLUENT[name] || ''); f.setAttribute('transform', 'scale(1.2)'); f.setAttribute('class', 'fl'); s.append(f);
  return s;
}
const tidy = kids => kids.flat(9).filter(k => k != null && k !== false && k !== 0);
// fill replaces an element's content, skipping the falsy leftovers of conditions.
export const fill = (e, ...kids) => e.replaceChildren(...tidy(kids));
export const add = (e, ...kids) => e.append(...tidy(kids));
export function h(tag, props, ...kids) {
  const [t, ...cls] = tag.split('.');
  const e = document.createElement(t || 'div');
  if (cls.length) e.className = cls.join(' ');
  for (const k in props || {}) {
    const v = props[k];
    if (v == null || v === false) continue;
    if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
    else if (k === 'style' && typeof v === 'object') for (const s in v) e.style.setProperty(s, v[s]);
    else if (k in e && k !== 'list' && k !== 'form' && typeof v !== 'string') e[k] = v;
    else e.setAttribute(k, v === true ? '' : v);
  }
  e.append(...tidy(kids));
  return e;
}
export const btn = (ic, label, onclick, cls = '') => h('button.ib' + (cls && '.' + cls), { type: 'button', title: label, 'aria-label': label, onclick }, icon(ic));
export const $ = (s, r = document) => r.querySelector(s);

export const TOO_BIG = 'The web server in front of Mailroom refuses uploads this large. In nginx, set client_max_body_size 200m; for Mailroom.';
export async function api(path, body, opt = {}) {
  const r = await fetch('api/' + path, body === undefined ? opt : { method: 'POST', headers: { 'X-Mailroom': '1', 'Content-Type': 'application/json' }, body: JSON.stringify(body), ...opt });
  if (r.status === 401) { location.replace('login.html'); throw new Error('signed out'); }
  if (r.status === 413) throw Object.assign(new Error(TOO_BIG), { final: true });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || 'Something went wrong (' + r.status + ').');
  return j;
}

const loc = navigator.language;
const fT = new Intl.DateTimeFormat(loc, { hour: '2-digit', minute: '2-digit' });
const fD = new Intl.DateTimeFormat(loc, { day: 'numeric', month: 'short' });
const fY = new Intl.DateTimeFormat(loc, { day: '2-digit', month: '2-digit', year: '2-digit' });
const fL = new Intl.DateTimeFormat(loc, { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' });
export function when(sec) {
  const d = new Date(sec * 1000), n = new Date();
  if (d.toDateString() === n.toDateString()) return fT.format(d);
  return d.getFullYear() === n.getFullYear() ? fD.format(d) : fY.format(d);
}
export const whenLong = sec => fL.format(new Date(sec * 1000));
export const size = n => n < 1024 ? n + ' B' : n < 1048576 ? Math.round(n / 1024) + ' KB' : n < 1073741824 ? (n / 1048576).toFixed(1) + ' MB' : (n / 1073741824).toFixed(1) + ' GB';
export const num = n => n.toLocaleString(loc);

const hues = ['#1a73e8', '#188038', '#c5221f', '#b06000', '#8430ce', '#00796b', '#a50e5b', '#3c5a99', '#6b5b00', '#455a64'];
export function avatar(name, email, sz = 36, two) {
  const s = (name || email || '?').replace(/^['"(\s]+/, '');
  let x = 0; for (const c of (email || name || '')) x = (x * 31 + c.charCodeAt(0)) >>> 0;
  return h('span.av', { style: { background: hues[x % hues.length], width: sz + 'px', height: sz + 'px', 'font-size': sz * .44 + 'px' }, 'aria-hidden': 'true' }, ((s[0] || '?') + (two && s.match(/^\S+ +(?:.* )?([\p{L}])\S*$/u)?.[1] || '')).toUpperCase());
}

export function toast(text, action, run, ms = 6000) {
  $('#toast')?.remove();
  const t = h('div', { role: 'status' }, h('span', {}, text), action && h('button', { type: 'button', onclick: () => { t.remove(); run(); } }, action), h('button.tx', { type: 'button', 'aria-label': 'Dismiss', onclick: () => t.remove() }, icon('x', 16)));
  t.id = 'toast';
  ([...document.querySelectorAll('dialog[open]')].pop() || document.body).append(t); // a page behind an open dialog is covered
  const timer = setTimeout(() => t.remove(), ms);
  return () => { clearTimeout(timer); t.remove(); };
}
export const oops = e => { if (e.message !== 'signed out') toast(e.message, null, null, 9000); };

let openMenu;
export function closeMenu() { openMenu?.remove(); openMenu = null; }
document.addEventListener('pointerdown', e => { if (openMenu && !openMenu.contains(e.target)) closeMenu(); }, true);
// menu shows items [{text, icon, run, color, checked, sep, head}] near an element or point; with find it gets a filter box.
export function menu(at, items, { find } = {}) {
  closeMenu();
  const list = h('div.mlist');
  const m = openMenu = h('div.menu', { role: 'menu' });
  let cur = -1, btns = [];
  const draw = q => {
    btns = []; cur = -1;
    list.replaceChildren(...items.filter(i => i && (!q || (i.text && !i.head && i.text.toLowerCase().includes(q)))).map(i => {
      if (i.sep) return h('hr');
      if (i.head) return h('div.mhead', {}, i.text);
      const b = h('button', { type: 'button', role: 'menuitem', onclick: () => { closeMenu(); i.run(); } }, i.color ? h('span.dot', { style: { background: i.color } }) : i.icon ? icon(i.icon, 18) : h('span.nil'), h('span.grow', {}, i.text), i.checked && icon('check', 16), i.key && h('kbd', {}, i.key));
      btns.push(b); return b;
    }));
    if (q && btns.length) { cur = 0; btns[0].classList.add('on'); }
  };
  if (find) m.append(h('input.mfind', { placeholder: find, 'aria-label': find, oninput: e => draw(e.target.value.trim().toLowerCase()) }));
  m.append(list); draw('');
  m.addEventListener('keydown', e => {
    e.stopPropagation();
    if (e.key === 'Escape') return closeMenu();
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault(); btns[cur]?.classList.remove('on');
      cur = (cur + (e.key === 'ArrowDown' ? 1 : -1) + btns.length) % btns.length;
      btns[cur]?.classList.add('on'); btns[cur]?.scrollIntoView({ block: 'nearest' });
      if (!find) btns[cur]?.focus();
    } else if (e.key === 'Enter' && find && btns[cur]) { e.preventDefault(); btns[cur].click(); }
  });
  document.body.append(m);
  const r = at.getBoundingClientRect ? at.getBoundingClientRect() : { left: at.x, bottom: at.y, top: at.y, right: at.x };
  const w = m.offsetWidth, hh = m.offsetHeight;
  m.style.left = Math.max(8, Math.min(r.left, innerWidth - w - 8)) + 'px';
  m.style.top = (r.bottom + hh + 8 > innerHeight && r.top - hh > 8 ? r.top - hh - 4 : Math.min(r.bottom + 4, Math.max(8, innerHeight - hh - 8))) + 'px';
  (find ? m.firstChild : btns[0])?.focus();
}

export function dialog(title, body, buttons = [], cls = '') {
  const before = document.activeElement;
  const d = h('dialog' + (cls && '.' + cls), {}, h('header', {}, h('h2', {}, title), btn('x', 'Close', () => d.close())), h('div.dbody', {}, body),
    buttons.length && h('footer', {}, buttons.map(b => h('button.btn' + (b.primary ? '.primary' : '') + (b.danger ? '.danger' : ''), { type: 'button', onclick: async () => { try { if (await b.run?.() !== false) d.close(); } catch (e) { oops(e); } } }, b.text))));
  d.addEventListener('close', () => { const t = $('#toast', d); if (t) document.body.append(t); d.remove(); before?.focus?.(); });
  d.addEventListener('keydown', e => e.stopPropagation());
  document.body.append(d); d.showModal();
  return d;
}
export const ask = (title, value, ok = 'Save') => new Promise(res => {
  const i = h('input', { value, 'aria-label': title });
  let v = null;
  const d = dialog(title, i, [{ text: 'Cancel' }, { text: ok, primary: true, run: () => { v = i.value.trim(); } }], 'small');
  i.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); v = i.value.trim(); d.close(); } });
  d.addEventListener('close', () => res(v || null)); i.focus(); i.select();
});
export const sure = (title, text, ok) => new Promise(res => {
  let v = false;
  dialog(title, h('p', {}, text), [{ text: 'Cancel' }, { text: ok, danger: true, run: () => { v = true; } }], 'small').addEventListener('close', () => res(v));
});
export const debounce = (f, ms) => { let t; return (...a) => { clearTimeout(t); t = setTimeout(f, ms, ...a); }; };
// highlight returns text split into nodes with matches of terms marked.
export function mark(text, terms) {
  if (!terms?.length || !text) return [text || ''];
  const re = new RegExp('(' + terms.map(t => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')).join('|') + ')', 'gi');
  return text.split(re).map((p, i) => i % 2 ? h('mark', {}, p) : p).filter(p => p !== '');
}
