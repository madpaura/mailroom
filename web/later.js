// Picking a moment: for snoozing, sending later and reminders.
import { h, menu, dialog, toast } from './util.js';

const loc = navigator.language;
const day = (d, hour, base = new Date()) => { const x = new Date(base); x.setDate(x.getDate() + d); x.setHours(hour, 0, 0, 0); return x; };
export const soon = d => { // Today 18:00, Tomorrow 08:00, Fri 08:00, 3 Mar 08:00
  const n = new Date(), t = d.toLocaleTimeString(loc, { hour: '2-digit', minute: '2-digit' }), days = Math.round((day(0, 0, d) - day(0, 0, n)) / 864e5);
  return (days === 0 ? 'Today' : days === 1 ? 'Tomorrow' : days > 1 && days < 7 ? d.toLocaleDateString(loc, { weekday: 'short' }) : d.toLocaleDateString(loc, { day: 'numeric', month: 'short', ...(d.getFullYear() !== n.getFullYear() && { year: 'numeric' }) })) + ' ' + t;
};
export const soonIn = d => soon(d).replace(/^T/, 't'); // within a sentence
const monday = () => { const d = new Date().getDay(); return (8 - d) % 7 || 7; };
function presets(send) {
  const n = new Date(), wd = n.getDay(), l = [];
  if (send) { if (n.getHours() < 8) l.push(['This morning', day(0, 8)]); l.push(['Tomorrow morning', day(1, 8)], ['Tomorrow afternoon', day(1, 13)]); if (monday() > 1) l.push(['Monday morning', day(monday(), 8)]); return l; }
  if (n.getHours() < 21) l.push(['In 3 hours', new Date(Math.ceil((+n + 3 * 36e5) / 3e5) * 3e5)]);
  if (n.getHours() < 17) l.push(['This evening', day(0, 18)]);
  l.push(['Tomorrow', day(1, 8)]);
  if (wd > 0 && wd < 5) l.push(['This weekend', day(6 - wd, 9)]);
  l.push(['Next week', day(monday(), 8)]);
  return l;
}
const local = d => new Date(d - d.getTimezoneOffset() * 6e4).toISOString().slice(0, 16);
export function askTime(title, start, ok, run) {
  const i = h('input', { type: 'datetime-local', value: local(start), min: local(new Date()), 'aria-label': title });
  dialog(title, i, [{ text: 'Cancel' }, { text: ok, primary: true, run: () => {
    const t = new Date(i.value); if (!(t > Date.now())) { toast('Choose a time in the future.'); return false; }
    run(Math.floor(t / 1000), t);
  } }], 'small');
}
// pickTime offers the usual moments next to an element. more adds lines below.
export function pickTime(at, title, run, { send, ok = 'Snooze', more = [], first = [] } = {}) {
  menu(at, [...first, { head: 1, text: title }, ...presets(send).map(([n, d]) => ({ text: n, icon: 'clock', key: soon(d).replace(/^(Today|Tomorrow) /, ''), run: () => run(Math.floor(d / 1000), d) })),
    { text: 'Pick date and time…', icon: 'calendar', run: () => askTime(title, day(1, 8), ok, run) }, ...more]);
}
export const WAITS = [[86400, '1 day'], [2 * 86400, '2 days'], [3 * 86400, '3 days'], [7 * 86400, '1 week'], [14 * 86400, '2 weeks']];
