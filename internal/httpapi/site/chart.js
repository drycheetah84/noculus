// A line per day with a crosshair, and the same numbers as a table.
import {h, day, plural} from './core.js';

const NS = 'http://www.w3.org/2000/svg', el = (t, at, text) => { const e = document.createElementNS(NS, t); for (const k in at) e.setAttribute(k, at[k]); if (text !== undefined) e.textContent = text; return e; };
// steps are round numbers from 0 to above the largest value.
function steps(max) {
  const unit = [1, 2, 5].flatMap(n => [0, 1, 2, 3, 4, 5, 6].map(p => n * 10 ** p)).sort((a, b) => a - b).find(u => u * 4 >= max) || max;
  return [0, 1, 2, 3, 4].map(i => i * unit).filter((v, i, l) => i < 2 || l[i - 1] < max);
}

export function chart(days, one) {
  const tip = h('div.tip', {hidden: true}), box = h('div.chart', {tabIndex: 0, role: 'img', 'aria-label': plural(Math.max(...days.map(d => d.count)), one) + ' on the best day of the last ' + days.length + '. The table below has every day.'}, tip);
  const date = d => new Date(d.day + 'T12:00:00'), short = d => date(d).toLocaleDateString(undefined, {month: 'short', day: 'numeric'}), ticks = steps(Math.max(1, ...days.map(d => d.count))), top = ticks.at(-1), H = 240, B = 212, T = 12;
  let at = -1, place = () => {};
  function draw() {
    const W = box.clientWidth; if (!W) return;
    const L = 12 + String(top).length * 8, x = i => L + i * (W - L - 8) / (days.length - 1), y = v => B - v / top * (B - T), s = el('svg', {width: W, height: H, 'aria-hidden': 'true'});
    for (const v of ticks) s.append(el('line', {x1: L, x2: W - 8, y1: y(v), y2: y(v), class: v ? 'grid' : 'base'}), el('text', {x: L - 8, y: y(v) + 4, 'text-anchor': 'end'}, v));
    const every = W < 560 ? 14 : 7;
    for (let i = days.length - 1; i >= 0; i -= every) s.append(el('text', {x: x(i), y: H - 8, 'text-anchor': i === days.length - 1 ? 'end' : 'middle'}, short(days[i])));
    s.append(el('path', {d: 'M' + days.map((d, i) => x(i) + ' ' + y(d.count)).join('L'), class: 'series'}));
    const cross = el('line', {y1: T, y2: B, class: 'cross'}), dot = el('circle', {r: 5, class: 'dot'}); s.append(cross, dot);
    place = () => {
      const on = at >= 0; tip.hidden = !on; cross.style.display = dot.style.display = on ? '' : 'none';
      if (!on) return;
      const d = days[at]; cross.setAttribute('x1', x(at)); cross.setAttribute('x2', x(at)); dot.setAttribute('cx', x(at)); dot.setAttribute('cy', y(d.count));
      tip.replaceChildren(h('b', plural(d.count, one)), h('span', day(date(d)))); const w = tip.offsetWidth;
      tip.style.left = Math.max(0, Math.min(W - w, x(at) - w / 2)) + 'px'; tip.style.top = Math.max(0, y(d.count) - tip.offsetHeight - 12) + 'px';
    };
    box.querySelector('svg')?.remove(); box.prepend(s); place();
    box.onpointermove = box.onpointerdown = ev => { at = Math.max(0, Math.min(days.length - 1, Math.round((ev.clientX - box.getBoundingClientRect().left - L) / (W - L - 8) * (days.length - 1)))); place(); };
  }
  box.onpointerleave = box.onblur = () => { at = -1; place(); };
  box.onkeydown = ev => { const step = {ArrowLeft: -1, ArrowRight: 1}[ev.key]; if (step) { ev.preventDefault(); at = at < 0 ? days.length - 1 : Math.max(0, Math.min(days.length - 1, at + step)); place(); } };
  new ResizeObserver(draw).observe(box);
  const rows = days.filter(d => d.count).reverse();
  return h('div', box, h('details', h('summary', 'Show as a table'), rows.length ? h('table', h('thead', h('tr', h('th', 'Day'), h('th', one[0].toUpperCase() + one.slice(1) + 's'))), h('tbody', rows.map(d => h('tr', h('td', day(date(d))), h('td', String(d.count)))))) : h('p.second', 'Nobody in the last 30 days')));
}
