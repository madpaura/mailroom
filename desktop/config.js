// The desktop app's own settings, in a small file. Mail settings live with the mail.
const fs = require('fs'), path = require('path');

class Config {
  constructor(file, defaults) {
    this.file = file; this.v = { ...defaults };
    try { Object.assign(this.v, JSON.parse(fs.readFileSync(file, 'utf8'))); } catch { }
  }
  set(change) {
    Object.assign(this.v, change);
    fs.mkdirSync(path.dirname(this.file), { recursive: true });
    fs.writeFileSync(this.file + '.new', JSON.stringify(this.v, null, 2));
    fs.renameSync(this.file + '.new', this.file); // never half a file
  }
}
module.exports = { Config };
