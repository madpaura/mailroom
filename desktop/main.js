// Mailroom as a desktop app: a window, a tray icon and notifications around the mail program.
const { app, BrowserWindow, Menu, Notification, Tray, dialog, ipcMain, screen, session, shell } = require('electron');
const fs = require('fs'), os = require('os'), path = require('path');
const { Backend } = require('./backend');
const { Config } = require('./config');
const mailto = require('./mailto');

const win32 = process.platform === 'win32', mac = process.platform === 'darwin', linux = !win32 && !mac;
const testing = process.env.MAILROOM_PROFILE; // a separate profile, so a test never touches real mail
if (testing) app.setPath('userData', path.resolve(testing));

if (!app.requestSingleInstanceLock()) app.quit(); // the running copy gets 'second-instance' and shows itself
else main();

function main() {
  app.setAppUserModelId('io.github.madpaura.mailroom'); // Windows shows no notifications without it

  // On Linux this is the folder that Mailroom without Docker uses too, so its mail is simply there.
  const usual = testing ? path.join(app.getPath('userData'), 'mail')
    : win32 ? path.join(process.env.LOCALAPPDATA || path.join(os.homedir(), 'AppData', 'Local'), 'Mailroom')
    : mac ? path.join(app.getPath('appData'), 'Mailroom', 'mail')
    : path.join(os.homedir(), '.local', 'share', 'mailroom');
  const config = new Config(path.join(app.getPath('userData'), 'desktop.json'), { port: 0, data: usual, tray: true, notify: true, hinted: false, bounds: null, max: false });
  const icon = path.join(__dirname, 'icons', 'icon.png');
  const program = app.isPackaged ? path.join(process.resourcesPath, 'bin', win32 ? 'mailroom.exe' : 'mailroom')
    : path.join(__dirname, 'bin', win32 ? 'windows' : 'linux', win32 ? 'mailroom.exe' : 'mailroom');
  const mail = new Backend(program, path.join(app.getPath('userData'), 'mailroom.log'), died);

  let win = null, tray = null, quitting = false, stopped = false, busy = false, pageReady = false, held = 0, unread = 0, crashes = [];
  let wanted = fromArgs(process.argv); // what to open once the page is there
  const origin = () => 'http://127.0.0.1:' + mail.port;
  const ours = url => { try { return new URL(url).origin === origin(); } catch { return false; } };

  app.on('second-instance', (_, argv) => { show(); open(fromArgs(argv)); });
  app.on('open-url', (e, url) => { e.preventDefault(); show(); open({ mailto: url }); });
  app.on('activate', () => show());
  app.on('window-all-closed', () => { if (!config.v.tray || quitting) app.quit(); });
  app.on('before-quit', () => { quitting = true; });
  app.on('will-quit', e => {
    if (stopped) return;
    e.preventDefault();
    mail.stop().finally(() => { stopped = true; app.quit(); });
  });
  for (const s of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.on(s, () => app.quit());

  app.whenReady().then(async () => {
    const ses = session.defaultSession;
    ses.webRequest.onBeforeSendHeaders({ urls: ['http://127.0.0.1/*'] }, (d, done) => {
      if (ours(d.url)) d.requestHeaders['X-Mailroom-Desktop'] = mail.token;
      done({ requestHeaders: d.requestHeaders });
    });
    const allowed = ['clipboard-sanitized-write', 'fullscreen'];
    ses.setPermissionRequestHandler((_, what, done) => done(allowed.includes(what)));
    ses.setPermissionCheckHandler((_, what) => allowed.includes(what));
    menu(); makeTray(); makeWindow();
    const slow = setTimeout(() => { win.loadFile('wait.html'); reveal(); }, 700);
    const up = await startMail();
    clearTimeout(slow);
    if (up) loadPage();
  });

  // ---- the mail program ----
  async function startMail() {
    for (;;) {
      try {
        const port = await mail.start(config.v.data, config.v.port);
        if (port !== config.v.port) config.set({ port });
        mail.listen(heard);
        return true;
      } catch (e) {
        if (quitting) return false;
        const { response } = await dialog.showMessageBox({ type: 'error', title: 'Mailroom', message: 'Mailroom could not open your mail.', detail: `${e.message}\n\nMail folder: ${config.v.data}`, buttons: ['Try again', 'Choose another mail folder…', 'Quit'], cancelId: 2 });
        if (response === 2) { app.quit(); return false; }
        if (response === 1) { const d = await askMailFolder(); if (d) config.set({ data: d }); }
      }
    }
  }
  async function died(why) {
    if (quitting || busy) return;
    crashes = [...crashes.filter(t => Date.now() - t < 60000), Date.now()];
    if (crashes.length > 3) {
      const { response } = await dialog.showMessageBox({ type: 'error', title: 'Mailroom', message: 'The mail program keeps stopping.', detail: `${why}\n\nThe details are in ${mail.logFile}`, buttons: ['Start it again', 'Quit'], cancelId: 1 });
      if (response === 1) return app.quit();
      crashes = [];
    }
    const before = mail.port;
    if (await startMail() && mail.port !== before) loadPage(); // on the same port the page reconnects by itself
  }
  // pause does something to the mail folder while the mail program is stopped.
  async function pause(f) {
    if (busy) return;
    busy = true;
    try {
      await leavePage(); await mail.stop(); await f();
    } finally {
      busy = false;
      if (!quitting && (mail.proc || await startMail())) loadPage();
    }
  }
  // leavePage gives drafts two chances to be saved before it goes ahead.
  let forced = false;
  async function leavePage() {
    for (let i = 0; i < 3 && !win.webContents.getURL().startsWith('file:'); i++) {
      forced = i === 2;
      await Promise.race([win.loadFile('wait.html').catch(() => { }), new Promise(ok => setTimeout(ok, 1500))]);
    }
    forced = false;
  }

  // ---- window ----
  function makeWindow() {
    const b = config.v.bounds;
    // Forget a place on a screen that is no longer connected.
    const seen = b && screen.getAllDisplays().some(({ workArea: a }) => b.x < a.x + a.width - 80 && b.x + b.width > a.x + 80 && b.y >= a.y - 10 && b.y < a.y + a.height - 80);
    win = new BrowserWindow({ width: 1360, height: 860, ...(seen ? b : {}), minWidth: 380, minHeight: 480, show: false, title: 'Mailroom', icon, autoHideMenuBar: true,
      webPreferences: { preload: path.join(__dirname, 'preload.js'), sandbox: true, contextIsolation: true, nodeIntegration: false, plugins: true } });
    win.once('ready-to-show', reveal);
    const keep = () => { if (placed && !win.isMinimized()) config.set({ max: win.isMaximized(), bounds: win.getNormalBounds() }); };
    win.on('close', e => {
      keep();
      if (quitting || !config.v.tray) return;
      e.preventDefault(); win.hide();
      if (!config.v.hinted) { config.set({ hinted: true }); notify({ title: 'Mailroom is still running', body: 'It keeps fetching mail. Open it from the tray or by starting it again. To stop it, press Ctrl+Q in its window.' }); }
    });
    win.on('closed', () => { win = null; pageReady = false; placed = false; });
    const c = win.webContents;
    // Drafts that are not saved yet hold the window open for a moment while they are.
    c.on('will-prevent-unload', e => {
      if (busy) return forced ? e.preventDefault() : undefined;
      if (++held < 3) return void setTimeout(() => quitting || !config.v.tray ? app.quit() : 0, 1200);
      const leave = dialog.showMessageBoxSync(win, { type: 'question', message: 'Mailroom is still saving something.', detail: 'If you leave now, your last changes to a message may be lost.', buttons: ['Stay', 'Leave anyway'], defaultId: 0, cancelId: 0 });
      held = 0;
      if (leave) e.preventDefault(); else quitting = false; // preventDefault means: do not let the page hold us
    });
    c.on('did-navigate', () => { pageReady = false; }); // the new page says when it is ready
    c.on('render-process-gone', (_, d) => { if (!quitting && d.reason !== 'clean-exit') loadPage(); });
    guard(c);
    c.on('context-menu', (_, p) => contextMenu(p));
  }
  const startHidden = () => process.argv.includes('--hidden');
  let revealed = false;
  function reveal() { if (!revealed && win) { revealed = true; if (!startHidden()) appear(); } }
  let placed = false;
  function appear() { if (!placed && config.v.max) win.maximize(); placed = true; win.show(); } // maximizing would show a window that should start hidden
  function show() {
    if (!app.isReady()) return;
    if (!win) { makeWindow(); revealed = true; loadPage(); }
    revealed = true;
    if (win.isMinimized()) win.restore();
    appear(); win.focus();
  }
  function loadPage() { if (win && mail.proc) win.loadURL(origin() + '/' + (location(win.webContents.getURL()))).catch(() => { }); }
  const location = url => ours(url) ? new URL(url).hash : '';
  // open shows a place in Mailroom ({go}), or starts a message ({mailto} or {compose}).
  function open(what) {
    if (!what) return;
    if (pageReady) win.webContents.send('open', what); else wanted = what;
  }
  function fromArgs(argv) {
    const m = argv.find(a => /^mailto:/i.test(a));
    return m ? { mailto: m } : argv.includes('--compose') ? { compose: true } : null;
  }
  // guard keeps the window on Mailroom. Links go to the browser, attachments to a window of their own.
  function guard(c) {
    const outside = url => { if (/^(https?|mailto):/i.test(url)) /^mailto:/i.test(url) ? open({ mailto: url }) : shell.openExternal(url); };
    c.on('will-navigate', e => { if (!ours(e.url)) { e.preventDefault(); outside(e.url); } });
    c.on('will-frame-navigate', e => { if (!e.isMainFrame && !ours(e.url) && !/^(about|blob|data|chrome-extension):/.test(e.url)) { e.preventDefault(); outside(e.url); } });
    c.on('will-attach-webview', e => e.preventDefault());
    c.setWindowOpenHandler(({ url }) => {
      if (!ours(url)) { outside(url); return { action: 'deny' }; }
      return { action: 'allow', overrideBrowserWindowOptions: { width: 1000, height: 800, icon, autoHideMenuBar: true, webPreferences: { preload: undefined, sandbox: true, contextIsolation: true, nodeIntegration: false, plugins: true } } };
    });
    c.on('did-create-window', w => guard(w.webContents));
  }

  function contextMenu(p) {
    const c = win.webContents, items = [];
    for (const s of p.dictionarySuggestions.slice(0, 5)) items.push({ label: s, click: () => c.replaceMisspelling(s) });
    if (p.misspelledWord) items.push({ label: 'Add to dictionary', click: () => session.defaultSession.addWordToSpellCheckerDictionary(p.misspelledWord) }, { type: 'separator' });
    if (p.linkURL) items.push({ label: 'Copy link', click: () => require('electron').clipboard.writeText(p.linkURL) }, { type: 'separator' });
    if (p.mediaType === 'image') items.push({ label: 'Copy picture', click: () => c.copyImageAt(p.x, p.y) }, { label: 'Save picture…', click: () => c.downloadURL(p.srcURL) }, { type: 'separator' });
    if (p.isEditable) items.push({ role: 'cut' }, { role: 'copy' }, { role: 'paste' }, { role: 'pasteAndMatchStyle' }, { role: 'selectAll' });
    else if (p.selectionText.trim()) items.push({ role: 'copy' });
    while (items.at(-1)?.type === 'separator') items.pop();
    if (items.length) Menu.buildFromTemplate(items).popup({ window: win });
  }

  function menu() {
    Menu.setApplicationMenu(Menu.buildFromTemplate([
      ...(mac ? [{ role: 'appMenu' }] : []),
      { label: '&File', submenu: [{ label: 'New message', accelerator: 'CmdOrCtrl+N', click: () => { show(); open({ compose: true }); } }, { label: 'Settings', accelerator: 'CmdOrCtrl+,', click: () => { show(); open({ go: '#/settings/general' }); } }, { type: 'separator' }, { role: 'close' }, { label: 'Quit', accelerator: 'CmdOrCtrl+Q', click: () => app.quit() }] },
      { role: 'editMenu' },
      { label: '&View', submenu: [{ role: 'reload' }, { type: 'separator' }, { role: 'resetZoom' }, { role: 'zoomIn' }, { role: 'zoomOut' }, { type: 'separator' }, { role: 'togglefullscreen' }, { role: 'toggleDevTools' }] },
    ]));
  }

  // ---- tray and notifications ----
  function makeTray() {
    if (!config.v.tray) { tray?.destroy(); tray = null; return; }
    if (tray) return;
    try { tray = new Tray(path.join(__dirname, 'icons', 'tray.png')); } catch { return; }
    tray.on('click', () => show());
    tray.setContextMenu(Menu.buildFromTemplate([{ label: 'Open Mailroom', click: () => show() }, { label: 'New message', click: () => { show(); open({ compose: true }); } }, { type: 'separator' }, { label: 'Quit', click: () => app.quit() }]));
    count(unread);
  }
  function count(n) {
    unread = n;
    tray?.setToolTip(n ? `Mailroom: ${n} unread` : 'Mailroom');
    if (!win32) app.setBadgeCount(n);
  }
  const shown = new Map(); // tag -> notification; also keeps them from being thrown away before a click
  function notify(n) {
    if (!Notification.isSupported()) return;
    const x = new Notification({ title: n.title, body: n.body, icon: linux ? icon : undefined }), tag = n.tag || n.title;
    shown.get(tag)?.close(); shown.set(tag, x);
    const drop = () => { if (shown.get(tag) === x) shown.delete(tag); };
    x.on('click', () => { drop(); show(); if (n.url) open({ go: n.url }); });
    x.on('close', drop);
    x.show();
    if (shown.size > 50) shown.delete(shown.keys().next().value);
  }
  function heard(kind, data) {
    if (kind !== 'note') return;
    if (config.v.notify && !(win?.isVisible() && win.isFocused())) notify(data); // whoever looks at Mailroom sees it there
  }

  // ---- start with the computer ----
  const autostart = path.join(process.env.XDG_CONFIG_HOME || path.join(os.homedir(), '.config'), 'autostart', 'mailroom.desktop');
  const loginArgs = { args: ['--hidden'] };
  const startsAtLogin = () => linux ? fs.existsSync(autostart) : app.getLoginItemSettings(loginArgs).openAtLogin;
  function startAtLogin(on) {
    if (!linux) return app.setLoginItemSettings({ openAtLogin: on, ...loginArgs });
    if (!on) return fs.rmSync(autostart, { force: true });
    const exe = (process.env.APPIMAGE || process.execPath).replace(/[\\"`$]/g, '\\$&').replace(/\\/g, '\\\\').replace(/%/g, '%%');
    fs.mkdirSync(path.dirname(autostart), { recursive: true });
    fs.writeFileSync(autostart, `[Desktop Entry]\nType=Application\nName=Mailroom\nExec="${exe}" --hidden\nTerminal=false\n`);
  }

  // ---- what the page may ask for ----
  const answer = (name, f) => ipcMain.handle(name, (e, ...a) => { if (e.senderFrame !== win?.webContents.mainFrame || !ours(e.senderFrame.url)) throw new Error('not allowed'); return f(...a); });
  const state = async () => ({ system: process.platform, notify: config.v.notify, tray: config.v.tray, login: startsAtLogin(), mailto: win32 ? await mailto.chosen() : app.isDefaultProtocolClient('mailto'), data: config.v.data, packaged: app.isPackaged, version: app.getVersion() });
  answer('state', state);
  answer('set', async c => {
    if (typeof c.notify === 'boolean') config.set({ notify: c.notify });
    if (typeof c.tray === 'boolean') { config.set({ tray: c.tray }); makeTray(); }
    if (typeof c.login === 'boolean') startAtLogin(c.login);
    if (typeof c.mailto === 'boolean' && win32) { await mailto.register(process.execPath); shell.openExternal('ms-settings:defaultapps?registeredAppUser=Mailroom'); }
    else if (typeof c.mailto === 'boolean') c.mailto ? app.setAsDefaultProtocolClient('mailto') : app.removeAsDefaultProtocolClient('mailto');
    if (c.notify === true) notify({ title: 'Alerts work', body: 'This is what Mailroom looks like when it calls.', tag: 'test' });
    return state();
  });
  answer('pickFiles', async () => (await dialog.showOpenDialog(win, { title: 'Choose Outlook files', filters: [{ name: 'Outlook data files', extensions: ['pst', 'ost', 'PST', 'OST'] }], properties: ['openFile', 'multiSelections'] })).filePaths);
  const pickFolder = async title => (await dialog.showOpenDialog(win, { title, properties: ['openDirectory', 'createDirectory'] })).filePaths[0] || '';
  answer('pickFolder', () => pickFolder('Choose a folder'));
  // A folder with other things in it gets a subfolder, so mail never mixes with them.
  async function askMailFolder() {
    const d = await pickFolder('Choose the mail folder');
    if (!d || fs.existsSync(path.join(d, 'mail.db'))) return d;
    let empty = true; try { empty = fs.readdirSync(d).every(n => n.startsWith('.')); } catch { }
    return empty ? d : path.join(d, 'Mailroom');
  }
  answer('mailFolder', async () => {
    const d = await askMailFolder();
    if (!d || d === config.v.data) return;
    const has = fs.existsSync(path.join(d, 'mail.db'));
    const { response } = await dialog.showMessageBox(win, { type: 'question', message: has ? 'Open the mail in this folder?' : 'Start with an empty mailbox in this folder?', detail: `${d}\n\nThe mail you have now stays where it is, in ${config.v.data}. You can switch back at any time.`, buttons: ['Cancel', has ? 'Open' : 'Start empty'], defaultId: 0, cancelId: 0 });
    if (response) setImmediate(() => pause(() => config.set({ data: d })));
  });
  answer('restore', async () => {
    const d = await pickFolder('Choose the backup folder');
    if (!d) return;
    const { response } = await dialog.showMessageBox(win, { type: 'warning', message: 'Replace the mail in Mailroom with the newest backup?', detail: `Backup: ${d}\n\nThe mail database you have now is renamed and kept in ${config.v.data}.`, buttons: ['Cancel', 'Restore'], defaultId: 0, cancelId: 0 });
    if (response) setImmediate(() => pause(async () => {
      try { await dialog.showMessageBox(win, { message: 'The backup is back.', detail: await mail.restore(config.v.data, d) }); }
      catch (e) { await dialog.showMessageBox(win, { type: 'error', message: 'The backup was not restored.', detail: e.message }); }
    }));
  });
  ipcMain.on('ready', e => { if (e.senderFrame !== win?.webContents.mainFrame || !ours(e.senderFrame.url)) return; pageReady = true; const w = wanted; wanted = null; open(w); });
  ipcMain.on('badge', (e, n) => { if (e.senderFrame === win?.webContents.mainFrame && Number.isInteger(n) && n >= 0) count(n); });
}
