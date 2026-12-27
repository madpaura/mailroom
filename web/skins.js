// Themes with the names Outlook on the web uses. The pictures are drawn for Mailroom, not Microsoft's.
import { h, dialog, icon, fill } from './util.js';
import { S, saveSettings, measure } from './app.js';

// Each theme: name, main colour, and where that colour or the picture goes:
//   plain    light bar, the colour only on buttons and marks
//   picture  a picture behind everything, with 'light' or 'dark' for the text on it
//   bar      a coloured top bar, or one with a drawing when art is set
const plain = (name, color) => ({ name, color, kind: 'plain' });
const picture = (name, color, ink) => ({ name, color, kind: 'picture', ink });
const bar = (name, color) => ({ name, color, kind: 'bar' });
const drawn = (name, color) => ({ name, color, kind: 'bar', art: true });
export const GROUPS = {
  Colours: { outlook: plain('Outlook', '#0f6cbd'), neutral: plain('Neutral', '#616161'), orange: plain('Orange', '#c43501'), red: plain('Red', '#c4314b'), green: plain('Green', '#107c41'), purple: plain('Purple', '#7160e8'), pink: plain('Pink', '#bf0077') },
  Pictures: {
    alpineglow: picture('Alpine Glow', '#6a4c9c', 'light'), arcticsolitude: picture('Arctic Solitude', '#1f6f93', 'dark'), natureundefined: picture('Nature Undefined', '#17855e', 'light'), readyconfetti: picture('Ready Confetti', '#c2407c', 'dark'), magneticmood: picture('Magnetic Mood', '#6d4fd8', 'light'),
    futureplus: picture('Future Plus', '#5b50d6', 'light'), ribbonrelease: picture('Ribbon Release', '#0f6cbd', 'dark'), rubyhills: picture('Ruby Hills', '#ab2a48', 'light'), marigoldhills: picture('Marigold Hills', '#a85a08', 'dark'), summersummit: picture('Summer Summit', '#2b7a3a', 'dark'),
  },
  Classic: {
    base: bar('Default', '#0078d4'), modern: drawn('20th Century Modern', '#2f6c74'), cubes: drawn('3D Cubes', '#27679a'), angular: drawn("Angular 80's", '#5b2a86'), balloons: drawn('Balloons', '#2a6fb0'), beach: drawn('Beach Sunset', '#a84b3c'), black: bar('Black', '#1f1f1f'), blueberry: bar('Blueberry', '#4052ab'), blueprint: drawn('Blueprint', '#2c5aa8'), bricks: drawn('Bricks', '#a93226'), cats: drawn('Cats', '#4a7c7e'), chevron: drawn('Chevron', '#0e6d76'), circuit: drawn('Circuit', '#2f6f85'), comic: drawn('Comic Book', '#1769aa'), contrast: bar('Contrast', '#000000'), cordovan: bar('Cordovan', '#7a1f2b'), crayon: drawn('Crayon', '#6b4a2f'), cubism: drawn('Cubism', '#6d4a33'),
    mediumdarkblue: bar('Dark Blue', '#1e4e8c'), darkcordovan: bar('Dark Cordovan', '#4a1018'), darkorange: bar('Dark Orange', '#a33b00'), far: drawn('Far, Far Away', '#3a4390'), paint: drawn('Finger Paints', '#345995'), diamonds: drawn('Floating Diamonds', '#1d5c96'), grape: bar('Grape', '#6b3fa0'), jelly: drawn('Jelly Fish', '#12457a'), lightblue: bar('Light Blue', '#2b88c9'), lightgreen: bar('Light Green', '#498205'), lite: plain('Lite', '#0078d4'), minimal: plain('Minimal', '#444444'), mountain: drawn('Mountain Peak', '#3d6a94'), wrld: drawn('One World', '#1b5a8a'), classicorange: bar('Orange', '#d24a0a'), classicpink: bar('Pink', '#c2398f'), pixel: drawn('Pixel Pop', '#4b3a8c'),
    polka: drawn('Polka Dot', '#b0305f'), pomegranate: bar('Pomegranate', '#a4262c'), primary: drawn('Primary', '#1d5fae'), rainbow: drawn('Rainbow', '#6a3d9a'), raspberry: bar('Raspberry', '#c30052'), ribbon: drawn('Ribbon', '#9b2d5e'), robot: drawn('Robot', '#44637a'), simple: drawn('Simple Facets', '#3a6ea5'), spectrum: drawn('Spectrum Facets', '#3b3b6d'), strawberry: drawn('Strawberry', '#a61e36'), super: drawn('Super Sparkle Happy', '#b8329a'), teagarden: drawn('Tea Garden', '#3f6b45'), teal: bar('Teal', '#008272'), unicorn: drawn('Unicorn', '#7a55a8'), watermelon: drawn('Watermelon', '#1f7a4d'), whale: drawn('Whale of a Time', '#0a7f9e'), whimsical: drawn('Whimsical', '#2b7daf'), wntrlnd: drawn('Winterland', '#3a7596'),
  },
};
export const SKINS = Object.assign({}, ...Object.values(GROUPS));

// ---- colours ----
const rgb = c => [1, 3, 5].map(i => parseInt(c.slice(i, i + 2), 16));
const mix = (a, b, t) => '#' + rgb(a).map((v, i) => Math.round(v + (rgb(b)[i] - v) * t).toString(16).padStart(2, '0')).join('');
const lum = c => rgb(c).map(v => (v /= 255) <= .03928 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((s, v, i) => s + v * [.2126, .7152, .0722][i], 0);
export const contrast = (a, b) => { const [x, y] = [lum(a), lum(b)].sort((p, q) => q - p); return (x + .05) / (y + .05); };
// until moves a colour towards black or white in small steps until text in it can be read on every one of the grounds.
const until = (c, to, ...grounds) => { for (let i = 0; i < 40 && grounds.some(g => contrast(c, g) < 4.6); i++) c = mix(c, to, .06); return c; };

// shades works out every colour of the interface from a theme's main colour.
export function shades({ color, kind, ink }, dark) {
  const v = {};
  if (dark) {
    const panel = '#292929', acc = until(color, '#ffffff', panel, '#353535'), soft = mix(panel, acc, .24);
    Object.assign(v, { bg: mix('#161616', color, .08), panel, line: '#414141', text: '#ffffff', dim: '#c2c2c2', faint: '#adadad', acc, acct: '#141414', soft, softt: until(mix(acc, '#ffffff', .5), '#ffffff', soft), hover: '#353535', read: '#222222', field: '#1c1c1c' });
  } else {
    const acc = until(color, '#000000', '#ffffff', '#f5f5f5'), soft = mix('#ffffff', acc, .17);
    Object.assign(v, { bg: mix('#f3f3f3', acc, .07), panel: '#ffffff', line: '#e0e0e0', text: '#242424', dim: '#565656', faint: '#616161', acc, acct: '#ffffff', soft, softt: until(acc, '#000000', soft), hover: '#f5f5f5', read: '#fafafa', field: '#f0f0f0' });
  }
  v.top = kind === 'bar' ? mix(until(color, '#000000', '#ffffff'), '#000000', dark ? .3 : 0) : v.bg;
  v.ink = kind === 'bar' || (kind === 'picture' && (dark || ink === 'light')) ? '#ffffff' : kind === 'picture' ? '#1b1b1b' : v.text;
  return v;
}
// wear puts a theme on the page, or takes it off when there is none. With an own background, that takes the picture's place.
export function wear(id, dark, ownBackground) {
  const root = document.documentElement, st = root.style, t = SKINS[id];
  const v = t && shades(ownBackground ? { ...t, kind: 'plain' } : t, dark);
  for (const k of ['bg', 'panel', 'line', 'text', 'dim', 'faint', 'acc', 'acct', 'soft', 'softt', 'hover', 'read', 'field', 'top', 'ink']) v && !(ownBackground && /^(line|dim|faint)$/.test(k)) ? st.setProperty('--' + k, v[k]) : st.removeProperty('--' + k);
  root.dataset.look = t ? 'outlook' : 'mailroom';
  root.dataset.top = !t ? '' : ownBackground ? 'plain' : t.kind + (t.art ? ' art' : '') + (t.ink ? ' ' + (dark ? 'light' : t.ink) : '');
  if (t && !ownBackground && (t.art || t.kind === 'picture')) st.setProperty('--art', `url("${new URL(`themes/${id}.${t.art ? 'svg' : 'webp'}`, document.baseURI)}")`); else st.removeProperty('--art');
  document.querySelector('meta[name=theme-color]')?.setAttribute('content', v ? v.top : dark ? '#14171c' : '#0b57d0');
}

// choose switches theme. Mailroom's own look comes back as it was before the first Outlook theme.
async function choose(id) {
  const s = S.set;
  if (id) await saveSettings({ skin: id, bg: '', ...(s.skin ? {} : { font: 'Segoe UI', was: { font: s.font, bg: s.bg } }) });
  else if (s.skin) await saveSettings({ skin: '', ...s.was });
  measure();
}
// themes draws the picker; done runs after each change.
export function themes(done) {
  const box = h('div.themes');
  const go = async p => { const id = document.activeElement?.dataset.id; await p; draw(); box.querySelector(`[data-id="${id}"]`)?.focus(); done?.(); };
  const tile = (id, t) => h('button' + ((S.set.skin || '') === id ? '.on' : ''), { type: 'button', 'data-id': id, 'aria-pressed': String((S.set.skin || '') === id), title: t.name, onclick: () => go(choose(id)) },
    h('span.' + t.kind, { style: { '--c': t.color, ...(t.art ? { 'background-image': `url("themes/${id}.svg")` } : t.kind === 'picture' ? { 'background-image': `url("themes/${id}-s.webp")` } : {}) } }, (S.set.skin || '') === id && icon('check', 16)), t.name);
  const draw = () => fill(box,
    h('div.modes', { role: 'group', 'aria-label': 'Light or dark' }, [['light', 'Light', 'sun'], ['dark', 'Dark', 'moon'], ['auto', 'System', 'phone']].map(([k, n, i]) => h('button' + (S.set.theme === k ? '.on' : ''), { type: 'button', 'data-id': 'mode-' + k, 'aria-pressed': String(S.set.theme === k), onclick: () => go(saveSettings({ theme: k })) }, icon(i, 18), n))),
    Object.entries(GROUPS).map(([g, l]) => [h('h4', {}, g), h('div.skins', {}, Object.entries(l).map(([id, t]) => tile(id, t)))]),
    h('h4', {}, 'Mailroom'), h('div.skins', {}, tile('', { name: 'Original look', color: '#0b57d0', kind: 'plain' })));
  draw();
  return box;
}
export const openThemes = () => dialog('Themes', themes(), [], 'drawer');
