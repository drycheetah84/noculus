# Phone app

`mobile/` is the Noculus app. It has the store with installs on the headset, your headsets, messages, photos, people and settings. It also sets a headset up in place of Meta's app: it finds it over Bluetooth, makes it yours, connects it to Wi-Fi, gets it a device certificate and signs your account in. One Expo (React Native) codebase builds for Android and iOS.

**The iPhone app has set up one real Quest 3.** The pages other than setup are newer and were tried in a browser and an Android emulator. The headset side was worked out from the decompiled `com.oculus.companion.server` of build 53145330037100520; the tests and the browser preview talk to a simulated headset (`src/headset/sim.ts`).

## What works on which headset

| Step | Stock system | System built for your server |
|---|---|---|
| Find, claim, clock, Wi-Fi, name, status | should work | works |
| Device certificate | refused: the headset only accepts packages signed by Meta's `FRL_EUREKA_SERVER_KEY` | needs `/pki/server-signing.pub.pem` in place of that key |
| Account | refused: the headset checks the sessions with Meta's servers | needs Meta's hosts to lead to your server |

`BUILD_IMAGE.md` covers the system image.

Claiming can't be undone from the app. A headset that belongs to another account, Meta's app included, refuses this one. A factory reset would free it, but **don't do that yet**: a Quest 3 also has a `pairing_identity` certificate from Meta, which seems to be for its controllers. A reset may delete it, and a Noculus server probably can't give a working replacement. Nobody has tested this. The app never touches the pairing of the controllers: the server never issues a `pairing_identity_cert`, and the app refuses a package that contains one.

## Getting it

The GitHub workflow **Phone app** builds it on every push that changes `mobile/`.

- **Android**: download `noculus-android` from the run and install the APK. It is signed with React Native's public debug key, so only install builds from your own repository.
- **iOS**: add `[ios]` to the commit message (Mac minutes count tenfold in a private repository). The result, `noculus-ios-unsigned`, must be signed before an iPhone accepts it, for example with Sideloadly or AltStore and an Apple ID. With a free Apple ID that lasts seven days.

The app suggests `noculus.fluxless.net` and takes any other server's address. `http://` is only accepted for addresses in your own network.

## Working on it

```sh
cd mobile
npm ci
npm run typecheck
npm test                 # NOCULUS_TEST_SERVER=http://127.0.0.1:8080 adds the test against a real server
npm run android          # needs the Android SDK and a phone; an emulator has no Bluetooth
```

`npx expo export --platform web` makes the browser preview with simulated headsets. Serve it from the same origin as the server, since the server allows no other origin.

## The headset's Bluetooth service

**Advertisement.** Service `0000feb8-0000-1000-8000-00805f9b34fb`. Manufacturer data of company 1422 is the serial number in ASCII. Service data is the model (34 = Quest 3) and flags: 1 claimed, 2 safe mode, 4 managed. The five digits that the headset shows are the first four bytes of SHA-256(serial), little-endian, modulo 100000.

**Transport.** One characteristic, `7a442881-509c-47fa-ac02-b06a37d9eb76`, is written with requests and read for answers. A message is cut into pieces of at most MTU − 5 bytes: two bytes with the top bit set on the last piece and a 15-bit counter below it, then data. A one-byte read means that there is nothing yet. No Bluetooth bonding.

**Messages** are protocol buffers (`src/headset/messages.ts`): `Request{version, method, seq, body}` and `Response{seq, code, body}`. `seq` must grow with every request.

**Handshake.** `HELLO` goes in plain text with a fresh Curve25519 key and a 16-byte challenge. The answer has the headset's key, whether it has a certificate and, if it has an owner, a challenge. After that every message is a 24-byte nonce followed by a NaCl `crypto_box`.

**Ownership.** The first phone to send `OCULUS_SET_USER_SECRET` owns the headset. Later connections answer the challenge with HMAC-SHA-256 under that secret. The app uses the account's `device_secret`, which the headset itself can fetch, so any phone signed in to the account is accepted. The server hands it out as hex, as the headset expects.

**Certificate.** The phone carries it, so the headset can be offline:

| Headset | Server |
|---|---|
| `DEVICE_REGISTRATION_CHALLENGE` gives a request | → `/remote_provisioning_registration_request` |
| `DEVICE_PROVISION` takes the signed challenge, gives a registration | → `/remote_provisioning_register` |
| `DEVICE_CERTIFICATE_INSTALLER` takes the certificate | |

**Account.** `META_SET_ACCESS_TOKEN_COMBINED` takes two sessions from `POST /api/v1/me/headset-tokens`.

The app doesn't check the signature in the `HELLO` answer: a headset without a certificate signs with a key that is built into every one, so it proves nothing during setup. Somebody with special equipment next to you during setup could pose as your headset. Compare the five digits, and set headsets up at home.
