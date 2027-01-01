// What every page of the website uses. Everything from the server is put on the
// page as text, never as HTML.
export const $ = id => document.getElementById(id);
export const me = {user: null, registration: 'closed'};
// Filled in by app.js.
export const site = {show: () => {}, signedOut: () => {}, signOut: () => {}};
export const reload = () => site.show(true);
export function go(path, replace) {
  history[replace ? 'replaceState' : 'pushState'](null, '', path);
  return site.show();
}

// h('p.second', {onclick}, 'text', node, ...) makes an element.
export function h(what, props, ...kids) {
  const [tag, ...classes] = what.split('.'), e = document.createElement(tag);
  if (classes.length) e.className = classes.join(' ');
  if (props instanceof Node || Array.isArray(props) || typeof props !== 'object' || props === null) { kids.unshift(props); props = {}; }
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === null || v === false) continue;
    if (k in e && typeof v !== 'string') e[k] = v; else e.setAttribute(k, v);
  }
  e.append(...kids.flat(9).filter(k => k !== null && k !== undefined && k !== false));
  return e;
}

export async function api(method, path, body) {
  const opt = {method, headers: {'X-Noculus': '1'}};
  if (body instanceof Blob) opt.body = body;
  else if (body) { opt.body = JSON.stringify(body); opt.headers['Content-Type'] = 'application/json'; }
  let r;
  try { r = await fetch(path, opt); } catch { throw Error("Can't reach the server. Check your connection and try again."); }
  const j = await r.json().catch(() => ({}));
  if (r.ok) return j;
  if (r.status === 401 && me.user) { me.user = null; site.signedOut(); }
  throw Object.assign(Error(j.error?.message || 'The server answered with error ' + r.status + '.'), {status: r.status});
}

let toastTimer;
export function toast(text) {
  const t = $('toast');
  t.textContent = text; t.className = 'on';
  t.popover = 'manual'; if (t.matches(':popover-open')) t.hidePopover();
  t.showPopover(); // above open dialogs
  clearTimeout(toastTimer); toastTimer = setTimeout(() => $('toast').className = '', 5000);
}
// act runs a button's work: disabled meanwhile, failures shown.
export const act = work => async ev => {
  const b = ev.currentTarget; b.disabled = true;
  try { await work(); } catch (e) { toast(e.message); }
  b.disabled = false;
};
// form calls send() on submit and shows its error above the button.
export function form(send, label, ...fields) {
  const msg = h('p.bad', {role: 'alert', hidden: true}), b = h('button.btn', label);
  return h('form.stack.narrow', {onsubmit: async ev => {
    ev.preventDefault(); b.disabled = true; msg.hidden = true;
    try { await send(); } catch (e) { msg.textContent = e.message; msg.hidden = false; }
    b.disabled = false;
  }}, fields, msg, h('div', b));
}

export const day = d => new Date(d).toLocaleDateString(undefined, {year: 'numeric', month: 'short', day: 'numeric'});
export const size = n => n >= 1e9 ? (n / 1e9).toFixed(1) + ' GB' : n >= 1e6 ? Math.round(n / 1e6) + ' MB' : Math.max(1, Math.round(n / 1e3)) + ' kB';
export const web = u => typeof u === 'string' && /^https?:\/\//i.test(u) ? u : null;
export const label = c => c && c === c.toUpperCase() ? c[0] + c.slice(1).toLowerCase() : c;
export const picture = (cls, url, alt = '') => web(url) && h('img' + cls, {src: url, alt, loading: 'lazy', onerror: ev => ev.target.remove()});

export function icon(a) {
  const plain = () => h('span.icon', {'aria-hidden': 'true'}, [...a.name][0] || '?');
  if (!web(a.icon)) return plain();
  return h('img.icon', {src: a.icon, alt: '', onerror: ev => ev.target.replaceWith(plain())});
}

// Line icons from Lucide.
const shapes = {
  search: 'm21 21-4.34-4.34M3 11a8 8 0 1 0 16 0 8 8 0 1 0-16 0', plus: 'M5 12h14M12 5v14', x: 'M18 6 6 18M6 6l12 12', back: 'm12 19-7-7 7-7M19 12H5',
  down: 'm6 9 6 6 6-6', left: 'm15 18-6-6 6-6', right: 'm9 18 6-6-6-6', user: 'M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2M8 7a4 4 0 1 0 8 0 4 4 0 1 0-8 0', share: 'M12 2v13m4-9-4-4-4 4M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8',
  early: 'M14 2v6a2 2 0 0 0 .245.96l5.51 10.08A2 2 0 0 1 18 22H6a2 2 0 0 1-1.755-2.96l5.51-10.08A2 2 0 0 0 10 8V2M6.453 15h11.094M8.5 2h7',
  bell: 'M10.268 21a2 2 0 0 0 3.464 0M3.262 15.326A1 1 0 0 0 4 17h16a1 1 0 0 0 .74-1.673C19.41 13.956 18 12.499 18 8A6 6 0 0 0 6 8c0 4.499-1.411 5.956-2.738 7.326',
  chat: 'M22 17a2 2 0 0 1-2 2H6.828a2 2 0 0 0-1.414.586l-2.202 2.202A.71.71 0 0 1 2 21.286V5a2 2 0 0 1 2-2h16a2 2 0 0 1 2 2z', check: 'M20 6 9 17l-5-5', send: 'M12 19V5M5 12l7-7 7 7',
  mic: 'M12 19v3M19 10v2a7 7 0 0 1-14 0v-2M9 5a3 3 0 0 1 6 0v7a3 3 0 0 1-6 0z', micoff: 'M12 19v3M15 9.34V5a3 3 0 0 0-5.68-1.33M16.95 16.95A7 7 0 0 1 5 12v-2M18.89 13.23A7 7 0 0 0 19 12v-2M2 2l20 20M9 9v3a3 3 0 0 0 5.12 2.12',
  camera: 'm16 13 5.223 3.482a.5.5 0 0 0 .777-.416V7.87a.5.5 0 0 0-.752-.432L16 10.5M4 6h10a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2z', screen: 'M4 3h16a2 2 0 0 1 2 2v10a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2zM8 21h8M12 17v4',
  info: 'M2 12a10 10 0 1 0 20 0 10 10 0 1 0-20 0M12 16v-4M12 8h.01', play: 'M7 4v16l13-8z', download: 'M12 3v12m5-5-5 5-5-5M4 21h16',
};
export function svg(viewBox, d, cls) {
  const make = (t, at) => { const e = document.createElementNS('http://www.w3.org/2000/svg', t); for (const k in at) e.setAttribute(k, at[k]); return e; };
  const s = make('svg', {viewBox, 'aria-hidden': 'true', ...(cls && {class: cls})});
  s.append(...[d].flat().map(d => make('path', {d})));
  return s;
}
export const line = name => svg('0 0 24 24', shapes[name], 'i');

export const star = on => svg('0 0 24 24', 'M12 1.8l3.1 6.6 7.1.9-5.2 5 1.3 7.1L12 17.9l-6.3 3.5L7 14.3l-5.2-5 7.1-.9z', on ? 'star' : 'star off');
export const stars = n => h('div.stars', {role: 'img', 'aria-label': n.toFixed(1) + ' out of 5'}, [1, 2, 3, 4, 5].map(i => star(n >= i - .5)));

export const empty = (title, text, ...actions) => h('section.empty', h('h1', title), h('p', text), actions.length > 0 && h('div.row', actions));
export const time = d => new Date(d).toLocaleTimeString(undefined, {hour: 'numeric', minute: '2-digit'});
export function ago(d) {
  const s = (Date.now() - new Date(d)) / 1000, f = new Intl.RelativeTimeFormat(undefined, {numeric: 'auto', style: 'short'});
  return s < 60 ? 'Just now' : s < 3600 ? f.format(-Math.floor(s / 60), 'minute') : s < 86400 ? f.format(-Math.floor(s / 3600), 'hour') : s < 7 * 86400 ? f.format(-Math.floor(s / 86400), 'day') : day(d);
}
export const plural = (n, one, many = one + 's') => n + ' ' + (n === 1 ? one : many);

export function avatar(p, big) {
  const cls = 'span.avatar' + (big ? '.big' : ''), plain = () => h(cls, {'aria-hidden': 'true'}, [...p.name || '?'][0]);
  return web(p.photo) ? h('img.avatar' + (big ? '.big' : ''), {src: p.photo, alt: '', onerror: ev => ev.target.replaceWith(plain())}) : plain();
}

export function field(text, props = {}, tag = 'input') {
  const {value, ...rest} = props, i = h(tag, rest);
  i.value = value ?? '';
  return [h('label', text, i), i];
}
export function choice(text, options, value) {
  const i = h('select', Object.entries(options).map(([k, v]) => h('option', {value: k}, v)));
  i.value = value;
  return [h('label', text, i), i];
}
export function check(text, on) {
  const i = h('input', {type: 'checkbox'});
  i.checked = !!on;
  return [h('label.check', i, text), i];
}

// dialog shows content over the page until it is closed.
export function dialog(title, ...content) {
  const d = h('dialog', {onclose: () => d.remove(), onclick: ev => { if (ev.target === d) d.close(); }}, h('div', h('div.title', h('h2', title), h('button.round', {type: 'button', 'aria-label': 'Close', onclick: () => d.close()}, line('x'))), content));
  document.body.append(d); d.showModal();
  return d;
}
// ask runs work once the reader agrees.
export function ask(title, text, yes, work) {
  const d = dialog(title, h('p', text), h('div.row', h('button.btn', {onclick: act(async () => { await work(); d.close(); })}, yes), h('button.btn.quiet', {onclick: () => d.close()}, 'Cancel')));
}

// send uploads a file and reports progress. Large ones go in pieces, because
// Cloudflare refuses requests over 100 MB.
const request = (method, path, body, progress) => new Promise((ok, no) => {
  const x = new XMLHttpRequest();
  x.open(method, path); x.setRequestHeader('X-Noculus', '1');
  x.upload.onprogress = e => progress(e.loaded);
  x.onerror = () => no(Error('The upload was interrupted. Try again.'));
  x.onload = () => { let j = {}; try { j = JSON.parse(x.responseText); } catch { } x.status < 300 ? ok(j) : no(Object.assign(Error(j.error?.message || 'The server answered with error ' + x.status + '.'), {status: x.status})); };
  x.send(body);
});
const pieces = 16e6;
export async function send(file, path, progress) {
  const part = n => progress(Math.min(1, n / file.size));
  if (file.size <= pieces) return request('POST', path, file, part);
  const {id} = await api('POST', '/web/uploads', {size: file.size});
  for (let at = 0; at < file.size;) {
    for (let left = 4; ; left--) {
      try { at = (await request('PUT', '/web/uploads/' + id + '?offset=' + at, file.slice(at, at + pieces), n => part(at + n))).offset; break; }
      catch (e) { if (!left || e.status && e.status < 500) throw e; await new Promise(ok => setTimeout(ok, 2000)); }
    }
  }
  return api('POST', path + (path.includes('?') ? '&' : '?') + 'upload=' + id);
}

// picker is an upload button with its progress below. take gets each file and
// a function to report progress with.
export function picker(text, props, take, quiet) {
  const bar = h('progress', {max: 1, value: 0, 'aria-label': 'Upload'}), note = h('p', {role: 'status'}), wait = h('div', {hidden: true}, bar, note);
  const input = h('input', {type: 'file', 'aria-label': text, ...props, onchange: async () => {
    const files = [...input.files]; if (!files.length) return;
    input.disabled = true; wait.hidden = false; note.className = ''; bar.hidden = false;
    try {
      for (const [i, f] of files.entries()) await take(f, p => { bar.value = p; note.textContent = (files.length > 1 ? 'File ' + (i + 1) + ' of ' + files.length + ', ' : '') + (p < 1 ? Math.floor(p * 100) + '%' : 'checking'); }, i === files.length - 1);
      wait.hidden = true;
    } catch (e) { bar.hidden = true; note.className = 'bad'; note.textContent = e.message; }
    input.disabled = false; input.value = '';
  }});
  return h('div.stack.upload', h('div', h('span.btn.pick' + (quiet ? '.quiet' : ''), line('plus'), text, input)), wait);
}

// side is a page with a sidebar: parts are [path, name, count].
export function side(head, parts, ...content) {
  const at = location.pathname;
  return h('div.aside', h('aside', head, h('nav', {'aria-label': 'Sections'}, parts.map(([to, name, n]) => h('a', {href: to, 'aria-current': to === at ? 'page' : null}, name, n > 0 && h('span.count', String(n)))))), h('div.sections', content));
}
