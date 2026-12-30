// The Noculus website. Everything from the server is put on the page as text,
// never as HTML.
const $ = id => document.getElementById(id), main = $('main');
let me = {user: null, registration: 'closed'}, turn = 0;

// h('p.second', {onclick}, 'text', node, ...) makes an element.
function h(what, props, ...kids) {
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

function icon(a) {
  const plain = () => h('span.icon', {'aria-hidden': 'true'}, [...a.name][0] || '?');
  if (!web(a.icon)) return plain();
  return h('img.icon', {src: a.icon, alt: '', onerror: ev => ev.target.replaceWith(plain())});
}

// Line icons from Lucide.
const shapes = {
  search: 'm21 21-4.34-4.34M3 11a8 8 0 1 0 16 0 8 8 0 1 0-16 0', plus: 'M5 12h14M12 5v14', x: 'M18 6 6 18M6 6l12 12', back: 'm12 19-7-7 7-7M19 12H5',
  down: 'm6 9 6 6 6-6', left: 'm15 18-6-6 6-6', right: 'm9 18 6-6-6-6', user: 'M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2M8 7a4 4 0 1 0 8 0 4 4 0 1 0-8 0', share: 'M12 2v13m4-9-4-4-4 4M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8',
  early: 'M14 2v6a2 2 0 0 0 .245.96l5.51 10.08A2 2 0 0 1 18 22H6a2 2 0 0 1-1.755-2.96l5.51-10.08A2 2 0 0 0 10 8V2M6.453 15h11.094M8.5 2h7',
  info: 'M2 12a10 10 0 1 0 20 0 10 10 0 1 0-20 0M12 16v-4M12 8h.01', play: 'M7 4v16l13-8z', download: 'M12 3v12m5-5-5 5-5-5M4 21h16',
};
function svg(viewBox, d, cls) {
  const make = (t, at) => { const e = document.createElementNS('http://www.w3.org/2000/svg', t); for (const k in at) e.setAttribute(k, at[k]); return e; };
  const s = make('svg', {viewBox, 'aria-hidden': 'true', ...(cls && {class: cls})});
  s.append(...[d].flat().map(d => make('path', {d})));
  return s;
}
const line = name => svg('0 0 24 24', shapes[name], 'i');

const star = on => svg('0 0 24 24', 'M12 1.8l3.1 6.6 7.1.9-5.2 5 1.3 7.1L12 17.9l-6.3 3.5L7 14.3l-5.2-5 7.1-.9z', on ? 'star' : 'star off');
const stars = n => h('div.stars', {role: 'img', 'aria-label': n.toFixed(1) + ' out of 5'}, [1, 2, 3, 4, 5].map(i => star(n >= i - .5)));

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

const signOut = act(async () => { await api('DELETE', '/web/session'); me.user = null; go('/'); });
function menu(open) { $('nav').classList.toggle('open', open); $('menu').setAttribute('aria-expanded', String(open)); }
$('menu').onclick = () => menu(!$('nav').classList.contains('open'));

function drawNav() {
  const first = '/' + location.pathname.split('/')[1], account = () => me.user ? h('button', {onclick: signOut}, 'Sign out') : h('a', {href: '/signin'}, 'Sign in');
  const link = (to, text, on = first === to) => h('a', {href: to, 'aria-current': on ? 'page' : null}, text);
  const mine = me.user ? [link('/library', 'Library'), link('/headsets', 'Headsets')] : [], admin = me.user?.is_admin ? [link('/manage', 'Manage')] : [];
  menu(false);
  $('nav').replaceChildren(link('/', 'Store', first === '/' || first === '/store'), ...mine, ...admin);
  const a = account(); a.prepend(line('user')); $('account').replaceChildren(a);
  const col = (title, ...links) => h('div', h('h2', title), h('ul', links.flat().map(l => h('li', l))));
  $('foot').replaceChildren(h('div', h('a.brand', {href: '/'}, 'Noculus'), h('p', 'A private server for Quest headsets. Not run by or connected to Meta.')),
    col('Store', h('a', {href: '/'}, 'Home'), cats().map(c => h('a', {href: tabUrl(c)}, label(c)))),
    col('Your account', me.user ? [h('a', {href: '/library'}, 'Library'), h('a', {href: '/headsets'}, 'Headsets')] : [], h('a', {href: '/device'}, 'Enter a headset code'), account()),
    ...(me.user?.is_admin ? [col('Run the server', h('a', {href: '/manage'}, 'Manage apps'))] : []));
}

// The second bar of the store: categories, order and search.
let catalog = [];
const cats = () => [...new Set(catalog.map(a => a.category).filter(Boolean))].sort((a, b) => a.localeCompare(b)), tabUrl = c => '/?category=' + encodeURIComponent(c);
const orders = {new: 'Newest', top: 'Top rated', name: 'A to Z'};
const find = h('input', {type: 'search', placeholder: 'Search apps, games and more', 'aria-label': 'Search apps', oninput: () => browse()});
const order = h('select', {'aria-label': 'Order', onchange: () => browse()}, Object.entries(orders).map(([k, v]) => h('option', {value: k}, v)));
$('sub').append(h('div.tabs', {role: 'navigation', 'aria-label': 'Categories'}), h('div.find', h('div', order, line('down')), h('label', line('search'), find)));
let wait;
function browse() {
  clearTimeout(wait);
  wait = setTimeout(() => {
    const at = new URLSearchParams(location.pathname === '/' ? location.search : ''), to = new URLSearchParams();
    if (find.value.trim()) to.set('q', find.value.trim()); else if (at.get('category')) to.set('category', at.get('category'));
    to.set('sort', order.value);
    go('/?' + to, location.pathname === '/' && !!at.get('q'));
  }, 200);
}
function drawTabs(cat, on) {
  const tab = (to, text, on) => h('a', {href: to, 'aria-current': on ? 'page' : null}, text);
  $('sub').firstChild.replaceChildren(tab('/', 'Home', on && !cat), ...cats().map(c => tab(tabUrl(c), label(c), on && c === cat)));
  drawNav();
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
    view = empty(e.status === 404 ? 'Nothing at this address' : 'That didn’t load', e.status === 404 ? 'The page doesn’t exist, or the app was taken down' : e.message,
      e.status === 404 ? h('a.btn', {href: '/'}, 'Go to the store') : h('button.btn', {onclick: show}, 'Try again'));
  }
  if (mine !== turn) return; // the reader went somewhere else meanwhile
  $('sub').hidden = page !== store && page !== appPage;
  if (document.activeElement !== find) { find.value = location.pathname === '/' && new URLSearchParams(location.search).get('q') || ''; main.focus({preventScroll: true}); }
  main.replaceChildren(view); scrollTo(0, 0);
  for (const f of view.querySelectorAll('.prose.cut')) if (f.scrollHeight <= f.clientHeight + 2) { f.classList.remove('cut'); f.nextSibling?.remove(); }
}

// ---------- store ----------

const empty = (title, text, ...actions) => h('section.empty', h('h1', title), h('p', text), actions.length > 0 && h('div.row', actions));

const states = {owned: 'In your library', get: 'Get', soon: 'Coming soon', ask: 'Ask an admin'};
const count = n => n >= 1000 ? (n / 1000).toFixed(n < 1e4 ? 1 : 0) + 'K' : String(n);
const meta = a => h('div.meta', a.ratings > 0 && star(true), h('span', [a.ratings > 0 && a.rating.toFixed(1) + ' (' + count(a.ratings) + ')', label(a.category), a.developer].filter(Boolean).join(' • ')));
const price = a => h('p.price' + (a.state === 'owned' ? '.mine' : ''), states[a.state]);
const early = a => a.early_access && h('p.badge', line('early'), 'Early Access');
const card = a => h('a.card', {href: '/store/' + a.id}, h('div.cover', icon(a), picture('.full', a.hero)), h('div', h('b', a.name), meta(a), price(a), early(a)));
const ranked = apps => h('ul.rank', apps.slice(0, 9).map((a, i) => h('li', h('a', {href: '/store/' + a.id}, h('i', i + 1), icon(a), h('div', h('b', a.name), meta(a), price(a), early(a))))));

const by = {new: (a, b) => b.added.localeCompare(a.added), top: (a, b) => (b.rating || 0) - (a.rating || 0) || (b.ratings || 0) - (a.ratings || 0), name: (a, b) => a.name.localeCompare(b.name)};

// slides is a row showing one thing at a time; moved(i) hears which.
function slides(items, moved) {
  const track = h('div.track', items), at = () => Math.round(track.scrollLeft / (track.clientWidth || 1));
  const to = i => track.scrollTo({left: (i + items.length) % items.length * track.clientWidth, behavior: 'smooth'});
  if (moved) track.addEventListener('scroll', () => moved(at()), {passive: true});
  return {track, to, arrows: items.length > 1 ? [h('button.arrow', {type: 'button', 'aria-label': 'Previous', onclick: () => to(at() - 1)}, line('left')), h('button.arrow', {type: 'button', 'aria-label': 'Next', onclick: () => to(at() + 1)}, line('right'))] : []};
}

async function store() {
  const at = new URLSearchParams(location.search), q = (at.get('q') || '').trim().toLowerCase(), cat = at.get('category') || '', sort = by[at.get('sort')] ? at.get('sort') : 'new';
  catalog = (await api('GET', '/web/apps')).apps;
  order.value = sort; drawTabs(cat, !q);
  if (!catalog.length) return me.user?.is_admin ? empty('There are no apps yet', 'Upload an APK and it shows up here and in every headset on this server.', h('a.btn', {href: '/manage'}, 'Add an app'))
    : empty('There are no apps yet', 'Apps show up here once an admin adds them.');
  const apps = [...catalog].sort(by[sort]);
  if (q || cat || at.has('sort')) {
    const hits = apps.filter(a => q ? [a.name, a.developer, a.short, a.category].some(t => (t || '').toLowerCase().includes(q)) : !cat || a.category === cat);
    return h('section', h('div.head', h('h1', q ? 'Apps & Games' : label(cat) || (sort === 'top' ? 'Top rated' : 'All apps'))), hits.length ? h('div.grid', hits.map(card)) : h('p.none', 'No app matches. Try another word.'));
  }
  const shelf = (title, all, body) => h('section', h('div.head', h('h2', title), h('a', {href: all, 'aria-label': 'See all: ' + title}, 'See all')), body), row = apps => h('div.shelf', apps.slice(0, 12).map(card));
  const lead = slides(apps.filter(a => web(a.hero)).slice(0, 6).map(a => h('a', {href: '/store/' + a.id}, h('img', {src: a.hero, alt: ''}), h('div.cap', h('b', a.name), states[a.state])))), rated = catalog.filter(a => a.ratings > 0).sort(by.top);
  return h('div.home', h('h1.sr', 'Store'), lead.track.childElementCount > 0 && h('section.hero', {'aria-label': 'Featured'}, lead.track, lead.arrows),
    rated.length > 0 && shelf('Top rated', '/?sort=top', ranked(rated)), shelf('New', '/?sort=new', row(apps)), cats().map(c => shelf(label(c), tabUrl(c), row(apps.filter(a => a.category === c)))));
}

async function appPage(id) {
  const [a, mine, all] = await Promise.all([api('GET', '/web/apps/' + encodeURIComponent(id)), me.user ? api('GET', '/web/headsets') : {headsets: []}, catalog.length ? {apps: catalog} : api('GET', '/web/apps')]);
  catalog = all.apps; drawTabs(a.category, true);
  document.title = a.name + ' · Noculus';
  const buttons = () => {
    if (a.state === 'soon') return h('button.btn', {disabled: true}, 'Coming soon');
    if (a.state === 'ask') return [h('button.btn', {disabled: true}, 'Ask an admin'), h('p.second', me.user ? 'An admin has to give you this one.' : 'An admin hands this one out. Sign in to see if you have it.')];
    if (a.state === 'get') return h('button.btn', {onclick: act(async () => {
      if (!me.user) return signIn();
      await api('POST', '/web/apps/' + a.id + '/claim'); toast(a.name + ' is in your library'); await show();
    })}, 'Get');
    if (!a.installable) return h('button.btn', {disabled: true}, 'No download yet');
    const pick = mine.headsets.length > 1 && h('select', {'aria-label': 'Headset'}, mine.headsets.map(d => h('option', {value: d.id}, d.model + ' …' + d.serial_end)));
    return [pick, mine.headsets.length ? h('button.btn', {onclick: act(async () => {
      await api('POST', '/api/v1/me/remote-installs', {device_id: pick ? pick.value : mine.headsets[0].id, app_id: a.id});
      toast('Sent. Your headset installs it the next time it checks in.');
    })}, 'Install on headset') : h('a.btn', {href: '/headsets'}, 'Connect a headset')];
  };
  const urls = [a.hero, ...(a.screenshots || [])].filter(web), trailer = web(a.trailer_url);
  const views = [trailer && h('video', {src: trailer, controls: true, preload: 'metadata'}), ...urls.map((u, i) => h('img', {src: u, alt: 'Picture ' + (i + 1) + ' of ' + a.name}))].filter(Boolean);
  const mark = i => { thumbs.forEach((t, k) => t.setAttribute('aria-current', String(k === i))); dots.forEach((d, k) => d.className = k === i ? 'on' : ''); };
  const gallery = slides(views, mark), thumbs = views.map((v, i) => h('button', {type: 'button', 'aria-label': 'Show ' + (v.alt || 'the trailer'), onclick: () => gallery.to(i)}, v.alt ? h('img', {src: v.src, alt: ''}) : h('span', line('play')))), dots = views.map(() => h('li'));
  mark(0);
  const text = h('p.prose.cut', a.description || 'No description yet.'), reviews = h('section', h('h2.thin', 'Ratings & reviews'), a.ratings > 0 ? [h('p', 'Reviews are written in the headset.'),
    h('div.scores', h('div', h('strong', a.rating.toFixed(1)), stars(a.rating), h('p', a.ratings + (a.ratings === 1 ? ' rating' : ' ratings') + ', ' + a.reviews.length + (a.reviews.length === 1 ? ' review' : ' reviews'))),
      h('ul', a.scores.map((n, i) => [i + 1, n / a.ratings]).reverse().map(([n, part]) => h('li', {'aria-label': n + ' stars: ' + Math.round(part * 100) + '%'}, String(n), star(true), h('progress', {max: 1, value: part}), Math.round(part * 100) + '%')))),
    a.reviews.map(r => h('article.review', h('header', h('span', {'aria-hidden': 'true'}, [...r.by][0] || '?'), h('div', h('b', r.by), h('span.second', day(r.date)), stars(r.score))), r.title && h('h3', r.title), r.text && h('p.prose', r.text)))] : h('p.second', 'No ratings yet. Reviews are written in the headset.'));
  const link = (u, t = u) => web(u) && h('a', {href: u, target: '_blank', rel: 'noopener noreferrer'}, t);
  const facts = [['Category', label(a.category)], ['Version', a.version], ['Developer', a.developer], ['Website', link(a.website_url)], ['Support', link(a.support_url)], ['Updated', a.installable && day(a.updated)], ['Developer Privacy Policy', link(a.privacy_policy_url, 'Privacy Policy')], ['Developer Terms of Service', link(a.terms_url, 'Terms of Service')],
    ['Space required', a.size && size(a.size)], ['Package', a.package]].filter(f => f[1]);
  const details = h('section', h('h2.thin', 'Additional details'), h('dl', facts.map(([k, v]) => h('div', h('dt', k), h('dd', v)))));
  const jump = (t, to) => h('button', {type: 'button', onclick: () => to.scrollIntoView({behavior: 'smooth', block: 'start'})}, t), about = h('section', {'aria-label': 'About'}, text, h('button.more', {type: 'button', onclick: ev => { text.classList.remove('cut'); ev.currentTarget.remove(); }}, 'more...'));
  return h('div.app', h('div.media', views.length ? [gallery.track, views.length > 1 && [h('div.thumbs', thumbs), h('div.dots', gallery.arrows[0], h('ul', {'aria-hidden': 'true'}, dots), gallery.arrows[1])]] : h('div.blank', icon(a))),
    h('section.buy', a.early_access && early(a), h('h1', a.name),
      h('div.meta', a.ratings > 0 && [star(true), h('b', a.rating.toFixed(1)), h('button.under', {type: 'button', onclick: () => reviews.scrollIntoView({behavior: 'smooth'})}, '(' + count(a.ratings) + ')')], h('span', (a.ratings > 0 ? '• ' : '') + [label(a.category), a.developer].filter(Boolean).join(' • '))),
      h('div.minis', h('button.mini', {type: 'button', onclick: act(async () => {
        const u = location.origin + '/store/' + a.id;
        if (navigator.share) { try { await navigator.share({title: a.name, url: u}); } catch (e) { if (e.name !== 'AbortError') throw e; } } else if (navigator.clipboard) { await navigator.clipboard.writeText(u); toast('Link copied'); } else toast(u);
      })}, line('share'), 'Share'), a.download && h('a.mini', {href: a.download, download: ''}, line('download'), 'Download APK')),
      a.short && a.short !== a.description && h('div.fact', line('info'), h('p.second', a.short)), buttons()),
    h('div.about', h('div', jump('About', about), jump('Reviews', reviews), jump('More', details)), about, details, reviews));
}

// ---------- account ----------

function signInPage() {
  const next = () => { const n = new URLSearchParams(location.search).get('next') || '/'; return routes.some(([re]) => re.test(n)) ? n : '/'; };
  if (me.user) { queueMicrotask(() => go(next(), true)); return h('p', 'Signed in'); }
  const box = h('div.stack.narrow.signin'), field = (text, props) => { const i = h('input', {required: true, ...props}); return [h('label', text, i), i]; };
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
    box.replaceChildren(h('h1', making ? 'Create your account' : 'Sign in'), h('p.second', 'It’s the same account you use in the headset'), f, me.registration === 'closed' ? h('p.second', 'New here? An admin has to make your account.')
      : h('div', h('button.link', {type: 'button', onclick: () => draw(!making)}, making ? 'I already have an account' : 'Create a new account')));
  }
  draw(false);
  return box;
}

async function library() {
  const {apps} = await api('GET', '/web/library');
  if (!apps.length) return empty('Your library is empty', 'Apps you get show up here and in your headset', h('a.btn', {href: '/'}, 'Browse the store'));
  return h('section', h('div.head', h('h1', 'Your library')), h('div.grid', apps.map(card)));
}

const opNames = {INSTALL: 'Install', UPDATE: 'Update', UNINSTALL: 'Remove', CANCEL: 'Cancel', RESTORE_BACKUP: 'Restore the backup of'};
const opStates = {PENDING: 'Waiting for the headset'};
async function headsets() {
  const {headsets: ds} = await api('GET', '/web/headsets');
  const code = quiet => h('a.btn' + (quiet ? '.quiet' : ''), {href: '/device'}, 'Enter a headset code');
  if (!ds.length) return empty('No headset connected', 'Your headset shows a code during setup. Enter it here to sign the headset in to your account.', code());
  return h('div.stack.page', h('div.title', h('h1', 'Your headsets'), code(true)), ds.map(d => h('section.panel.stack', h('div.title', h('div', h('h2', d.model), h('p.second', 'Last seen ' + day(d.last_seen))), h('p.second', '…' + d.serial_end)),
    d.operations.length ? h('ul.lines', d.operations.map(o => h('li', h('span', (opNames[o.operation] || o.operation) + ' ' + o.app), h('span.second', opStates[o.status] || label(o.status))))) : h('p.second', 'Nothing sent to it lately. Open an app in your library to install it from here.'))));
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
  return h('div.stack', h('div', h('span.btn.pick' + (quiet ? '.quiet' : ''), line('plus'), text, input)), wait);
}

async function manage() {
  if (!me.user.is_admin) return becomeAdmin();
  const {apps} = await api('GET', '/web/admin/apps');
  return h('div.stack.page', h('div.title', h('h1', 'Manage apps'), apkPicker('Add an app', '', async j => { toast(j.new ? 'Added. Fill in the details, then publish it.' : 'That app is already here, so this became its new version.'); go('/manage/' + j.id); })), h('p.second', 'The package name and version are read from the APK. A new app stays hidden until you publish it.'),
    h('ul.rank.many', apps.map(a => h('li', h('a', {href: '/manage/' + a.id}, icon(a), h('div', h('b', a.name), h('p.second', a.package)), h('span.second.end', a.system ? 'System' : a.published ? 'In the store' : 'Hidden'))))));
}

function becomeAdmin() {
  const t = h('input', {type: 'password', required: true, autocomplete: 'off'});
  return h('div.stack.narrow.signin', h('h1', 'Become an admin'), h('p.second', 'Enter the server’s admin token, ', h('span.mono', 'META_ADMIN_TOKEN'), ' in its settings. You only do this once.'),
    form(async () => { await api('POST', '/web/admin', {token: t.value}); me = await api('GET', '/web/me'); show(); }, 'Make me an admin', h('label', 'Admin token', t)));
}

const sendPicture = async f => (await api('POST', '/web/admin/images', f)).url;

// pictureField shows the picture itself, with an upload and, folded away, its address.
function pictureField(name, value) {
  const box = h('div.box'), url = h('input', {type: 'url', placeholder: 'https://…', 'aria-label': name + ' link', oninput: () => draw()});
  const draw = () => box.replaceChildren(picture('', url.value, name) || h('span', 'No ' + name.toLowerCase()));
  url.value = value || ''; draw();
  const f = h('input', {type: 'file', accept: 'image/png,image/jpeg', 'aria-label': 'Upload: ' + name, onchange: async () => {
    if (!f.files[0]) return;
    try { url.value = await sendPicture(f.files[0]); draw(); toast('Uploaded. Save to use it.'); } catch (e) { toast(e.message); }
    f.value = '';
  }});
  return [h('div.slot', h('span.second', name), box, h('div', h('span.btn.quiet.pick', 'Upload', f)), h('details', h('summary', 'Use a link'), url)), url];
}

function screenshotsField(list) {
  const out = h('ul.shots'), f = h('input', {type: 'file', multiple: true, accept: 'image/png,image/jpeg', 'aria-label': 'Upload screenshots', onchange: async () => {
    try { for (const x of [...f.files]) { list.push(await sendPicture(x)); draw(); } toast('Uploaded. Save to use them.'); } catch (e) { toast(e.message); }
    f.value = '';
  }});
  const link = h('input', {type: 'url', placeholder: 'https://…', 'aria-label': 'Screenshot link', onchange: () => { if (web(link.value)) { list.push(link.value.trim()); link.value = ''; draw(); } }});
  const draw = () => { out.hidden = !list.length; out.replaceChildren(...list.map((u, i) => h('li', h('img', {src: u, alt: 'Screenshot ' + (i + 1)}), h('button', {type: 'button', 'aria-label': 'Remove screenshot ' + (i + 1), onclick: () => { list.splice(i, 1); draw(); }}, line('x'))))); };
  draw();
  return h('div.slot', h('span.second', 'Screenshots'), out, h('div', h('span.btn.quiet.pick', 'Upload screenshots', f)), h('details', h('summary', 'Use a link'), link));
}

async function manageApp(id) {
  if (!me.user.is_admin) return becomeAdmin();
  const {app: a, people} = await api('GET', '/web/admin/apps/' + encodeURIComponent(id)), m = a.metadata || {}, path = '/web/admin/apps/' + a.id;
  document.title = a.display_name + ' · Noculus';
  const text = (label, value, tag = 'input') => { const i = h(tag); i.value = value || ''; return [h('label', label, i), i]; };
  const check = (label, on) => { const i = h('input', {type: 'checkbox'}); i.checked = !!on; return [h('label.check', i, label), i]; };
  const [nameL, name] = text('Name', a.display_name), [devL, dev] = text('Made by', a.developer_name), [catL, cat] = text('Category', a.category), [shortL, short] = text('One-line summary', m.short_description), [descL, desc] = text('Description', a.description, 'textarea');
  const [iconL, ico] = pictureField('Icon', a.icon_url), [heroL, hero] = pictureField('Cover', a.hero_url), shots = (m.screenshots || []).filter(web);
  const [pubL, pub] = check('Show it in the store', a.published), [freeL, free] = check('Anyone can get it', m.free), [soonL, soon] = check('Coming soon', m.coming_soon), [earlyL, early] = check('Early access', m.early_access);
  name.required = true;
  const msg = h('p.bad', {role: 'alert', hidden: true}), save = h('button.btn', 'Save');
  const send = async () => {
    await api('PATCH', path, {display_name: name.value.trim(), developer_name: dev.value.trim(), category: cat.value.trim(), description: desc.value.trim(), icon_url: ico.value.trim(), hero_url: hero.value.trim(), published: pub.checked,
      metadata: {short_description: short.value.trim() || null, screenshots: shots.length ? shots : null, free: free.checked || null, coming_soon: soon.checked || null, early_access: early.checked || null}});
    title.textContent = name.value.trim(); document.title = title.textContent + ' · Noculus';
    toast(pub.checked ? 'Saved. It’s in the store.' : 'Saved. It’s still hidden from the store.');
  };
  const title = h('h1', a.display_name), who = h('ul', people.map(p => {
    const [l, i] = check(p.name || p.username, p.has);
    i.onchange = async () => { i.disabled = true; try { await api(i.checked ? 'PUT' : 'DELETE', path + '/people/' + p.id); } catch (e) { i.checked = !i.checked; toast(e.message); } i.disabled = false; };
    return h('li', l);
  }));
  return h('div.sections.page', h('div.stack', h('div', h('a.link.row', {href: '/manage'}, line('back'), 'All apps')),
      h('div.title', h('div', title, h('p.second', a.package_name), h('p.second', a.latest_binary_id ? 'Version ' + a.version + ', code ' + a.version_code : 'No APK yet')),
        h('div.row', h('a.btn.quiet', {href: '/store/' + a.id}, 'View page'), apkPicker(a.latest_binary_id ? 'New version' : 'Upload the APK', a.id, async j => { toast('Version ' + j.version + ' is up'); show(); }, true)))),
    h('form.split', {onsubmit: async ev => {
      ev.preventDefault(); save.disabled = true; msg.hidden = true;
      try { await send(); } catch (e) { msg.textContent = e.message; msg.hidden = false; }
      save.disabled = false;
    }}, h('div.sections', h('section.stack', h('h2', 'Details'), h('div.pair', nameL, devL), h('div.pair', catL, shortL), descL),
      h('section.stack', h('h2', 'Pictures'), h('div.pics', iconL, heroL), screenshotsField(shots))),
      h('div.stack', h('section.panel', h('h2', 'Store'), pubL, freeL, soonL, earlyL), h('section.panel', h('h2', 'Who has it'), h('p.second', 'Changes here save right away'), who)), h('div.save', save, msg)));
}

try { [me, {apps: catalog}] = await Promise.all([api('GET', '/web/me'), api('GET', '/web/apps')]); } catch (e) { toast(e.message); }
show();
