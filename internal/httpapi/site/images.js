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
  const get = h('a.btn'), code = h('pre.code'), note = h('p.second');
  const command = () => {
    const number = build.value.trim() || 'BUILD', unix = tool !== tools[0];
    return (unix ? 'chmod +x ' + tool[1] + '\n' : '') + (mac && unix ? 'xattr -d com.apple.quarantine ' + tool[1] + '\n' : '') + tool[2] + (location.host === 'noculus.fluxless.net' ? '' : ' --server ' + location.origin) + ' ' + number;
  };
  const draw = () => {
    get.href = '/downloads/' + tool[1]; get.textContent = 'Download for ' + tool[0];
    code.textContent = command();
    note.textContent = tool === tools[0] ? 'Windows may warn about an unknown app. Pick More info, then Run anyway. You can also just open the file, and it asks for the build.' : 'Run this in the folder of the download.';
  };
  pick.onchange = () => { tool = tools.find(t => t[1] === pick.value); draw(); };
  build.oninput = draw;
  draw();
  return h('div.page.sections.guide',
    h('div', h('h1', 'System images'), h('p.second', 'Make a Quest 3 system that uses this server in place of Meta’s')),
    h('section.panel.stack', h('h2', 'Not tried on a headset yet'), h('p', 'The images are checked on your computer only. Go first only with a headset you can afford to lose. It needs an unlocked bootloader.')),
    h('section.stack', h('h2', 'Find the build'), h('p', 'The images only fit the build that is on the headset. With the headset connected to your computer, this shows it:'), h('pre.code', 'adb shell getprop ro.build.version.incremental'), line),
    h('section.stack', h('h2', 'Make the images'), h('p', 'The tool downloads the stock update for that build, gets the patches from this server and writes the images on your computer. It never touches the headset by itself. It needs 4 GB of space.'),
      h('label', 'Your computer', pick), h('div.row', get), code, note,
      h('div.row', h('button.btn.quiet', {type: 'button', onclick: act(async () => { await navigator.clipboard.writeText(command()); toast('Copied'); })}, 'Copy command'))),
    h('section.stack', h('h2', 'Install them'), h('p', 'Follow FLASH.txt in the folder with the images. It has every command, what each check must say, and the way back to the stock system. The stock images are saved next to the new ones.')));
}
