import assert from 'node:assert/strict';
import { test } from 'node:test';
import { Headset, NotYoursError } from '../src/headset/headset';
import { HeadsetError, LinkError } from '../src/headset/link';
import { ErrorCode, Method, WifiAuth } from '../src/headset/messages';
import { SimHeadset } from '../src/headset/sim';

const fast = { pollMs: 1, settleMs: 0 };
const SECRET = 'a1'.repeat(32);

test('a new headset becomes the property of the account that sets it up', async () => {
  const hmd = new SimHeadset('SIM1');
  hmd.mtu = 23; // the smallest Bluetooth allows
  const h = await Headset.connect(hmd.connect(), fast);
  assert.equal(h.claimed, false);
  await assert.rejects(h.rename('x'), (e) => e instanceof HeadsetError && e.code === ErrorCode.AUTHENTICATION_FAILURE);
  await h.unlock(SECRET);
  assert.equal(h.claimed, true);
  await h.rename('Mine');
  assert.equal((await h.version()).name, 'Mine');
  await h.setTime(1_798_600_000_123, 'Europe/Berlin');
  assert.equal(hmd.timeMs, 1_798_600_000_123);

  const again = await Headset.connect(hmd.connect(), fast);
  assert.equal(again.claimed, true);
  await again.unlock(SECRET);
  await again.rename('Still mine');
  const other = await Headset.connect(hmd.connect(), fast);
  await assert.rejects(other.unlock('b2'.repeat(32)), NotYoursError);
  await assert.rejects(other.rename('Stolen'));
  assert.equal(hmd.name, 'Still mine');
});

test('Wi-Fi', async () => {
  const hmd = new SimHeadset('SIM2');
  const h = await Headset.connect(hmd.connect(), fast);
  await h.unlock(SECRET);
  const [first] = await h.scanWifi();
  assert.deepEqual(first, { ssid: 'Apartment 4', auth: [WifiAuth.WPA], signalLevel: 4 });
  const wifi = { ssid: first.ssid, auth: WifiAuth.WPA, password: 'nope' };
  const locale = { language: 'de', country: 'DE' };
  await assert.rejects(h.joinWifi(wifi, locale), (e) => e instanceof HeadsetError && e.code === ErrorCode.WIFI_INVALID_AUTH);
  assert.equal(await h.joinWifi({ ...wifi, password: 'lighthouse' }, { language: 'fr' }), true);
  assert.equal(hmd.language, 'de', 'a language that is already set stays');
  assert.equal(await h.joinWifi({ ssid: 'Cafe Guest', auth: WifiAuth.NONE }), false, 'joined without reaching the server');
  assert.equal((await h.wifi()).network?.ssid, 'Cafe Guest');
});

test('requests at the same time are answered in order', async () => {
  const hmd = new SimHeadset('SIM3');
  hmd.delayMs = 5;
  const h = await Headset.connect(hmd.connect(), fast);
  const [status, version, wifi] = await Promise.all([h.status(), h.version(), h.wifi()]);
  assert.equal(status.battery, 82);
  assert.equal(version.serial, 'SIM3');
  assert.equal(wifi.enabled, true);
  assert.deepEqual(hmd.log, [Method.HMD_STATUS, Method.HMD_VERSION, Method.WIFI_STATUS]);
});

test('a lost connection ends a waiting request at once', async () => {
  const hmd = new SimHeadset('SIM4');
  const pipe = hmd.connect();
  const h = await Headset.connect(pipe, fast);
  hmd.delayMs = 3000;
  const started = Date.now();
  const waiting = h.status();
  setTimeout(() => pipe.drop(), 10);
  await assert.rejects(waiting, (e) => e instanceof LinkError && e.reason === 'closed');
  assert.ok(Date.now() - started < 1000);
  assert.equal(h.open, false);
  await assert.rejects(h.status(), LinkError);
});
