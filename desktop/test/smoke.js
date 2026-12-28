// Starts the built app and walks through what depends on the operating system:
//   node test/smoke.js <program> [arguments for it]
// Uses a profile of its own, so it never touches real mail. Needs a desktop (on Linux: dbus-run-session xvfb-run).
const { _electron } = require('playwright-core');
const cp = require('child_process'), fs = require('fs'), http = require('http'), os = require('os'), path = require('path');

const [exe, ...args] = process.argv.slice(2), win32 = process.platform === 'win32';
const tmp = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'mailroom smoke '))), at = (...p) => path.join(tmp, ...p); // a space in the path, as in many Windows user names
const env = { ...process.env, MAILROOM_PROFILE: at('profile'), XDG_CONFIG_HOME: at('config') };
const sleep = ms => new Promise(ok => setTimeout(ok, ms));
let failed = 0;
const check = (name, good, more = '') => { if (!good) failed++; const l = `${good ? 'PASS' : 'FAIL'} ${name} ${more}`; console.log(!good && process.env.GITHUB_ACTIONS ? '::error::' + l : l); };
const until = async (f, ms = 20000) => { for (const end = Date.now() + ms; Date.now() < end; await sleep(200)) if (await f()) return true; return false; };
const alive = pid => { try { process.kill(pid, 0); return true; } catch { return false; } };

async function launch(...more) {
  const app = await _electron.launch({ executablePath: exe, args: [...args, ...more], env, timeout: 60000 });
  const page = await app.firstWindow();
  page.on('dialog', () => { });
  await booted(page);
  const proc = app.process();
  return { app, page, proc, gone: new Promise(ok => proc.once('exit', ok)) };
}
const booted = page => page.waitForFunction(() => window.desktop && document.body.innerText.includes('Inbox'), null, { timeout: 40000 });
const server = () => { // the process id of the mail program
  const out = win32 ? cp.execFileSync('powershell', ['-NoProfile', '-Command', "Get-CimInstance Win32_Process -Filter \"Name='mailroom.exe'\" | Where-Object { $_.CommandLine -match ' -desktop ' } | ForEach-Object { $_.ProcessId }"]).toString()
    : cp.execSync("pgrep -f -- '[ ]-desktop -data' || true").toString();
  return +out.trim().split(/\s+/)[0] || 0;
};
const call = (page, p, body) => page.evaluate(async ([p, body]) => { const r = await fetch('api/' + p, body && { method: 'POST', headers: { 'X-Mailroom': '1' }, body: JSON.stringify(body) }); const j = await r.json().catch(() => ({})); if (!r.ok) throw new Error(p + ': ' + (j.error || r.status)); return j; }, [p, body]);

(async () => {
  let t = Date.now(), a = await launch(), { page, app } = a;
  check('starts', true, `${Date.now() - t} ms`);
  const port = +new URL(page.url()).port;
  check('refuses other programs', await new Promise(ok => http.get(`http://127.0.0.1:${port}/api/boot`, r => ok(r.statusCode === 403))));
  check('finds its folder', (await page.evaluate(() => desktop.state())).data === at('profile', 'mail'));

  // Stand in for the dialogs and notifications of the system.
  await app.evaluate(({ dialog, Notification, shell }) => {
    globalThis.notes = []; globalThis.went = [];
    Notification.isSupported = () => true;
    Notification.prototype.show = function () { notes.push(this.title); globalThis.last = this; };
    shell.openExternal = async u => { went.push(u); };
    dialog.showOpenDialog = async () => ({ filePaths: globalThis.picked });
    dialog.showMessageBox = async (...x) => { globalThis.said = x.at(-1); return { response: 1 }; };
  });
  const pick = p => app.evaluate((_, p) => { globalThis.picked = [p]; }, p);

  // Export to a PST and read it back.
  await call(page, 'account', { do: 'save', account: { email: 'me@example.com', name: 'Me', receive: false, smtp: { host: 'localhost', port: 2525 } } });
  for (let i = 0; i < 20; i++) await call(page, 'draft', { account: 1, to: [{ name: 'Bob', email: 'bob@example.com', type: 'to' }], subject: 'Zebra ' + i, html: '<p>Grüße ' + i });
  await call(page, 'export', { folder: 2 });
  let files; await until(async () => (files = (await call(page, 'boot')).exports.files).length);
  check('exports a PST', files?.length === 1, JSON.stringify(files));
  fs.copyFileSync(at('profile', 'mail', 'export', files[0].name), at('old mail.pst'));
  await pick(at('old mail.pst'));
  await page.evaluate(() => { location.hash = '#/settings/import'; });
  await page.getByText('Leave out duplicates').waitFor();
  await page.locator('.opt', { hasText: 'Leave out duplicates' }).locator('label').click();
  await page.locator('.opt', { hasText: 'Combine with my folders' }).locator('label').click();
  await page.getByRole('button', { name: 'Choose files' }).click();
  let job; await until(async () => ['done', 'failed'].includes((job = (await call(page, 'boot')).jobs.at(-1))?.state));
  check('imports a PST', job?.state === 'done' && job.added === 20, `${job?.state} ${job?.added} ${job?.error || ''}`);
  check('leaves the PST alone', fs.existsSync(at('old mail.pst')));
  check('searches', (await call(page, 'search?q=zebra')).rows.length > 0);
  if (process.env.SHOTS) { fs.mkdirSync(process.env.SHOTS, { recursive: true }); await page.evaluate(() => { location.hash = '#/settings/alerts'; }); await sleep(800); await page.screenshot({ path: path.join(process.env.SHOTS, 'settings.png') }); }

  // Back up, restore.
  fs.mkdirSync(at('backup')); await pick(at('backup'));
  await page.evaluate(() => { location.hash = '#/settings/backup'; });
  await page.getByRole('button', { name: 'Choose…' }).click();
  await until(async () => (await call(page, 'boot')).backup.dir);
  await page.getByRole('button', { name: 'Back up now' }).click();
  let b; await until(async () => { b = (await call(page, 'boot')).backup; return b.done || b.error; });
  check('backs up', b.done && !b.error, b.error);
  await page.getByRole('button', { name: 'Restore…' }).click();
  await until(() => app.evaluate(() => /backup/.test(globalThis.said.message) && !/Replace/.test(said.message)));
  await sleep(500); await booted(page);
  check('restores', (await app.evaluate(() => said.message)) === 'The backup is back.', await app.evaluate(() => said.detail));
  check('still has the mail', (await call(page, 'search?q=zebra')).rows.length > 0);
  check('keeps its port', +new URL(page.url()).port === port);

  await page.evaluate(() => { window.open('https://example.com/x', '_blank', 'noopener'); });
  check('sends links to the browser', await until(() => app.evaluate(() => went.includes('https://example.com/x')), 3000));

  // Closed to the tray, a reminder comes in, and a click on it brings the window back.
  const visible = () => app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].isVisible());
  await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].close());
  check('hides when closed', await until(async () => !await visible(), 3000));
  await call(page, 'task', { do: 'save', task: { title: 'Call Bob', due: '2030-01-01', remind: Math.floor(Date.now() / 1000) + 4 } });
  check('notifies', await until(() => app.evaluate(() => notes.includes('Task: Call Bob')), 40000));
  await app.evaluate(() => { last.emit('click'); });
  check('opens from a notification', await until(visible, 3000) && await until(() => page.evaluate(() => location.hash === '#/tasks'), 3000));

  // A second start hands over to the first.
  const second = cp.spawnSync(exe, [...args, 'mailto:amy@example.com?subject=Hello%20there'], { env, timeout: 20000 });
  check('second copy leaves', second.status === 0, String(second.status));
  const inputs = () => page.evaluate(() => [...document.querySelectorAll('input')].map(i => i.value));
  check('writes to a clicked address', await until(async () => (await inputs()).includes('Hello there'), 5000));

  // The mail program dies; the app starts it again.
  const old = server(); if (old) process.kill(old, 'SIGKILL');
  check('recovers from a crash', old && await until(() => page.evaluate(() => fetch('api/boot').then(r => r.ok, () => false)), 10000));

  // Type and quit at once: the draft must be kept, and nothing may stay behind.
  await page.evaluate(() => [...document.querySelectorAll('input')].find(i => i.value === 'Hello there').focus());
  await page.keyboard.press('End'); await page.keyboard.type(' quagga');
  await app.evaluate(({ app }) => { setTimeout(() => app.quit(), 0); });
  await Promise.race([a.gone, sleep(20000)]);
  check('quits', !alive(a.proc.pid) && await until(() => !server(), 5000));

  a = await launch('--hidden'); ({ page, app } = a);
  check('starts hidden', !await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows()[0].isVisible()));
  check('kept the draft', JSON.stringify(await call(page, 'list?view=2')).includes('quagga'));
  check('same port as last time', +new URL(page.url()).port === port);
  await page.evaluate(() => desktop.set({ login: true })); check('starts with the computer', (await page.evaluate(() => desktop.state())).login);
  await page.evaluate(() => desktop.set({ login: false })); check('and can be turned off', !(await page.evaluate(() => desktop.state())).login);
  if (win32) {
    await app.evaluate(({ shell }) => { shell.openExternal = async u => { globalThis.went = u; }; });
    await page.evaluate(() => desktop.set({ mailto: true }));
    check('is offered as mail program', cp.execFileSync('reg', ['query', 'HKCU\\Software\\RegisteredApplications', '/v', 'Mailroom']).toString().includes('Capabilities') && /^ms-settings:/.test(await app.evaluate(() => went)));
  }
  a.proc.kill('SIGKILL'); await a.gone;
  check('mail program ends with the app', await until(() => !server(), 8000));
  console.log(failed ? failed + ' failed' : 'All good'); process.exit(failed ? 1 : 0);
})().catch(e => {
  console.log((process.env.GITHUB_ACTIONS ? '::error::' : '') + 'stopped: ' + e.message.slice(0, 600).replace(/\n/g, ' | '));
  try { console.log(fs.readFileSync(at('profile', 'mailroom.log'), 'utf8').slice(-2000)); } catch { }
  process.exit(1);
});
