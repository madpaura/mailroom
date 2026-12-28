// Settings: look and feel, accounts, rules, Outlook import, labels.
import { desktop, h, icon, btn, $, api, num, size, whenLong, toast, oops, dialog, sure, ask, fill, add as put } from './util.js';
import { alerts } from './alerts.js';
import { templates, away } from './texts.js';
import { themes } from './skins.js';
import { S, saveSettings, refresh, measure, folderPath, folder, KEYS, look, fontStack, backdrop, exportMail, PICTURES, BLENDS } from './app.js';

const TABS = [['general', 'General', 'gear'], ['looks', 'Appearance', 'image'], ['accounts', 'Accounts', 'user'], ['rules', 'Rules', 'rule'], ['ai', 'AI assistant', 'ai'], ['templates', 'Templates', 'drafts'], ['away', 'Out of office', 'moon'], ['alerts', 'Alerts and app', 'bell'], ['import', 'Import and export', 'upload'], ['backup', 'Backups', 'archive'], ['labels', 'Labels', 'label'], ['keys', 'Shortcuts', 'key']];
let box, tab;
export function openSettings(which = 'general', arg) {
  if (box?.open) { tab(which, arg); return; }
  const side = h('div.stabs', { role: 'tablist' }), body = h('div.sbody');
  tab = (t, a) => { fill(side, ...TABS.map(([k, n, i]) => h('button' + (k === t ? '.on' : ''), { type: 'button', role: 'tab', 'aria-selected': String(k === t), onclick: () => tab(k) }, icon(i), n))); body.scrollTop = 0; body.dataset.tab = t; body.replaceChildren(); VIEW[t](body, a); };
  box = dialog('Settings', h('div.settings', {}, side, body), [], 'big');
  tab(which, arg);
}
const again = () => tab(box.querySelector('.sbody').dataset.tab);
const opt = (label, hint, ctl) => h('div.opt', {}, h('div.grow', {}, h('b', {}, label), hint && h('p', {}, hint)), ctl);
const pick = (v, items, on) => h('select', { onchange: e => on(e.target.value) }, items.map(([k, t]) => h('option', { value: k, selected: String(v) === String(k) }, t)));
const tick = (v, on) => h('label.sw', {}, h('input', { type: 'checkbox', checked: v, onchange: e => on(e.target.checked) }), h('span'));
const VIEW = { general, looks, accounts, rules, ai, templates, away, alerts, import: importer, backup, labels, keys };

export { opt, pick, tick, again };

function general(el) {
  const s = S.set, set = async (p, reload) => { await saveSettings(p); look(); measure(); if (reload) refresh(true); };
  put(el, h('h3', {}, 'General'),
    opt('Reading pane', 'On narrow windows a message always opens over the list.', pick(s.pane, [['right', 'Beside the list'], ['off', 'Open over the list']], v => set({ pane: v }))),
    opt('Group mail into conversations', '', tick(s.group, v => set({ group: v }, true))),
    opt('Search inside attachments', filesNote(), tick(s.files, v => set({ files: v }))),
    opt('Pictures from the internet', 'Loading them tells the sender when and where you opened the message.', pick(s.images, [['ask', 'Ask before loading'], ['always', 'Always load']], v => set({ images: v }))),
    opt('Undo send', 'How long a message waits before it really leaves.', pick(s.undo, [[0, 'Off'], [5, '5 seconds'], [10, '10 seconds'], [20, '20 seconds'], [30, '30 seconds']], v => set({ undo: +v }))),
    s.trusted.length && opt('Senders whose pictures always load', s.trusted.join(', '), h('button.btn', { type: 'button', onclick: () => { set({ trusted: [] }); again(); } }, 'Forget all')),
    S.boot.password && opt('Sign out everywhere', '', h('button.btn', { type: 'button', onclick: () => api('logout', {}).then(() => location.replace('login.html')).catch(oops) }, 'Sign out')));
}
const filesNote = () => { const n = S.boot.filesLeft; return h('span.fnote', {}, 'Finds words in PDF, Word, Excel, PowerPoint and text files.' + (n ? ` ${num(n)} ${n === 1 ? 'message' : 'messages'} still to read; this runs in the background.` : '')); };
export const filesChanged = () => $('.fnote')?.replaceWith(filesNote());
const FONTS = ['Segoe UI', 'Plus Jakarta Sans', 'Outfit', 'Figtree', 'Manrope', 'Space Grotesk', 'Nunito', 'Lexend', 'Sora', 'system'];
const COLOURS = ['#dbe7ff', '#d9f2e6', '#ffe9d6', '#fbdde7', '#e7defa', '#1f2a44', '#173b3a', '#3a1f3d'];
function looks(el) {
  const s = S.set, set = async p => { await saveSettings(p); measure(); again(); };
  const tile = (v, name, st = {}) => h('button' + (s.bg === v ? '.on' : ''), { type: 'button', title: name, 'aria-label': name, 'aria-pressed': String(s.bg === v), style: v ? { 'background-image': backdrop(v), ...st } : {}, onclick: () => set({ bg: v }) }, v ? '' : 'None');
  const slide = (k, max, unit) => { const out = h('span.cnt', {}, s[k] + unit); return h('span.row2', {}, out, h('input', { type: 'range', min: '0', max: String(max), value: String(s[k]), 'aria-label': k === 'glass' ? 'Transparency' : 'Soften', oninput: e => { s[k] = +e.target.value; out.textContent = s[k] + unit; look(); }, onchange: () => saveSettings({}) })); };
  const custom = /^#/.test(s.bg) && !COLOURS.includes(s.bg), own = s.bg.startsWith('own:');
  put(el, h('h3', {}, 'Appearance'),
    themes(again),
    opt('List spacing', '', pick(s.density, [['compact', 'Compact'], ['cozy', 'Normal'], ['roomy', 'Roomy']], v => set({ density: v }))),
    h('h4', {}, 'Font'), h('div.fonts', {}, FONTS.map(f => h('button' + (s.font === f ? '.on' : ''), { type: 'button', 'aria-pressed': String(s.font === f), style: { 'font-family': fontStack(f) }, onclick: () => set({ font: f }) }, h('b', {}, 'Aa'), f === 'system' ? 'System font' : f))),
    h('h4', {}, 'Background picture'), h('div.tiles', {}, tile('', 'No background'), Object.entries(PICTURES).map(([k, n]) => tile('pic:' + k, n)), own && tile(s.bg, 'Your picture'),
      h('label', {}, h('input', { type: 'file', accept: 'image/*', 'aria-label': 'Use your own picture', onchange: e => ownPicture(e.target.files[0]).then(v => v && set({ bg: v })).catch(oops) }), own ? 'Replace…' : 'Your own…')),
    h('h4', {}, 'Background colour'), h('div.tiles', {}, Object.keys(BLENDS).map(k => tile('blend:' + k, k[0].toUpperCase() + k.slice(1))), COLOURS.map(c => tile(c, 'Colour ' + c)),
      h('label' + (custom ? '.on' : ''), { style: custom ? { background: s.bg } : {} }, h('input', { type: 'color', value: custom ? s.bg : '#88aadd', 'aria-label': 'Pick any colour', onchange: e => set({ bg: e.target.value }) }), custom ? '' : 'Any colour…')),
    s.bg && opt('Transparency', 'How much of the background shows through the panels.', slide('glass', 45, '%')),
    s.bg && !/^(#|blend)/.test(s.bg) && opt('Soften the picture', 'Blurs it, so text stands out more.', slide('soften', 30, ' px')));
}
// ownPicture shrinks a picture to screen size in the browser, which also drops its location data, and stores it.
async function ownPicture(f) {
  if (!f) return;
  const b = await createImageBitmap(f).catch(() => { throw new Error('This browser cannot open that picture. Try a JPG or PNG.'); });
  const k = Math.min(1, 2560 / Math.max(b.width, b.height)), c = h('canvas', { width: Math.round(b.width * k), height: Math.round(b.height * k) });
  c.getContext('2d').drawImage(b, 0, 0, c.width, c.height);
  const body = await new Promise(r => c.toBlob(r, 'image/jpeg', .88));
  await api('background', undefined, { method: 'POST', headers: { 'X-Mailroom': '1' }, body });
  return 'own:' + Date.now();
}
function keys(el) { put(el, h('h3', {}, 'Keyboard shortcuts'), h('div.keys', {}, KEYS.map(([k, t]) => h('div', {}, h('kbd', {}, k), t)))); }

// ---- accounts ----
const PRESET = {
  gmail: { t: 'Gmail', d: ['gmail.com', 'googlemail.com'], pop: 'pop.gmail.com', smtp: 'smtp.gmail.com', note: 'Turn on POP in Gmail settings, and use an app password (Google account, Security, 2-Step Verification, App passwords). Your normal password will not work.' },
  yahoo: { t: 'Yahoo', d: ['yahoo.com', 'yahoo.co.in', 'ymail.com'], pop: 'pop.mail.yahoo.com', smtp: 'smtp.mail.yahoo.com', note: 'Create an app password under Yahoo account security and use it here.' },
  zoho: { t: 'Zoho', d: ['zoho.com', 'zohomail.com', 'zoho.in'], pop: 'pop.zoho.com', smtp: 'smtp.zoho.com', note: 'Enable POP access in Zoho Mail settings. Accounts in India use pop.zoho.in and smtp.zoho.in.' },
  ms: { t: 'Outlook.com or Microsoft 365', d: ['outlook.com', 'hotmail.com', 'live.com'], pop: 'outlook.office365.com', smtp: 'smtp.office365.com', sp: 587, ss: 'starttls', note: 'Microsoft has been switching off password sign-in for mail programs, so this may be refused. Use Test before saving.' },
  other: { t: 'Other', d: [], pop: '', smtp: '', note: 'Your mail provider or IT team can tell you the server names.' },
};
function accounts(el) {
  put(el, h('h3', {}, 'Accounts'), h('p.lead', {}, 'Mail is received with POP3 and sent with SMTP. Passwords are stored encrypted on the computer running Mailroom.'),
    ...S.boot.accounts.map(a => h('div.item', {}, h('div.grow', {}, h('b', {}, a.email), h('p' + (a.lastError ? '.bad' : ''), {}, a.lastError || (a.syncing ? 'Checking for mail…' : !a.receive ? 'Sending only' : a.lastSync ? 'Last checked ' + new Date(a.lastSync * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : 'Not checked yet'))), h('button.btn', { type: 'button', onclick: () => accountForm(el, a) }, 'Edit'))),
    h('button.btn.primary', { type: 'button', onclick: () => accountForm(el) }, 'Add account'));
}
function accountForm(el, a) {
  const nw = !a;
  a = structuredClone(a || { name: '', email: '', signature: '', receive: true, keep: true, keepDays: 0, every: 5, pop: { host: '', port: 995, security: 'tls', user: '' }, smtp: { host: '', port: 465, security: 'tls', user: '' } });
  const inp = (o, k, p = {}) => h('input', { value: o[k] ?? '', ...p, oninput: e => { o[k] = p.type === 'number' ? +e.target.value : e.target.value; p.after?.(); } });
  const f = (label, c) => h('label.fld', {}, h('span', {}, label), c);
  const note = h('p.note'), out = h('div.tests');
  const secs = [['tls', 'SSL/TLS'], ['starttls', 'STARTTLS'], ['none', 'None (not encrypted)']];
  const DP = { pop: { tls: 995, starttls: 110, none: 110 }, smtp: { tls: 465, starttls: 587, none: 25 } };
  const srv = {}, server = k => {
    const s = a[k]; const g = srv[k] = { host: inp(s, 'host', { spellcheck: 'false' }), port: inp(s, 'port', { type: 'number', min: '1', max: '65535' }), user: inp(s, 'user', { spellcheck: 'false', autocomplete: 'off' }), pass: inp(s, 'pass', { type: 'password', autocomplete: 'new-password', placeholder: s.hasPass ? 'Saved. Leave empty to keep it.' : '' }) };
    g.sec = h('select', { onchange: () => { s.security = g.sec.value; s.port = DP[k][s.security]; g.port.value = s.port; } }, secs.map(([v, t]) => h('option', { value: v, selected: s.security === v }, t)));
    return h('fieldset', {}, h('legend', {}, k === 'pop' ? 'Receiving (POP3)' : 'Sending (SMTP)'), f('Server', g.host), f('Security', g.sec), f('Port', g.port), f('User name', g.user), f('Password', g.pass));
  };
  const apply = p => { const x = PRESET[p]; note.textContent = x.note; if (!x.pop) return; Object.assign(a.pop, { host: x.pop, port: 995, security: 'tls' }); Object.assign(a.smtp, { host: x.smtp, port: x.sp || 465, security: x.ss || 'tls' }); for (const k of ['pop', 'smtp']) { srv[k].host.value = a[k].host; srv[k].port.value = a[k].port; srv[k].sec.value = a[k].security; } };
  const prov = h('select', { onchange: () => apply(prov.value) }, Object.entries(PRESET).map(([k, p]) => h('option', { value: k, selected: k === 'other' }, p.t)));
  const email = inp(a, 'email', { type: 'email', spellcheck: 'false', after: () => { if (!nw) return; for (const k of ['pop', 'smtp']) { a[k].user = a.email; srv[k].user.value = a.email; } const d = a.email.split('@')[1]?.toLowerCase(), p = Object.keys(PRESET).find(k => PRESET[k].d.includes(d)); if (p && prov.value !== p) { prov.value = p; apply(p); } } });
  const popBox = server('pop'), smtpBox = server('smtp');
  srv.pop.pass.addEventListener('input', () => { if (nw && !srv.smtp.pass.dataset.own) { a.smtp.pass = a.pop.pass; srv.smtp.pass.value = a.pop.pass; } }); srv.smtp.pass.addEventListener('input', () => { srv.smtp.pass.dataset.own = 1; });
  const sig = h('div.sig', { contenteditable: 'true', role: 'textbox', 'aria-label': 'Signature' }); const tpl = new DOMParser().parseFromString(a.signature || '', 'text/html'); tpl.querySelectorAll('script,style,iframe,object,embed,link,meta,base').forEach(x => x.remove()); sig.append(...tpl.body.childNodes);
  const days = h('select', { onchange: e => { const v = +e.target.value; a.keep = v >= 0; a.keepDays = Math.max(0, v); } }, [[0, 'Keep a copy on the server (safest)'], [14, 'Remove from the server after 14 days'], [90, 'Remove from the server after 90 days'], [-1, 'Remove as soon as it is downloaded']].map(([v, t]) => h('option', { value: String(v), selected: (a.keep ? a.keepDays : -1) === v }, t)));
  const extra = h('div', {}, popBox, f('Server copies', days), f('Check every', h('select', { onchange: e => { a.every = +e.target.value; } }, [1, 2, 5, 10, 15, 30, 60].map(m => h('option', { value: String(m), selected: a.every === m }, m === 1 ? 'minute' : m + ' minutes')))));
  extra.hidden = !a.receive;
  const run = async (b, fn) => { b.disabled = true; try { await fn(); } catch (e) { oops(e); } b.disabled = false; };
  const body = () => { a.signature = sig.textContent.trim() || sig.querySelector('img') ? sig.innerHTML : ''; const { after, ...x } = a; return x; };
  fill(el, h('h3', {}, nw ? 'Add account' : 'Edit ' + a.email), h('div.form', {}, f('Your name', inp(a, 'name')), f('E-mail address', email), nw && f('Provider', prov), note, f('Receive mail', tick(a.receive, v => { a.receive = v; extra.hidden = !v; })), extra, smtpBox, h('div.fld', {}, h('span', {}, 'Signature'), sig)), out,
    h('div.row2', {}, h('button.btn.primary', { type: 'button', onclick: e => run(e.currentTarget, async () => { await api('account', { do: 'save', account: body() }); await refresh(); tab('accounts'); toast('Account saved.'); }) }, 'Save'),
      h('button.btn', { type: 'button', onclick: e => run(e.currentTarget, async () => { fill(out, h('p', {}, 'Testing…')); const r = await api('account', { do: 'test', account: body() }).catch(x => { fill(out, ); throw x; }); fill(out, ...['pop', 'popError', 'smtp', 'smtpError'].filter(k => r[k]).map(k => h('p' + (k.endsWith('Error') ? '.bad' : '.ok'), {}, icon(k.endsWith('Error') ? 'x' : 'check', 16), r[k]))); }) }, 'Test'),
      h('button.btn', { type: 'button', onclick: () => tab('accounts') }, 'Cancel'), h('span.grow'),
      !nw && h('button.btn.danger', { type: 'button', onclick: async () => { if (await sure('Remove ' + a.email + '?', 'Mail already in Mailroom stays. New mail will no longer arrive for this account.', 'Remove account')) { await api('account', { do: 'delete', account: { id: a.id } }).catch(oops); await refresh(); tab('accounts'); } } }, 'Remove')));
}

// ---- AI ----
const LOCAL = desktop ? 'http://localhost' : 'http://host.docker.internal'; // a container reaches its computer by this name
const SERVICES = {
  anthropic: { t: 'Claude (Anthropic)', kind: 'anthropic', url: 'https://api.anthropic.com/v1', get: 'https://platform.claude.com/settings/keys' },
  openai: { t: 'ChatGPT models (OpenAI)', kind: 'openai', url: 'https://api.openai.com/v1', get: 'https://platform.openai.com/api-keys' },
  gemini: { t: 'Gemini (Google)', url: 'https://generativelanguage.googleapis.com/v1beta/openai', get: 'https://aistudio.google.com/apikey' },
  mistral: { t: 'Mistral', url: 'https://api.mistral.ai/v1', get: 'https://console.mistral.ai/api-keys' },
  deepseek: { t: 'DeepSeek', url: 'https://api.deepseek.com/v1', get: 'https://platform.deepseek.com/api_keys' },
  groq: { t: 'Groq', url: 'https://api.groq.com/openai/v1', get: 'https://console.groq.com/keys' },
  openrouter: { t: 'OpenRouter (many models)', url: 'https://openrouter.ai/api/v1', get: 'https://openrouter.ai/settings/keys' },
  ollama: { t: 'Ollama, on this computer', url: LOCAL + ':11434/v1', own: true, note: 'Your mail stays on your computer. ' + (desktop ? 'Install Ollama and start it first.' : 'The README explains the two Ollama settings this needs. Without Docker, use http://localhost:11434/v1.') },
  lmstudio: { t: 'LM Studio, on this computer', url: LOCAL + ':1234/v1', own: true, note: 'Your mail stays on your computer. Start the server in LM Studio' + (desktop ? '.' : ' and let it serve on the local network. Without Docker, use http://localhost:1234/v1.') },
  other: { t: 'Other', url: '', own: true, note: 'Any service with an OpenAI-compatible address will do. Its documentation calls this the base URL.' },
};
const KINDS = [['chat', 'OpenAI-compatible (chat completions)'], ['openai', 'OpenAI Responses'], ['anthropic', 'Anthropic Messages']];
const serviceOf = m => Object.keys(SERVICES).find(k => SERVICES[k].url === m.url && (SERVICES[k].kind || 'chat') === m.kind) || 'other';
const host = u => { try { return new URL(u).hostname; } catch { return u; } };
function ai(el) {
  const a = S.boot.ai, set = async p => { try { S.boot.ai = await api('ai/model', { do: 'set', use: a.use, askAll: a.askAll, ...p }); } catch (e) { oops(e); } again(); };
  put(el, h('h3', {}, 'AI assistant'), h('p.lead', {}, 'Find, sort and answer mail in plain words. To answer you, Mailroom sends your question and the messages it needs to the service you choose here. Keys are stored encrypted on the computer running Mailroom.'),
    ...a.models.map(m => h('div.item', {}, h('div.grow', {}, h('b', {}, m.name), h('p', {}, m.model + ' at ' + host(m.url))), a.models.length > 1 && (m.id === a.use ? h('span.fo', {}, 'In use') : h('button.btn', { type: 'button', onclick: () => set({ use: m.id }) }, 'Use this')), h('button.btn', { type: 'button', onclick: () => aiForm(el, m) }, 'Edit'))),
    h('button.btn' + (a.models.length ? '' : '.primary'), { type: 'button', onclick: () => aiForm(el) }, 'Add a model'),
    h('h3', {}, 'What it may do'), opt('Ask before every change', 'It always asks before it sends anything, makes a rule, deletes for good or changes more than 25 messages. With this on, it also asks before small things such as moving a message.', tick(a.askAll, v => set({ askAll: v }))));
}
function aiForm(el, m) {
  const nw = !m; m = m ? { ...m } : { id: 0, name: '', kind: 'anthropic', url: SERVICES.anthropic.url, model: '' };
  const inp = (k, p = {}) => h('input', { value: m[k] || '', spellcheck: 'false', autocomplete: 'off', ...p, oninput: e => { m[k] = e.target.value.trim(); } });
  const f = (label, c) => h('label.fld', {}, h('span', {}, label), c), out = h('div.tests', { role: 'status' }), names = h('datalist', { id: 'ainames' }), note = h('p.note');
  const url = inp('url', { type: 'url', placeholder: 'https://example.com/v1' }), key = inp('key', { type: 'password', autocomplete: 'new-password', placeholder: m.hasKey ? 'Saved. Leave empty to keep it.' : '' }), model = inp('model', { placeholder: 'Type a name or load the list' }), name = inp('name', { placeholder: 'Optional' });
  model.setAttribute('list', 'ainames');
  const kind = h('select', { onchange: () => { m.kind = kind.value; } }, KINDS.map(([k, t]) => h('option', { value: k, selected: k === m.kind }, t))), urlF = f('Address', url), kindF = f('Protocol', kind);
  const show = k => { const x = SERVICES[k]; urlF.hidden = !x.own; kindF.hidden = k !== 'other'; fill(note, x.note || '', x.get && ['Create a key at ', h('a.link', { href: x.get, target: '_blank', rel: 'noopener noreferrer' }, host(x.get)), '. The service charges you for what you use.']); };
  const svc = h('select', { onchange: () => { const x = SERVICES[svc.value]; m.url = url.value = x.url; m.kind = kind.value = x.kind || 'chat'; m.model = model.value = ''; names.replaceChildren(); fill(out); show(svc.value); } }, Object.entries(SERVICES).map(([k, x]) => h('option', { value: k, selected: k === serviceOf(m) }, x.t)));
  show(svc.value);
  const run = async (b, wait, fn) => { b.disabled = true; fill(out, wait && h('p', {}, wait)); try { await fn(); } catch (e) { fill(out, h('p.bad', {}, icon('x', 16), e.message)); } b.disabled = false; };
  const list = h('button.btn', { type: 'button', onclick: () => run(list, 'Loading…', async () => { const r = await api('ai/model', { do: 'list', model: m }); names.replaceChildren(...r.models.map(x => h('option', { value: x }))); fill(out, h('p.ok', {}, icon('check', 16), r.models.length ? `${num(r.models.length)} models found. Choose one in the Model box.` : 'The service lists no models. Type the name.')); model.focus(); }) }, 'Load list');
  fill(el, h('h3', {}, nw ? 'Add a model' : 'Edit ' + m.name), h('div.form', {}, f('Service', svc), note, urlF, kindF, f('API key', key), h('div.fld', {}, h('span', {}, 'Model'), model, names, list), f('Name in Mailroom', name)), out,
    h('div.row2', {}, h('button.btn.primary', { type: 'button', onclick: e => run(e.currentTarget, '', async () => { S.boot.ai = await api('ai/model', { do: 'save', model: m }); tab('ai'); toast('Model saved.'); }) }, 'Save'),
      h('button.btn', { type: 'button', onclick: e => run(e.currentTarget, 'Asking the model…', async () => { if (!m.model) throw new Error('Choose a model first.'); const r = await api('ai/model', { do: 'test', model: m }); fill(out, h('p.' + (r.tools ? 'ok' : 'bad'), {}, icon(r.tools ? 'check' : 'x', 16), r.tools ? 'It works.' : 'The model answers but did not use the tool it was given. The assistant needs that, so choose a different model.')); }) }, 'Test'),
      h('button.btn', { type: 'button', onclick: () => tab('ai') }, 'Cancel'), h('span.grow'),
      !nw && h('button.btn.danger', { type: 'button', onclick: async () => { if (await sure('Remove ' + m.name + '?', 'Its key is deleted from Mailroom.', 'Remove')) { try { S.boot.ai = await api('ai/model', { do: 'delete', model: { id: m.id } }); } catch (e) { oops(e); } tab('ai'); } } }, 'Remove')));
}

// ---- rules ----
const FIELD = { anywhere: 'Anywhere in the message', from: 'Sender', to: 'Recipient', subject: 'Subject', body: 'Message text', any: 'Sender, subject or text', header: 'Mail headers', files: 'Attachments', filename: 'Attachment name', size: 'Size (MB)', account: 'Received by' };
const TEXTOP = { contains: 'contains any of', lacks: 'does not contain', words: 'has the word or phrase', nowords: 'does not have the word or phrase', is: 'is exactly', starts: 'starts with', ends: 'ends with', regex: 'matches pattern' };
const DO = { move: 'Move to', label: 'Add label', forward: 'Forward to', read: 'Mark as read', star: 'Star it', important: 'Mark as important', trash: 'Move to Trash', stop: 'Stop checking further rules' };
const opsFor = f => f === 'files' ? { yes: 'are present', no: 'are absent' } : f === 'size' ? { over: 'is over', under: 'is under' } : f === 'account' ? { is: 'account' } : TEXTOP;
const say = r => 'If ' + r.conds.map(c => FIELD[c.field].toLowerCase() + ' ' + opsFor(c.field)[c.op] + (c.field === 'files' ? '' : ' "' + (c.field === 'account' ? S.boot.accounts.find(a => a.id == c.value)?.email : c.value) + '"')).join(r.any ? ' or ' : ' and ') + ': ' + r.actions.map(a => DO[a.do].toLowerCase() + (a.do === 'move' ? ' ' + (folder(a.value) ? folderPath(folder(a.value)) : '(deleted folder)') : a.value ? ' ' + a.value : '')).join(', ') + '.';
function rules(el, from) {
  if (from?.search) return ruleForm(el, from.rule, from);
  if (from) return ruleForm(el, { id: 0, name: 'Mail from ' + (from.name || from.from), enabled: true, any: false, conds: [{ field: 'from', op: 'contains', value: from.from }], actions: [{ do: 'move', value: '' }] });
  const rs = S.boot.rules, save = r => api('rule', { do: 'save', rule: r }).then(() => refresh()).catch(oops);
  const shift = async (i, d) => { [rs[i], rs[i + d]] = [rs[i + d], rs[i]]; again(); await api('rule', { do: 'order', order: rs.map(r => r.id) }).catch(oops); };
  put(el, h('h3', {}, 'Rules'), h('p.lead', {}, 'Rules run from top to bottom on every new message.'),
    ...rs.map((r, i) => h('div.item', {}, tick(r.enabled, v => { r.enabled = v; save(r); }), h('div.grow', {}, h('b', {}, r.name || 'Unnamed rule'), h('p', {}, say(r))), btn('down', 'Move up', () => shift(i, -1), 'flip' + (i ? '' : ' off')), btn('down', 'Move down', () => shift(i, 1), i < rs.length - 1 ? '' : 'off'), h('button.btn', { type: 'button', onclick: () => ruleForm(el, r) }, 'Edit'))),
    h('button.btn.primary', { type: 'button', onclick: () => ruleForm(el, { id: 0, name: '', enabled: true, any: false, conds: [{ field: 'from', op: 'contains', value: '' }], actions: [{ do: 'move', value: '' }] }) }, 'New rule'));
}
function ruleForm(el, r, from) {
  r = structuredClone(r);
  const cs = h('div.lines'), as = h('div.lines');
  const sel = (o, v, on) => h('select', { onchange: e => on(e.target.value) }, Object.entries(o).map(([k, t]) => h('option', { value: k, selected: k === v }, t)));
  const draw = () => {
    fill(cs, ...r.conds.map((c, i) => h('div.line', {}, sel(FIELD, c.field, v => { c.field = v; c.op = Object.keys(opsFor(v))[0]; c.value = v === 'account' ? String(S.boot.accounts[0]?.id || '') : ''; draw(); }), sel(opsFor(c.field), c.op, v => { c.op = v; }),
      c.field === 'account' ? sel(Object.fromEntries(S.boot.accounts.map(a => [a.id, a.email])), c.value, v => { c.value = v; }) : c.field !== 'files' && h('input', { value: c.value, type: c.field === 'size' ? 'number' : 'text', placeholder: c.field === 'size' ? '10' : c.op === 'regex' || c.field === 'header' ? '' : 'Separate alternatives with ; or ,', title: c.op === 'words' || c.op === 'nowords' ? 'Whole words, like search. End with * to match the beginning of a word.' : '', 'aria-label': 'Value', oninput: e => { c.value = e.target.value; } }),
      r.conds.length > 1 && btn('x', 'Remove condition', () => { r.conds.splice(i, 1); draw(); }))), h('button.link', { type: 'button', onclick: () => { r.conds.push({ field: 'subject', op: 'contains', value: '' }); draw(); } }, 'Add condition'));
    fill(as, ...r.actions.map((a, i) => h('div.line', {}, sel(DO, a.do, v => { a.do = v; a.value = ''; draw(); }),
      a.do === 'move' && h('select', { onchange: async e => { if (e.target.value === '+') { const n = await ask('New folder', '', 'Create'); if (n) { const x = await api('folder', { do: 'create', parent: 0, name: n }).catch(oops); await refresh(); if (x) a.value = String(x.id); } draw(); } else a.value = e.target.value; } }, h('option', { value: '' }, 'Choose a folder'), S.boot.folders.filter(f => f.kind !== 'snoozed' && f.kind !== 'outbox' && f.kind !== 'drafts').map(f => h('option', { value: String(f.id), selected: String(f.id) === a.value }, folderPath(f))), h('option', { value: '+' }, 'New folder…')),
      a.do === 'label' && h('input', { value: a.value, placeholder: 'Label name', 'aria-label': 'Label name', list: 'lbls', oninput: e => { a.value = e.target.value; } }), a.do === 'forward' && h('input', { value: a.value, placeholder: 'name@example.com', 'aria-label': 'Forward to', oninput: e => { a.value = e.target.value; } }),
      r.actions.length > 1 && btn('x', 'Remove action', () => { r.actions.splice(i, 1); draw(); }))), h('button.link', { type: 'button', onclick: () => { r.actions.push({ do: 'read', value: '' }); draw(); } }, 'Add action'),
      r.actions.some(a => a.do === 'forward') && h('p.note', {}, 'Only mail that arrives from now on is forwarded. Automatic replies and already forwarded mail are left out, so two forwarding mailboxes cannot loop.'));
  };
  draw();
  const where = h('select', { 'aria-label': 'Folder' }, h('option', { value: '0', selected: !!from }, 'All received mail'), S.boot.folders.filter(f => f.total && !['outbox', 'drafts'].includes(f.kind)).map(f => h('option', { value: String(f.id) }, folderPath(f))));
  const act = async (e, fn) => { const b = e.currentTarget; b.disabled = true; try { await fn(); } catch (x) { oops(x); } b.disabled = false; };
  fill(el, h('h3', {}, r.id ? 'Edit rule' : from ? 'New rule from search' : 'New rule'), from?.skipped.length && h('p.left', {}, 'Left out, because it does not describe new mail: ' + from.skipped.join('  ')), h('datalist', { id: 'lbls' }, S.boot.labels.map(l => h('option', { value: l.name }))), h('div.form', {}, h('label.fld', {}, h('span', {}, 'Name'), h('input', { value: r.name, oninput: e => { r.name = e.target.value; } })),
    h('div.fld', {}, h('span', {}, 'When'), sel({ 0: 'all of these are true', 1: 'any of these is true' }, r.any ? '1' : '0', v => { r.any = v === '1'; })), cs, h('div.fld', {}, h('span', {}, 'Then')), as,
    where.options.length > 1 && h('div.fld', {}, h('span', {}, 'Existing mail'), h('span.line', {}, where, h('button.btn', { type: 'button', onclick: e => act(e, async () => { const x = await api('rule', { do: 'run', rule: r, folder: +where.value }); toast(x.count === 1 ? '1 message changed.' : num(x.count) + ' messages changed.'); refresh(true); }) }, 'Apply now')))),
    h('div.row2', {}, h('button.btn.primary', { type: 'button', onclick: e => act(e, async () => { await api('rule', { do: 'save', rule: r }); await refresh(); tab('rules'); }) }, 'Save rule'), h('button.btn', { type: 'button', onclick: () => tab('rules') }, 'Cancel'), h('span.grow'), r.id > 0 && h('button.btn.danger', { type: 'button', onclick: e => act(e, async () => { await api('rule', { do: 'delete', rule: r }); await refresh(); tab('rules'); }) }, 'Delete')));
}

// ---- backups ----
let bakEl;
export function backupChanged() { if (bakEl?.isConnected) drawBackup(); }
function backup(el) {
  const b = S.boot.backup, f = { on: b.on, dir: b.dir, at: b.at, keep: b.keep };
  const save = async () => { try { S.boot.backup = await api('backup', { do: 'save', ...f }); drawBackup(); return true; } catch (e) { oops(e); return false; } };
  const on = tick(b.on, async v => { f.on = v; if (!await save()) { f.on = !v; on.firstChild.checked = !v; } });
  bakEl = h('div');
  put(el, h('h3', {}, 'Backups'), h('p.lead', {}, 'Every night Mailroom copies all mail, attachments and settings to a folder of your choice. Only new attachments are copied each time.'),
    opt('Back up every night', 'If the computer was off, the backup runs when it is back on.', on),
    opt(desktop ? 'Folder' : 'Folder on the Mailroom computer', b.dir === '/backup' ? 'This is the folder set with MAILROOM_BACKUP in your .env file.' : 'Best on another disk, so a broken disk does not take the backup with it.', desktop ? h('div.row2', {}, h('span', {}, f.dir || 'None yet'), h('button.btn', { type: 'button', onclick: async () => { const d = await desktop.pickFolder().catch(oops), was = f.dir; if (!d) return; f.dir = d; if (await save()) tab('backup'); else f.dir = was; } }, 'Choose…'))
        : h('input', { value: f.dir, 'aria-label': 'Backup folder', placeholder: '/mnt/backup/mailroom', spellcheck: 'false', onchange: e => { f.dir = e.target.value; save(); } })),
    opt('Time', '', h('input', { type: 'time', value: f.at, 'aria-label': 'Time', onchange: e => { f.at = e.target.value; save(); } })),
    opt('Keep', 'Older nights are removed. Each night takes as much space as the database; attachments are stored once.', pick(f.keep, [[1, 'the last night'], [3, '3 nights'], [7, '7 nights'], [14, '14 nights'], [30, '30 nights']], v => { f.keep = +v; save(); })), bakEl);
  drawBackup();
}
function drawBackup() {
  const b = S.boot.backup, go = o => api('backup', { do: o }).then(x => { S.boot.backup = x; drawBackup(); }).catch(oops);
  fill(bakEl, h('div.item.col', {}, h('div.row2', {}, h('b.grow', {}, b.running ? (b.step || 'Starting') + '…' : b.done ? 'Last backup ' + whenLong(b.done) : 'No backup yet'), h('button.btn' + (b.done || b.running ? '' : '.primary'), { type: 'button', disabled: !b.dir, onclick: () => go(b.running ? 'cancel' : 'run') }, b.running ? 'Cancel' : 'Back up now')),
    b.running && h('progress', b.percent ? { max: 100, value: b.percent } : {}), !b.running && b.size > 0 && h('p', {}, 'The backup folder holds ' + size(b.size) + '.'), !b.running && b.error && h('p.bad', {}, b.error)),
    b.sameDisk && h('p.note', {}, 'This folder is on the same disk as your mail. It protects against mistakes, but not against a broken disk.'),
    desktop && opt('Bring a backup back', 'Replaces the mail in Mailroom with the newest backup from a folder. Also works with a backup from another computer.', h('button.btn', { type: 'button', onclick: () => desktop.restore().catch(oops) }, 'Restore…')),
    h('p.note', {}, (desktop ? '' : 'The README explains how to bring a backup back. ') + 'The folder contains your mail unencrypted, so keep it somewhere safe.'));
}

// ---- labels ----
function labels(el) {
  const save = o => api('label', o).then(() => refresh(true)).then(again).catch(oops);
  put(el, h('h3', {}, 'Labels'), h('p.lead', {}, 'A message has one folder but can carry several labels. Outlook categories become labels when you import.'),
    ...S.boot.labels.map(l => h('div.item', {}, h('input.col', { type: 'color', value: l.color, 'aria-label': 'Colour of ' + l.name, onchange: e => save({ ...l, color: e.target.value }) }), h('b.grow', {}, l.name), h('button.btn', { type: 'button', onclick: async () => { const n = await ask('Rename label', l.name); if (n) save({ ...l, name: n }); } }, 'Rename'), btn('trash', 'Delete label', async () => { if (await sure('Delete the label "' + l.name + '"?', 'The messages themselves are kept.', 'Delete label')) save({ ...l, delete: true }); }))),
    h('button.btn.primary', { type: 'button', onclick: async () => { const n = await ask('New label', '', 'Create'); if (n) save({ name: n, color: ['#1a73e8', '#188038', '#d93025', '#e37400', '#9334e6', '#12858d'][S.boot.labels.length % 6] }); } }, 'New label'));
}

// ---- import ----
const ups = new Map(); // name -> {file, have, state}
let jobsEl, upsEl, expEl, merge = true, dedupe = true, onlyCal = false, from = 'all', bin = false;
export function jobsChanged() { if (jobsEl?.isConnected) { drawJobs(); drawExports(); } }
function importer(el) {
  const file = h('input', { type: 'file', multiple: true, accept: '.pst,.ost', hidden: true, onchange: () => { add([...file.files]); file.value = ''; } });
  const zone = h('div.zone', { ondragover: e => { e.preventDefault(); zone.classList.add('drop'); }, ondragleave: () => zone.classList.remove('drop'), ondrop: e => { e.preventDefault(); zone.classList.remove('drop'); add([...e.dataTransfer.files]); } }, icon('upload', 32), h('p', {}, 'Drop .pst or .ost files here'), h('div', {}, h('button.btn.primary', { type: 'button', onclick: () => desktop ? desktop.pickFiles().then(addPaths).catch(oops) : file.click() }, desktop ? 'Choose files' : 'Upload from this computer'), !desktop && h('button.btn', { type: 'button', onclick: () => browse('') }, 'Choose on the Mailroom computer')), file);
  jobsEl = h('div'); upsEl = h('div'); expEl = h('div');
  put(el, h('h3', {}, 'Import Outlook files'), h('p.lead', {}, 'Close Outlook before you start. Your files are only read, never changed. Importing the same file twice adds nothing twice.'), zone,
    opt('Combine with my folders', 'Inbox goes into Inbox, Sent Items into Sent, and so on. When off, each file keeps its own top folder.', tick(merge, v => { merge = v; })),
    opt('Leave out duplicates', 'An email that is already here is not added again, even from another file or folder. One copy stays: in your own folder if there is one, before the Inbox and Trash.', tick(dedupe, v => { dedupe = v; })),
    opt('Calendar and tasks only', 'Quick way to add the calendar from a file whose mail you imported before.', tick(onlyCal, v => { onlyCal = v; })), upsEl, jobsEl,
    opt('Duplicates in mail you already have', 'Extra copies move to Trash. Copies in Drafts, Spam and Trash are not touched.', h('button.btn', { type: 'button', onclick: e => clean(e.currentTarget) }, 'Find duplicates')),
    h('h3', {}, 'Export to Outlook'), h('p.lead', {}, 'Makes a .pst file that Outlook can open. You can also export selected emails, a search or a folder from their own menus.'),
    opt('What to export', 'A folder includes its subfolders.', h('div.row2', {}, pick(from, [['all', 'All mail'], ...S.boot.folders.filter(f => f.kind !== 'outbox').map(f => [f.id, folderPath(f)])], v => { from = v; again(); }), h('button.btn.primary', { type: 'button', onclick: () => exportMail(from === 'all' ? { whole: true, bin } : { folder: +from }) }, 'Export'))),
    from === 'all' && opt('Include Trash and Spam', '', tick(bin, v => { bin = v; })), expEl);
  drawJobs(); drawUps(); drawExports();
}
async function clean(b) {
  b.disabled = true; b.textContent = 'Looking…';
  try {
    const { left: n } = await api('duplicates', {});
    if (!n) toast('There are no duplicates.');
    else if (await sure(`Move ${num(n)} extra ${n === 1 ? 'copy' : 'copies'} to Trash?`, 'One copy of every email stays, with the labels and stars of the others. Nothing is deleted for good.', 'Move to Trash')) {
      let done = 0;
      for (let r = { left: 1 }; r.left;) { r = await api('duplicates', { remove: true }); done += r.moved; b.textContent = `${num(done)} of ${num(n)}`; if (!r.moved) break; }
      toast(`${num(done)} extra ${done === 1 ? 'copy' : 'copies'} moved to Trash.`); refresh(true);
    }
  } catch (e) { oops(e); }
  b.disabled = false; b.textContent = 'Find duplicates';
}
function drawExports() {
  if (!expEl?.isConnected) return;
  const { job: j, files } = S.boot.exports, send = o => api('export', o).then(x => { S.boot.exports = x; drawExports(); }).catch(oops);
  fill(expEl, ...[j && (j.state !== 'done' || j.skipped > 0 || j.missing > 0) && h('div.item.col', {}, h('div.row2', {}, h('b.grow', {}, j.name), h('span.stt.' + j.state, {}, { running: 'Exporting', done: 'Finished', failed: 'Stopped by a problem', cancelled: 'Cancelled' }[j.state]), h('button.link', { type: 'button', onclick: () => send({ cancel: true }) }, j.state === 'running' ? 'Cancel' : 'Clear')),
    j.state === 'running' && h('progress', { max: j.total || 1, value: j.done }),
    j.state === 'running' && h('p', {}, `${num(j.done)} of ${num(j.total)} emails` + (j.rate ? ` · ${left((j.total - j.done) / j.rate)}` : '')),
    j.skipped > 0 && h('p.bad', {}, `${num(j.skipped)} could not be read and ${j.skipped === 1 ? 'is' : 'are'} not in the file.`), j.missing > 0 && h('p.bad', {}, `${num(j.missing)} attachments were no longer on the disk and are left out.`), j.error && h('p.bad', {}, j.error)),
    ...files.map(f => h('div.item', {}, h('div.grow', {}, h('b', {}, f.name), h('p', {}, size(f.size))), h('a.btn', { href: 'api/export/file?name=' + encodeURIComponent(f.name), download: f.name }, 'Download'), btn('trash', 'Delete this file', async () => { if (await sure('Delete this export?', 'Your mail is not affected.', 'Delete file')) send({ remove: f.name }); }))),
    files.length > 0 && h('p.note', {}, 'In Outlook: File, Open & Export, Open Outlook Data File. These files take up space until you delete them here.')].filter(Boolean));
}
// The desktop app reads files where they are, so there is nothing to upload.
async function addPaths(paths) { try { for (const path of paths) await api('import', { path, merge, dedupe, onlyCal }); } catch (e) { oops(e); } }
function add(files) {
  if (desktop) return addPaths(files.filter(f => /\.(pst|ost)$/i.test(f.name) || toast(f.name + ' is not an Outlook data file.')).map(f => desktop.pathOf(f)));
  for (const f of files) { if (!/\.(pst|ost)$/i.test(f.name)) { toast(f.name + ' is not an Outlook data file.'); continue; } if (!ups.has(f.name)) ups.set(f.name, { file: f, have: 0, state: 'wait', merge, dedupe, onlyCal }); }
  drawUps(); pump();
}
let pumping = false;
// Files go up in pieces, one file at a time. An interrupted upload carries on where it stopped.
async function pump() {
  if (pumping) return; pumping = true;
  for (let u; (u = [...ups.values()].find(u => u.state === 'wait'));) {
    u.state = 'up'; const f = u.file, q = `upload?name=${encodeURIComponent(f.name)}&size=${f.size}`; let tries = 0; const t0 = Date.now();
    try { u.have = (await api(q)).have; } catch (e) { u.state = 'fail'; u.error = e.message; }
    const from = u.have;
    while (u.state === 'up' && u.have < f.size) {
      try {
        const r = await api(`${q}&offset=${u.have}&merge=${u.merge ? 1 : 0}&dedupe=${u.dedupe ? 1 : 0}&cal=${u.onlyCal ? 1 : 0}`, undefined, { method: 'PUT', headers: { 'X-Mailroom': '1' }, body: f.slice(u.have, u.have + 16777216) });
        u.have = r.have; tries = 0; u.speed = (u.have - from) / ((Date.now() - t0) / 1000);
      } catch (e) { if (e.final || e.name === 'NotReadableError' || ++tries > 20) { u.state = 'fail'; u.error = e.message; } else await new Promise(r => setTimeout(r, Math.min(30000, 1000 * tries))); }
      drawUps();
    }
    if (u.state === 'up') ups.delete(f.name);
    drawUps();
  }
  pumping = false;
}
const left = s => s > 5400 ? Math.round(s / 3600) + ' hours left' : s > 90 ? Math.round(s / 60) + ' minutes left' : 'about a minute left';
function drawUps() {
  if (!upsEl?.isConnected) return;
  fill(upsEl, ...[...ups.values()].map(u => h('div.item.col', {}, h('div.row2', {}, h('b.grow', {}, 'Uploading ' + u.file.name), h('button.link', { type: 'button', onclick: () => { if (u.state === 'fail') { u.state = 'wait'; pump(); } else { u.state = 'stop'; ups.delete(u.file.name); } drawUps(); } }, u.state === 'fail' ? 'Try again' : 'Stop')), h('progress', { max: u.file.size, value: u.have }), h('p' + (u.state === 'fail' ? '.bad' : ''), {}, u.state === 'fail' ? u.error : u.state === 'wait' ? 'Waiting' : `${size(u.have)} of ${size(u.file.size)}` + (u.speed ? ` · ${size(u.speed)}/s · ${left((u.file.size - u.have) / u.speed)}` : '')))));
  if (ups.size) upsEl.append(h('p.note', {}, 'Keep this browser tab open until the upload finishes. If it stops, choose the same file again and it continues.'));
}
addEventListener('beforeunload', e => { if ([...ups.values()].some(u => u.state === 'up')) e.preventDefault(); });
function drawJobs() {
  const ST = { queued: 'Waiting', running: 'Importing', done: 'Finished', failed: 'Stopped by a problem', cancelled: 'Cancelled' };
  fill(jobsEl, ...[...S.boot.jobs].reverse().map(j => h('div.item.col', {}, h('div.row2', {}, h('b.grow', {}, j.name), h('span.stt.' + j.state, {}, ST[j.state]), ['failed', 'cancelled'].includes(j.state) && h('button.link', { type: 'button', onclick: async () => { await api('import', { cancel: j.id }).catch(oops); api('import', { path: j.path, merge: j.merge, dedupe: j.dedupe, onlyCal: j.onlyCal }).catch(oops); } }, 'Resume'), h('button.link', { type: 'button', onclick: () => api('import', { cancel: j.id }).catch(oops) }, j.state === 'running' ? 'Cancel' : 'Clear')),
    j.state === 'running' && h('progress', { max: j.total || 1, value: j.done }),
    h('p', {}, j.state === 'queued' ? '' : (j.onlyCal ? 'Calendar and tasks' : `${num(j.added)} messages added`) + (j.events ? ` · ${num(j.events)} events and tasks added` : '') + (j.state === 'running' ? ` · ${num(j.done)} of ${num(j.total)} read` + (j.rate ? ` · ${left((j.total - j.done) / j.rate)}` : '') : '') + (j.duplicates ? ` · ${num(j.duplicates)} duplicates left out` : '') + (j.contacts ? ` · ${num(j.contacts)} contacts` : '') + (j.skipped ? ` · ${num(j.skipped)} notes, journal or other items left out` : '') + (j.unreadable ? ` · ${num(j.unreadable)} could not be read` : '')),
    j.error && h('p.bad', {}, j.error))));
}
async function browse(dir) {
  let d; const list = h('div.brw'), path = h('input', { 'aria-label': 'Folder', onkeydown: e => { if (e.key === 'Enter') go(path.value); } }), sel = new Set();
  const go = async p => {
    let r; try { r = await api('browse?dir=' + encodeURIComponent(p)); } catch (e) { return oops(e); }
    path.value = r.dir;
    fill(list, ...[r.parent !== r.dir && h('button', { type: 'button', onclick: () => go(r.parent) }, icon('back', 18), 'Up one level'), ...r.entries.map(e => e.dir ? h('button', { type: 'button', onclick: () => go(e.path) }, icon('folder', 18), e.name) : h('label', {}, h('input', { type: 'checkbox', checked: sel.has(e.path), onchange: x => x.target.checked ? sel.add(e.path) : sel.delete(e.path) }), h('b.grow', {}, e.name), size(e.size)))].filter(Boolean));
    if (!r.entries.length) list.append(h('p.note', {}, 'No folders or Outlook files here.'));
  };
  d = dialog('Choose Outlook files', h('div', {}, path, list), [{ text: 'Cancel' }, { text: 'Import selected', primary: true, run: async () => { if (!sel.size) { toast('Tick at least one file.'); return false; } for (const p of sel) await api('import', { path: p, merge, dedupe, onlyCal }); } }]);
  go(dir);
}
