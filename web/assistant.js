// The assistant: a panel in which mail is searched, sorted and answered in plain words.
import { h, icon, btn, $, api, when, toast, oops, fill } from './util.js';
import { S, pane, goTo } from './app.js';
import { composeFrom, resume, flush, reopen } from './composer.js';
import { openSettings } from './settings.js';
import { openNow } from './reader.js';

let el, log, box, go, busy = null, items = new Map();
const newId = () => [...crypto.getRandomValues(new Uint8Array(12))].map(b => b.toString(16).padStart(2, '0')).join('');
let chat = sessionStorage.getItem('ai') || newId();
sessionStorage.setItem('ai', chat);

export const ready = () => S.boot.ai.models.length > 0;
const roomy = matchMedia('(min-width: 1000px)');
let folded = false; // the folder menu was put away to make room

export function assistant(open = !document.body.classList.contains('ai-open')) {
  if (!el) build();
  if (open && roomy.matches && innerWidth < 1400 && !document.body.classList.contains('nav-min')) { document.body.classList.add('nav-min'); folded = true; }
  if (!open && folded) { document.body.classList.remove('nav-min'); folded = false; }
  document.body.classList.toggle('ai-open', open);
  el.hidden = !open;
  sessionStorage.setItem('ai-open', open ? '1' : '');
  if (open) { draw(); box.focus(); }
}
// tell opens the panel and puts a question.
export function tell(text) { assistant(true); if (ready()) say(text); }
// The panel comes back after a reload, with what was in it.
export function restore() {
  if (!sessionStorage.getItem('ai-open')) return;
  assistant(true);
  api('ai/chat?id=' + chat).then(r => { r.items.forEach(x => items.set(x.id, x)); draw(); }).catch(() => { });
}
// modelsChanged redraws what depends on the settings.
export function modelsChanged() { if (el && !el.hidden && !busy) { head(); if (!items.size) draw(); } }

function build() {
  log = h('div.ailog', { 'aria-live': 'polite' });
  box = h('textarea', { rows: '1', placeholder: 'Ask, or say what to do', 'aria-label': 'Message to the assistant', oninput: grow });
  go = h('button.ib.aigo', { type: 'submit' });
  el = h('aside.ai', { 'aria-label': 'Assistant' }, h('header'), log, h('form', { onsubmit: e => { e.preventDefault(); if (busy) return busy.abort(); const t = box.value.trim(); if (t) { box.value = ''; grow(); say(t); } } }, box, go));
  box.addEventListener('keydown', e => {
    e.stopPropagation();
    if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); if (!busy) el.querySelector('form').requestSubmit(); }
    else if (e.key === 'Escape') busy ? busy.abort() : assistant(false);
  });
  log.addEventListener('click', e => { if (e.target.closest('a[href^="#"]')) aside(); });
  $('.body').append(el); pane(el); head(); working(null);
}
const grow = () => { box.style.height = 'auto'; box.style.height = Math.min(box.scrollHeight + 2, 180) + 'px'; };
function head() {
  const a = S.boot.ai;
  fill($('header', el), icon('ai'), h('h2', {}, 'Assistant'), h('span.grow'),
    a.models.length > 1 && h('select', { title: 'Model', 'aria-label': 'Model', onchange: async e => { try { S.boot.ai = await api('ai/model', { do: 'set', use: +e.target.value, askAll: a.askAll }); } catch (x) { oops(x); } } }, a.models.map(m => h('option', { value: String(m.id), selected: m.id === a.use }, m.name))),
    btn('plus', 'New conversation', fresh), btn('gear', 'Settings of the assistant', () => openSettings('ai')), btn('x', 'Close', () => assistant(false)));
}
function fresh() { busy?.abort(); chat = newId(); sessionStorage.setItem('ai', chat); items = new Map(); draw(); box.focus(); }

function working(c) {
  busy = c;
  const t = c ? 'Stop' : 'Send';
  go.title = t; go.setAttribute('aria-label', t); go.replaceChildren(icon(c ? 'stop' : 'up'));
  $('.aiwait', log)?.remove();
  if (c) { log.append(h('div.aiwait', {}, h('i'), h('i'), h('i'), h('span', {}, 'Working'))); down(); }
}
// aside uncovers the page on narrow windows, where the panel lies over it.
const aside = () => { if (!roomy.matches) assistant(false); };
const near = () => log.scrollHeight - log.scrollTop - log.clientHeight < 80;
const down = () => { log.scrollTop = log.scrollHeight; };

// screen says what the user has in front of them, so that "this mail" means something.
const screen = draft => ({ zone: Intl.DateTimeFormat().resolvedOptions().timeZone, folder: S.q ? 0 : +S.view || 0, q: S.q, open: openNow() || 0, selected: [...S.sel], draft: draft || 0 });

async function say(text) {
  if (busy) return toast('The assistant is still working. Stop it first.');
  if (!ready()) return draw();
  if (!items.size) log.replaceChildren();
  const draft = await flush();
  run('ai/chat', { id: chat, text, model: S.boot.ai.use, context: screen(draft) });
}
async function answer(it, ok) {
  if (busy) return;
  if (ok) await flush(); // a draft still open in a window is compared with what the card shows
  run('ai/answer', { id: chat, item: it.id, ok, model: S.boot.ai.use });
}

// run reads the items as the server sends them, one JSON object a line.
async function run(path, body) {
  const c = new AbortController(), mine = chat;
  working(c);
  try {
    const r = await fetch('api/' + path, { method: 'POST', headers: { 'X-Mailroom': '1', 'Content-Type': 'application/json' }, body: JSON.stringify(body), signal: c.signal });
    if (r.status === 401) return location.replace('login.html');
    if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || 'Something went wrong (' + r.status + ').');
    const rd = r.body.pipeThrough(new TextDecoderStream()).getReader();
    for (let rest = ''; ;) {
      const { done, value } = await rd.read();
      if (done) break;
      const l = (rest + value).split('\n'); rest = l.pop();
      for (const x of l) if (x && mine === chat) arrived(JSON.parse(x));
    }
  } catch (e) {
    if (mine === chat && e.name !== 'AbortError') note(e instanceof TypeError ? 'Mailroom could not be reached.' : e.message);
  }
  if (busy === c) working(null);
}
function note(text) { log.append(h('div.aierr', { role: 'alert' }, h('p', {}, text))); down(); }

function arrived(it) {
  const old = items.get(it.id), stay = near();
  items.set(it.id, it);
  const n = item(it), was = old && $(`[data-i="${it.id}"]`, log);
  if (was) was.replaceWith(n); else { const w = $('.aiwait', log); w ? w.before(n) : log.append(n); }
  if (stay || it.kind === 'user') down();
  if (it.kind !== 'step' || it.state !== 'done') return;
  if (it.go && it.hash) { aside(); goTo(it.hash); }
  if (it.sent) {
    reopen(it.mail.id, true);
    const back = () => api('unsend', { id: it.sent }).then(c => resume(c)).catch(oops);
    toast(/^Will/.test(it.text) ? it.text + '.' : 'Sending…', 'Undo', back, S.set.undo * 1000 - 300 > 0 ? S.set.undo * 1000 - 300 : 3000);
  } else if (it.mail) reopen(it.mail.id);
}

function draw() {
  if (!ready()) return fill(log, h('div.aihello', {}, icon('ai', 40), h('h3', {}, 'Work with your mail in plain words'), h('p', {}, 'Connect an AI model first: Claude, ChatGPT, Gemini, or one that runs on your own computer.'), h('button.btn.primary', { type: 'button', onclick: () => openSettings('ai') }, 'Choose a model')));
  if (items.size) { fill(log, [...items.values()].map(item)); return down(); }
  const ideas = [openNow() && 'Summarize this conversation', openNow() && 'Write a draft reply to this message', 'Which unread mail from this week needs an answer?', 'Find invoices from last month and label them Bills', 'From now on, move newsletters to a folder called News', 'What is in my calendar this week?'];
  fill(log, h('div.aihello', {}, icon('ai', 40), h('h3', {}, 'What can I do for you?'), h('p', {}, 'Find, sort and answer mail, make rules, plan events and tasks. Nothing is sent until you press Send.')), h('div.aiideas', {}, ideas.filter(Boolean).slice(0, 5).map(t => h('button', { type: 'button', onclick: () => say(t) }, t))));
}

// ---- items ----
const link = (id, text) => h('a.airef', { href: '#/m/' + id, title: text }, icon('mail', 14), h('span', {}, text || '(no subject)'));
// words puts the little formatting models use into elements; addresses stay plain text on purpose.
function words(t, refs = {}) {
  return t.split(/(\*\*[^*\n]+\*\*|`[^`\n]+`|\[?\bm\d+\b\]?)/).map((p, i) => {
    if (i % 2 === 0) return p;
    if (p.startsWith('**')) return h('b', {}, words(p.slice(2, -2), refs));
    if (p[0] === '`') return h('code', {}, p.slice(1, -1));
    const r = refs[p.replace(/[[\]]/g, '')];
    return r ? link(r.id, r.subject) : p;
  });
}
function text(t, refs) {
  const out = []; let list;
  for (const l of t.split('\n')) {
    const m = l.match(/^(\s*)(?:[-*•]|(\d+)[.)])\s+(.*)$/);
    if (m) {
      const k = m[2] ? 'ol' : 'ul';
      if (list?.localName !== k) out.push(list = h(k, m[2] ? { start: m[2] } : {}));
      list.append(h('li', m[1].length > 1 ? { style: { 'margin-left': '14px' } } : {}, words(m[3], refs)));
    } else if (l.trim()) { list = null; out.push(h('p', {}, words(l.replace(/^#+\s*/, ''), refs))); }
  }
  return out;
}
const who = p => p.name && p.name !== p.email ? `${p.name} <${p.email}>` : p.email;
function mail(m, open) {
  const line = (k, v) => v && h('div', {}, h('span', {}, k), h('span', {}, v)), to = t => m.to.filter(p => p.type === t).map(who).join(', ');
  return h('div.aimail', {}, open && line('From', m.from), line('To', to('to')), line('Cc', to('cc')), line('Bcc', to('bcc')), line('Subject', m.subject || '(no subject)'), m.files?.length > 0 && line('Files', m.files.join(', ')),
    open && m.new?.length > 0 && h('p.ainew', {}, icon('important', 16), h('span', {}, 'You have not written to ' + m.new.join(', ') + ' before.')), h('div.aitext', { tabindex: '0' }, m.text));
}
const row = r => h('a', { href: '#/m/' + r.id }, h('b', {}, r.fromName || r.fromEmail || r.to), h('span', {}, r.subject || '(no subject)'), h('time', {}, when(r.date)));
function item(it) {
  const at = { 'data-i': String(it.id) };
  if (it.kind === 'user') return h('div.aiyou', at, it.text);
  if (it.kind === 'text') return h('div.aisay', at, text(it.text, it.refs));
  if (it.kind === 'error') return h('div.aierr', { ...at, role: 'alert' }, h('p', {}, it.text), h('button.link', { type: 'button', onclick: () => say('Please try again.') }, 'Try again'));
  const asks = it.state === 'ask', big = asks || it.state === 'failed' || it.mail && !it.sent && it.state === 'done' || it.lines?.length;
  const mark = { running: 'sync', ask: it.mail ? 'send' : 'important', done: 'check', failed: 'x', declined: 'x', undone: 'back' }[it.state];
  const name = { declined: 'Not done: ', undone: 'Undone: ' }[it.state] || '';
  const title = it.hash && it.state === 'done' ? h('a.link', { href: it.hash }, it.text) : h('span', {}, name + it.text);
  return h('div.aistep.' + it.state + (big ? '.big' : '') + (asks && it.danger ? '.danger' : ''), at,
    h('div.aihead', {}, icon(mark, 16), h('div.grow', {}, title, it.note && ['done', 'failed'].includes(it.state) && h('small', {}, it.note)), it.undo && h('button.link', { type: 'button', onclick: e => undo(it, e.currentTarget) }, 'Undo')),
    big && it.state !== 'declined' && it.state !== 'undone' && [it.lines?.length > 0 && h('div.ailines', {}, it.lines.map(l => h('p', {}, l))),
      asks && it.rows?.length > 0 && h('div.airows', {}, it.rows.map(row), it.more > 0 && (it.hash ? h('a.link', { href: it.hash }, `and ${it.more} more`) : h('small', {}, `and ${it.more} more`))),
      it.mail && !it.sent && mail(it.mail, asks)],
    asks && h('p.ainote', {}, it.note),
    asks && h('div.aibtns', {}, h('button.btn.' + (it.danger ? 'danger' : 'primary'), { type: 'button', onclick: () => answer(it, true) }, it.ok), h('button.btn', { type: 'button', onclick: () => answer(it, false) }, 'No'), it.mail && h('button.link', { type: 'button', onclick: () => composeFrom('draft', it.mail.id) }, 'Edit first')),
    it.state === 'done' && it.mail && !it.sent && h('div.aibtns', {}, h('button.btn', { type: 'button', onclick: () => composeFrom('draft', it.mail.id) }, icon('pen', 16), 'Open draft')));
}
async function undo(it, b) {
  b.disabled = true;
  try { arrived(await api('ai/undo', { id: chat, item: it.id })); if (it.mail) reopen(it.mail.id); } catch (e) { oops(e); b.disabled = false; }
}
