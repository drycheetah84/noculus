// Running the server: apps, reviews, accounts, reports, updates and status.
import {h, api, me, go, reload, toast, act, form, day, ago, size, icon, empty, field, check, dialog, ask, side} from './core.js';
import {appRows} from './dev.js';

const parts = {'': ['Apps', apps], review: ['Review queue', queue], accounts: ['Accounts', accounts], reports: ['Reports', reports], updates: ['System updates', updates], status: ['Unanswered requests', unknown], log: ['Server log', log]};

export async function managePage(part = '') {
  if (!me.user.is_admin) return becomeAdmin();
  if (/^\d+$/.test(part)) { queueMicrotask(() => go('/developer/' + part, true)); return h('p', 'Opening the app'); }
  const [title, page] = parts[part] || parts[part = ''];
  document.title = title + ' · Noculus';
  return side(h('h1', 'Manage'), Object.entries(parts).map(([k, [name]]) => ['/manage' + (k && '/' + k), name]), await page());
}

function becomeAdmin() {
  const t = h('input', {type: 'password', required: true, autocomplete: 'off'});
  return h('div.stack.narrow.signin', h('h1', 'Become an admin'), h('p.second', 'Enter the server’s admin token, ', h('span.mono', 'META_ADMIN_TOKEN'), ' in its settings. You only do this once.'),
    form(async () => { await api('POST', '/web/admin', {token: t.value}); Object.assign(me, await api('GET', '/web/me')); go(location.pathname, true); }, 'Make me an admin', h('label', 'Admin token', t)));
}

async function apps() {
  const l = (await api('GET', '/web/admin/apps')).apps;
  if (!l.length) return empty('There are no apps yet', 'Apps that anybody uploads in the developer portal show up here', h('a.btn', {href: '/developer'}, 'Add an app'));
  return [h('div.title', h('h2', 'All apps'), h('a.btn.quiet', {href: '/developer'}, 'Add an app')), appRows(l)];
}

async function queue() {
  const l = (await api('GET', '/web/admin/review')).apps;
  if (!l.length) return empty('Nothing to review', 'Apps that developers send in wait here for you');
  const refuse = a => { const [t, i] = field('What should they change?', {required: true, maxLength: 2000}, 'textarea'); const d = dialog('Send ' + a.name + ' back', form(async () => { await api('POST', '/web/admin/review/' + a.id, {approve: false, note: i.value}); d.close(); toast('Sent back'); await reload(); }, 'Send back', t)); };
  return [h('div', h('h2', 'Review queue'), h('p.second', 'Install the app on your own headset before you let it in')), l.map(a => h('section.panel.stack', h('div.who', icon(a), h('div', h('b', a.name), h('p.second', a.package + ' • Version ' + a.version), h('p.second', 'Sent ' + ago(a.updated).toLowerCase()))),
    h('div.row', h('button.btn', {onclick: act(async () => { await api('POST', '/web/admin/review/' + a.id, {approve: true}); toast(a.name + ' is in the store'); await reload(); })}, 'Put it in the store'), h('button.btn.quiet', {onclick: () => refuse(a)}, 'Send back'), h('a.btn.quiet', {href: '/developer/' + a.id}, 'Look at it'))))];
}

async function accounts() {
  const l = (await api('GET', '/web/admin/users')).users;
  const add = () => {
    const [l1, name] = field('Name others see', {required: true, maxLength: 60}), [l2, username] = field('Username', {required: true, autocapitalize: 'none', maxLength: 30}), [l3, email] = field('E-mail', {type: 'email', required: true}), [l4, pw] = field('First password', {required: true, minLength: 8, autocomplete: 'off'});
    const d = dialog('New account', form(async () => { await api('POST', '/web/admin/users', {name: name.value, username: username.value.trim(), email: email.value, password: pw.value}); d.close(); toast('Account made. Tell them the password.'); await reload(); }, 'Create account', l1, l2, l3, l4));
  };
  const edit = u => {
    const at = '/web/admin/users/' + u.id, set = (c, said) => act(async () => { await api('PATCH', at, c); d.close(); toast(said); await reload(); }), [l, pw] = field('New password', {required: true, minLength: 8, autocomplete: 'off'});
    const d = dialog(u.name, h('p.second', u.email), h('div.row', h('button.btn.quiet', {onclick: set({admin: !u.admin}, u.admin ? 'No longer an admin' : u.name + ' is an admin now')}, u.admin ? 'Take admin away' : 'Make admin'), h('button.btn.quiet', {onclick: set({disabled: !u.disabled}, u.disabled ? 'Unlocked' : 'Locked. They’re signed out everywhere.')}, u.disabled ? 'Unlock account' : 'Lock account')),
      form(async () => { await api('PATCH', at, {password: pw.value}); d.close(); toast('Password set. They’re signed out everywhere.'); }, 'Set password', l),
      h('div', h('p.second', 'Or send them a link to choose one themselves. It works once, for a day.'), h('button.btn.quiet', {onclick: act(async () => { const {url} = await api('POST', at + '/reset'); d.close(); const i = h('input', {readOnly: true, 'aria-label': 'Link'}); i.value = url; i.onfocus = () => i.select(); dialog('Link for ' + u.name, h('p.second', 'Only give it to them: whoever opens it gets into the account'), i, h('div', h('button.btn', {onclick: act(async () => { await navigator.clipboard.writeText(url); toast('Copied'); })}, 'Copy'))); })}, 'Make a link')));
  };
  return [h('div.title', h('h2', 'Accounts'), h('button.btn.quiet', {onclick: add}, 'New account')), h('ul.lines', l.map(u => h('li', h('div', h('b', u.name), h('p.second', '@' + u.username + ' • since ' + day(u.joined))), h('div.row', u.disabled && h('span.bad', 'Locked'), u.admin && h('span.second', 'Admin'), u.you ? h('span.second', 'You') : h('button.link', {onclick: () => edit(u)}, 'Change')))))];
}

async function reports() {
  const {people, bugs} = await api('GET', '/web/admin/reports'), [l, closed] = check('Show closed ones', new URLSearchParams(location.search).has('all')), show = x => closed.checked || !x.closed;
  closed.onchange = () => go('/manage/reports' + (closed.checked ? '?all=1' : ''), true);
  const end = (kind, x) => x.closed ? h('span.second', 'Closed') : h('button.link', {onclick: act(async () => { await api('POST', '/web/admin/reports/' + kind + '/' + x.id + '/close'); await reload(); })}, 'Close');
  const box = (title, list, none, row) => h('section', h('h2', title), list.length ? h('ul.lines', list.map(row)) : h('p.none', none));
  return [l, box('About people and content', people.filter(show), 'No open reports', x => h('li', h('div', h('b', x.about), h('p.prose', x.reason), h('p.second', 'From ' + x.by + ', ' + ago(x.at).toLowerCase())), end('abuse', x))),
    box('Problems with headsets', bugs.filter(show), 'No open problems', x => h('li', h('div', h('b', x.text || 'No description'), h('p.second', 'From ' + x.by + ', ' + ago(x.at).toLowerCase()), x.files.length > 0 && h('div.row', x.files.map(f => h('a.link', {href: f.url, download: f.name}, f.name + (f.size ? ' (' + size(Number(f.size)) + ')' : ''))))), end('bug', x)))];
}

async function updates() {
  const {releases: l} = await api('GET', '/web/admin/ota');
  if (!l.length) return empty('No system updates', 'Headsets on this server keep the system they have. Updates are added on the server, as docs/BUILD_IMAGE.md describes.');
  return [h('div', h('h2', 'System updates'), h('p.second', 'Headsets on a channel install its newest offered update by themselves')), h('ul.lines', l.map(r => h('li', h('div', h('b', r.semantic_version || r.build_display_name || r.version || r.id), h('p.second', [r.channel, r.incremental ? 'From ' + r.base_version : 'Full update', r.payload_size && size(r.payload_size), day(r.created_at)].filter(Boolean).join(' • '))),
    h('div.row', h('span.second', r.published ? 'Offered' : 'Held back'), h('button.link', {onclick: () => ask(r.published ? 'Stop offering this update?' : 'Offer this update?', r.published ? 'Headsets that already have it keep it.' : 'Every headset on ' + r.channel + ' downloads and installs it.', r.published ? 'Stop' : 'Offer', async () => { await api('PATCH', '/web/admin/ota/' + r.id, {published: !r.published}); await reload(); })}, r.published ? 'Stop' : 'Offer'),
      !r.published && h('button.link', {onclick: () => ask('Delete this update?', 'It has to be added on the server again to bring it back.', 'Delete', async () => { await api('DELETE', '/web/admin/ota/' + r.id); await reload(); })}, 'Delete')))))];
}

async function unknown() {
  const l = (await api('GET', '/web/admin/unknown')).operations || [], by = new Map();
  for (const o of l) { const k = o.operation_name || o.doc_id; by.set(k, {name: k, n: (by.get(k)?.n || 0) + 1, at: by.get(k)?.at || o.occurred_at, app: o.app_hint}); }
  if (!by.size) return empty('Everything was answered', 'If a headset asks for something this server doesn’t know, it shows up here');
  return [h('div.title', h('div', h('h2', 'Unanswered requests'), h('p.second', 'What headsets asked for and this server doesn’t know yet')), h('button.btn.small.quiet', {onclick: act(async () => { await api('DELETE', '/web/admin/unknown'); toast('Cleared. New ones show up here.'); await reload(); })}, 'Clear')), h('ul.lines', [...by.values()].map(o => h('li', h('div', h('b.mono', o.name), o.app && h('p.second', o.app)), h('span.second', o.n + ' times, last ' + ago(o.at).toLowerCase()))))];
}

async function log() {
  const {lines} = await api('GET', '/web/admin/log');
  if (!lines.length) return empty('Nothing yet', 'Anything out of the ordinary shows up here');
  const [l, bad] = check('Only problems', true), list = h('ul.lines.journal');
  const draw = () => { const some = lines.filter(x => !bad.checked || x.level !== 'INFO'); list.replaceChildren(...some.length ? some.map(x => h('li', h('div', h('b' + (x.level === 'ERROR' ? '.bad' : ''), x.text), h('p.second.mono', Object.entries(x.data || {}).map(([k, v]) => k + ': ' + v).join('  '))), h('span.second', ago(x.at)))) : [h('li', 'No problems since the server started')]); };
  bad.onchange = draw; draw();
  return [h('div', h('h2', 'Server log'), h('p.second', 'The newest lines since the server started. Ordinary requests are left out.')), l, list];
}
