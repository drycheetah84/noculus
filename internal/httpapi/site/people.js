// People, parties, messages and notifications.
import {calling, startCall} from './call.js';
import {h, api, me, go, reload, toast, act, form, day, time, ago, plural, icon, line, avatar, field, dialog, ask, empty} from './core.js';

const to = p => '/people/' + encodeURIComponent(p.username);
const relate = (p, what) => api('POST', '/web' + to(p) + '/' + what);
// step is a button that changes how the reader stands to somebody.
const step = (p, text, what, quiet = true, said) => h('button.btn.small' + (quiet ? '.quiet' : ''), {onclick: act(async () => { await relate(p, what); if (said) toast(said); await reload(); })}, text);

function follow(p) {
  switch (p.you) {
    case 'self': return null;
    case 'blocked': return step(p, 'Unblock', 'unblock');
    case 'friends': case 'following': return h('button.btn.small.quiet', {onclick: () => ask('Unfollow ' + p.name + '?', p.private ? 'Their profile is private, so you’d have to ask again later.' : 'You can follow them again any time.', 'Unfollow', async () => { await relate(p, 'unfollow'); await reload(); })}, p.you === 'friends' ? 'Friends' : 'Following');
    case 'requested': return step(p, 'Requested', 'unfollow', true, 'Request taken back');
  }
  return step(p, p.follows_you ? 'Follow back' : 'Follow', 'follow', false);
}

const person = (p, ...buttons) => h('li', h('a', {href: to(p)}, h('span.face', avatar(p), p.online && h('span.on', {title: 'Online'})), h('div', h('b', p.name), h('p.second', '@' + p.username + (p.online ? ' • ' + (p.activity || 'Online') : '')))), h('div.row', buttons));
const list = (people, none, buttons = p => [follow(p)]) => people.length ? h('ul.persons', people.map(p => person(p, ...buttons(p)))) : h('p.none', none);

export async function peoplePage() {
  const at = new URLSearchParams(location.search), q = (at.get('q') || '').trim(), tab = at.get('tab') || 'friends';
  const [all, party, found] = await Promise.all([api('GET', '/web/people'), api('GET', '/web/party'), q && api('GET', '/web/people?q=' + encodeURIComponent(q))]);
  const search = h('input', {type: 'search', placeholder: 'Search by name or username', 'aria-label': 'Search people'});
  search.value = q;
  const tabs = {friends: ['Friends', 'Nobody yet. You’re friends once you follow each other.'], following: ['Following', 'You don’t follow anybody yet'], followers: ['Followers', 'Nobody follows you yet'], requested: ['Asked', 'No open requests'], blocked: ['Blocked', 'You haven’t blocked anybody']};
  const shown = tabs[tab] ? tab : 'friends';
  const buttons = p => shown === 'followers' ? [follow(p), h('button.link', {onclick: () => ask('Remove ' + p.name + '?', 'They stop following you and aren’t told.', 'Remove', async () => { await relate(p, 'remove'); await reload(); })}, 'Remove')] : shown === 'friends' ? [inviteButton(p), follow(p)] : [follow(p)];
  return h('div.sections.page', h('div.title', h('h1', 'People'), h('form.seek', {role: 'search', onsubmit: ev => { ev.preventDefault(); go(search.value.trim() ? '/people?q=' + encodeURIComponent(search.value.trim()) : '/people'); }}, line('search'), search)),
    q ? h('section', h('div.head', h('h2', 'Results'), h('a', {href: '/people'}, 'Clear')), list(found.people, 'Nobody by that name. Some people don’t show up in searches.')) : [
      all.requests.length > 0 && h('section', h('h2', 'Want to follow you'), list(all.requests, '', p => [step(p, 'Accept', 'accept', false), step(p, 'Decline', 'decline')])),
      partyPanel(party),
      h('section', h('div.tabs.plain', Object.entries(tabs).filter(([k]) => k in {friends: 1, following: 1, followers: 1} || all[k].length || k === shown).map(([k, [name]]) => h('a', {href: '/people?tab=' + k, 'aria-current': k === shown ? 'page' : null}, name, all[k].length > 0 && h('span.second', ' ' + all[k].length)))), list(all[shown], tabs[shown][1], buttons)),
      shown === 'friends' && all.suggested.length > 0 && h('section', h('h2', 'You may know'), list(all.suggested.slice(0, 8), '', p => [follow(p), h('button.round', {'aria-label': 'Don’t suggest ' + p.name, title: 'Don’t suggest', onclick: act(async () => { await relate(p, 'hide'); await reload(); })}, line('x'))]))]);
}

// ---------- party ----------

const inviteButton = p => h('button.btn.small.quiet', {onclick: act(async () => { await api('POST', '/web/party/invite/' + encodeURIComponent(p.username)); toast(p.name + ' is invited to your party'); await reload(); })}, 'Invite to party');

function partyPanel({current: c, invited}) {
  const join = p => act(async () => { await api('POST', '/api/v1/parties/' + p.id + '/join'); toast('You’re in the party. Your headset connects when you put it on.'); await reload(); });
  if (!c && !invited.length) return null;
  return h('section.panel.stack', h('h2', 'Party'),
    invited.map(p => h('div.title', h('p', (p.by ? p.by.name : 'Somebody') + ' invites you to a party of ' + p.people.length), h('div.row', h('button.btn.small', {onclick: join(p)}, 'Join'), h('button.btn.small.quiet', {onclick: act(async () => { await api('DELETE', '/web/party/invited/' + p.id); await reload(); })}, 'Decline')))),
    c && [h('ul.persons', c.people.map(p => person(p, h('span.second', p.you === 'self' ? 'You' : ''))), c.invited.map(p => person(p, h('span.second', 'Invited')))),
      h('div.row', h('a.btn.small.quiet', {href: '/chats/' + c.chat}, 'Party chat'),
        c.leads && h('button.btn.small.quiet', {onclick: act(async () => { await api('PATCH', '/web/party', {open: !c.open}); toast(c.open ? 'Only invited people can join now' : 'Everybody can join now'); await reload(); })}, c.open ? 'Close to invited people' : 'Open to everybody'),
        h('button.btn.small.quiet', {onclick: act(async () => { await api('POST', '/api/v1/party/leave'); await reload(); })}, 'Leave'))]);
}

// ---------- one person ----------

export async function personPage(name) {
  const p = await api('GET', '/web/people/' + encodeURIComponent(name)), blocked = p.you === 'blocked';
  document.title = p.name + ' · Noculus';
  const people = (title, l) => () => dialog(title, l.length ? h('ul.persons', l.map(x => person(x))) : h('p.second', 'Nobody yet'));
  const count = (n, one, many, l) => p.lists ? h('button.under', {onclick: people(many[0].toUpperCase() + many.slice(1), l)}, plural(n, one, many)) : h('span', plural(n, one, many));
  const report = () => {
    const [l, text] = field('What happened?', {required: true, maxLength: 2000}, 'textarea');
    const d = dialog('Report ' + p.name, form(async () => { await api('POST', '/web' + to(p) + '/report', {reason: text.value}); d.close(); toast('Reported. An admin reads it.'); }, 'Send', l));
  };
  return h('div.sections.page', h('section.profile', avatar(p, true), h('div.stack', h('div', h('h1', p.name), h('p.second', '@' + p.username + (p.follows_you && p.you !== 'self' ? ' • Follows you' : ''))),
      p.biography && h('p.prose', p.biography), !blocked && h('p.row.counts', count(p.followers, 'follower', 'followers', p.follower_list), count(p.following, 'person followed', 'people followed', p.following_list)),
      h('p.second', p.online ? p.activity || 'Online now' : 'Here since ' + day(p.joined)),
      h('div.row', p.you === 'self' ? h('a.btn.quiet', {href: '/settings'}, 'Edit profile') : [follow(p), !blocked && [h('button.btn.small.quiet', {onclick: act(async () => go('/chats/' + (await api('POST', '/web/chats', {people: [p.username]})).id))}, 'Message'), inviteButton(p)]]))),
    p.apps.length > 0 && h('section.stack', h('h2', 'You both have'), h('ul.icons', p.apps.map(a => h('li', h('a', {href: '/store/' + a.id}, icon(a), h('span', a.name)))))),
    p.you !== 'self' && h('div.row', !blocked && h('button.link', {onclick: () => ask('Block ' + p.name + '?', 'You won’t see or hear from each other, here or in the headset. They aren’t told.', 'Block', async () => { await relate(p, 'block'); await reload(); })}, 'Block'), h('button.link', {onclick: report}, 'Report')));
}

// ---------- messages ----------

// shown is a voice message, picture or other file in a chat.
const shown = f => f.kind === 'audio' ? h('audio', {controls: '', preload: 'metadata', src: f.url}) :
  f.kind === 'video' ? h('video', {controls: '', preload: 'metadata', src: f.url}) :
  f.kind === 'image' ? h('a', {href: f.url, target: '_blank'}, h('img', {src: f.url, alt: 'Picture', loading: 'lazy'})) :
  h('a', {href: f.url}, f.name || 'File');

export async function chatsPage(id) {
  const [{chats}, chat] = await Promise.all([api('GET', '/web/chats'), id && api('GET', '/web/chats/' + encodeURIComponent(id))]);
  const face = c => c.direct ? avatar({name: c.name, photo: c.picture}) : h('span.avatar', line('user'));
  const rows = chats.map(c => h('li', h('a', {href: '/chats/' + c.id, 'aria-current': c.id === id ? 'page' : null}, face(c), h('div', h('b', c.name), h('p' + (c.unread && c.id !== id ? '.fresh' : '.second'), (c.mine ? 'You: ' : '') + (c.last || 'No messages yet'))), h('span.second', ago(c.at)))));
  const start = h('button.btn.small.quiet', {onclick: act(newChat)}, line('plus'), 'New');
  if (!chats.length && !chat) return h('div.page', h('section.empty', h('h1', 'No messages yet'), h('p', 'Write to somebody here and it shows up in their headset too.'), h('div.row', h('button.btn', {onclick: act(newChat)}, 'New message'))));
  return h('div.chats' + (chat ? '.open' : ''), h('section', h('div.title', h('h1', 'Messages'), start), h('ul.persons.threads', rows)), chat ? thread(id, chat, face) : h('p.none', 'Pick a conversation'));
}

async function newChat() {
  const all = await api('GET', '/web/people'), seen = new Set(), known = [...all.friends, ...all.following, ...all.followers].filter(p => !seen.has(p.id) && seen.add(p.id)), picked = new Set();
  if (!known.length) return go('/people');
  const [l, name] = field('Name of the group', {maxLength: 100}); l.hidden = true;
  const d = dialog('New message', form(async () => { const {id} = await api('POST', '/web/chats', {people: [...picked], name: picked.size > 1 ? name.value : ''}); d.close(); go('/chats/' + id); }, 'Start',
    h('ul.persons.pickers', known.map(p => { const i = h('input', {type: 'checkbox', onchange: () => { i.checked ? picked.add(p.username) : picked.delete(p.username); l.hidden = picked.size < 2; }}); return h('li', h('label', i, avatar(p), h('b', p.name))); })), l));
}

function thread(id, chat, face) {
  const log = h('div.log', {role: 'log', 'aria-label': 'Messages', tabIndex: 0}), who = Object.fromEntries(chat.people.map(p => [p.id, p])), text = h('textarea', {rows: 1, placeholder: 'Message', 'aria-label': 'Message', maxLength: 5000});
  let last = 0, before = null, asking = false;
  const add = ms => {
    const end = log.scrollHeight - log.scrollTop - log.clientHeight < 80;
    for (const m of ms) {
      if (m.id <= last) continue;
      const p = who[m.sender_id], mine = p?.you === 'self', fresh = !before || new Date(m.created_at) - new Date(before.created_at) > 3600e3;
      if (fresh) log.append(h('p.when', day(m.created_at) === day(new Date()) ? time(m.created_at) : day(m.created_at) + ', ' + time(m.created_at)));
      if (!mine && !chat.direct && (fresh || before.sender_id !== m.sender_id)) log.append(h('p.by', p?.name || 'Former member'));
      log.append(h('p.say' + (mine ? '.mine' : ''), {title: time(m.created_at)}, m.files ? m.files.map(shown) : m.body || 'Sticker'));
      last = m.id; before = m;
      document.querySelector('.threads [aria-current] p')?.replaceChildren((mine ? 'You: ' : '') + (m.body || 'Sticker'));
    }
    if (end) log.scrollTop = log.scrollHeight;
  };
  const poll = async () => {
    if (asking) return;
    asking = true;
    try { const r = await api('GET', '/web/chats/' + id + '?after=' + last); add(r.messages); ring(r); } catch { }
    asking = false;
  };
  const timer = setInterval(() => { if (!log.isConnected) clearInterval(timer); else if (!document.hidden) poll(); }, 3000);
  const say = async () => {
    const t = text.value; if (!t.trim()) return;
    text.value = ''; grow();
    try { await api('POST', '/web/chats/' + id, {text: t}); await poll(); log.scrollTop = log.scrollHeight; } catch (e) { text.value = t; toast(e.message); }
  };
  // Who is in the call, and the way in.
  const join = h('button.btn.small.quiet', {onclick: act(async () => { await startCall(id, chat.name, chat.people); ring(chat); })}, 'Call'), there = h('p.incall', {role: 'status', hidden: true});
  const ring = r => {
    chat.in_call = r.in_call || [];
    const on = calling(id), n = chat.in_call;
    join.hidden = on || !r.calls || chat.closed; join.textContent = n.length ? 'Join call' : 'Call'; join.classList.toggle('quiet', !n.length);
    there.hidden = on || !n.length; there.textContent = n.length ? (n.length > 2 ? n[0] + ' and ' + (n.length - 1) + ' others are' : n.join(' and ') + (n.length > 1 ? ' are' : ' is')) + ' in a call' : '';
  };
  const ended = () => log.isConnected ? poll() : document.removeEventListener('callend', ended);
  document.addEventListener('callend', ended);
  ring(chat);
  const grow = () => { text.style.height = 'auto'; text.style.height = Math.min(text.scrollHeight + 2, 160) + 'px'; };
  text.oninput = grow;
  text.onkeydown = ev => { if (ev.key === 'Enter' && !ev.shiftKey && !ev.isComposing) { ev.preventDefault(); say(); } };
  queueMicrotask(() => requestAnimationFrame(() => { add(chat.messages); log.scrollTop = log.scrollHeight; }));
  const other = chat.direct && chat.people.find(p => p.you !== 'self');
  return h('section.thread', h('div.top', h('a.round.backlink', {href: '/chats', 'aria-label': 'All messages'}, line('back')), face(chat), h('h2', other ? h('a', {href: to(other)}, chat.name) : chat.name),
      !chat.direct && [h('button.link', {onclick: () => dialog('In this group', h('ul.persons', chat.people.map(p => person(p))))}, plural(chat.people.length, 'person', 'people')), h('button.link', {onclick: () => ask('Leave ' + chat.name + '?', 'Somebody in the group has to add you again if you want to come back.', 'Leave', async () => { await api('DELETE', '/web/chats/' + id); go('/chats'); })}, 'Leave')], join),
    there, log, chat.closed ? h('p.none', 'You can’t write to each other any more') : h('form.write', {onsubmit: ev => { ev.preventDefault(); say(); }}, text, h('button.round.send', {'aria-label': 'Send'}, line('send'))));
}

// ---------- notifications ----------

export async function notificationsPage() {
  const n = await api('GET', '/web/notifications');
  if (n.new) api('POST', '/web/notifications/read').catch(() => {});
  if (!n.notifications.length && !n.tests.length && !n.follow_requests) return h('div.page', empty('Nothing new', 'Test invitations, replies and requests show up here'));
  return h('div.sections.page', h('h1', 'Notifications'),
    n.tests.length > 0 && h('section', h('h2', 'Test invitations'), h('ul.persons', n.tests.map(t => h('li', h('div.who', icon(t.app), h('div', h('b', t.app.name), h('p.second', t.channel + ' builds' + (t.app.developer ? ' by ' + t.app.developer : '')))),
      h('div.row', h('button.btn.small', {onclick: act(async () => { await api('PUT', '/web/apps/' + t.app.id + '/channel', {channel: t.channel}); toast('You’re testing ' + t.app.name); go('/store/' + t.app.id); })}, 'Start testing'),
        h('button.btn.small.quiet', {onclick: act(async () => { await api('DELETE', '/web/apps/' + t.app.id + '/channel/' + encodeURIComponent(t.channel)); await reload(); })}, 'Decline')))))),
    n.follow_requests > 0 && h('p', h('a.link', {href: '/people'}, plural(n.follow_requests, 'person wants', 'people want') + ' to follow you')),
    n.notifications.length > 0 && h('ul.persons.news', n.notifications.map(x => { const inside = [h('div', h('b', x.title), x.text && h('p.second.prose', x.text)), h('span.second', x.new && h('span.dot'), ago(x.at))]; return h('li', x.link ? h('a', {href: x.link}, inside) : h('div.who', inside)); })));
}
