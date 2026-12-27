// The reading pane: one conversation, newest message open.
import { h, icon, btn, $, api, when, whenLong, size, avatar, toast, oops, menu, dialog } from './util.js';
import { S, pane, act, exportMail, del, closeConv, snoozeMenu, remind, step, folder, pickFolder, pickLabel, saveSettings, key, fromMail } from './app.js';
import { composeFrom, resume } from './composer.js';
import { inviteCard } from './calendar.js';
import { pickTime, soonIn } from './later.js';
import { openSettings } from './settings.js';
import { ready, tell } from './assistant.js';

const convs = new Map(), msgs = new Map();
let shown = null, token = 0;
const put = (m, k, v) => { m.set(k, v); if (m.size > 80) m.delete(m.keys().next().value); return v; };
const getConv = r => {
  const k = S.set.group ? r.conv : 'm' + r.id;
  return convs.get(k) || put(convs, k, api(`conv/${r.conv}?folder=${r.folder}` + (S.set.group ? '' : '&only=' + r.id)).catch(e => { convs.delete(k); throw e; }));
};
const getMsg = id => msgs.get(id) || put(msgs, id, api('msg/' + id).catch(e => { msgs.delete(id); throw e; }));
export function forget(conv) { conv ? convs.delete(conv) : convs.clear(); }
export function prefetch(r) { getConv(r).then(l => l.length && getMsg(l.at(-1).id)).catch(() => { }); }
export function clearReader(el) { token++; shown = null; el.replaceChildren(h('div.idle', {}, icon('mail', 56), h('p', {}, 'Select a message to read it here.'))); }
// openNow is the id of the message being read.
export const openNow = () => shown?.last;
export function readerKey(kind) { if (shown) composeFrom(kind, shown.last); else { const r = S.rows[S.focus]; if (r) composeFrom(kind, r.id); } }

// refreshConv redraws the open conversation, but only when a message came or went.
export async function refreshConv(el, view) {
  const was = shown, t = token; if (!was) return;
  const list = await getConv(was.row);
  if (t === token && list.length && list.map(m => m.id).join() !== was.list.map(m => m.id).join()) showConv(el, was.row, view);
}
export async function showConv(el, row, view) {
  const t = ++token;
  let list;
  try { list = await getConv(row); } catch (e) { return oops(e); }
  if (t !== token) return;
  if (!list.length) return clearReader(el);
  const subject = list[0].subject || '(no subject)';
  const last = [...list].reverse().find(m => m.folder !== 2 && m.folder !== 4) || list.at(-1);
  shown = { row, list, last: last.id };
  const ids = [row.id], f = folder(row.folder);
  const labels = [...new Set(list.flatMap(m => m.labels || []))];
  const bar = h('div.rbar', {}, btn('back', 'Back to list', () => closeConv(), 'bk'), btn('archive', 'Archive (e)', () => act('move', '5', ids)), btn('trash', 'Delete (#)', () => del(ids)), btn('spam', view === '6' ? 'Not spam' : 'Report spam (!)', () => act('move', view === '6' ? '1' : '6', ids)),
    h('span.vr'), btn('mail', 'Mark as unread', () => { act('unread', '', ids); if (!document.body.classList.contains('split')) closeConv(); }), btn('folder', 'Move to (v)', e => pickFolder(e.currentTarget, v => act('move', v, ids))),
    (![2, 3, 4].includes(row.folder) || row.pin === 'noreply') && btn('clock', 'Snooze (b)', e => snoozeMenu(e.currentTarget, ids, row)),
    btn('label', 'Label (l)', e => pickLabel(e.currentTarget, labels, async (n, on) => { await act(on ? 'label' : 'unlabel', n, ids); forget(row.conv); showConv(el, row, view); })),
    h('span.grow'), ready() && btn('ai', 'Summarize', () => tell('Summarize this conversation')), btn('down', 'Next (j)', () => step(1)), btn('down', 'Previous (k)', () => step(-1), 'flip'));
  const wrap = h('div.conv', {}, h('div.subj', {}, h('h2', {}, subject), f && h('span.fo', {}, f.name), labels.map(id => S.boot.labels.find(l => l.id === id)).filter(Boolean).map(l => h('span.lb', { style: { '--c': l.color } }, l.name))));
  const expand = new Set([list.at(-1).id, last.id, row.id, ...list.filter(m => m.unread).slice(-5).map(m => m.id)]);
  // A long run of already-read messages folds into one line.
  const cards = list.map(m => card(m, expand.has(m.id), list.length));
  const fold = list.length > 6 ? list.slice(1, -2).filter(m => !expand.has(m.id)).length : 0;
  if (fold > 3) {
    const hide = cards.filter((c, i) => i > 0 && i < list.length - 2 && !expand.has(list[i].id)); hide.forEach(c => c.hidden = true);
    const b = h('button.fold', { type: 'button', onclick: () => { hide.forEach(c => c.hidden = false); b.remove(); } }, `Show ${fold} earlier messages`);
    cards.splice(1, 0, b);
  }
  wrap.append(...cards);
  if (last.folder !== 2) wrap.append(h('div.answer', {}, h('button.btn', { type: 'button', onclick: () => composeFrom('reply', last.id) }, icon('reply', 18), 'Reply'), h('button.btn', { type: 'button', onclick: () => composeFrom('all', last.id) }, icon('replyall', 18), 'Reply all'), h('button.btn', { type: 'button', onclick: () => composeFrom('forward', last.id) }, icon('forward', 18), 'Forward'), ready() && h('button.btn', { type: 'button', title: 'The assistant writes a draft for you to check', onclick: () => tell('Write a draft reply to this message') }, icon('ai', 18), 'Draft with AI')));
  const sc = pane(h('div.rscroll', {}, wrap));
  el.replaceChildren(bar, sc);
  const open = cards.filter(c => c.classList?.contains('openm'));
  if (list.length > 1 && open.length) requestAnimationFrame(() => { sc.scrollTop = Math.max(0, open[0].offsetTop - 60); });
}

const person = (p, own) => p.name && p.name !== p.email ? p.name : p.email;
function card(m, openNow, n) {
  const c = h('article.msg');
  const draw = async open => {
    c.classList.toggle('openm', open);
    if (!open) {
      c.replaceChildren(h('button.mini', { type: 'button', onclick: () => draw(true) }, avatar(m.fromName, m.fromEmail, 32), h('b', {}, m.fromName || m.fromEmail || '(unknown)'), h('span.sn', {}, m.snippet), m.files > 0 && icon('clip', 15), h('time', {}, when(m.date))));
      return;
    }
    let d; try { d = await getMsg(m.id); } catch (e) { return oops(e); }
    const vis = d.to.filter(p => p.type !== 'bcc'), own = new Set(S.boot.accounts.map(a => a.email.toLowerCase()));
    const names = vis.map(p => own.has(p.email.toLowerCase()) ? 'me' : person(p));
    const det = h('div.det', { hidden: true }, [['From', [d.from]], ['To', d.to.filter(p => p.type === 'to')], ['Cc', d.to.filter(p => p.type === 'cc')], ['Bcc', d.to.filter(p => p.type === 'bcc')]].filter(x => x[1].length).map(([k, v]) => h('div', {}, h('span', {}, k), h('span', {}, v.map(p => p.name && p.email && p.name !== p.email ? `${p.name} <${p.email}>` : p.email || p.name).join(', ')))), h('div', {}, h('span', {}, 'Date'), h('span', {}, whenLong(d.date))), folder(m.folder) && h('div', {}, h('span', {}, 'In'), h('span', {}, folder(m.folder).name + (n > 1 ? `, listed as one line with ${n - 1} other ${n === 2 ? 'message' : 'messages'} of this conversation` : ''))));
    const files = d.files.filter(f => !f.inline), pics = S.set.images === 'always' || S.set.trusted.includes(d.from.email.toLowerCase());
    const frame = h('iframe', { title: 'Message content', sandbox: 'allow-same-origin allow-popups allow-popups-to-escape-sandbox', src: `api/msg/${m.id}/html${pics ? '?images=1' : ''}` });
    fit(frame);
    const show = () => { frame.src = `api/msg/${m.id}/html?images=1`; $('.banner', c)?.remove(); };
    const more = e => menu(e.currentTarget, [
      { text: 'Reply all', icon: 'replyall', run: () => composeFrom('all', m.id) }, { text: 'Forward', icon: 'forward', run: () => composeFrom('forward', m.id) }, { sep: 1 },
      m.folder === 3 && { text: m.at ? 'Change reply reminder…' : 'Remind me if nobody replies…', icon: 'clock', run: () => pickTime(c.querySelector('.mh .ib:last-child'), 'Remind me if nobody replies by', t => { m.at = t; remind(m.id, t).then(() => draw(true)); }, { ok: 'Remind me', more: [m.at && { text: 'Stop waiting for a reply', icon: 'x', run: () => { m.at = 0; remind(m.id, 0).then(() => draw(true)); } }] }) },
      { text: 'Make a task…', icon: 'check', run: () => fromMail(m.id, 'task') }, { text: 'Make an event…', icon: 'calendar', run: () => fromMail(m.id, 'event') }, { sep: 1 },
      { text: 'Print or save as PDF', icon: 'print', run: () => print(m.id, pics) }, d.raw && { text: 'Download original', icon: 'dl', run: () => { location.href = `api/msg/${m.id}/source`; } },
      { text: 'Export to PST', icon: 'dl', run: () => exportMail({ ids: [m.id] }) },
      d.headers && { text: 'Show headers', icon: 'key', run: () => dialog('Message headers', h('pre.hdr', {}, d.headers), [], 'big') }, { text: 'Create a rule from this…', icon: 'rule', run: () => openSettings('rules', { from: d.from.email, name: d.from.name }) }]);
    const head = h('div.mh', { onclick: e => { if (!e.target.closest('button') && !getSelection().toString()) draw(false); } }, avatar(d.from.name, d.from.email, 40),
      h('div.grow', {}, h('div.fr', {}, h('b', {}, d.from.name || d.from.email || '(unknown)'), d.from.name && d.from.email && h('span.em', {}, '<' + d.from.email + '>'), d.unsubscribe && h('button.link', { type: 'button', onclick: () => open_(d.unsubscribe) }, 'Unsubscribe')),
        h('button.to', { type: 'button', onclick: () => { det.hidden = !det.hidden; } }, 'to ' + (names.slice(0, 4).join(', ') || '(nobody)') + (names.length > 4 ? ` and ${names.length - 4} more` : ''), icon('down', 14))),
      h('time', { title: whenLong(d.date) }, when(d.date)),
      m.folder === 2 ? h('button.btn', { type: 'button', onclick: () => composeFrom('draft', m.id) }, 'Edit draft') : [h('button.ib.st' + (m.starred ? '.on' : ''), { type: 'button', title: 'Star', 'aria-label': 'Star', onclick: async e => { m.starred = !m.starred; e.currentTarget.classList.toggle('on', m.starred); await api('act', { ids: [m.id], do: 'star', value: m.starred ? '1' : '0' }).catch(oops); const r = S.rows.find(r => r.id === m.id); if (r) { r.starred = m.starred; } } }, icon('star')), btn('reply', 'Reply (r)', () => composeFrom('reply', m.id)), btn('more', 'More', more)]);
    c.replaceChildren(...[head, det,
      m.folder === 4 && m.at > 0 && h('div.banner', {}, icon('clock', 18), h('span.grow', {}, 'Goes out ' + soonIn(new Date(m.at * 1000)) + '.'), h('button.link', { type: 'button', onclick: () => api('retry', { id: m.id }).then(() => { closeConv(); toast('Sending now…'); }).catch(oops) }, 'Send now'), h('button.link', { type: 'button', onclick: () => api('unsend', { id: m.id }).then(x => { closeConv(); resume(x); }).catch(oops) }, 'Edit or cancel')),
      m.folder === 3 && m.at > 0 && h('div.banner', {}, icon('clock', 18), h('span.grow', {}, 'You get a reminder if nobody replies by ' + soonIn(new Date(m.at * 1000)) + '.'), h('button.link', { type: 'button', onclick: () => { m.at = 0; remind(m.id, 0).then(() => draw(true)); } }, 'Cancel')),
      m.error && h('div.banner.bad', {}, h('span.grow', {}, 'Not sent: ' + m.error), h('button.link', { type: 'button', onclick: () => api('retry', { id: m.id }).then(() => toast('Trying again.')).catch(oops) }, 'Try again'), h('button.link', { type: 'button', onclick: () => api('unsend', { id: m.id }).then(x => { closeConv(); resume(x); }).catch(oops) }, 'Edit')),
      d.remote > 0 && !pics && h('div.banner', {}, icon('image', 18), h('span.grow', {}, 'Pictures from the internet are not loaded, so the sender cannot tell you opened this.'), h('button.link', { type: 'button', onclick: show }, 'Show pictures'), d.from.email && h('button.link', { type: 'button', onclick: () => { saveSettings({ trusted: [...S.set.trusted, d.from.email.toLowerCase()] }); show(); } }, 'Always for this sender')),
      d.invite && inviteCard(d.invite, m.id, () => { msgs.delete(m.id); draw(true); }),
      frame, files.length && h('div.files', {}, h('div.fh', {}, `${files.length} attachment${files.length > 1 ? 's' : ''}`), files.map(attachment))].filter(Boolean));
  };
  draw(openNow);
  return c;
}
const open_ = u => window.open(u, '_blank', 'noopener,noreferrer');

// fit makes the frame exactly as tall as the message, and keeps shortcuts working inside it.
function fit(fr) {
  fr.addEventListener('load', () => {
    const d = fr.contentDocument; if (!d?.body) return;
    const go = () => {
      if (!fr.isConnected) return;
      // Older mail lays out in quirks mode, where the body always fills the frame, so measure the content itself.
      const range = d.createRange(); range.selectNodeContents(d.body);
      const y = Math.max(range.getBoundingClientRect().bottom + (fr.contentWindow.scrollY || 0), 20), wide = d.documentElement.scrollWidth > d.documentElement.clientWidth + 1;
      const w = Math.ceil(y + 12 + (wide ? 16 : 0));
      if (Math.abs(w - fr.offsetHeight) > 1) fr.style.height = w + 'px';
    };
    d.documentElement.style.overflowY = 'hidden'; d.documentElement.style.height = 'auto'; d.body.style.height = 'auto'; d.body.style.minHeight = '0';
    go(); const o = new fr.contentWindow.ResizeObserver(go); o.observe(d.body); [...d.body.children].slice(0, 200).forEach(k => o.observe(k));
    d.querySelectorAll('img').forEach(i => i.complete || i.addEventListener('load', go));
    d.addEventListener('keydown', key);
    d.addEventListener('pointerdown', () => document.dispatchEvent(new PointerEvent('pointerdown')));
    fr.classList.add('ready');
  });
}
function print(id, pics) {
  const f = h('iframe.pr', { src: `api/msg/${id}/html?print=1${pics ? '&images=1' : ''}` });
  f.addEventListener('load', () => { f.contentWindow.focus(); f.contentWindow.print(); setTimeout(() => f.remove(), 60000); });
  document.body.append(f);
}
const KINDS = { pdf: '#c5221f', doc: '#185abc', docx: '#185abc', xls: '#188038', xlsx: '#188038', csv: '#188038', ppt: '#c26401', pptx: '#c26401', zip: '#5f6368', eml: '#0b57d0' };
function attachment(f) {
  const ext = (f.name.match(/\.(\w{1,5})$/)?.[1] || 'file').toLowerCase(), img = /^image\/(png|jpe?g|gif|webp|bmp)$/.test(f.mime), url = `api/file/${f.id}`;
  const can = img || f.mime === 'application/pdf' || ext === 'pdf' || ext === 'txt' || f.mime === 'text/plain' || ext === 'eml' || f.mime === 'message/rfc822';
  return h('div.file', {}, h('button.fb', { type: 'button', title: (can ? 'Open ' : 'Download ') + f.name, onclick: () => can ? view(f, img, ext) : (location.href = url + '?dl=1') },
    img && f.size < 15e6 ? h('img', { src: url, loading: 'lazy', alt: '' }) : h('span.ext', { style: { background: KINDS[ext] || '#5f6368' } }, ext.toUpperCase()), h('span.grow', {}, h('b', {}, f.name), h('small', {}, size(f.size)))), h('a.ib', { href: url + '?dl=1', title: 'Download', 'aria-label': 'Download ' + f.name }, icon('dl', 18)));
}
function view(f, img, ext) {
  const url = `api/file/${f.id}`, eml = ext === 'eml' || f.mime === 'message/rfc822';
  const d = dialog(f.name, img ? h('img.pv', { src: url, alt: f.name }) : h('iframe.pv', { src: eml ? url + '/eml' : url, title: f.name, sandbox: eml ? 'allow-same-origin allow-popups' : null }), [{ text: 'Download', run: () => { location.href = url + '?dl=1'; return false; } }, { text: 'Close', primary: true }], 'big');
  d.addEventListener('click', e => { if (e.target === d) d.close(); });
}
