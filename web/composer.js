// Writing mail: floating windows with a rich editor, autosaved drafts, undo send.
import { BASE, TOO_BIG, h, icon, btn, api, size, toast, oops, menu, closeMenu, dialog, ask, sure, debounce } from './util.js';
import { S } from './app.js';
import { editTemplate } from './texts.js';
import { pickTime, WAITS, soonIn } from './later.js';
import { openSettings } from './settings.js';
import { ready } from './assistant.js';

let dock;
const live = new Set();
const FONTS = ['Calibri', 'Arial', 'Aptos', 'Cambria', 'Courier New', 'Georgia', 'Segoe UI', 'Tahoma', 'Times New Roman', 'Verdana'];
const SIZES = [['1', 'Small'], ['3', 'Normal'], ['5', 'Large'], ['6', 'Huge']];
const COLORS = ['#000000', '#5f6368', '#c5221f', '#e37400', '#b08d00', '#188038', '#1a73e8', '#8430ce', '#ffffff', '#f1f3f4', '#fad2cf', '#fde293', '#ceead6', '#d2e3fc', '#e9d2fd', '#fff475'];

const signature = a => a?.signature ? `<div class="mr-sig"><br>${a.signature}</div>` : '';
export async function composeFrom(kind, id) {
  if (kind === 'draft') for (const w of live) if (w.c.draft === id) return w.focus();
  if (!S.boot.accounts.length && kind !== 'draft') return needAccount();
  try {
    const c = await api(`compose?kind=${kind}&id=${id}`);
    const a = S.boot.accounts.find(a => a.id === c.account);
    if (kind !== 'draft') c.html = c.html.replace('<div><br></div>', '<div><br></div>' + signature(a) + (a?.signature ? '<div><br></div>' : ''));
    window_(c, kind === 'forward' ? 'to' : 'body');
  } catch (e) { oops(e); }
}
export function compose(c = {}) {
  if (!S.boot.accounts.length) return needAccount();
  const a = S.boot.accounts[0];
  window_({ account: a.id, to: [], subject: '', html: '<div><br></div>' + signature(a), files: [], ...c }, 'to');
}
// composeWith starts a message with a text above the signature.
export function composeWith(c, html) { compose({ ...c, ...(html && S.boot.accounts.length ? { html: html + '<div><br></div>' + signature(S.boot.accounts[0]) } : {}) }); }
export const resume = c => window_(c, 'body');
function needAccount() { toast('Add an e-mail account first, so Mailroom knows how to send.', 'Add account', () => openSettings('accounts'), 9000); }

function window_(c, focus) {
  if (!dock) { dock = h('div.dock'); document.body.append(dock); }
  if (innerWidth > 760) for (const w of [...live].slice(0, -1)) w.min(true);
  c.files ||= []; c.to ||= [];
  let dirty = false, saving = null, sent = false, closed = false, uploads = 0;
  const w = h('section.cw', { 'aria-label': 'New message' });
  const head = h('span.grow', {}, c.subject || 'New message'), state = h('small');
  const frame = h('iframe.ed', { src: 'api/editor', title: 'Message text', sandbox: 'allow-same-origin' });
  const files = h('div.cfiles');
  const doc = () => frame.contentDocument;
  const touch = () => { dirty = true; state.textContent = ''; save(); };

  // Recipients as removable chips, with suggestions from everyone you have mailed.
  const fields = {};
  const field = (type, label) => {
    const list = c.to.filter(p => p.type === type), inp = h('input', { 'aria-label': label, autocomplete: 'off', spellcheck: 'false' }), box = h('div.chips'), sug = h('div.sug', { hidden: true });
    let on = 0, got = [];
    const draw = () => { box.replaceChildren(...list.map((p, i) => h('span.pc' + (/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(p.email) ? '' : '.bad'), { title: p.email }, p.name || p.email, h('button', { type: 'button', 'aria-label': 'Remove ' + (p.name || p.email), onclick: () => { list.splice(i, 1); draw(); touch(); } }, icon('x', 12)))), inp); };
    const add = p => { if (!list.some(x => x.email.toLowerCase() === p.email.toLowerCase())) list.push({ name: p.name || '', email: p.email, type }); inp.value = ''; sug.hidden = true; got = []; draw(); inp.focus(); touch(); };
    const commit = () => {
      const v = inp.value.trim(); if (!v) return true;
      for (const part of v.split(/[;,\n](?=(?:[^"]*"[^"]*")*[^"]*$)/).map(s => s.trim()).filter(Boolean)) { const m = part.match(/^"?([^"<]*?)"?\s*<([^>]+)>$/); add(m ? { name: m[1], email: m[2].trim() } : { email: part }); }
      return true;
    };
    const look = debounce(async () => {
      const q = inp.value.trim(); if (!q) { sug.hidden = true; return; }
      got = await api('contacts?q=' + encodeURIComponent(q)).catch(() => []); if (inp.value.trim() !== q) return;
      on = 0; paintSug();
    }, 60);
    const paintSug = () => { sug.hidden = !got.length; sug.replaceChildren(...got.map((p, i) => h('button' + (i === on ? '.on' : ''), { type: 'button', onpointerdown: e => { e.preventDefault(); add(p); } }, h('b', {}, p.name || p.email), p.name && h('small', {}, p.email)))); };
    inp.addEventListener('input', () => { if (/[;,]$/.test(inp.value) || /\n/.test(inp.value)) commit(); else look(); });
    inp.addEventListener('keydown', e => {
      if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && got.length) { e.preventDefault(); on = (on + (e.key === 'ArrowDown' ? 1 : -1) + got.length) % got.length; paintSug(); }
      else if ((e.key === 'Enter' || e.key === 'Tab') && inp.value.trim()) { e.preventDefault(); !sug.hidden && got[on] ? add(got[on]) : commit(); }
      else if (e.key === 'Backspace' && !inp.value && list.length) { list.pop(); draw(); touch(); }
      else if (e.key === 'Escape' && !sug.hidden) { e.stopPropagation(); sug.hidden = true; }
    });
    inp.addEventListener('blur', () => { sug.hidden = true; commit(); });
    draw();
    const row = h('div.cf', { onclick: e => { if (e.target === box || e.target === row) inp.focus(); } }, h('span.cl', {}, label), box, sug);
    fields[type] = { list, inp, row, commit };
    return row;
  };
  const to = field('to', 'To'), cc = field('cc', 'Cc'), bcc = field('bcc', 'Bcc');
  cc.hidden = !fields.cc.list.length; bcc.hidden = !fields.bcc.list.length;
  to.append(h('span.ccb', {}, ['cc', 'bcc'].map(k => h('button.link', { type: 'button', onclick: e => { fields[k].row.hidden = false; fields[k].inp.focus(); e.currentTarget.remove(); }, hidden: !fields[k].row.hidden }, k === 'cc' ? 'Cc' : 'Bcc'))));
  const subj = h('input.subjf', { value: c.subject || '', placeholder: 'Subject', 'aria-label': 'Subject', oninput: () => { head.textContent = subj.value || 'New message'; touch(); } });
  const from = h('select', { 'aria-label': 'From', onchange: () => {
    const a = S.boot.accounts.find(a => a.id == from.value), s = doc().querySelector('.mr-sig'); c.account = a.id;
    if (s) s.outerHTML = signature(a) || '<div class="mr-sig"></div>'; touch();
  } }, S.boot.accounts.map(a => h('option', { value: String(a.id), selected: a.id === c.account }, a.name ? `${a.name} <${a.email}>` : a.email)));

  // Formatting.
  const cmd = (k, v) => { frame.contentWindow.focus(); doc().execCommand('styleWithCSS', false, true); doc().execCommand(k, false, v); touch(); marks(); };
  const tb = {};
  const tool = (ic, label, k, v) => tb[k + (v || '')] = btn(ic, label, () => cmd(k, v));
  const swatch = (ic, label, k) => btn(ic, label, e => { const r = keep(); menu(e.currentTarget, []); const m = document.querySelector('.menu'); m.replaceChildren(h('div.sw', {}, COLORS.map(x => h('button', { type: 'button', title: x, 'aria-label': x, style: { background: x }, onclick: () => { closeMenu(); r(); cmd(k, x); } })))); });
  const keep = () => { const s = doc().getSelection(), r = s.rangeCount ? s.getRangeAt(0).cloneRange() : null; return () => { frame.contentWindow.focus(); if (r) { s.removeAllRanges(); s.addRange(r); } }; };
  const pickSel = (label, opts, k) => { const s = h('select', { title: label, 'aria-label': label, onchange: () => { cmd(k, s.value); } }, opts); return s; };
  const fontS = pickSel('Font', FONTS.map(f => h('option', { value: f, style: { 'font-family': f } }, f)), 'fontName'), sizeS = pickSel('Text size', SIZES.map(([v, t]) => h('option', { value: v, selected: v === '3' }, t)), 'fontSize');
  const insert = html => { cmd('insertHTML', html); };
  const link = async () => { const r = keep(), sel = doc().getSelection().toString(); const u = await ask('Link address', 'https://', 'Insert link'); if (!u || !/^(https?:|mailto:)/i.test(u)) return u && toast('Links must start with https://, http:// or mailto:.'); r(); const a = document.createElement('a'); a.href = u; a.textContent = sel || u; sel ? cmd('createLink', u) : insert(a.outerHTML + '&nbsp;'); };
  const table = async e => { const r = keep(); const v = await ask('Table size (columns x rows)', '3 x 3', 'Insert table'); const m = v?.match(/(\d+)\D+(\d+)/); if (!m) return; r(); insert('<table style="border-collapse:collapse;width:100%">' + ('<tr>' + '<td style="border:1px solid #bbb;padding:4px 8px"><br></td>'.repeat(Math.min(20, m[1])) + '</tr>').repeat(Math.min(100, m[2])) + '</table><div><br></div>'); };
  const file = h('input', { type: 'file', multiple: true, hidden: true, onchange: () => { attach([...file.files]); file.value = ''; } });
  const pic = h('input', { type: 'file', accept: 'image/*', multiple: true, hidden: true, onchange: () => { inline([...pic.files]); pic.value = ''; } });
  const tools = h('div.tools', {}, fontS, sizeS, h('span.vr'), tool('bold', 'Bold (Ctrl+B)', 'bold'), tool('italic', 'Italic (Ctrl+I)', 'italic'), tool('underline', 'Underline (Ctrl+U)', 'underline'), tool('strike', 'Strikethrough', 'strikeThrough'), swatch('color', 'Text colour', 'foreColor'), swatch('hilite', 'Highlight', 'hiliteColor'), h('span.vr'),
    tool('left', 'Align left', 'justifyLeft'), tool('center', 'Align centre', 'justifyCenter'), tool('ralign', 'Align right', 'justifyRight'), tool('ul', 'Bulleted list', 'insertUnorderedList'), tool('ol', 'Numbered list', 'insertOrderedList'), tool('indent', 'Indent', 'indent'), tool('quote', 'Quote', 'formatBlock', 'blockquote'), h('span.vr'), btn('table', 'Table', table), tool('clear', 'Clear formatting', 'removeFormat'));
  const marks = () => { for (const k of ['bold', 'italic', 'underline', 'strikeThrough', 'insertUnorderedList', 'insertOrderedList']) tb[k].classList.toggle('on', doc().queryCommandState(k)); const f = doc().queryCommandValue('fontName').split(',')[0].replace(/["']/g, ''); if (FONTS.includes(f)) fontS.value = f; };

  const drawFiles = () => files.replaceChildren(...c.files.map((f, i) => h('span.cfile', {}, icon('clip', 15), h('span', {}, f.name), h('small', {}, f.pct != null ? f.pct + '%' : size(f.size)), h('button', { type: 'button', 'aria-label': 'Remove ' + f.name, onclick: () => { f.xhr?.abort(); c.files.splice(c.files.indexOf(f), 1); drawFiles(); touch(); } }, icon('x', 13)))));
  const upload = (f, tick) => new Promise((ok, no) => {
    const x = new XMLHttpRequest(); x.open('POST', 'api/files?name=' + encodeURIComponent(f.name || 'image.png')); x.setRequestHeader('X-Mailroom', '1');
    x.upload.onprogress = e => tick?.(Math.round(e.loaded / e.total * 100), x); x.onload = () => x.status === 200 ? ok(JSON.parse(x.response)) : no(new Error(x.status === 413 ? TOO_BIG : 'Could not attach ' + f.name)); x.onerror = () => no(new Error('Could not attach ' + f.name)); x.onabort = () => no(null); x.send(f);
  });
  const attach = async list => {
    for (const f of list) {
      const e = { name: f.name, size: f.size, pct: 0 }; c.files.push(e); drawFiles(); uploads++;
      upload(f, (p, x) => { e.pct = p; e.xhr = x; drawFiles(); }).then(r => { delete e.pct; delete e.xhr; Object.assign(e, r); touch(); }, er => { const i = c.files.indexOf(e); if (i >= 0) c.files.splice(i, 1); er && oops(er); }).finally(() => { uploads--; drawFiles(); });
    }
    if (c.files.reduce((a, f) => a + f.size, 0) > 20e6) toast('Most mail servers refuse messages over about 20 to 25 MB.');
  };
  const inline = async list => { for (const f of list) try { const r = await upload(f); insert(`<img src="${BASE}api/blob/${r.sha}?mime=${encodeURIComponent(r.mime)}" style="max-width:100%">`); } catch (e) { e && oops(e); } };

  const gather = () => {
    for (const k in fields) if (fields[k].inp.value.trim()) fields[k].commit();
    return { ...c, account: +from.value || c.account, to: [...fields.to.list, ...fields.cc.list, ...fields.bcc.list], subject: subj.value, html: doc().body.innerHTML, files: c.files.filter(f => f.sha) };
  };
  const saveNow = async () => {
    if (!dirty || sent || !doc()?.body) return saving;
    dirty = false;
    saving = (saving || Promise.resolve()).then(() => api('draft', gather())).then(r => { c.draft = r.id; state.textContent = 'Draft saved'; }, e => { dirty = true; state.textContent = 'Draft not saved'; });
    return saving;
  };
  const save = debounce(saveNow, 1500);
  const done = () => { closed = true; live.delete(me); w.remove(); };
  const close = async () => { if (!closed) { w.hidden = true; await saveNow(); if (state.textContent === 'Draft not saved') { w.hidden = false; return toast('The draft could not be saved, so the window stays open.'); } done(); if (c.draft && !sent) toast('Draft saved.'); } };
  const discard = async () => { sent = true; await saving; done(); if (c.draft) api('act', { ids: [c.draft], do: 'move', value: '7' }).then(r => toast('Draft discarded.', 'Undo', () => api('undo', r.undo).catch(oops))).catch(oops); };
  const send = async at => {
    if (sent) return; at = typeof at === 'number' ? at : 0;
    const m = gather();
    if (!m.to.length) { fields.to.inp.focus(); return toast('Add at least one recipient.'); }
    if (uploads) return toast('Wait for the attachments to finish uploading.');
    const bad = m.to.find(p => !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(p.email)); if (bad) return toast(`"${bad.email || bad.name}" is not a valid e-mail address.`);
    if (!m.subject.trim() && !await sure('Send without a subject?', 'This message has no subject.', 'Send anyway')) return;
    const own = doc().body.cloneNode(true); own.querySelectorAll('blockquote,.mr-sig').forEach(x => x.remove());
    if (!m.files.length && !c.forward && /\b(attached|attachment|enclosed)\b/i.test(own.textContent) && !await sure('No attachment?', 'You mention an attachment, but nothing is attached.', 'Send anyway')) return;
    sent = true; w.classList.add('sending');
    try {
      await saving; m.draft = c.draft || 0;
      const r = await api('send', { ...m, delay: S.set.undo, at });
      done();
      if (at) toast('Will be sent ' + soonIn(new Date(at * 1000)) + '.', 'Undo', () => api('unsend', { id: r.id }).then(resume).catch(oops), 10000);
      else if (S.set.undo) toast('Sending…', 'Undo', () => api('unsend', { id: r.id }).then(resume).catch(oops), S.set.undo * 1000 - 300);
    } catch (e) { sent = false; w.classList.remove('sending'); oops(e); }
  };
  // Templates: insert one where the cursor is, or keep what is written here as a new one.
  const plain = t => h('div', {}, t).innerHTML;
  const texts = e => {
    const back = keep(), who = [...fields.to.list, ...fields.cc.list][0], first = (n => (n.includes(',') ? n.split(',')[1] : n).trim().split(/\s+/)[0])(who?.name && !who.name.includes('@') ? who.name : '');
    const named = (s, n) => n ? s.replaceAll('{name}', () => n) : s.replace(/( |&nbsp;)?\{name\}/g, '');
    const put = t => { back(); insert(named(t.html, plain(first))); if (t.subject && !subj.value.trim()) { subj.value = named(t.subject, first); head.textContent = subj.value; } touch(); };
    const saveAs = () => { const own = doc().body.cloneNode(true); own.querySelectorAll('.mr-sig').forEach(x => x.remove()); own.querySelectorAll(':scope > blockquote').forEach(x => { if (/:\s*$/.test(x.previousElementSibling?.textContent)) x.previousElementSibling.remove(); x.remove(); }); while (own.lastElementChild && !own.lastElementChild.textContent.trim() && !own.lastElementChild.querySelector('img') && own.children.length > 1) own.lastElementChild.remove(); if (!own.textContent.trim() && !own.querySelector('img')) return toast('Write the text first.'); editTemplate({ name: '', subject: c.replyTo ? '' : subj.value, html: own.innerHTML }); };
    menu(e.currentTarget, [...S.boot.templates.map(t => ({ text: t.name, icon: 'drafts', run: () => put(t) })), S.boot.templates.length > 0 && { sep: 1 }, { text: 'Save this text as template…', icon: 'plus', run: saveAs }, { text: 'Edit templates', icon: 'gear', run: () => openSettings('templates') }]);
  };
  // Writing with AI: a new text from a few words, or changes to what is there. Ctrl+Z takes them back.
  const body = () => { // what the user wrote, without signature and quoted mail
    const d = doc(), r = d.createRange(); let end = null;
    for (const x of d.body.children) if (x.matches('.mr-sig,blockquote,div[style*="border-top"]')) { end = x; break; }
    if (end?.localName === 'blockquote' && /:\s*$/.test(end.previousElementSibling?.textContent)) end = end.previousElementSibling;
    r.setStart(d.body, 0); end ? r.setEndBefore(end) : r.setEnd(d.body, d.body.childNodes.length);
    return r;
  };
  const helper = e => {
    const s = doc().getSelection(), some = s.rangeCount && !s.isCollapsed && s.toString().trim(), r = some ? s.getRangeAt(0).cloneRange() : body(), what = some ? 'the selection' : 'my text';
    const has = !!r.toString().trim(), pics = !!r.cloneContents().querySelector('img,table');
    const work = async (what, wish) => {
      if (pics) return toast('Select only the text to change. Pictures and tables would get lost.');
      const d = doc(), sel = d.getSelection(); sel.removeAllRanges(); sel.addRange(r);
      const text = sel.toString();
      w.classList.add('sending'); state.textContent = 'Writing…';
      try {
        const a = await api('ai/write', { do: what, ask: wish, text, subject: subj.value, to: [...fields.to.list, ...fields.cc.list], replyTo: c.replyTo || 0, model: S.boot.ai.use });
        frame.contentWindow.focus(); sel.removeAllRanges(); sel.addRange(r);
        insert(a.html + (some ? '' : '<div><br></div>'));
        if (a.subject && !subj.value.trim()) { subj.value = a.subject; head.textContent = a.subject; }
        touch(); toast('Read it before you send it.', 'Undo', () => { frame.contentWindow.focus(); d.execCommand('undo'); touch(); }, 9000);
      } catch (x) { state.textContent = ''; oops(x); }
      w.classList.remove('sending');
    };
    const wish = () => {
      const t = h('textarea', { rows: '4', 'aria-label': 'What to write', placeholder: has ? 'For example: Translate it into Hindi' : 'For example: Thank them, say Tuesday at 10 works, ask for the address' });
      const d = dialog(has ? 'What should change?' : 'What should it say?', t, [{ text: 'Cancel' }, { text: has ? 'Change it' : 'Write it', primary: true, run: () => { if (!t.value.trim()) return false; work('', t.value.trim()); } }], 'small');
      t.addEventListener('keydown', x => { if (x.key === 'Enter' && (x.ctrlKey || x.metaKey)) { x.preventDefault(); d.querySelector('.primary').click(); } });
      t.focus();
    };
    menu(e.currentTarget, [{ text: has ? `Change ${what}…` : 'Write it for me…', icon: 'ai', run: wish }, ...(has ? [{ sep: 1 }, { head: 1, text: some ? 'Only the selection' : 'All of my text' }, ...[['improve', 'Improve wording'], ['fix', 'Correct mistakes'], ['shorter', 'Make shorter'], ['formal', 'More formal'], ['friendly', 'Friendlier']].map(([k, t]) => ({ text: t, run: () => work(k) }))] : [])]);
  };
  const wait = h('button.chip.on', { type: 'button', title: 'Remind me if nobody replies', onclick: e => later(e) }), drawWait = () => { const x = WAITS.find(x => x[0] === c.remind); wait.hidden = !x; wait.replaceChildren(icon('clock', 14), ' No reply in ' + x?.[1]); };
  const later = e => pickTime(e.currentTarget, 'Send later', send, { send: true, ok: 'Schedule', more: [{ sep: 1 }, { head: 1, text: 'Remind me if nobody replies in' }, ...WAITS.map(([s, n]) => ({ text: n, icon: 'bell', checked: c.remind === s, run: () => { c.remind = c.remind === s ? 0 : s; drawWait(); touch(); } }))] });
  drawWait();
  const max = btn('max', 'Full size', () => { w.classList.remove('mini'); w.classList.toggle('big'); });
  const imp = btn('important', 'High importance', () => { c.important = !c.important; imp.classList.toggle('on', c.important); touch(); }); imp.classList.toggle('on', !!c.important);
  w.append(h('header', { ondblclick: () => max.click(), onclick: e => { if (w.classList.contains('mini') && !e.target.closest('button')) me.min(false); } }, head, state, btn('min', 'Minimise', () => me.min(!w.classList.contains('mini'))), max, btn('x', 'Save and close', close)),
    S.boot.accounts.length > 1 && h('div.cf', {}, h('span.cl', {}, 'From'), from) || '', to, cc, bcc, subj, frame, files, tools,
    h('footer', {}, h('button.btn.primary', { type: 'button', title: 'Send (Ctrl+Enter)', onclick: () => send() }, 'Send'), h('button.btn.primary.caret', { type: 'button', title: 'Send later and reminders', 'aria-label': 'Send later and reminders', onclick: later }, icon('down', 16)), wait, btn('clip', 'Attach files', () => file.click()), btn('image', 'Insert picture', () => pic.click()), btn('link', 'Insert link (Ctrl+K)', link), btn('drafts', 'Templates', texts), ready() && btn('ai', 'Write with AI', helper), imp, h('span.grow'), btn('trash', 'Discard draft', discard)), file, pic);
  const keys = e => {
    const m = e.ctrlKey || e.metaKey; e.stopPropagation();
    if (m && e.key === 'Enter') { e.preventDefault(); send(); } else if (m && e.key.toLowerCase() === 'k') { e.preventDefault(); link(); } else if (m && e.key.toLowerCase() === 's') { e.preventDefault(); dirty = true; saveNow(); } else if (e.key === 'Escape') close();
  };
  w.addEventListener('keydown', keys);
  const drop = n => { n.addEventListener('dragover', e => { if (e.dataTransfer.types.includes('Files')) { e.preventDefault(); w.classList.add('drop'); } }); n.addEventListener('dragleave', () => w.classList.remove('drop')); n.addEventListener('drop', e => { if (e.dataTransfer.files.length) { e.preventDefault(); w.classList.remove('drop'); attach([...e.dataTransfer.files]); } }); };
  drop(w);
  frame.addEventListener('load', () => {
    const d = doc(); d.body.contentEditable = 'true'; d.body.innerHTML = c.html || '<div><br></div>'; d.body.spellcheck = true;
    d.addEventListener('keydown', keys); d.addEventListener('input', touch); d.addEventListener('selectionchange', debounce(marks, 80)); drop(d);
    d.addEventListener('pointerdown', () => document.dispatchEvent(new PointerEvent('pointerdown')));
    d.addEventListener('paste', e => { const p = [...e.clipboardData.files].filter(f => f.type.startsWith('image/')); if (p.length && !e.clipboardData.types.includes('text/html')) { e.preventDefault(); inline(p); } });
    if (focus === 'body') { frame.contentWindow.focus(); d.body.focus(); const r = d.createRange(); r.setStart(d.body.firstChild || d.body, 0); r.collapse(true); const s = d.getSelection(); s.removeAllRanges(); s.addRange(r); } else fields.to.inp.focus();
  });
  const me = { c, focus: () => { me.min(false); frame.contentWindow.focus(); }, min: on => w.classList.toggle('mini', on), save: () => { if (dirty) { saveNow(); return true; } }, store: saveNow, small: () => w.classList.contains('mini'), drop: () => { if (dirty || sent) return false; sent = true; done(); return true; } };
  drawFiles(); live.add(me); dock.append(w);
}
// flush stores what is being written, so that the assistant sees it, and returns the draft in front.
export async function flush() {
  let id = 0;
  for (const w of live) { await w.store(); if (w.c.draft && !w.small()) id = w.c.draft; }
  return id;
}
// reopen shows a draft anew after the assistant has changed it, or closes its window when it is gone.
export function reopen(id, gone) {
  for (const w of [...live]) if (w.c.draft === id && w.drop()) { if (!gone) composeFrom('draft', id); }
}
addEventListener('beforeunload', e => { let busy = false; for (const w of live) busy = w.save() || busy; if (busy) e.preventDefault(); });
