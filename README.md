# Noculus

**Your Quest 3, without Meta's servers.** Noculus is a free, community-run replacement for the servers behind a Quest: accounts, store, friends, parties, messages, photos and app installs. Your headset keeps its normal system and talks to Noculus instead.

**[noculus.fluxless.net](https://noculus.fluxless.net)** is our server. Everybody can sign up. You can also [run your own](docs/SELF_HOSTING.md).

> [!CAUTION]
> **This can permanently break your headset.** It needs an unlocked bootloader and replaces part of the system. Very few headsets have done it. Only use one that is yours and that you can afford to lose. If somebody else bought it, they have to read this and decide.

Noculus is an independent hobby project. It isn't made by, connected to or endorsed by Meta. Quest and Meta are trademarks of Meta Platforms.

## What works

| | Quest 3 | Quest 2 |
|---|---|---|
| Unlocking | with [Quest3Unlocker](https://github.com/GoshaByte/Quest3Unlocker) | the same tool, one build only, and it calls that unreliable |
| Setup and sign-in | yes | not tried |
| Store, installing and starting apps | yes | not tried |
| Notifications, photo sync | yes | not tried |
| Friends, parties | built, hardly tried between headsets | not tried |
| Chats | website, phone app and the headset's browser | not tried |
| Installing Noculus on it | yes | **not yet.** Images can be made, but nobody has started one |

**What doesn't work:** Meta's own chat screen, Horizon Worlds, buying apps, and anything you bought from Meta. Apps that check your purchase with Meta may not start. Your controllers and tracking aren't touched.

## Get started

1. **Make an account** at [noculus.fluxless.net](https://noculus.fluxless.net). It works on the website, in the phone app and in the headset.
2. **Look around first.** The store, people, chats and photos work on the website without a headset.
3. **Install it on your Quest 3** with the [step-by-step guide](docs/INSTALL.md). Read all of it before you start.

The short version, for a Quest 3 that is already unlocked with Quest3Unlocker:

```powershell
curl.exe -o noculus-patcher.exe https://noculus.fluxless.net/downloads/noculus-patcher-windows.exe
.\noculus-patcher.exe flash
```

The tool reads the build from your headset, downloads Meta's update for it, makes the changed images **on your own computer**, checks everything and asks you before it writes. We don't host Meta's system or changed copies of it. [Mac and Linux](https://noculus.fluxless.net/images) work too.

## Using our server

- **It's a hobby.** It can be down, change or go away. Keep copies of what matters to you.
- **It isn't private like an encrypted messenger.** Whoever runs the server could read messages and see photos stored on it.
- **Only upload apps that you made or are allowed to share.** No pirated games. New apps are looked at before they show up in the store.
- **Be decent.** You can block and report people from their profile.
- **What it stores:** your account, messages, photos, uploaded apps, and your headset's serial number, certificate and sign-ins.

## For developers

Everybody can publish. Sign in, open [Developer](https://noculus.fluxless.net/developer) and upload an APK. You get release channels with testers, a store page, reviews, achievements, leaderboards and statistics. Your app stays between you, your team and your testers until it's approved.

## Help

- **The headset doesn't start:** hold power and volume down for the bootloader, connect it, and run `noculus-patcher restore`. [More](docs/INSTALL.md#if-something-goes-wrong)
- **An app won't install or something loads forever:** open an issue with your headset's build, what you did and what it said. Leave out serial numbers, tokens and codes.

## Documentation

| | |
|---|---|
| [INSTALL.md](docs/INSTALL.md) | putting Noculus on a Quest 3, and going back |
| [SELF_HOSTING.md](docs/SELF_HOSTING.md) | your own server, administration, what is implemented |
| [PHONE_APP.md](docs/PHONE_APP.md) | the Android and iOS app |
| [BUILD_IMAGE.md](docs/BUILD_IMAGE.md) | how the patcher works, Quest 2 |
| [PROTOCOL.md](docs/PROTOCOL.md) | notes on how the headset talks to its servers |
| [ROADMAP.md](docs/ROADMAP.md) | what is left |

## Repository layout

```
cmd/meta-server/          entrypoint, graceful shutdown
internal/config/          env configuration
internal/database/        the SQLite file, its tables and how Go values are stored
internal/store/           data access (users, sessions, devices, certs, apps, binaries, entitlements, backups, OTA, telemetry)
internal/auth/            Argon2id password hashing, opaque session tokens
internal/pki/             private root/intermediate CA, device cert issuance, CRL, challenge signature verification
internal/blob/            content-addressed blob store
internal/ota/             OSUpdater release-check protocol: fields parser, OTA package inspection, release selection
internal/graphapi/        GraphQL for native and React Native apps, text queries, Platform SDK
internal/httpapi/         HTTP server, website, middleware, DeviceAuth endpoints, admin/public APIs, metrics
docs/                     guides and protocol notes
mobile/                   phone app (Android and iOS)
cmd/noculus-patcher/      makes and installs system images
tools/firmware/           scripts that extract the React Native documents from the OTA
```

## Development

```bash
go vet ./...
go test ./...
```

The Go module is still called `meta-backend`, the name this started with.

The tests need nothing installed. Each makes its own database file.

The server copies its database to `data/backups` once a day and keeps the last seven. They are on the same disk, so also copy them, `pki` and `data/blobstore` somewhere else now and then.

## Protocol extraction provenance

Everything here was derived offline from the Quest 3 OTA (firmware 53145330037100520): JADX decompilation of the system apps, their `*_client_persist_ids.json` assets, and the Hermes bytecode of the React Native bundles. No Meta code or assets are included.

## License

[GNU Affero General Public License 3](LICENSE). You may use, change and share it. If you run a changed version for others, let them have its source too.
