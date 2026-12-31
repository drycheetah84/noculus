import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { test } from 'node:test';
import { pairingCode, parseAdvertisement } from '../src/headset/discovery';
import { Joiner, isIdle, split } from '../src/headset/frames';
import { Method, Request, WifiConnect, WifiNetwork, WifiScanResponse, WifiStatus } from '../src/headset/messages';
import { message } from '../src/headset/proto';
import { secretBytes } from '../src/headset/headset';
import { serverAddress } from '../src/server';

const hex = (b: Uint8Array) => Buffer.from(b).toString('hex');

test('messages have the wire format of protocol buffers', () => {
  assert.equal(hex(Request.encode({ version: 1, method: Method.WIFI_SCAN, seq: 300 })), '080110e90718ac02');
  assert.equal(hex(WifiConnect.encode({ ssid: 'é', password: '', auth: 3, hidden: true })), '0a02c3a9120018032001');
  const scan = { networks: [{ ssid: 'a', auth: [3, 5], signalLevel: -60 }, { ssid: 'b', auth: [] }], mac: 'x' };
  assert.deepEqual(WifiScanResponse.decode(WifiScanResponse.encode(scan)), scan);
  // Packed numbers, an unknown field of every kind, and a time beyond 32 bits.
  assert.deepEqual(WifiNetwork.decode(Buffer.from('0a01611202030518c4ffffffffffffffff01', 'hex')).signalLevel, -60);
  assert.deepEqual(WifiNetwork.decode(Buffer.from('0a0161' + '12020305', 'hex')).auth, [3, 5]);
  assert.deepEqual(WifiStatus.decode(Buffer.from('9801019901000000000000000' + '09a0101ff9d01000000000801', 'hex')), { enabled: true });
  const Time = message<{ t: number }>({ t: [1, 'int'] });
  assert.equal(Time.decode(Time.encode({ t: 1_798_600_000_123 })).t, 1_798_600_000_123);
  assert.throws(() => WifiNetwork.decode(Buffer.from('0a0561', 'hex')));
});

test('pieces: counter, last-piece bit, and lost pieces', () => {
  const data = Uint8Array.from({ length: 700 }, (_, i) => i);
  for (const size of [3, 18, 242]) {
    const pieces = split(data, size);
    assert.ok(pieces.every((p) => p.length <= size));
    const j = new Joiner();
    pieces.forEach((p, i) => {
      const whole = j.add(p);
      if (i < pieces.length - 1) assert.equal(whole, null);
      else assert.deepEqual(whole, data);
    });
  }
  assert.equal(hex(split(Uint8Array.of(1, 2, 3), 4)[0]), '00000102');
  assert.equal(hex(split(Uint8Array.of(1, 2, 3), 4)[1]), '800103');
  assert.ok(isIdle(Uint8Array.of(0xff)));
  const j = new Joiner();
  const p = split(data, 100);
  j.add(p[0]);
  assert.throws(() => j.add(p[2]));
  assert.equal(j.add(p[0]), null, 'starts over after an error');
});

test('advertisements', () => {
  const serial = '2G0YC5ZG8L0001';
  const code = String(createHash('sha256').update(serial).digest().readUInt32LE(0) % 100000).padStart(5, '0');
  assert.equal(pairingCode(serial), code);
  const manufacturerData = Uint8Array.from([0x8e, 5, ...Buffer.from(serial)]);
  const found = parseAdvertisement({ id: 'x', name: 'Q', rssi: -40, manufacturerData, serviceData: Uint8Array.of(34, 5) });
  assert.deepEqual(found, { id: 'x', name: 'Q', serial, model: 34, claimed: true, managed: true, code, rssi: -40 });
  assert.equal(parseAdvertisement({ id: 'x', manufacturerData: Uint8Array.of(0x4c, 0, 65, 66) }), null);
  assert.equal(parseAdvertisement({ id: 'x' }), null);
});

test('the account key is read the way the headset reads it', () => {
  assert.equal(hex(secretBytes('00ff7Fa')), '00ff7f');
  // Java: (digit << 4) | digit with -1 for anything else, cut to a byte.
  assert.equal(hex(secretBytes('g01/z=')), 'f0ffff');
});

test('server addresses', () => {
  assert.equal(serverAddress(' noculus.example '), 'https://noculus.example');
  assert.equal(serverAddress('https://Noculus.example/login?x'), 'https://noculus.example');
  assert.equal(serverAddress('192.168.1.5:8080'), 'http://192.168.1.5:8080');
  assert.equal(serverAddress('http://nas.local:8080/'), 'http://nas.local:8080');
  assert.equal(serverAddress('172.20.0.1'), 'http://172.20.0.1');
  for (const bad of ['', 'http://noculus.example', 'http://172.32.0.1', 'http://10.evil.example', 'http://me@evil.example', 'ftp://a.b', 'http://192.168.1.5.evil.example'])
    assert.throws(() => serverAddress(bad), bad);
});
