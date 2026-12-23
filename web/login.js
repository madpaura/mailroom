const f = document.getElementById('f'), p = document.getElementById('p'), e = document.getElementById('e');
f.addEventListener('submit', async ev => {
  ev.preventDefault();
  e.textContent = '';
  const r = await fetch('api/login', { method: 'POST', headers: { 'X-Mailroom': '1' }, body: JSON.stringify({ password: p.value }) }).catch(() => null);
  if (r?.ok) return location.replace((await r.json()).base + '/');
  e.textContent = r ? (await r.json().catch(() => ({}))).error || 'Sign-in failed.' : 'Mailroom is not responding.';
  p.select();
});
