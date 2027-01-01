// The reader's own account.
import {h, api, me, go, site, reload, toast, act, form, day, ago, avatar, field, choice, check, dialog, picker, send} from './core.js';

const kinds = {web: 'Website', user: 'App or tool', device: 'Headset', companion: 'Phone app'};

export async function settingsPage() {
  const s = await api('GET', '/web/settings'), save = change => api('PATCH', '/web/settings', change);
  const [l1, name] = field('Name others see', {value: s.name, required: true, maxLength: 60}), [l2, username] = field('Username', {value: s.username, required: true, autocapitalize: 'none', maxLength: 30}), [l3, bio] = field('About you', {value: s.biography, maxLength: 500}, 'textarea');
  const words = {ANYONE: 'Everybody', FOLLOWERS: 'People who follow you', FRIENDS: 'Friends', SELF: 'Nobody'};
  const privacy = s.choices.map(c => {
    if (c.values.length > 2) {
      const [l, i] = choice(c.name, Object.fromEntries(c.values.map(v => [v, words[v]])), s.privacy[c.key]);
      i.onchange = async () => { try { await save({privacy: {[c.key]: i.value}}); toast('Saved'); } catch (e) { toast(e.message); reload(); } };
      return h('div', l, h('p.second', c.about));
    }
    const [l, i] = check(c.name, s.privacy[c.key] === 'ON');
    i.onchange = async () => { try { await save({privacy: {[c.key]: i.checked ? 'ON' : 'OFF'}}); toast('Saved'); } catch (e) { toast(e.message); reload(); } };
    return h('div', l, h('p.second', c.about));
  });
  const password = () => {
    const [p1, now] = field('Current password', {type: 'password', required: true, autocomplete: 'current-password'}), [p2, next] = field('New password', {type: 'password', required: true, minLength: 8, autocomplete: 'new-password'});
    const d = dialog('Change your password', h('p.second', 'You stay signed in here and get signed out everywhere else, headsets too'), form(async () => { await api('POST', '/web/settings/password', {current: now.value, next: next.value}); d.close(); toast('Password changed'); await reload(); }, 'Change password', p1, p2));
  };
  const gone = () => {
    const [l, pw] = field('Your password', {type: 'password', required: true, autocomplete: 'current-password'});
    const d = dialog('Delete your account?', h('p', 'This deletes your profile, messages, photos, apps you got and saved games from this server, and signs your headsets out. It can’t be undone. Backups of the server keep a copy for up to a week.'),
      form(async () => { await api('POST', '/web/settings/delete', {password: pw.value}); d.close(); me.user = null; toast('Your account is deleted'); go('/'); }, 'Delete my account', l));
  };
  return h('div.sections.page.settings', h('div.title', h('h1', 'Settings'), h('button.btn.quiet', {onclick: site.signOut}, 'Sign out')),
    h('section.stack', h('h2', 'Profile'), h('div.row', avatar(s, true), h('div', picker('New picture', {accept: 'image/png,image/jpeg'}, async (f, progress) => { const m = await send(f, '/web/photos?name=' + encodeURIComponent(f.name), progress); await save({photo: m.id}); await reload(); }, true), s.own_photo && h('button.link', {onclick: act(async () => { await save({photo: ''}); await reload(); })}, 'Remove picture'))),
      form(async () => { await save({name: name.value, username: username.value.trim(), biography: bio.value}); Object.assign(me, await api('GET', '/web/me')); toast('Saved'); }, 'Save', l1, l2, l3)),
    h('section.stack', h('h2', 'Privacy'), h('p.second', 'These count in the headset too, and save right away'), h('div.stack.narrow', privacy)),
    h('section.stack', h('h2', 'Sign-in'), h('p', s.email), h('div', h('button.btn.quiet', {onclick: password}, 'Change password')), h('ul.lines', s.sign_ins.map(x => h('li', h('div', h('b', x.headset ? 'Headset' : kinds[x.kind] || 'App in the headset'), h('p.second', x.here ? 'This browser' : 'Since ' + day(x.since) + (x.used ? ', last used ' + ago(x.used).toLowerCase() : ''))), !x.here && h('button.link', {onclick: act(async () => { await api('DELETE', '/web/settings/sign-ins/' + x.id); toast('Signed out'); await reload(); })}, 'Sign out'))))),
    h('section.stack', h('h2', 'Delete your account'), h('p.second', 'What we keep about you and for how long is in the ', h('a.link', {href: '/rules'}, 'rules and privacy'), ' page'), h('div', h('button.btn.quiet', {onclick: gone}, 'Delete my account'))));
}
