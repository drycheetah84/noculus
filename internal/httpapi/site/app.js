// The Noculus website: navigation, store, library and headsets.
import {$, h, api, me, site, go, reload, toast, act, form, day, size, web, label, picture, icon, line, star, stars, empty, field, choice} from './core.js';
import {peoplePage, personPage, chatsPage, notificationsPage} from './people.js';
import {photosPage} from './photos.js';
import {imagesPage} from './images.js';
import {settingsPage} from './settings.js';
import {devPage, devAppPage} from './dev.js';
import {managePage} from './manage.js';

const main = $('main');
let turn = 0, news = {};

// ---------- navigation ----------

document.addEventListener('click', ev => {
  const a = ev.target.closest('a');
  if (!a || a.origin !== location.origin || a.target || a.hasAttribute('download') || ev.button || ev.metaKey || ev.ctrlKey || ev.shiftKey || a.hash) return;
  if (!routes.some(([re]) => re.test(a.pathname))) return; // /device and other pages of the server
  ev.preventDefault(); go(a.pathname + a.search);
});
addEventListener('popstate', () => show());

const signOut = site.signOut = act(async () => { await api('DELETE', '/web/session'); me.user = null; go('/'); });
site.signedOut = () => drawNav();
function menu(open) { $('nav').classList.toggle('open', open); $('menu').setAttribute('aria-expanded', String(open)); }
$('menu').onclick = () => menu(!$('nav').classList.contains('open'));

function drawNav(keep) {
  const first = '/' + location.pathname.split('/')[1], out = () => h('button', {onclick: signOut}, 'Sign out'), signInLink = () => h('a', {href: '/signin'}, 'Sign in');
  const link = (to, text, on = first === to) => h('a', {href: to, 'aria-current': on ? 'page' : null}, text);
  const mine = me.user ? [link('/library', 'Library'), link('/headsets', 'Headsets'), link('/people', 'People'), link('/photos', 'Photos'), link('/developer', 'Developer')] : [], admin = me.user?.is_admin ? [link('/manage', 'Manage')] : [];
  if (!keep) menu(false);
  $('nav').replaceChildren(link('/', 'Store', first === '/' || first === '/store'), ...mine, ...admin);
  const top = (to, name, icon, n) => h('a.round', {href: to, 'aria-current': first === to ? 'page' : null, 'aria-label': name + (n ? ', ' + n + ' new' : ''), title: name}, line(icon), n > 0 && h('span.dot'));
  const a = signInLink(); a.prepend(line('user'));
  $('account').replaceChildren(...me.user ? [top('/chats', 'Messages', 'chat', news.unread_chats), top('/notifications', 'Notifications', 'bell', (news.new || 0) + (news.tests?.length || 0) + (news.follow_requests || 0)), top('/settings', 'Account settings', 'user')] : [a]);
  const col = (title, ...links) => h('div', h('h2', title), h('ul', links.flat().map(l => h('li', l))));
  $('foot').replaceChildren(h('div', h('a.brand', {href: '/'}, 'Noculus'), h('p', 'A private server for Quest headsets. Not run by or connected to Meta.')),
    col('Store', h('a', {href: '/'}, 'Home'), cats().map(c => h('a', {href: tabUrl(c)}, label(c)))),
    col('Your account', me.user ? [h('a', {href: '/library'}, 'Library'), h('a', {href: '/headsets'}, 'Headsets'), h('a', {href: '/settings'}, 'Settings')] : [], h('a', {href: '/device'}, 'Enter a headset code'), me.user ? out() : signInLink()),
    col('Build', h('a', {href: '/developer'}, 'Developer portal'), h('a', {href: '/images'}, 'System images'), h('a', {href: '/rules'}, 'Rules and privacy'), me.user?.is_admin ? h('a', {href: '/manage'}, 'Run the server') : []));
}
// What waits for the reader, asked again now and then.
async function hear() {
  if (!me.user || document.hidden) return;
  try { news = await api('GET', '/web/notifications'); drawNav(true); } catch { }
}
setInterval(hear, 60000);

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
  [/^\/$/, 'Store', store], [/^\/store\/([^/]+)$/, 'App', appPage], [/^\/signin$/, 'Sign in', signInPage], [/^\/rules$/, 'Rules and privacy', rulesPage], [/^\/reset$/, 'New password', resetPage],
  [/^\/images$/, 'System images', imagesPage],
  [/^\/library$/, 'Library', library, true], [/^\/headsets$/, 'Headsets', headsets, true],
  [/^\/people$/, 'People', peoplePage, true], [/^\/people\/([^/]+)$/, 'People', personPage, true],
  [/^\/chats$/, 'Messages', chatsPage, true], [/^\/chats\/([^/]+)$/, 'Messages', chatsPage, true],
  [/^\/photos$/, 'Photos', photosPage, true], [/^\/notifications$/, 'Notifications', notificationsPage, true], [/^\/settings$/, 'Settings', settingsPage, true],
  [/^\/developer$/, 'Developer', devPage, true], [/^\/developer\/([^/]+)$/, 'Developer', devAppPage, true], [/^\/developer\/([^/]+)\/([^/]+)$/, 'Developer', devAppPage, true],
  [/^\/manage$/, 'Manage', managePage, true], [/^\/manage\/([^/]+)$/, 'Manage', managePage, true],
];

// show draws the page of the address. keep leaves the reader where they are,
// for a page that only changed.
site.show = show;
async function show(keep) {
  const mine = ++turn, [re, title, page, priv] = routes.find(([re]) => re.test(location.pathname)) || routes[0];
  drawNav(keep); hear();
  if (priv && !me.user) return signIn();
  if (!keep) document.title = title + ' · Noculus';
  let view;
  try { view = await page(...(location.pathname.match(re) || []).slice(1).map(decodeURIComponent)); }
  catch (e) {
    if (e.status === 401 && mine === turn) return signIn();
    view = empty(e.status === 404 ? 'Nothing at this address' : 'That didn’t load', e.status === 404 ? 'The page doesn’t exist, or the app was taken down' : e.message,
      e.status === 404 ? h('a.btn', {href: '/'}, 'Go to the store') : h('button.btn', {onclick: () => show()}, 'Try again'));
  }
  if (mine !== turn) return; // the reader went somewhere else meanwhile
  $('sub').hidden = page !== store && page !== appPage;
  if (document.activeElement !== find) { find.value = location.pathname === '/' && new URLSearchParams(location.search).get('q') || ''; if (!keep) main.focus({preventScroll: true}); }
  main.replaceChildren(view); if (!keep) scrollTo(0, 0);
  const tab = view.querySelector('aside [aria-current]'); if (tab) tab.parentNode.scrollLeft = tab.offsetLeft - 48;
  for (const f of view.querySelectorAll('.prose.cut')) if (f.scrollHeight <= f.clientHeight + 2) { f.classList.remove('cut'); f.nextSibling?.remove(); }
}

// ---------- store ----------

const states = {owned: 'In your library', get: 'Get', soon: 'Coming soon', ask: 'On request', test: 'Open for testing'};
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
  if (!catalog.length) return me.user?.is_admin ? empty('There are no apps yet', 'Upload an APK and it shows up here and in every headset on this server.', h('a.btn', {href: '/developer'}, 'Add an app'))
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
  const pickChannel = async c => {
    try { await api('PUT', '/web/apps/' + a.id + '/channel', {channel: c}); toast(c === 'LIVE' ? 'You get the released version again' : 'You get ' + c + ' builds now'); } catch (e) { toast(e.message); }
    await reload();
  };
  const channels = () => {
    if (a.state !== 'owned' || !a.channels.length) return null;
    const [l, i] = choice('Version you get', {LIVE: 'Released version', ...Object.fromEntries(a.channels.map(c => [c, c + ' test builds']))}, a.channel);
    i.onchange = () => pickChannel(i.value);
    return [l, a.channel !== 'LIVE' && h('p.second', 'To go back to an older version, remove the app from your headset first')];
  };
  const buttons = () => {
    if (a.state === 'soon') return h('button.btn', {disabled: true}, 'Coming soon');
    if (a.state === 'ask') return [h('button.btn', {disabled: a.asked, onclick: act(async () => {
      if (!me.user) return signIn();
      await api('POST', '/web/apps/' + a.id + '/ask'); toast('Asked. You’ll hear when they answer.'); await reload();
    })}, a.asked ? 'Asked for' : 'Ask for it'), h('p.second', 'Its team decides who gets this one')];
    if (a.state === 'test') return [a.channels.map(c => h('button.btn', {onclick: () => pickChannel(c)}, 'Test the ' + c + ' build')), h('p.second', 'This app isn’t in the store yet. Test builds can break.')];
    if (a.state === 'get') return h('button.btn', {onclick: act(async () => {
      if (!me.user) return signIn();
      await api('POST', '/web/apps/' + a.id + '/claim'); toast(a.name + ' is in your library'); await reload();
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
  const text = h('p.prose.cut', a.description || 'No description yet.'), reviews = h('section', h('h2.thin', 'Ratings & reviews'), a.state === 'owned' && myReview(a), a.ratings > 0 ? [
    h('div.scores', h('div', h('strong', a.rating.toFixed(1)), stars(a.rating), h('p', a.ratings + (a.ratings === 1 ? ' rating' : ' ratings') + ', ' + a.reviews.length + (a.reviews.length === 1 ? ' review' : ' reviews'))),
      h('ul', a.scores.map((n, i) => [i + 1, n / a.ratings]).reverse().map(([n, part]) => h('li', {'aria-label': n + ' stars: ' + Math.round(part * 100) + '%'}, String(n), star(true), h('progress', {max: 1, value: part}), Math.round(part * 100) + '%')))),
    a.reviews.map(r => h('article.review', h('header', h('span', {'aria-hidden': 'true'}, [...r.by][0] || '?'), h('div', h('b', r.by), h('span.second', day(r.date)), stars(r.score))), r.title && h('h3', r.title), r.text && h('p.prose', r.text), r.reply && h('div.reply', h('b', 'Reply from ' + (a.developer || 'the developer')), h('p.prose', r.reply))))] : h('p.second', 'No ratings yet'));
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
      a.short && a.short !== a.description && h('div.fact', line('info'), h('p.second', a.short)), buttons(), channels()),
    h('div.about', h('div', jump('About', about), jump('Reviews', reviews), jump('More', details)), about, details, reviews));
}

// myReview lets the reader rate an app they have.
function myReview(a) {
  const old = a.my_review, box = h('div.stack.rate');
  const closed = () => box.replaceChildren(h('div.row', h('button.btn.quiet', {onclick: open}, old ? 'Edit your review' : 'Write a review'), old && h('button.link', {onclick: act(async () => { await api('DELETE', '/web/apps/' + a.id + '/review'); toast('Review deleted'); await reload(); })}, 'Delete it')));
  function open() {
    let n = old?.score || 0;
    const pick = [1, 2, 3, 4, 5].map(i => h('button', {type: 'button', role: 'radio', 'aria-label': i + (i === 1 ? ' star' : ' stars'), onclick: () => { n = i; draw(); }}));
    const draw = () => pick.forEach((b, i) => { b.replaceChildren(star(i < n)); b.setAttribute('aria-checked', String(i + 1 === n)); });
    const [l1, title] = field('Title', {value: old?.title, maxLength: 200}), [l2, text] = field('What was it like?', {value: old?.text, maxLength: 5000}, 'textarea');
    draw();
    box.replaceChildren(form(async () => {
      if (!n) throw Error('Pick a number of stars');
      await api('PUT', '/web/apps/' + a.id + '/review', {stars: n, title: title.value, text: text.value}); toast('Thanks for your review'); await reload();
    }, 'Post review', h('div.pickstars', {role: 'radiogroup', 'aria-label': 'Stars'}, pick), l1, l2));
  }
  closed();
  return box;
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
      const [l3, name] = field('Name others see', {autocomplete: 'nickname'});
      f = form(async () => done(await api('POST', '/web/account', {email: email.value, username: username.value, display_name: name.value, password: pw.value})), 'Create account', l1, l2, l3, pwLabel);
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

function resetPage() {
  const [l, pw] = field('New password', {type: 'password', required: true, minLength: 8, autocomplete: 'new-password'}), code = location.hash.slice(1);
  if (!code) return empty('This link isn’t complete', 'Open it exactly as you got it, or ask for a new one', h('a.btn', {href: '/signin'}, 'Sign in'));
  return h('div.stack.narrow.signin', h('h1', 'Choose a new password'), h('p.second', 'This signs you out everywhere, headsets too'), form(async () => { await api('POST', '/web/reset', {code, password: pw.value}); toast('Password changed. Sign in with it.'); go('/signin', true); }, 'Save', l));
}

function rulesPage() {
  const part = (title, ...what) => h('section.stack', h('h2', title), what.map(w => Array.isArray(w) ? h('ul.points', w.map(x => h('li', x))) : h('p', w))), contact = () => h('a.link', {href: 'https://github.com/drycheetah84/noculus/issues', rel: 'noopener'}, 'the project’s page on GitHub');
  return h('div.sections.page.rules', h('h1', 'Rules and privacy'),
    part('What this is', 'Noculus is a hobby project that lets Quest headsets work without Meta’s servers. Meta didn’t make it, doesn’t approve it and has nothing to do with it. It comes without any guarantee: it can lose data, break or stop.'),
    part('Rules', ['You have to be at least 13 years old.', 'Be decent. No harassment, threats, hate, sexual content or anything illegal.', 'Only upload apps and files that you may share. No pirated games and no copies of Meta’s software.', 'Don’t try to get into other people’s accounts or to slow the server down.'], 'Whoever breaks these can lose their account and what they uploaded.'),
    part('What the server keeps', ['Your e-mail address, username, name, profile, and your password in a form that can’t be read back.', 'Messages, photos, backups and apps that you send or save. They are not end-to-end encrypted, so whoever runs the server could read them.', 'Your headset’s model and serial number, when it was last seen, and what you chose to install.', 'Who you follow and block, parties, achievements and scores.', 'A technical log with the time and kind of requests, to find problems.']),
    part('Calls', 'Sound and pictures pass through the server and aren’t recorded. They are encrypted on the way to and from it.'),
    part('Who gets it', 'Nobody. There are no ads and no trackers, and nothing is sold. Other people see what your privacy settings let them see. The website’s traffic passes through Cloudflare. Some parts of the headset’s own system still talk to Meta.'),
    h('section.stack', h('h2', 'Deleting it'), h('p', 'You can delete your account yourself in the ', h('a.link', {href: '/settings'}, 'settings'), '. That removes everything above right away. Daily backups keep a copy for up to a week.')),
    h('section.stack', h('h2', 'Something here is yours?'), h('p', 'If something on this server belongs to you and shouldn’t be here, say so on ', contact(), ', with a link to it. It gets taken down. To report a person, use the button on their profile.')));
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

try { const [who, all] = await Promise.all([api('GET', '/web/me'), api('GET', '/web/apps')]); Object.assign(me, who); catalog = all.apps; } catch (e) { toast(e.message); }
show();
