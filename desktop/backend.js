// Runs the mail program behind the window and talks to it.
const { spawn } = require('child_process');
const crypto = require('crypto'), fs = require('fs'), http = require('http'), net = require('net');

// The page's own storage belongs to its address, so keep the same port as long as it is free.
const freePort = want => new Promise((ok, no) => {
  const s = net.createServer();
  s.once('error', e => want ? freePort(0).then(ok, no) : no(e));
  s.listen(want || 0, '127.0.0.1', () => { const { port } = s.address(); s.close(() => ok(port)); });
});

class Backend {
  constructor(program, logFile, died) {
    this.program = program; this.logFile = logFile; this.died = died;
    this.token = crypto.randomBytes(32).toString('hex'); // proves to the mail program that a request is ours
    this.proc = null; this.port = 0;
  }

  // start resolves with the port, or rejects with what the mail program said.
  async start(data, port) {
    this.port = await freePort(port);
    try { if (fs.statSync(this.logFile).size > 5e6) fs.renameSync(this.logFile, this.logFile + '.old'); } catch { }
    const log = fs.createWriteStream(this.logFile, { flags: 'a', mode: 0o600 });
    log.on('error', () => { });
    const p = spawn(this.program, ['-desktop', '-data', data, '-listen', '127.0.0.1:' + this.port], { stdio: ['pipe', 'pipe', 'pipe'], windowsHide: true });
    this.proc = p;
    let said = '', ready = false;
    p.stdin.on('error', () => { });
    p.stdin.write(this.token + '\n');
    p.stderr.on('data', b => { log.write(b); said = (said + b).slice(-2000); });
    p.gone = new Promise(ok => { p.once('error', e => { said += e.message; ok(); }); p.once('close', ok); });
    p.gone.then(() => log.end());
    await new Promise((ok, no) => {
      let out = '';
      p.stdout.on('data', b => { if (!ready && /^READY /m.test(out += b)) { ready = true; ok(); } });
      p.gone.then(() => {
        const mine = this.proc === p; if (mine) this.proc = null;
        if (!ready) no(new Error(lastLine(said) || 'The mail program did not start.'));
        else if (mine && !p.stopping) this.died(lastLine(said));
      });
    });
    return this.port;
  }

  // stop lets the mail program finish what it is writing. It does so when its input closes.
  async stop() {
    const p = this.proc; if (!p) return;
    p.stopping = true; p.stdin.end();
    const t = setTimeout(() => p.kill('SIGKILL'), 10000);
    await p.gone; clearTimeout(t);
  }

  restore(data, backup) {
    return new Promise((ok, no) => {
      const p = spawn(this.program, ['-data', data, '-backup', backup, 'restore'], { stdio: ['ignore', 'ignore', 'pipe'], windowsHide: true });
      let said = '';
      p.stderr.on('data', b => { said = (said + b).slice(-4000); });
      p.once('error', no);
      p.once('close', code => code ? no(new Error(lastLine(said) || 'The backup could not be restored.')) : ok(said.split('\n').filter(l => /Restored|attachment files/.test(l)).map(bare).join('\n')));
    });
  }

  // listen calls heard(kind, data) for everything the mail program announces, until it stops.
  listen(heard) {
    const p = this.proc; if (!p) return;
    let rest = '';
    const again = () => { if (this.proc === p && !p.stopping && !done) { done = true; setTimeout(() => this.proc === p && this.listen(heard), 1000); } };
    let done = false;
    http.get({ host: '127.0.0.1', port: this.port, path: '/api/events', headers: { 'X-Mailroom-Desktop': this.token } }, r => {
      r.setEncoding('utf8');
      r.on('data', t => {
        const parts = (rest + t).split('\n\n'); rest = parts.pop();
        for (const x of parts) if (x.startsWith('data: ')) { let m; try { m = JSON.parse(x.slice(6)); } catch { continue; } heard(m.kind, m.data); }
      });
      r.on('close', again);
    }).on('error', again);
  }
}

const bare = l => l.replace(/^\d{4}\/\d\d\/\d\d \d\d:\d\d:\d\d /, '');
const lastLine = t => bare(t.trim().split('\n').pop() || '');

module.exports = { Backend };
