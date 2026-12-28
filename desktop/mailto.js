// Windows lets only the user choose the default mail program. We can put
// Mailroom on the list of choices and open the page where the choice is made.
const { execFile } = require('child_process');
const reg = (...a) => new Promise((ok, no) => execFile('reg.exe', a, { windowsHide: true }, (e, out) => e ? no(e) : ok(out)));
const add = (key, name, value) => reg('add', 'HKCU\\' + key, ...(name ? ['/v', name] : ['/ve']), '/t', 'REG_SZ', '/d', value, '/f');

async function register(exe) {
  const id = 'Software\\Classes\\Mailroom.mailto', cap = 'Software\\Mailroom\\Capabilities';
  await add(id, '', 'E-mail address');
  await add(id, 'URL Protocol', '');
  await add(id + '\\DefaultIcon', '', `"${exe}",0`);
  await add(id + '\\shell\\open\\command', '', `"${exe}" "%1"`);
  await add(cap, 'ApplicationName', 'Mailroom');
  await add(cap, 'ApplicationDescription', 'A fast personal mail client');
  await add(cap + '\\URLAssociations', 'mailto', 'Mailroom.mailto');
  await add('Software\\RegisteredApplications', 'Mailroom', cap);
}
const chosen = () => reg('query', 'HKCU\\Software\\Microsoft\\Windows\\Shell\\Associations\\UrlAssociations\\mailto\\UserChoice', '/v', 'ProgId').then(o => /Mailroom\.mailto/.test(o), () => false);

module.exports = { register, chosen };
