// New mail alerts through the browser's push service, and Mailroom as an app.
import { desktop, h, icon, $, api, whenLong, toast, oops, add as put } from './util.js';
import { S, goTo } from './app.js';
import { opt, pick, tick, again } from './settings.js';

const ua = navigator.userAgent, ios = /iphone|ipad/i.test(ua) || (/macintosh/i.test(ua) && navigator.maxTouchPoints > 1), android = /android/i.test(ua);
export const asApp = () => matchMedia('(display-mode: standalone)').matches || navigator.standalone === true;
let install = null, reg = null, problem = '';
addEventListener('beforeinstallprompt', e => { e.preventDefault(); install = e; redraw(); });
addEventListener('appinstalled', () => { install = null; redraw(); });
const redraw = () => $('.sbody[data-tab=alerts]') && again();

export async function start() {
  if (desktop) return badge();
  if (navigator.setAppBadge) badge();
  if (!('serviceWorker' in navigator)) { problem = isSecureContext ? 'old' : 'http'; return; }
  try { reg = await navigator.serviceWorker.register('sw.js'); } catch { problem = 'cert'; }
  navigator.serviceWorker.addEventListener('message', e => e.data?.go && goTo(e.data.go));
}
export function badge() {
  const n = S.boot.folders.find(f => f.id === 1)?.unread || 0;
  if (desktop) return desktop.badge(n);
  (n ? navigator.setAppBadge?.(n) : navigator.clearAppBadge?.())?.catch(() => { });
}
const inTab = () => localStorage.getItem('tabAlerts') === '1';
// showNote is for open windows. Mail announces itself in the list, other things get a line on the screen.
export function showNote(n) {
  if (desktop) return; // it shows its own
  const seen = document.visibilityState === 'visible' && document.hasFocus();
  if (!n.quiet) toast(n.title + (n.body ? '. ' + n.body.split('\n')[0] : '.'), n.url && 'Open', () => goTo(n.url), 20000);
  if (seen || !inTab() || Notification.permission !== 'granted') return;
  try { const x = new Notification(n.title, { body: n.body, tag: n.tag, icon: 'icons/icon-192.png' }); x.onclick = () => { focus(); goTo(n.url); x.close(); }; } catch { }
}

function deviceName() {
  const os = /iphone/i.test(ua) ? 'iPhone' : ios ? 'iPad' : android ? (ua.match(/Android [\d.]+; ([^;)]+)/)?.[1] || 'Android').replace(/^K$/, 'Android') : /windows/i.test(ua) ? 'Windows' : /mac os/i.test(ua) ? 'Mac' : /linux/i.test(ua) ? 'Linux' : 'Computer';
  const br = /edg/i.test(ua) ? 'Edge' : /firefox|fxios/i.test(ua) ? 'Firefox' : /samsungbrowser/i.test(ua) ? 'Samsung Internet' : /opr/i.test(ua) ? 'Opera' : /chrome|crios/i.test(ua) ? 'Chrome' : /safari/i.test(ua) ? 'Safari' : 'browser';
  return `${br} on ${os}`;
}
const bytes = k => Uint8Array.from(atob(k.replace(/-/g, '+').replace(/_/g, '/')), c => c.charCodeAt(0));
async function allow() {
  if (await Notification.requestPermission() === 'granted') return true;
  toast(Notification.permission === 'denied' ? 'This browser blocks alerts from Mailroom. Allow notifications for this page in the browser (lock icon next to the address), then try again.' : 'Without permission Mailroom cannot show alerts.', null, null, 15000);
  return false;
}
async function turnOn(key) {
  if (!await allow()) return;
  await navigator.serviceWorker.ready;
  await (await reg.pushManager.getSubscription())?.unsubscribe();
  let sub;
  try { sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(key) }); } catch (e) { throw new Error('The browser could not sign up for alerts: ' + e.message); }
  const { id } = await api('alerts', { do: 'add', name: deviceName(), sub: sub.toJSON() });
  localStorage.removeItem('tabAlerts');
  await api('alerts', { do: 'test', id });
}
async function turnOff(id) { await (await reg.pushManager.getSubscription())?.unsubscribe(); await api('alerts', { do: 'remove', id }); }

// The desktop app shows notifications itself, so there is no browser to sign up.
async function onDesktop(el) {
  let a, d; try { [a, d] = await Promise.all([api('alerts'), desktop.state()]); } catch (e) { return oops(e); }
  if (el.dataset.tab !== 'alerts') return;
  const set = c => desktop.set(c).then(x => { Object.assign(d, x); }).catch(oops);
  const save = p => api('alerts', { do: 'save', ...a.set, ...p }).then(() => { Object.assign(a.set, p); }).catch(oops);
  put(el, h('h3', {}, 'Alerts and app'),
    opt('Alerts on this computer', 'New mail and reminders show up here while Mailroom is running.', tick(d.notify, v => set({ notify: v }))),
    mailOpts(a.set, save),
    h('h4', {}, 'Mailroom on this computer'),
    opt('Keep running when I close the window', 'Fetching mail, send later, reminders and out-of-office replies only work while Mailroom runs. Quit it from the tray icon or with Ctrl+Q.', tick(d.tray, v => set({ tray: v }))),
    d.packaged && opt('Start with the computer', 'Mailroom starts in the background when you sign in.', tick(d.login, v => set({ login: v }))),
    d.packaged && (d.system === 'win32'
      ? opt('Open e-mail links with Mailroom', d.mailto ? 'Mailroom is the default. Clicking an address on a web page starts a message here.' : 'Opens the Windows settings, where you choose Mailroom for MAILTO.', h('button.btn', { type: 'button', onclick: () => set({ mailto: true }) }, 'Choose…'))
      : opt('Open e-mail links with Mailroom', 'Clicking an address on a web page starts a message here.', tick(d.mailto, v => set({ mailto: v })))),
    h('h4', {}, 'Where your mail is'),
    opt('Mail folder', d.data, h('button.btn', { type: 'button', onclick: () => desktop.mailFolder().catch(oops) }, 'Change…')),
    h('p.note', {}, 'Your mail is not moved. To take it to another disk, quit Mailroom, copy the folder there and then choose the copy.'),
    h('p.note', {}, 'Mailroom ' + d.version));
}
const mailOpts = (s, set) => [
  opt('Tell me about', 'Only mail that arrives in the Inbox. Mail that a rule files elsewhere stays quiet.', pick(s.mail, [['all', 'All new mail'], ['known', 'People I have written to'], ['off', 'No new mail']], v => set({ mail: v }))),
  opt('Show sender and subject', 'Turn this off if others can see your screen.', tick(s.preview, v => set({ preview: v })))];

export async function alerts(el) {
  if (desktop) return onDesktop(el);
  const sub = await reg?.pushManager?.getSubscription().catch(() => null);
  let a; try { a = await api('alerts?endpoint=' + encodeURIComponent(sub?.endpoint || '')); } catch (e) { return oops(e); }
  if (el.dataset.tab !== 'alerts') return;
  const set = p => api('alerts', { do: 'save', ...a.set, ...p }).then(() => { Object.assign(a.set, p); }).catch(oops);
  const go = f => async e => { e.target.disabled = true; try { await f(); } catch (x) { oops(x); } again(); };
  const push = reg && reg.pushManager, on = a.me > 0;
  let here;
  if (push) here = opt('Alerts on this device', on ? 'New mail shows up here, also when Mailroom is closed.' : 'Shows new mail also when Mailroom is closed.', tick(on, go(() => on ? turnOff(a.me) : turnOn(a.key))));
  else {
    const why = ios && !asApp() ? 'On iPhone and iPad, add Mailroom to the home screen first (Share, then Add to Home Screen) and open it from there.'
      : problem === 'http' ? 'Alerts and the app need a secure address. You opened Mailroom with http://; put it behind https, for example with nginx and a free Let\'s Encrypt certificate.'
      : problem === 'cert' ? 'The browser does not trust the certificate of this address, and without that it allows neither alerts nor the app. Use an address with a proper certificate, for example nginx with a free one from Let\'s Encrypt. The README shows how.'
      : 'This browser has no support for alerts.';
    here = [h('p.warn', {}, icon('bell', 18), h('span', {}, why)),
      'Notification' in window && isSecureContext && !android && !ios && opt('Alerts while Mailroom is open', 'Works in this browser as long as Mailroom is open in a tab or window.', tick(inTab(), go(async () => { if (inTab()) localStorage.removeItem('tabAlerts'); else if (await allow()) localStorage.setItem('tabAlerts', '1'); })))];
  }
  put(el, h('h3', {}, 'Alerts and app'), here,
    mailOpts(a.set, set),
    a.devices.length > 0 && [h('h4', {}, 'Devices with alerts'), h('div.items', {}, a.devices.map(d => h('div.item', {}, icon(/android|iphone|ipad/i.test(d.name) || !/ on (Windows|Mac|Linux)/.test(d.name) ? 'phone' : 'all', 18), h('div.grow', {}, h('b', {}, d.name + (d.id === a.me ? ' (this device)' : '')), h('p' + (d.error ? '.bad' : ''), {}, d.error ? 'Last alert failed: ' + d.error : 'Since ' + whenLong(d.added))),
      h('button.btn', { type: 'button', onclick: go(() => api('alerts', { do: 'test', id: d.id }).then(() => toast('Test sent.'))) }, 'Test'), h('button.btn', { type: 'button', onclick: go(() => d.id === a.me ? turnOff(d.id) : api('alerts', { do: 'remove', id: d.id })) }, 'Remove'))))],
    h('h4', {}, 'Mailroom as an app'),
    asApp() ? h('p', {}, 'You are using the app.') : install ? opt('Install Mailroom', 'Gets its own icon and window.', h('button.btn.primary', { type: 'button', onclick: async () => { install.prompt(); await install.userChoice; install = null; again(); } }, 'Install'))
      : h('p', {}, ios ? 'Tap Share, then "Add to Home Screen".' : android ? 'Open the browser menu and tap "Add to home screen" or "Install app".' : 'In Chrome or Edge, use the install icon at the right end of the address bar.'),
    !asApp() && problem === 'cert' && h('p', {}, 'Installing also needs the trusted certificate.'),
    'registerProtocolHandler' in navigator && isSecureContext && opt('E-mail links', 'Clicking an address on a web page starts a message in Mailroom.', h('button.btn', { type: 'button', onclick: () => { try { navigator.registerProtocolHandler('mailto', new URL('./?mailto=%s', location.href.split('#')[0].split('?')[0]).href.replace('%25s', '%s')); } catch (e) { oops(e); } } }, 'Use Mailroom')));
}
