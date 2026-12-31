// How to make system images that use this server.
import {h, field, toast, act} from './core.js';

const tools = [
  ['Windows', 'noculus-patcher-windows.exe', '.\\noculus-patcher-windows.exe'],
  ['Mac (Apple chip)', 'noculus-patcher-mac-apple', './noculus-patcher-mac-apple'],
  ['Mac (Intel)', 'noculus-patcher-mac-intel', './noculus-patcher-mac-intel'],
  ['Linux', 'noculus-patcher-linux', './noculus-patcher-linux'],
  ['Linux (ARM)', 'noculus-patcher-linux-arm', './noculus-patcher-linux-arm'],
];

export function imagesPage() {
  const agent = navigator.userAgent, mac = /Mac/.test(agent) && !/iPhone|iPad/.test(agent);
  let tool = tools[/Windows/.test(agent) ? 0 : mac ? 1 : /Linux/.test(agent) && !/Android/.test(agent) ? 3 : 0];
  const pick = h('select', tools.map(t => h('option', {value: t[1], selected: t === tool}, t[0])));
  const [line, build] = field('Build number', {inputMode: 'numeric', placeholder: '53145330037100520', autocomplete: 'off', maxLength: 20});
  const get = h('a.btn'), code = h('pre.code'), back = h('pre.code'), only = h('pre.code'), note = h('p.second');
  const command = () => {
    const number = build.value.trim() || 'BUILD', unix = tool !== tools[0], run = tool[2] + (location.host === 'noculus.fluxless.net' ? '' : ' --server ' + location.origin);
    return {flash: (unix ? 'chmod +x ' + tool[1] + '\n' : '') + (mac && unix ? 'xattr -d com.apple.quarantine ' + tool[1] + '\n' : '') + run + ' flash', restore: run + ' restore', make: run + ' ' + number};
  };
  const draw = () => {
    get.href = '/downloads/' + tool[1]; get.textContent = 'Download for ' + tool[0];
    const c = command();
    code.textContent = c.flash; back.textContent = c.restore; only.textContent = c.make;
    note.textContent = tool === tools[0] ? 'Windows may warn about an unknown app. Pick More info, then Run anyway. You can also just open the file and choose from its menu.' : 'Run this in the folder of the download.';
  };
  pick.onchange = () => { tool = tools.find(t => t[1] === pick.value); draw(); };
  build.oninput = draw;
  draw();
  return h('div.page.sections.guide',
    h('div', h('h1', 'System images'), h('p.second', 'Make a Quest 3 system that uses this server in place of Meta’s')),
    h('section.panel.stack', h('h2', 'This can break your headset'), h('p', 'It may never start again, and nobody will fix it for you. Very few headsets have done this so far. Only do it if the headset is yours and you can afford to lose it. If somebody else bought it, they have to read this and decide.')),
    h('section.stack', h('h2', 'What you need'), h('p', 'A Quest 3 unlocked with Quest3Unlocker, charged to at least 50 %, a cable, and a computer with 4 GB of free space. The tool checks the headset first and stops if anything is different from what it knows to work.')),
    h('section.stack', h('h2', 'Install it'), h('label', 'Your computer', pick), h('div.row', get), code, note,
      h('p', 'The tool reads the build from the headset, makes the right images for it and asks you a few questions. Read them. It takes about 10 minutes. Don’t unplug the headset while it writes.'),
      h('div.row', h('button.btn.quiet', {type: 'button', onclick: act(async () => { await navigator.clipboard.writeText(command().flash); toast('Copied'); })}, 'Copy command'))),
    h('section.stack', h('h2', 'Go back'), h('p', 'This puts the stock system back, also if the headset doesn’t start any more. Run it in the same folder as before.'), back),
    h('section.stack', h('h2', 'Afterwards'), h('p', 'Never install a system update from Meta, never lock the bootloader, and don’t factory reset the headset.')),
    h('section.stack', h('h2', 'Only make the images'), h('p', 'For flashing by hand with the commands in FLASH.txt. The images only fit this exact build:'), h('p.second', 'Quest 2 builds work here too, but nobody has started a Quest 2 with these images yet. Don’t flash them.'), line, only));
}
