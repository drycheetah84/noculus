// A call in a chat. It stays open while its person looks at other pages.
import {api, avatar, h, line, toast} from './core.js';

let call = null;
export const calling = chat => call?.chat === chat;

export async function startCall(chat, name, people) {
  if (call) { if (call.chat === chat) return; hangUp(); }
  if (!window.RTCPeerConnection || !navigator.mediaDevices) throw Error('This browser can’t make calls.');
  let mic;
  try { mic = await navigator.mediaDevices.getUserMedia({audio: {echoCancellation: true, noiseSuppression: true, autoGainControl: true}}); }
  catch { throw Error('Allow the microphone for this site to join the call.'); }
  const pc = new RTCPeerConnection(), c = call = {chat, pc, mic, id: null, me: null, people: [], muted: false, video: null, kind: '', streams: new Map(), next: 0, photos: Object.fromEntries(people.map(p => [p.id, p.photo]))};
  draw(c, name);
  try {
    pc.addTransceiver(mic.getAudioTracks()[0], {direction: 'sendrecv', streams: [mic]});
    c.sender = pc.addTransceiver('video', {direction: 'sendrecv'}).sender;
    pc.ontrack = ev => heard(c, ev);
    pc.onconnectionstatechange = () => { if (call === c && pc.connectionState === 'failed') { toast('The call lost its connection'); hangUp(); } };
    await pc.setLocalDescription();
    const r = await api('POST', '/web/chats/' + encodeURIComponent(chat) + '/call', {sdp: pc.localDescription.sdp});
    if (call !== c) { api('DELETE', '/web/calls/' + r.id).catch(() => {}); return; }
    c.id = r.id; c.me = r.me;
    await pc.setRemoteDescription({type: 'answer', sdp: r.sdp});
    listen(c);
  } catch (e) { if (call === c) end(c); throw e; }
}

async function listen(c) {
  for (let bad = 0; call === c;) {
    try {
      const r = await api('GET', '/web/calls/' + c.id + '?after=' + c.next);
      if (call !== c) return;
      for (const n of r.news) await take(c, n);
      c.next = r.next; bad = 0;
    } catch (e) {
      if (call !== c) return;
      if (e.status === 404 || ++bad > 5) { toast('The call ended'); return end(c); }
      await new Promise(f => setTimeout(f, 1000 * bad));
    }
  }
}

async function take(c, {kind, data}) {
  if (kind === 'offer') {
    await c.pc.setRemoteDescription({type: 'offer', sdp: data});
    await c.pc.setLocalDescription();
    await api('POST', '/web/calls/' + c.id, {answer: c.pc.localDescription.sdp});
  } else if (kind === 'people') { c.people = data; tiles(c); }
  else if (kind === 'over') { toast('The call ended'); end(c); }
}

// heard gets each track of the others; its stream is named after the person.
function heard(c, ev) {
  const id = ev.streams[0]?.id;
  if (!id) return;
  const s = c.streams.get(id) || {};
  c.streams.set(id, s);
  if (ev.track.kind === 'audio') {
    s.audio ??= h('audio', {autoplay: true});
    s.audio.srcObject = new MediaStream([ev.track]);
    c.box.append(s.audio);
    s.audio.play().catch(() => {});
  } else {
    s.video ??= h('video', {autoplay: true, playsInline: true, muted: true});
    s.video.srcObject = new MediaStream([ev.track]);
  }
  tiles(c);
}

function tiles(c) {
  const mine = c.video && (c.preview ??= h('video', {autoplay: true, playsInline: true, muted: true}));
  if (mine && mine.srcObject !== c.video) mine.srcObject = c.video;
  for (const id of c.streams.keys()) if (c.people.length && !c.people.some(p => p.id === id)) { c.streams.get(id).audio?.remove(); c.streams.delete(id); }
  c.grid.replaceChildren(...c.people.map(p => {
    const self = p.id === c.me, video = self ? mine : p.camera && c.streams.get(p.id)?.video;
    return h('li' + (video ? '.seen' : ''), video || avatar({name: p.name, photo: c.photos[p.user]}, true), h('span', p.muted && [line('micoff'), h('span.sr', 'Muted: ')], self ? 'You' : p.name));
  }));
  c.grid.querySelectorAll('video').forEach(v => v.play().catch(() => {}));
  c.count.textContent = c.people.length > 1 ? '' : c.id ? 'Nobody else is here yet' : 'Joining';
}

const tell = c => c.id && api('POST', '/web/calls/' + c.id, {state: true, muted: c.muted, camera: !!c.video}).catch(() => {});

async function show(c, kind) {
  const old = c.video, was = c.kind;
  c.video = null; c.kind = ''; c.preview = null;
  old?.getTracks().forEach(t => t.stop());
  if (kind !== was) {
    try { c.video = await (kind === 'screen' ? navigator.mediaDevices.getDisplayMedia({video: {frameRate: 15}}) : navigator.mediaDevices.getUserMedia({video: {width: 1280, height: 720, facingMode: 'user'}})); c.kind = kind; }
    catch { toast(kind === 'screen' ? 'Nothing was shared' : 'The camera can’t be used'); }
  }
  if (call !== c) { c.video?.getTracks().forEach(t => t.stop()); return; }
  const track = c.video?.getVideoTracks()[0] || null;
  if (track) track.onended = () => { if (call === c && c.video?.getVideoTracks()[0] === track) show(c, c.kind); };
  await c.sender.replaceTrack(track);
  buttons(c); tiles(c); tell(c);
}

function buttons(c) {
  const b = (icon, label, on, work) => h('button.round' + (on ? '.on' : ''), {'aria-label': label, title: label, 'aria-pressed': String(!!on), onclick: work}, line(icon));
  c.row.replaceChildren(
    b(c.muted ? 'micoff' : 'mic', c.muted ? 'Turn the microphone on' : 'Turn the microphone off', c.muted, () => { c.muted = !c.muted; c.mic.getAudioTracks()[0].enabled = !c.muted; buttons(c); tell(c); }),
    b('camera', c.kind === 'camera' ? 'Turn the camera off' : 'Turn the camera on', c.kind === 'camera', () => show(c, 'camera')),
    ...navigator.mediaDevices.getDisplayMedia ? [b('screen', c.kind === 'screen' ? 'Stop sharing the screen' : 'Share the screen', c.kind === 'screen', () => show(c, 'screen'))] : [],
    h('button.btn.small.stop', {onclick: hangUp}, 'Leave'));
}

function draw(c, name) {
  c.grid = h('ul'); c.row = h('div.row'); c.count = h('p.second');
  c.box = h('aside.call', {'aria-label': 'Call'}, h('h2', h('a', {href: '/chats/' + c.chat}, name)), c.count, c.grid, c.row);
  document.body.append(c.box);
  buttons(c); tiles(c);
}

function end(c) {
  if (call === c) call = null;
  c.pc.close();
  for (const s of [c.mic, c.video]) s?.getTracks().forEach(t => t.stop());
  c.box.remove();
  document.dispatchEvent(new Event('callend'));
}

export function hangUp() {
  const c = call;
  if (!c) return;
  if (c.id) api('DELETE', '/web/calls/' + c.id).catch(() => {});
  end(c);
}
addEventListener('pagehide', () => { if (call?.id) fetch('/web/calls/' + call.id, {method: 'DELETE', headers: {'X-Noculus': '1'}, keepalive: true}); });
