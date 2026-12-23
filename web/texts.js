// Reply templates and the out-of-office reply.
import { h, icon, btn, api, num, toast, oops, dialog, sure, fill, add as put } from './util.js';
import { S, drawNav } from './app.js';
import { opt, tick, again } from './settings.js';

// rich is a small text box that keeps formatting; get returns '' when it is empty.
function rich(html, label) {
  const e = h('div.sig.richbox', { contenteditable: 'true', role: 'textbox', 'aria-label': label, 'aria-multiline': 'true' }), d = new DOMParser().parseFromString(html || '', 'text/html');
  d.querySelectorAll('script,style,iframe,object,embed,link,meta,base').forEach(x => x.remove()); e.append(...d.body.childNodes);
  return { el: e, get: () => e.textContent.trim() || e.querySelector('img') ? e.innerHTML : '' };
}
// whole puts pictures into the text itself, so a template does not depend on the message it came from.
export async function whole(html) {
  const d = new DOMParser().parseFromString(html, 'text/html');
  for (const i of d.querySelectorAll('img[src*="api/blob/"]')) {
    const b = await (await fetch(i.getAttribute('src'))).blob();
    i.src = await new Promise((ok, no) => { const r = new FileReader(); r.onload = () => ok(r.result); r.onerror = no; r.readAsDataURL(b); });
  }
  return d.body.innerHTML;
}
// editTemplate resolves once the dialog has closed.
export const editTemplate = t => new Promise(res => {
  const name = h('input', { value: t.name || '', placeholder: 'For example: Thanks, received', 'aria-label': 'Name' }), subject = h('input', { value: t.subject || '', placeholder: 'Only used when the message has none', 'aria-label': 'Subject' }), text = rich(t.html, 'Text');
  dialog(t.id ? 'Edit template' : 'New template', h('div.form', {}, h('div.fld', {}, h('span', {}, 'Name'), name), h('div.fld', {}, h('span', {}, 'Subject'), subject), text.el, h('p.note', {}, '{name} becomes the first name of the person you write to.')),
    [{ text: 'Cancel' }, { text: 'Save', primary: true, run: async () => { S.boot.templates = await api('template', { id: t.id || 0, name: name.value, subject: subject.value.trim(), html: await whole(text.get()) }); toast('Template saved.'); } }]).addEventListener('close', res);
  name.focus();
});
export function templates(el) {
  put(el, h('h3', {}, 'Templates'), h('p.lead', {}, 'Texts you send often. Insert one with the template button at the bottom of a message, or save a message you are writing as a new one.'),
    S.boot.templates.map(t => h('div.item', {}, h('div.grow', {}, h('b', {}, t.name), h('p.oneline', {}, new DOMParser().parseFromString(t.html, 'text/html').body.textContent.slice(0, 160))), btn('pen', 'Edit ' + t.name, () => editTemplate(t).then(again)),
      btn('trash', 'Delete ' + t.name, async () => { if (await sure(`Delete "${t.name}"?`, 'Messages you wrote with it stay as they are.', 'Delete')) try { S.boot.templates = await api('template', { id: t.id, remove: true }); again(); } catch (e) { oops(e); } }))),
    h('button.btn.primary.after', { type: 'button', onclick: () => editTemplate({}).then(again) }, 'New template'));
}

const iso = d => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
export async function away(el) {
  let a; try { a = await api('away'); } catch (e) { return oops(e); }
  if (el.dataset.tab !== 'away') return;
  const now = new Date(), past = a.to && a.to * 1000 < now, first = h('input', { type: 'date', value: iso(a.from && !past && a.on ? new Date(a.from * 1000) : now), 'aria-label': 'First day' }), last = h('input', { type: 'date', value: a.to && !past ? iso(new Date(a.to * 1000 - 1000)) : '', 'aria-label': 'Last day' });
  const subject = h('input', { value: a.subject, placeholder: 'Automatic reply: (their subject)', 'aria-label': 'Subject' }), text = rich(a.html || '<div>Thank you for your message. I am away and will answer when I am back.</div>', 'Reply'), known = h('input', { type: 'checkbox', checked: a.known });
  const save = on => async e => {
    const b = e.currentTarget; b.disabled = true;
    try {
      if (on && !first.value) throw new Error('Choose the first day.');
      // Starting today means now, so mail from this morning gets no late answer.
      const f = first.value === iso(now) ? (a.on && a.from * 1000 < now ? a.from : Math.floor(now / 1000)) : Math.floor(new Date(first.value + 'T00:00') / 1000), t = last.value ? Math.floor(new Date(last.value + 'T00:00').setHours(24) / 1000) : 0;
      a = await api('away', { on, from: f || 0, to: t, subject: subject.value.trim(), html: await whole(text.get()), known: known.checked });
      S.boot.away = a.on && a.from <= Date.now() / 1000 && (!a.to || a.to > Date.now() / 1000); drawNav(); toast(on ? 'Out-of-office reply is on.' : 'Out-of-office reply is off.'); again();
    } catch (x) { oops(x); b.disabled = false; }
  };
  const state = !a.on ? 'Off.' : past ? 'Finished on ' + new Date(a.to * 1000 - 1000).toLocaleDateString(navigator.language, { day: 'numeric', month: 'long' }) + '.' : a.from * 1000 > now ? 'Starts on ' + new Date(a.from * 1000).toLocaleDateString(navigator.language, { day: 'numeric', month: 'long' }) + '.' : 'On' + (a.to ? ' until ' + new Date(a.to * 1000 - 1000).toLocaleDateString(navigator.language, { day: 'numeric', month: 'long' }) : ' until you turn it off') + '.', live = a.on && !past;
  put(el, h('h3', {}, 'Out of office'), h('p.lead', {}, 'Answers new mail for you while you are away. Each sender gets it at most once a week. Newsletters, mailing lists, spam and other automatic mail get no answer.'),
    h('p' + (live ? '.ok' : ''), {}, h('b', {}, state), a.sent > 0 && ` Sent to ${num(a.sent)} ${a.sent === 1 ? 'person' : 'people'}.`),
    h('div.form.awayf', {}, h('div.fld', {}, h('span', {}, 'First day'), first), h('div.fld', {}, h('span', {}, 'Last day'), last), h('div.fld', {}, h('span', {}, 'Subject'), subject), text.el, h('label.cb', {}, known, 'Only answer people I have written to before')),
    h('div.row2.after', {}, h('button.btn.primary', { type: 'button', onclick: save(true) }, live ? 'Save changes' : 'Turn on'), live && h('button.btn', { type: 'button', onclick: save(false) }, 'Turn off')),
    h('p.note', {}, 'Leave the last day empty to keep it on until you turn it off. Replies go out when Mailroom checks for mail, so the Mailroom computer has to stay on.'));
}
