// The reader's pictures and videos: what the headset uploaded and what they
// add here.
import {h, api, reload, toast, act, day, size, plural, line, picker, send, dialog, ask, empty} from './core.js';

const video = f => (f.mime_type || '').startsWith('video/'), image = f => (f.mime_type || '').startsWith('image/');
const remove = files => ask('Delete ' + plural(files.length, 'file') + '?', 'They’re deleted from this server. Copies in your headset stay.', 'Delete', async () => { for (const f of files) await api('DELETE', '/api/v1/me/media/' + f.id); toast('Deleted'); document.querySelector('dialog.view')?.close(); await reload(); });

async function share(files) {
  const {url} = await api('POST', '/web/photos/share', {ids: files.map(f => f.id)});
  const link = h('input', {readOnly: true, 'aria-label': 'Link', onfocus: ev => ev.target.select()}); link.value = url;
  dialog('Share ' + plural(files.length, 'file'), h('p', 'Everybody with this link can see ' + (files.length === 1 ? 'it' : 'them') + ' for 30 days'), link, h('div.row', h('button.btn', {onclick: act(async () => { await navigator.clipboard.writeText(url); toast('Link copied'); })}, 'Copy link')));
}

function view(f) {
  const d = dialog(f.name || day(f.created_at), video(f) ? h('video', {src: f.url, controls: true, autoplay: true}) : image(f) ? h('img', {src: f.url, alt: f.name || 'Picture'}) : h('p.none', 'This file can’t be shown here'),
    h('div.title', h('p.second', [day(f.created_at), f.width && f.width + ' × ' + f.height, size(f.size)].filter(Boolean).join(' • ')), h('div.row', h('a.btn.small.quiet', {href: f.url, download: f.name || ''}, 'Download'), h('button.btn.small.quiet', {onclick: act(() => share([f]))}, 'Share'),
      image(f) && h('button.btn.small.quiet', {onclick: act(async () => { await api('PATCH', '/web/settings', {photo: f.id}); toast('That’s your profile picture now'); })}, 'Use as profile picture'), h('button.btn.small.quiet', {onclick: () => remove([f])}, 'Delete'))));
  d.classList.add('view');
}

export async function photosPage() {
  const {files, used, quota} = await api('GET', '/web/photos');
  const add = () => picker('Upload', {accept: 'image/*,video/*', multiple: true}, async (f, progress, last) => { await send(f, '/web/photos?name=' + encodeURIComponent(f.name) + '&type=' + encodeURIComponent(f.type), progress); if (last) await reload(); }, files.length > 0);
  if (!files.length) return h('div.page', h('section.empty', h('h1', 'No photos yet'), h('p', 'Pictures and videos that your headset syncs show up here. You can also add some from this device.'), add()));
  const picked = new Set(), bar = h('div.row.chosen', {hidden: true}), chosen = () => files.filter(f => picked.has(f.id));
  const draw = () => { bar.hidden = !picked.size; bar.replaceChildren(h('span', plural(picked.size, 'file') + ' picked'), h('button.btn.small.quiet', {onclick: act(() => share(chosen()))}, 'Share'), h('button.btn.small.quiet', {onclick: () => remove(chosen())}, 'Delete')); };
  const days = Map.groupBy ? [...Map.groupBy(files, f => day(f.created_at))] : [['All', files]];
  return h('div.sections', h('div.title', h('div', h('h1', 'Photos'), h('p.second', size(used) + (quota > 0 ? ' of ' + size(quota) : '') + ' used')), add()), bar,
    days.map(([title, l]) => h('section.stack', h('h2', title), h('ul.photos', l.map(f => {
      const i = h('input', {type: 'checkbox', 'aria-label': 'Pick ' + (f.name || 'this file'), onchange: () => { i.checked ? picked.add(f.id) : picked.delete(f.id); draw(); }});
      return h('li', h('button', {'aria-label': 'Open ' + (f.name || 'file'), onclick: () => view(f)}, f.thumbnail_url || image(f) ? h('img', {src: f.thumbnail_url || f.url, alt: '', loading: 'lazy'}) : h('span', line('play'), f.name)), i);
    })))));
}
