// The developer portal: one's own apps, their builds, testers, Store page and
// Platform SDK definitions.
import {h, api, me, go, reload, toast, act, form, day, ago, size, web, picture, icon, line, star, stars, empty, field, choice, check, dialog, ask, picker, send, side, plural} from './core.js';
import {chart} from './chart.js';

const reviewText = a => a.system ? 'System app' : a.published ? 'In the store' : {pending: 'In review', rejected: 'Changes asked for'}[a.review] || 'Not in the store';
const apk = {accept: '.apk,application/vnd.android.package-archive'};
const newApp = quiet => picker('Upload an APK', apk, async (f, progress) => {
  const j = await send(f, '/web/dev/apk', progress);
  toast(j.new ? 'Your app is here. Fill in its page next.' : 'That app is already here, so this became its new version.'); go('/developer/' + j.id);
}, quiet);
export const appRows = apps => h('ul.rank.many', apps.map(a => h('li', h('a', {href: '/developer/' + a.id}, icon(a), h('div', h('b', a.name), h('p.second', a.package), h('p.second', a.version ? 'Version ' + a.version : 'No build yet')), h('span.second.end', reviewText(a))))));

function nameFirst() {
  const [l1, name] = field('Name', {required: true, maxLength: 100}), [l2, pkg] = field('Package name', {required: true, autocapitalize: 'none', spellcheck: false, placeholder: 'com.yourname.game'});
  const d = dialog('New app', h('p.second', 'The package name is the one in your build and can’t change later'), form(async () => { const {id} = await api('POST', '/web/dev/apps', {name: name.value, package: pkg.value.trim()}); d.close(); go('/developer/' + id); }, 'Create app', l1, l2));
}

export async function devPage() {
  const {apps, used, quota} = await api('GET', '/web/dev/apps'), named = h('button.btn.quiet', {onclick: nameFirst}, 'Start without a build');
  if (!apps.length) return h('div.page', h('section.empty', h('h1', 'Put your app on everybody’s headset'), h('p', 'Upload a build, let friends test it, then send it in for review. The name, package and version are read from the APK.'), h('div.row.top', newApp(), named)));
  return h('div.sections.page', h('div.title', h('div', h('h1', 'Your apps'), h('p.second', size(used) + (quota > 0 ? ' of ' + size(quota) : '') + ' used by your builds')), h('div.row.top', named, newApp())), appRows(apps));
}

// ---------- one app ----------

const parts = {
  '': ['Overview', overview], builds: ['Builds', builds], channels: ['Release channels', channels], page: ['Store page', storePage], people: ['Who has it', owners, true], reviews: ['Reviews', reviews],
  achievements: ['Achievements', sdk], leaderboards: ['Leaderboards', sdk], products: ['Add-ons', sdk], destinations: ['Destinations', sdk], team: ['Team', team],
};

export async function devAppPage(id, part = '') {
  const a = await api('GET', '/web/dev/apps/' + encodeURIComponent(id)), base = '/developer/' + a.id, path = '/web/dev/apps/' + a.id;
  a.leads = a.role !== 'developer';
  const [title, page] = parts[part] && (!parts[part][2] || a.leads) ? parts[part] : parts[part = ''];
  document.title = title + ' · ' + a.name + ' · Noculus';
  const all = me.user.is_admin && a.role ? '/manage' : '/developer';
  return side(h('div.stack', h('a.link.row', {href: all}, line('back'), all === '/manage' ? 'All apps' : 'Your apps'), h('div.who', icon(a), h('div', h('b', a.name), h('p.second', reviewText(a))))),
    Object.entries(parts).filter(([, p]) => !p[2] || a.leads).map(([k, [name]]) => [k ? base + '/' + k : base, name]), await page(a, path, part));
}

const missing = {build: ['A build on LIVE', 'builds'], description: ['A description', 'page'], summary: ['A one-line summary', 'page'], icon: ['An icon', 'page'], cover: ['A cover picture', 'page'], screenshots: ['At least one screenshot', 'page']};

function standing(a, path) {
  const base = '/developer/' + a.id, admin = me.user.is_admin, submit = async () => { await api('POST', path + '/submit'); toast('Sent. An admin looks at it and you’ll hear back.'); await reload(); };
  const publish = async () => { await api('POST', '/web/admin/review/' + a.id, {approve: true}); toast('It’s in the store'); await reload(); };
  const back = (title, text, yes) => h('button.btn.quiet', {onclick: () => ask(title, text, yes, async () => { await api('DELETE', path + '/submit'); await reload(); })}, yes);
  if (a.system) return h('section.panel.stack', h('h2', 'Part of the system'), h('p', 'Headsets install its LIVE build by themselves, between system updates'));
  if (a.published) return h('section.panel.stack', h('h2', 'In the store'), h('p', 'New builds on LIVE reach everybody who has the app without another review'), a.leads && h('div.row', h('a.btn.quiet', {href: '/store/' + a.id}, 'View page'), back('Take ' + a.name + ' out of the store?', 'People who have it keep it. To bring it back it has to go through review again.', 'Take it out')));
  if (a.review === 'pending') return h('section.panel.stack', h('h2', 'In review'), h('p', 'An admin tries the app before it goes into the store. You can still change its page and builds.'), h('div.row', admin && h('a.btn', {href: '/manage/review'}, 'Review it'), a.leads && back('Take it back from review?', 'You can send it again any time.', 'Take it back')));
  return h('section.panel.stack', h('h2', a.missing.length ? 'Before it can go into the store' : 'Ready for the store'), a.review === 'rejected' && h('div.reply', h('b', 'What the reviewer asked for'), h('p.prose', a.review_note)),
    h('ul.todo', Object.entries(missing).map(([k, [text, to]]) => { const done = !a.missing.includes(k); return h('li' + (done ? '.done' : ''), h('span.tick', done && line('check')), done ? h('span', text, h('span.sr', ', done')) : h('a', {href: base + '/' + to}, text)); })),
    a.leads && h('div.row', admin ? h('button.btn', {disabled: a.missing.includes('build'), onclick: act(publish)}, 'Put it in the store') : h('button.btn', {disabled: a.missing.length > 0, onclick: act(submit)}, 'Send for review')));
}

async function overview(a, path) {
  const {stats: s, ratings, rating} = await api('GET', path + '/stats');
  const figure = (value, name, under) => h('div', h('dt', name), h('dd', value), h('p.second', under));
  return [h('h1.sr', a.name), standing(a, path),
    h('dl.figures', figure(s.owners.toLocaleString(), 'People who have it', '+' + s.new_owners.reduce((n, d) => n + d.count, 0) + ' in 30 days'), figure(s.players.toLocaleString(), 'Players', 'in 30 days'), figure(s.launches.toLocaleString(), 'Launches', 'in 30 days'), figure(ratings ? rating.toFixed(1) : '–', 'Rating', ratings ? 'from ' + plural(ratings, 'rating') : 'No ratings yet')),
    h('section.stack', h('h2', 'Players per day'), chart(s.daily_players, 'player')),
    a.leads && !a.published && !a.system && h('div', h('button.link', {onclick: () => ask('Delete ' + a.name + '?', 'Its builds, testers, achievements and page are deleted for good. Its package name becomes free again.', 'Delete app', async () => { await api('DELETE', path); go('/developer'); })}, 'Delete this app'))];
}

// ---------- builds and channels ----------

const names = a => Object.fromEntries(a.channels.map(c => [c.name, c.name]));
function uploadBuild(a, path) {
  const [l1, channel] = choice('Put it on', {'': 'No channel yet', ...names(a)}, a.channels.some(c => c.name === 'ALPHA') ? 'ALPHA' : ''), [l2, notes] = field('What changed (only your team sees this)', {maxLength: 2000}, 'textarea');
  if (!a.leads) channel.querySelector('[value=LIVE]').remove();
  const d = dialog('Upload a build', h('div.stack.narrow', l1, l2, picker('Pick the APK', apk, async (f, progress) => { const j = await send(f, path + '/builds?channel=' + encodeURIComponent(channel.value) + '&notes=' + encodeURIComponent(notes.value), progress); d.close(); toast('Version ' + j.version + ' is up'); await reload(); })));
}
// fits lists the channels a build can go to: headsets only install newer versions.
const fits = (a, b) => a.channels.filter(c => !b.channels.includes(c.name) && (a.leads || c.name !== 'LIVE') && !(a.builds.find(x => x.id === c.build)?.code > b.code));
function promote(a, path, b) {
  const open = fits(a, b);
  const [l, channel] = choice('Channel', Object.fromEntries(open.map(c => [c.name, c.name])));
  const d = dialog('Release version ' + b.version, h('p.second', 'Everybody on the channel gets this build with their next update'), form(async () => { await api('PATCH', path + '/channels/' + channel.value, {build: b.id}); d.close(); toast(b.version + ' is on ' + channel.value); await reload(); }, 'Release', l));
  channel.selectedIndex = channel.options.length - 1;
}

function builds(a, path) {
  const upload = h('button.btn', {onclick: () => uploadBuild(a, path)}, line('plus'), 'Upload a build');
  if (!a.builds.length) return empty('No builds yet', 'Upload an APK signed with your own key. Keep the key: headsets only update an app when the next build has the same one.', upload);
  const addFile = b => { const d = dialog('Files for version ' + b.version, h('p.second', 'The headset downloads these together with the app. An .obb is put where Android expects it.'), b.files.length > 0 && h('ul.lines', b.files.map(f => h('li', h('span', f.name), h('span.second', size(f.size))))), picker('Add a file', {}, async (f, progress) => { await send(f, path + '/builds/' + b.id + '/files?name=' + encodeURIComponent(f.name), progress); d.close(); toast(f.name + ' added'); await reload(); })); };
  return [h('div.title', h('h1', 'Builds'), upload), h('ul.builds', a.builds.map(b => h('li', h('div', h('b', b.version), h('span.second', 'Code ' + b.code), b.channels.map(c => h('span.tag' + (c === 'LIVE' ? '.live' : ''), c))),
      h('p.second', [size(b.size), day(b.at), b.by, b.files.length > 0 && plural(b.files.length, 'more file')].filter(Boolean).join(' • ')), b.notes && h('p.prose', b.notes),
      h('div.row', fits(a, b).length > 0 && h('button.link', {onclick: () => promote(a, path, b)}, 'Release'), h('a.link', {href: b.download, download: ''}, 'Download'), h('button.link', {onclick: () => addFile(b)}, 'Files'),
        a.leads && !b.channels.length && h('button.link', {onclick: () => ask('Delete version ' + b.version + '?', 'No channel uses it. You can’t get it back from here.', 'Delete', async () => { await api('DELETE', path + '/builds/' + b.id); await reload(); })}, 'Delete')))))];
}

const about = {LIVE: 'Everybody who has the app', RC: 'For the build you’re about to release', BETA: 'For wider testing', ALPHA: 'For early testing'};
async function channels(a, path) {
  const testers = Object.fromEntries(await Promise.all(a.channels.slice(1).map(async c => [c.name, (await api('GET', path + '/channels/' + c.name + '/testers')).testers])));
  const add = () => { const [l, n] = field('Name', {required: true, maxLength: 30, placeholder: 'FRIENDS'}); const d = dialog('New channel', form(async () => { await api('POST', path + '/channels', {name: n.value}); d.close(); await reload(); }, 'Create channel', l)); };
  const link = location.origin + '/store/' + a.id;
  const one = c => {
    const b = a.builds.find(b => b.id === c.build), at = path + '/channels/' + c.name, live = c.name === 'LIVE';
    const [pubL, pub] = check('Open to everybody', c.public), who = h('input', {'aria-label': 'Username', placeholder: 'Username', required: true, autocapitalize: 'none'});
    pub.disabled = !a.leads; pub.onchange = async () => { pub.disabled = true; try { await api('PATCH', at, {public: pub.checked}); } catch (e) { toast(e.message); } await reload(); };
    return h('section.panel.stack', h('div.title', h('div', h('h2', c.name), h('p.second', about[c.name] || 'Your own channel')), h('div.build', b ? [h('b', b.version), h('p.second', 'Code ' + b.code + ' • ' + day(b.at))] : h('p.second', 'No build yet'))),
      !live && [h('div', pubL, c.public && h('p.second', 'Anybody who opens ', h('a.text', {href: '/store/' + a.id}, link.replace(/^https?:\/\//, '')), ' can join')),
        testers[c.name].length > 0 && h('ul.lines', testers[c.name].map(t => h('li', h('a', {href: '/people/' + t.username}, h('b', t.name), h('span.second', ' @' + t.username)), h('div.row', h('span.second', t.state === 'invited' ? 'Invited' : 'Testing'), a.leads && h('button.link', {onclick: act(async () => { await api('DELETE', at + '/testers/' + t.username); await reload(); })}, 'Remove'))))),
        a.leads && h('form.inline', {onsubmit: async ev => { ev.preventDefault(); try { await api('PUT', at + '/testers/' + encodeURIComponent(who.value.trim().replace(/^@/, ''))); toast('Invited. They start once they accept.'); await reload(); } catch (e) { toast(e.message); } }}, who, h('button.btn.small.quiet', 'Invite')),
        a.leads && c.own && h('div', h('button.link', {onclick: () => ask('Delete ' + c.name + '?', 'Its testers get the LIVE build again.', 'Delete channel', async () => { await api('DELETE', at); await reload(); })}, 'Delete channel'))]);
  };
  return [h('div.title', h('div', h('h1', 'Release channels'), h('p.second', 'Testers get a channel’s newest build in place of the one on LIVE')), a.leads && h('button.btn.quiet', {onclick: add}, 'New channel')), a.channels.map(one)];
}

// ---------- store page ----------

const upload = async f => (await api('POST', '/web/dev/images', f)).url;
// slot shows a picture with a button to change it.
function slot(name, value, shape) {
  const box = h('div.box'), out = {value: value || ''}, draw = () => box.replaceChildren(picture('', out.value, name) || h('span', shape));
  const f = h('input', {type: 'file', accept: 'image/png,image/jpeg', 'aria-label': 'Upload: ' + name, onchange: async () => {
    if (!f.files[0]) return;
    try { out.value = await upload(f.files[0]); draw(); toast('Uploaded. Save to use it.'); } catch (e) { toast(e.message); }
    f.value = '';
  }});
  draw();
  return [h('div.slot', h('span.second', name), box, h('div', h('span.btn.small.quiet.pick', 'Upload', f))), out];
}
function screenshots(list) {
  const out = h('ul.shots'), f = h('input', {type: 'file', multiple: true, accept: 'image/png,image/jpeg', 'aria-label': 'Upload screenshots', onchange: async () => {
    try { for (const x of [...f.files]) { list.push(await upload(x)); draw(); } toast('Uploaded. Save to use them.'); } catch (e) { toast(e.message); }
    f.value = '';
  }});
  const draw = () => { out.hidden = !list.length; out.replaceChildren(...list.map((u, i) => h('li', h('img', {src: u, alt: 'Screenshot ' + (i + 1)}), h('button', {type: 'button', 'aria-label': 'Remove screenshot ' + (i + 1), onclick: () => { list.splice(i, 1); draw(); }}, line('x'))))); };
  draw();
  return h('div.slot', h('span.second', 'Screenshots, 16 by 9'), out, h('div', h('span.btn.small.quiet.pick', 'Upload screenshots', f)));
}

function storePage(a, path) {
  const p = a.page, [nameL, name] = field('Name', {value: p.name, required: true, maxLength: 100}), [devL, dev] = field('Made by', {value: p.developer, maxLength: 100}), [catL, cat] = field('Category', {value: p.category, maxLength: 100}), [shortL, short] = field('One-line summary', {value: p.short_description, maxLength: 200}), [descL, desc] = field('Description', {value: p.description, maxLength: 10000}, 'textarea');
  const [iconL, ico] = slot('Icon', p.icon, '512 × 512'), [heroL, hero] = slot('Cover', p.hero, '16 by 9'), shots = (p.screenshots || []).filter(web);
  const links = Object.entries({website_url: 'Website', support_url: 'Support', privacy_policy_url: 'Privacy policy', terms_url: 'Terms of service'}).map(([k, n]) => [k, ...field(n, {type: 'url', value: p[k], placeholder: 'https://'})]);
  const [freeL, free] = check('Anybody can get it', p.free), [soonL, soon] = check('Coming soon', p.coming_soon), [earlyL, early] = check('Early access', p.early_access);
  const msg = h('p.bad', {role: 'alert', hidden: true}), save = h('button.btn', 'Save');
  return h('form.sections', {onsubmit: async ev => {
    ev.preventDefault(); save.disabled = true; msg.hidden = true;
    try {
      await api('PATCH', path, {name: name.value, developer: dev.value, category: cat.value, short_description: short.value, description: desc.value, icon: ico.value, hero: hero.value, screenshots: shots, free: free.checked, coming_soon: soon.checked, early_access: early.checked, ...Object.fromEntries(links.map(([k, , i]) => [k, i.value]))});
      toast('Saved'); await reload();
    } catch (e) { msg.textContent = e.message; msg.hidden = false; save.disabled = false; }
  }}, h('fieldset.sections', {disabled: !a.leads}, h('div.title', h('h1', 'Store page'), h('a.btn.quiet', {href: '/store/' + a.id}, 'View page')), !a.leads && h('p.second', 'Owners and admins of the team can change this'),
    h('section.stack', h('div.pair', nameL, devL), h('div.pair', catL, shortL), descL), h('section.stack', h('h2', 'Pictures'), h('div.pics', iconL, heroL), screenshots(shots)),
    h('section', h('h2', 'Who can get it'), h('div', freeL, h('p.second.under-check', 'Otherwise people ask and your team decides')), soonL, earlyL), h('section.stack', h('h2', 'Links'), h('div.pair', links.map(l => l[1]))), a.leads && h('div.save', save, msg)));
}

// ---------- people, reviews and team ----------

async function owners(a, path) {
  const {owners: l, requests} = await api('GET', path + '/people'), who = h('input', {'aria-label': 'Username', placeholder: 'Username', required: true, autocapitalize: 'none'});
  const give = async n => { await api('PUT', path + '/people/' + encodeURIComponent(n.trim().replace(/^@/, ''))); toast('It’s in their library'); await reload(); }, take = p => act(async () => { await api('DELETE', path + '/people/' + p.username); await reload(); });
  const row = (p, ...b) => h('li', h('a', {href: '/people/' + p.username}, h('b', p.name), h('span.second', ' @' + p.username)), h('div.row', b));
  return [h('h1', 'Who has it'), requests.length > 0 && h('section', h('h2', 'Asked for it'), h('ul.lines', requests.map(p => row(p, h('button.btn.small', {onclick: act(() => give(p.username))}, 'Give it'), h('button.btn.small.quiet', {onclick: take(p)}, 'Decline'))))),
    (a.published || me.user.is_admin) && h('form.inline', {onsubmit: async ev => { ev.preventDefault(); try { await give(who.value); } catch (e) { toast(e.message); } }}, who, h('button.btn.small.quiet', 'Give it')),
    l.length ? h('ul.lines', l.map(p => row(p, h('button.link', {onclick: () => ask('Take ' + a.name + ' from ' + p.name + '?', 'It leaves their library. A copy that is installed stays on their headset.', 'Take it back', async () => { await api('DELETE', path + '/people/' + p.username); await reload(); })}, 'Take back')))) : h('p.none', 'Nobody yet')];
}

async function reviews(a, path) {
  const {reviews: l} = await api('GET', path + '/reviews');
  if (!l.length) return empty('No reviews yet', 'People who have the app can rate it on its page and in the headset');
  const reply = r => { const [t, i] = field('Your reply', {value: r.reply, maxLength: 5000}, 'textarea'); const d = dialog('Reply to ' + r.by, form(async () => { await api('PUT', path + '/reviews/' + encodeURIComponent(r.id) + '/reply', {text: i.value}); d.close(); toast(i.value.trim() ? 'Everybody can see your reply' : 'Reply removed'); await reload(); }, 'Save', t)); };
  return [h('h1', 'Reviews'), h('div', l.map(r => h('article.review', h('div', stars(r.score), h('p.second', r.by + ' • ' + day(r.date))), r.title && h('h3', r.title), r.text && h('p.prose', r.text), r.reply && h('div.reply', h('b', 'Your reply'), h('p.prose', r.reply)), a.leads && h('div', h('button.link', {onclick: () => reply(r)}, r.reply ? 'Edit reply' : 'Reply')))))];
}

const roles = {owner: 'Owner', admin: 'Admin', developer: 'Developer'};
async function team(a, path) {
  const {team: l} = await api('GET', path + '/team'), owner = a.role === 'owner';
  const add = () => { const [l1, n] = field('Username', {required: true, autocapitalize: 'none'}), [l2, r] = choice('Role', roles, 'developer'); const d = dialog('Add somebody', form(async () => { await api('PUT', path + '/team/' + encodeURIComponent(n.value.trim().replace(/^@/, '')), {role: r.value}); d.close(); await reload(); }, 'Add', l1, l2)); };
  return [h('div.title', h('div', h('h1', 'Team'), h('p.second', 'Developers upload builds and use test channels. Admins also release to LIVE and edit the page. Owners manage the team.')), owner && h('button.btn.quiet', {onclick: add}, 'Add somebody')),
    l.length ? h('ul.lines', l.map(p => {
      const [, r] = choice('', roles, p.role); r.setAttribute('aria-label', 'Role of ' + p.name);
      r.onchange = async () => { try { await api('PUT', path + '/team/' + p.username, {role: r.value}); } catch (e) { toast(e.message); } await reload(); };
      return h('li', h('a', {href: '/people/' + p.username}, h('b', p.name), h('span.second', ' @' + p.username + (p.you ? ', you' : ''))), h('div.row', owner ? r : h('span.second', roles[p.role]), p.role !== 'owner' && (owner || p.you) && h('button.link', {onclick: () => ask(p.you ? 'Leave the team?' : 'Remove ' + p.name + '?', 'An owner can add them again.', p.you ? 'Leave' : 'Remove', async () => { await api('DELETE', path + '/team/' + p.username); p.you ? go('/developer') : await reload(); })}, p.you ? 'Leave' : 'Remove')));
    })) : h('p.none', 'Nobody is on the team')];
}

// ---------- platform SDK ----------

const kinds = {
  achievements: {name: 'Achievements', one: 'achievement', key: 'api_name', none: 'Your app unlocks these through the Platform SDK and the headset shows them', title: x => x.title || x.api_name, text: x => ({SIMPLE: 'Unlocked at once', COUNT: 'Counts to ' + x.target, BITFIELD: x.target + ' of ' + x.bitfield_length + ' parts'})[x.type],
    fields: [['title', 'Title'], ['description', 'Description'], ['type', 'Kind', {SIMPLE: 'Unlocked at once', COUNT: 'Counts up to a number', BITFIELD: 'Collects different parts'}], ['target', 'Number needed', 0], ['bitfield_length', 'Number of parts', 0]]},
  leaderboards: {name: 'Leaderboards', one: 'leaderboard', key: 'api_name', none: 'Your app sends scores through the Platform SDK and ranks players with them', title: x => x.api_name, text: x => x.lower_is_better ? 'Lowest score wins' : 'Highest score wins', fields: [['lower_is_better', 'The lowest score wins', false], ['destination', 'Destination it opens']]},
  products: {name: 'Add-ons', one: 'add-on', key: 'sku', none: 'Things people get inside your app. Nothing costs money here, so every price is zero.', title: x => x.name || x.sku, text: x => ({CONSUMABLE: 'Used up', DURABLE: 'Kept for good', SUBSCRIPTION: 'Subscription'})[x.type], fields: [['name', 'Name'], ['description', 'Description'], ['type', 'Kind', {DURABLE: 'Kept for good', CONSUMABLE: 'Used up and bought again', SUBSCRIPTION: 'Subscription'}]]},
  destinations: {name: 'Destinations', one: 'destination', key: 'api_name', none: 'Places inside your app that friends can join each other in', title: x => x.display_name || x.api_name, text: x => x.deeplink_message, fields: [['display_name', 'Name'], ['deeplink_message', 'Deeplink message']]},
};
async function sdk(a, path, kind) {
  const k = kinds[kind], at = path + '/sdk/' + kind, l = (await api('GET', at))[kind] || [];
  const edit = x => {
    const [l1, key] = field(k.key === 'sku' ? 'SKU' : 'API name', {required: true, maxLength: 200, pattern: '[^\\/]+', value: x?.[k.key], readOnly: !!x, spellcheck: false, autocapitalize: 'none'});
    const inputs = k.fields.map(([f, name, type]) => {
      const v = x?.[f], [l, i] = type === false ? check(name, v) : typeof type === 'object' ? choice(name, type, v || Object.keys(type)[0]) : type === 0 ? field(name, {type: 'number', min: 0, value: v || ''}) : field(name, {value: v});
      return {f, l, get: () => type === false ? i.checked : type === 0 ? Number(i.value) || 0 : i.value, i};
    });
    const type = inputs.find(i => i.f === 'type')?.i, fit = () => { for (const i of inputs) { if (i.f === 'target') i.l.hidden = type.value === 'SIMPLE'; if (i.f === 'bitfield_length') i.l.hidden = type.value !== 'BITFIELD'; } };
    if (kind === 'achievements') { type.onchange = fit; fit(); }
    const d = dialog(x ? k.title(x) : 'New ' + k.one, form(async () => {
      const {app_id, id, ...old} = x || {};
      await api('PUT', at + '/' + encodeURIComponent(key.value.trim()), {...old, ...Object.fromEntries(inputs.map(i => [i.f, i.l.hidden ? 0 : i.get()]))}); d.close(); toast('Saved'); await reload();
    }, 'Save', l1, inputs.map(i => i.l)));
  };
  const add = h('button.btn' + (l.length ? '.quiet' : ''), {onclick: () => edit()}, 'New ' + k.one);
  if (!l.length) return empty('No ' + k.name.toLowerCase() + ' yet', k.none, add);
  return [h('div.title', h('h1', k.name), add), h('ul.lines', l.map(x => h('li', h('div', h('b', k.title(x)), h('p.second', h('span.mono', x[k.key]), k.text(x) && ' • ' + k.text(x))), h('div.row', h('button.link', {onclick: () => edit(x)}, 'Edit'),
    h('button.link', {onclick: () => ask('Delete ' + k.title(x) + '?', 'What players did with it is deleted too.', 'Delete', async () => { await api('DELETE', at + '/' + encodeURIComponent(x[k.key])); await reload(); })}, 'Delete')))))];
}
