// Runs against a real server: NOCULUS_TEST_SERVER=http://127.0.0.1:8080
import assert from 'node:assert/strict';
import { X509Certificate } from 'node:crypto';
import { test } from 'node:test';
import { Headset } from '../src/headset/headset';
import { HeadsetError } from '../src/headset/link';
import { SimHeadset } from '../src/headset/sim';
import { Server, ServerError } from '../src/server';

const at = process.env.NOCULUS_TEST_SERVER;
const fast = { pollMs: 1, settleMs: 0 };

test('setup from sign-in to signed-in headset', { skip: !at && 'NOCULUS_TEST_SERVER is not set' }, async () => {
  const name = `phone${Date.now()}`;
  await Server.register(at!, { email: `${name}@x.test`, username: name, password: 'correct horse battery' });
  await assert.rejects(Server.signIn(at!, name, 'wrong password'), ServerError);
  const { server } = await Server.signIn(at!, name, 'correct horse battery');
  const secret = await server.headsetSecret();
  assert.match(secret, /^[0-9a-f]{64}$/);
  assert.equal(await server.headsetSecret(), secret);

  const trustedKey = async () => (await fetch(`${at}/pki/server-signing.pub.pem`)).text();
  const hmd = new SimHeadset(`T${Date.now()}`, { server: at, trustedKey });
  const h = await Headset.connect(hmd.connect(), fast);
  await h.unlock(secret);
  await h.setTime();
  // The headset needs no network for its certificate: the phone carries it.
  await h.provision(server);
  assert.equal(h.provisioned, true);
  assert.match(new X509Certificate(hmd.certificate).subject, new RegExp(hmd.serial));

  assert.equal(await h.joinWifi({ ssid: 'Apartment 4', password: 'lighthouse', auth: 3 }, { language: 'en', country: 'US' }), true);
  await h.signIn(server);
  assert.equal((await h.status()).signedIn, true);
  assert.match(hmd.tokens?.userId ?? '', /^\d+$/);
  await server.signOut();
  await assert.rejects(server.me(), ServerError);
  assert.equal((await new Server(at!, hmd.tokens!.meta).me()).user.username, name, 'the headset stays signed in');

  const stock = new SimHeadset('STOCK1', { server: at });
  const s = await Headset.connect(stock.connect(), fast);
  const { server: again } = await Server.signIn(at!, name, 'correct horse battery');
  await assert.rejects(s.provision(again), (e) => e instanceof HeadsetError && e.code === 1400);
});

test('the pages of the app', { skip: !at && 'NOCULUS_TEST_SERVER is not set' }, async () => {
  const join = async (name: string) => (await Server.register(at!, { email: `${name}@x.test`, username: name, password: 'correct horse battery' })).server;
  const [a, b] = [`ann${Date.now()}`, `ben${Date.now()}`];
  const [ann, ben] = [await join(a), await join(b)];
  assert.deepEqual((await ann.get('/web/library')).apps, []);
  await ann.call('POST', `/web/people/${b}/follow`, {});
  await ben.call('POST', `/web/people/${a}/follow`, {});
  assert.equal((await ann.get('/web/people')).friends[0].username, b);
  const { id } = await ann.call('POST', '/web/chats', { people: [b] });
  await ann.call('POST', `/web/chats/${id}`, { text: 'Hi' });
  assert.equal((await ben.get('/web/notifications')).unread_chats, 1);
  assert.equal((await ben.get(`/web/chats/${id}`)).messages[0].body, 'Hi');
  await ben.call('PATCH', '/web/settings', { biography: 'Hello' });
  assert.equal((await ben.get('/web/settings')).biography, 'Hello');
  let expired = 0;
  ben.onExpired = () => expired++;
  await ben.signOut();
  await assert.rejects(ben.get('/web/photos'), ServerError);
  assert.equal(expired, 1);
});
