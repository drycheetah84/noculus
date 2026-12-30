// The Noculus website. Everything from the server is put on the page as text,
// never as HTML.
const $ = id => document.getElementById(id), main = $('main');
let me = {user: null, registration: 'closed'}, turn = 0;

// h('p.soft', {onclick}, 'text', node, ...) makes an element.
function h(what, props, ...kids) {
  const [tag, ...classes] = what.split('.'), e = document.createElement(tag);
  if (classes.length) e.className = classes.join(' ');
  if (props instanceof Node || Array.isArray(props) || typeof props !== 'object' || props === null) { kids.unshift(props); props = {}; }
  for (const [k, v] of Object.entries(props)) {
    if (v === undefined || v === null || v === false) continue;
    if (k in e && typeof v !== 'string') e[k] = v; else e.setAttribute(k, v);
  }
  e.append(...kids.flat().filter(k => k !== null && k !== undefined && k !== false));
  return e;
}

async function api(method, path, body) {
  const opt = {method, headers: {'X-Noculus': '1'}};
  if (body instanceof Blob) opt.body = body;
  else if (body) { opt.body = JSON.stringify(body); opt.headers['Content-Type'] = 'application/json'; }
  let r;
  try { r = await fetch(path, opt); } catch { throw Error("Can't reach the server. Check your connection and try again."); }
  const j = await r.json().catch(() => ({}));
  if (r.ok) return j;
  if (r.status === 401 && me.user) { me.user = null; drawNav(); }
  throw Object.assign(Error(j.error?.message || 'The server answered with error ' + r.status + '.'), {status: r.status});
}

let toastTimer;
function toast(text) {
  $('toast').textContent = text; $('toast').className = 'on';
  clearTimeout(toastTimer); toastTimer = setTimeout(() => $('toast').className = '', 5000);
}
// act runs a button's work: disabled meanwhile, failures shown.
const act = work => async ev => {
  const b = ev.currentTarget; b.disabled = true;
  try { await work(); } catch (e) { toast(e.message); }
  b.disabled = false;
};
// form calls send() on submit and shows its error above the button.
function form(send, label, ...fields) {
  const msg = h('p.bad', {role: 'alert', hidden: true}), b = h('button.btn', label);
  return h('form.stack.narrow', {onsubmit: async ev => {
    ev.preventDefault(); b.disabled = true; msg.hidden = true;
    try { await send(); } catch (e) { msg.textContent = e.message; msg.hidden = false; }
    b.disabled = false;
  }}, fields, msg, h('div', b));
}

const day = d => new Date(d).toLocaleDateString(undefined, {year: 'numeric', month: 'short', day: 'numeric'});
const size = n => n >= 1e9 ? (n / 1e9).toFixed(1) + ' GB' : n >= 1e6 ? Math.round(n / 1e6) + ' MB' : Math.max(1, Math.round(n / 1e3)) + ' kB';
const web = u => typeof u === 'string' && /^https?:\/\//i.test(u) ? u : null;
const label = c => c && c === c.toUpperCase() ? c[0] + c.slice(1).toLowerCase() : c;
const picture = (cls, url, alt = '') => web(url) && h('img' + cls, {src: url, alt, loading: 'lazy', onerror: ev => ev.target.remove()});

function icon(a, big) {
  const plain = () => h('span.icon' + (big ? '.big' : '') + '.h' + [...a.id].reduce((n, c) => (n * 31 + c.charCodeAt(0)) % 7, 0), {'aria-hidden': 'true'}, [...a.name][0] || '?');
  if (!web(a.icon)) return plain();
  return h('img.icon' + (big ? '.big' : ''), {src: a.icon, alt: '', onerror: ev => ev.target.replaceWith(plain())});
}

// ---------- navigation ----------

function go(path, replace) {
  history[replace ? 'replaceState' : 'pushState'](null, '', path);
  show();
}
document.addEventListener('click', ev => {
  const a = ev.target.closest('a');
  if (!a || a.origin !== location.origin || a.target || a.hasAttribute('download') || ev.button || ev.metaKey || ev.ctrlKey || ev.shiftKey || a.hash) return;
  if (!routes.some(([re]) => re.test(a.pathname))) return; // /device and other pages of the server
  ev.preventDefault(); go(a.pathname + a.search);
});
addEventListener('popstate', () => show());

function drawNav() {
  const at = location.pathname, first = '/' + at.split('/')[1];
  const link = (to, text, on = first === to) => h('a', {href: to, 'aria-current': on ? 'page' : null}, text);
  $('nav').replaceChildren(link('/', 'Store', at === '/' || first === '/store'),
    ...(me.user ? [link('/library', 'Library'), link('/headsets', 'Headsets'), me.user.is_admin && link('/manage', 'Manage')].filter(Boolean) : []));
  $('account').replaceChildren(me.user ? h('button', {onclick: act(async () => { await api('DELETE', '/web/session'); me.user = null; go('/'); })}, 'Sign out') : link('/signin', 'Sign in'));
}

const signIn = () => go('/signin?next=' + encodeURIComponent(location.pathname), true);

const routes = [
  [/^\/$/, 'Store', store], [/^\/store\/([^/]+)$/, 'App', appPage], [/^\/signin$/, 'Sign in', signInPage],
  [/^\/library$/, 'Library', library, true], [/^\/headsets$/, 'Headsets', headsets, true],
  [/^\/manage$/, 'Manage', manage, true], [/^\/manage\/([^/]+)$/, 'Manage app', manageApp, true],
];

async function show() {
  const mine = ++turn, [re, title, page, priv] = routes.find(([re]) => re.test(location.pathname)) || routes[0];
  drawNav();
  if (priv && !me.user) return signIn();
  document.title = title + ' · Noculus';
  let view;
  try { view = await page(...(location.pathname.match(re) || []).slice(1).map(decodeURIComponent)); }
  catch (e) {
    if (e.status === 401 && mine === turn) return signIn();
    view = h('div.empty', h('h1', e.status === 404 ? 'Nothing here' : 'That didn’t load'), h('p', e.status === 404 ? 'This page doesn’t exist, or the app was taken down.' : e.message),
      e.status === 404 ? h('a.btn', {href: '/'}, 'Go to the store') : h('button.btn', {onclick: show}, 'Try again'));
  }
  if (mine !== turn) return; // the reader went somewhere else meanwhile
  main.replaceChildren(view); scrollTo(0, 0); main.focus({preventScroll: true});
}

// ---------- store ----------

const states = {owned: 'In library', get: 'Get', soon: 'Coming soon', ask: 'Ask admin'};
function appList(apps, to = a => '/store/' + a.id, state = a => h('span.state' + (a.state === 'get' ? '' : '.mute'), states[a.state])) {
  return h('ul.apps', apps.map(a => h('li', h('a', {href: to(a)}, icon(a), h('div', h('b', a.name), h('p', a.short || a.developer || label(a.category))), state(a)))));
}

async function store() {
  const {apps} = await api('GET', '/web/apps');
  if (!apps.length) return h('div.empty', h('h1', 'Nothing in the store yet'),
    me.user?.is_admin ? [h('p', 'Add the first app by uploading its APK.'), h('a.btn', {href: '/manage'}, 'Add an app')] : h('p', 'Apps show up here once an admin adds them.'));
  const lead = [...apps].sort((a, b) => b.added.localeCompare(a.added)).find(a => web(a.hero)), cats = [...new Set(apps.map(a => a.category).filter(Boolean))].sort();
  let cat = '';
  const search = h('input', {type: 'search', placeholder: 'Search', 'aria-label': 'Search apps', oninput: () => draw()}), out = h('div'), chips = h('div.chips', {role: 'group', 'aria-label': 'Category'});
  const top = lead && h('a.lead', {href: '/store/' + lead.id}, picture('', lead.hero), h('div', h('span.soft', 'Newest'), h('strong', lead.name), lead.short && h('p', lead.short)));
  function draw() {
    const q = search.value.trim().toLowerCase();
    const hits = apps.filter(a => (!cat || a.category === cat) && [a.name, a.developer, a.short].some(t => (t || '').toLowerCase().includes(q)));
    if (top) top.hidden = !!(q || cat);
    chips.replaceChildren(...['', ...cats].map(c => h('button', {type: 'button', 'aria-pressed': String(c === cat), onclick: () => { cat = c; draw(); }}, label(c) || 'All')));
    out.replaceChildren(hits.length ? appList(hits) : h('p.soft', 'No app matches. Try another word or category.'));
  }
  draw();
  return h('div', h('div.top', h('h1', 'Store'), search), top, cats.length > 1 && chips, out);
}

const stars = n => h('span.stars', {role: 'img', 'aria-label': n + ' out of 5 stars'}, '★'.repeat(Math.round(n)) + '☆'.repeat(5 - Math.round(n)));

async function appPage(id) {
  const [a, mine] = await Promise.all([api('GET', '/web/apps/' + encodeURIComponent(id)), me.user ? api('GET', '/web/headsets') : {headsets: []}]);
  document.title = a.name + ' · Noculus';
  const again = async () => show();
  const buttons = () => {
    if (a.state === 'soon') return h('p', 'Coming soon');
    if (a.state === 'ask') return h('p', me.user ? 'An admin gives this one out. Ask them for it.' : 'An admin gives this one out. Sign in to see if you have it.');
    if (a.state === 'get') return h('button.btn', {onclick: act(async () => {
      if (!me.user) return signIn();
      await api('POST', '/web/apps/' + a.id + '/claim'); toast(a.name + ' is in your library.'); await again();
    })}, 'Get');
    if (!a.installable) return h('p', 'In your library. There’s nothing to install yet.');
    const pick = mine.headsets.length > 1 && h('select', {'aria-label': 'Headset'}, mine.headsets.map(d => h('option', {value: d.id}, d.model + ' …' + d.serial_end)));
    return [pick && h('div', pick), mine.headsets.length ? h('button.btn', {onclick: act(async () => {
      await api('POST', '/api/v1/me/remote-installs', {device_id: pick ? pick.value : mine.headsets[0].id, app_id: a.id});
      toast('Sent. Your headset installs it the next time it checks in.');
    })}, 'Install on headset') : h('a.btn', {href: '/headsets'}, 'Connect a headset'),
    a.download && h('a.btn.quiet', {href: a.download, download: ''}, 'Download APK')];
  };
  const shots = (a.screenshots || []).map(u => picture('', u, 'Screenshot')).filter(Boolean);
  if (web(a.trailer_url)) shots.unshift(h('video', {src: a.trailer_url, controls: true, preload: 'metadata'}));
  const facts = [['Category', label(a.category)], ['Version', a.version], ['Size', a.size && size(a.size)], ['Updated', a.installable && day(a.updated)], ['Package', a.package]].filter(f => f[1]);
  const links = [['Website', a.website_url], ['Support', a.support_url], ['Privacy', a.privacy_policy_url], ['Terms', a.terms_url]].filter(l => web(l[1]));
  return h('div.app',
    picture('.wide', a.hero),
    h('div.head', icon(a, true), h('div', h('h1', a.name), h('p.soft', [a.developer, a.early_access && 'Early access'].filter(Boolean).join(', ')),
      a.ratings > 0 && h('p', stars(a.rating), ' ' + a.rating.toFixed(1) + ' from ' + a.ratings + (a.ratings === 1 ? ' rating' : ' ratings')))),
    h('div.row', buttons()),
    shots.length > 0 && h('div.shots', {tabindex: '0', role: 'group', 'aria-label': 'Pictures'}, shots),
    h('div.split', h('div.stack', h('p.prose', a.description || 'No description yet.'),
      a.reviews.length > 0 && h('div', h('h2', 'Reviews'), h('p.soft', 'Written in the headset.'), a.reviews.map(r => h('div.review', stars(r.score), r.title && h('b', r.title), r.text && h('p.prose', r.text), h('p.soft', r.by + ', ' + day(r.date)))))),
      h('dl', facts.map(([k, v]) => h('div', h('dt', k), h('dd', v))), links.length > 0 && h('div', h('dt', 'Links'), links.map(([t, u]) => h('dd', h('a', {href: u, target: '_blank', rel: 'noopener noreferrer'}, t)))))));
}

// ---------- account ----------

function signInPage() {
  const next = () => { const n = new URLSearchParams(location.search).get('next') || '/'; return routes.some(([re]) => re.test(n)) ? n : '/'; };
  if (me.user) { queueMicrotask(() => go(next(), true)); return h('p', 'Signed in.'); }
  const box = h('div.stack'), field = (text, props) => { const i = h('input', {required: true, ...props}); return [h('label', text, i), i]; };
  const done = j => { me.user = j.user; go(next(), true); };
  function draw(making) {
    const [pwLabel, pw] = field('Password', {type: 'password', autocomplete: making ? 'new-password' : 'current-password', minLength: making ? 8 : 0});
    let f;
    if (making) {
      const [l1, email] = field('E-mail', {type: 'email', autocomplete: 'email'}), [l2, username] = field('Username', {autocomplete: 'username', autocapitalize: 'none'});
      const [l3, name] = field('Name others see', {autocomplete: 'nickname'}), [l4, invite] = field('Invite code', {autocomplete: 'off'}), asks = me.registration === 'invite';
      f = form(async () => done(await api('POST', '/web/account', {email: email.value, username: username.value, display_name: name.value, password: pw.value, invite_code: asks ? invite.value : ''})), 'Create account', l1, l2, l3, pwLabel, asks && l4);
    } else {
      const [l1, login] = field('E-mail or username', {autocomplete: 'username', autocapitalize: 'none'});
      f = form(async () => done(await api('POST', '/web/session', {login: login.value, password: pw.value})), 'Sign in', l1, pwLabel);
    }
    box.replaceChildren(h('h1', making ? 'Create your account' : 'Sign in'), h('p.soft', 'It’s the same account you use in the headset.'), f, me.registration === 'closed' ? h('p.soft', 'New here? An admin has to make your account.')
      : h('div', h('button.link', {type: 'button', onclick: () => draw(!making)}, making ? 'I already have an account' : 'Create a new account')));
  }
  draw(false);
  return box;
}

async function library() {
  const {apps} = await api('GET', '/web/library');
  if (!apps.length) return h('div.empty', h('h1', 'Your library is empty'), h('p', 'Apps you get from the store show up here and in your headset.'), h('a.btn', {href: '/'}, 'Browse the store'));
  return h('div.stack', h('h1', 'Library'), appList(apps, undefined, a => a.installable ? null : h('span.state.mute', 'No download yet')));
}

const opNames = {INSTALL: 'Install', UPDATE: 'Update', UNINSTALL: 'Remove', CANCEL: 'Cancel', RESTORE_BACKUP: 'Restore backup'};
const opStates = {PENDING: 'Waiting for the headset'};
async function headsets() {
  const {headsets: ds} = await api('GET', '/web/headsets');
  const add = h('div.stack', h('h2', ds.length ? 'Add another headset' : 'How to connect one'), h('p', 'The headset shows a code when you set it up. Enter that code on the next page to sign it in to your account.'), h('div', h('a.btn' + (ds.length ? '.quiet' : ''), {href: '/device'}, 'Enter a headset code')));
  if (!ds.length) return h('div.empty', h('h1', 'No headsets yet'), add);
  return h('div.stack', h('h1', 'Headsets'), ds.map(d => h('section.panel.stack', h('div', h('h2', d.model), h('p.soft', 'Serial ends in ' + d.serial_end + '. Last seen ' + day(d.last_seen) + '.')),
    d.operations.length ? h('ul.lines', d.operations.map(o => h('li', h('span', (opNames[o.operation] || o.operation) + ': ' + o.app), h('span.soft', opStates[o.status] || label(o.status))))) : h('p', 'Nothing sent to it lately. Open an app in your library to install it from here.'))), add);
}

// ---------- manage ----------

// upload sends an APK and reports progress, which fetch can't.
function upload(file, app, progress) {
  return new Promise((ok, no) => {
    const x = new XMLHttpRequest();
    x.open('POST', '/web/admin/apk' + (app ? '?app=' + encodeURIComponent(app) : '')); x.setRequestHeader('X-Noculus', '1');
    x.upload.onprogress = e => progress(e.loaded / e.total);
    x.onerror = () => no(Error('The upload was interrupted. Try again.'));
    x.onload = () => { let j = {}; try { j = JSON.parse(x.responseText); } catch { } x.status < 300 ? ok(j) : no(Error(j.error?.message || 'The server answered with error ' + x.status + '.')); };
    x.send(file);
  });
}
function apkPicker(text, app, done, quiet) {
  const bar = h('progress', {max: 1, value: 0, 'aria-label': 'Upload'}), note = h('p', {role: 'status'}), wait = h('div', {hidden: true}, bar, note);
  const input = h('input', {type: 'file', accept: '.apk,application/vnd.android.package-archive', 'aria-label': text, onchange: async () => {
    const f = input.files[0]; if (!f) return;
    input.disabled = true; wait.hidden = false; note.className = ''; bar.hidden = false;
    try { await done(await upload(f, app, p => { bar.value = p; note.textContent = p < 1 ? 'Uploading, ' + Math.floor(p * 100) + '%' : 'Checking the APK…'; })); wait.hidden = true; }
    catch (e) { bar.hidden = true; note.className = 'bad'; note.textContent = e.message; }
    input.disabled = false; input.value = '';
  }});
  return h('div.stack', h('div', h('span.btn.pick' + (quiet ? '.quiet' : ''), text, input)), wait);
}

async function manage() {
  if (!me.user.is_admin) return becomeAdmin();
  const {apps} = await api('GET', '/web/admin/apps');
  return h('div.stack', h('h1', 'Manage apps'), h('p', 'Upload an APK to add an app. The package name and version are read from the file, and it stays hidden until you publish it.'),
    apkPicker('Add an app', '', async j => { toast(j.new ? 'Added. Fill in the details, then publish it.' : 'That app is already here, so this became its new version.'); go('/manage/' + j.id); }),
    apps.length > 0 && appList(apps.map(a => ({...a, short: a.package})), a => '/manage/' + a.id, a => h('span.state' + (a.published ? '' : '.mute'), a.system ? 'System' : a.published ? 'Published' : 'Hidden')));
}

function becomeAdmin() {
  const t = h('input', {type: 'password', required: true, autocomplete: 'off'});
  return h('div.stack', h('h1', 'Become an admin'), h('p', 'Enter the admin token from this server’s settings (META_ADMIN_TOKEN). You only do this once for your account.'),
    form(async () => { await api('POST', '/web/admin', {token: t.value}); me = await api('GET', '/web/me'); show(); }, 'Make me an admin', h('label', 'Admin token', t)));
}

async function manageApp(id) {
  if (!me.user.is_admin) return becomeAdmin();
  const {app: a, people} = await api('GET', '/web/admin/apps/' + encodeURIComponent(id)), m = a.metadata || {}, path = '/web/admin/apps/' + a.id;
  document.title = a.display_name + ' · Noculus';
  const text = (label, value, small, tag = 'input') => { const i = h(tag); i.value = value || ''; return [h('label', label, small && h('small', small), i), i]; };
  const check = (label, on) => { const i = h('input', {type: 'checkbox'}); i.checked = !!on; return [h('label.check', i, label), i]; };
  const image = (label, value, small) => {
    const [l, i] = text(label, value, small); i.type = 'url'; i.placeholder = 'https://…';
    const f = h('input', {type: 'file', accept: 'image/png,image/jpeg', 'aria-label': 'Upload: ' + label, onchange: async () => {
      if (!f.files[0]) return;
      try { i.value = (await api('POST', '/web/admin/images', f.files[0])).url; toast('Uploaded. Save to use it.'); } catch (e) { toast(e.message); }
      f.value = '';
    }});
    return [h('div.stack', l, h('div', h('span.btn.quiet.pick', 'Upload a picture', f))), i];
  };
  const [nameL, name] = text('Name', a.display_name), [devL, dev] = text('Made by', a.developer_name), [catL, cat] = text('Category', a.category), [shortL, short] = text('One-line summary', m.short_description);
  const [descL, desc] = text('Description', a.description, '', 'textarea'), [iconL, ico] = image('Icon', a.icon_url, 'Square'), [heroL, hero] = image('Cover', a.hero_url, 'Wide, shown at the top of the app’s page');
  const [shotL, shots] = text('Screenshots', (m.screenshots || []).join('\n'), 'One address per line', 'textarea');
  const shotFile = h('input', {type: 'file', multiple: true, accept: 'image/png,image/jpeg', 'aria-label': 'Upload screenshots', onchange: async () => {
    try { for (const f of [...shotFile.files]) shots.value = (shots.value.trim() + '\n' + (await api('POST', '/web/admin/images', f)).url).trim(); toast('Uploaded. Save to use them.'); } catch (e) { toast(e.message); }
    shotFile.value = '';
  }});
  const [pubL, pub] = check('Show it in the store', a.published), [freeL, free] = check('Anyone can get it', m.free), [soonL, soon] = check('Coming soon', m.coming_soon), [earlyL, early] = check('Early access', m.early_access);
  name.required = true;
  const f = form(async () => {
    await api('PATCH', path, {display_name: name.value.trim(), developer_name: dev.value.trim(), category: cat.value.trim(), description: desc.value.trim(), icon_url: ico.value.trim(), hero_url: hero.value.trim(), published: pub.checked,
      metadata: {short_description: short.value.trim() || null, screenshots: shots.value.split(/\s+/).filter(web).length ? shots.value.split(/\s+/).filter(web) : null, free: free.checked || null, coming_soon: soon.checked || null, early_access: early.checked || null}});
    toast(pub.checked ? 'Saved. It’s in the store.' : 'Saved. It’s still hidden from the store.');
  }, 'Save', h('div', pubL, freeL, soonL, earlyL), nameL, devL, catL, shortL, descL, iconL, heroL, h('div.stack', shotL, h('div', h('span.btn.quiet.pick', 'Upload screenshots', shotFile))));
  const who = h('ul.lines', people.map(p => {
    const [l, i] = check(p.name || p.username, p.has);
    i.onchange = async () => { i.disabled = true; try { await api(i.checked ? 'PUT' : 'DELETE', path + '/people/' + p.id); } catch (e) { i.checked = !i.checked; toast(e.message); } i.disabled = false; };
    return h('li', l);
  }));
  return h('div.stack', h('div', h('a', {href: '/manage'}, 'All apps')), h('h1', a.display_name), h('p.soft', a.package_name + (a.latest_binary_id ? ', version ' + a.version + ' (code ' + a.version_code + ')' : ', no APK yet')),
    h('div.row', apkPicker(a.latest_binary_id ? 'Upload a new version' : 'Upload the APK', a.id, async j => { toast('Version ' + j.version + ' is up.'); show(); }, true), h('a', {href: '/store/' + a.id}, 'See its page')),
    h('div.split', f, h('section.panel.stack', h('h2', 'Who has it'), h('p.soft', 'Changes here save right away.'), who)));
}

try { me = await api('GET', '/web/me'); } catch (e) { toast(e.message); }
show();
