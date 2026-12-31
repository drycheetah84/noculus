# Roadmap

The server answers every call that was found in the system apps of firmware 53145330037100520 (see the table in SELF_HOSTING.md). An earlier version of this file claimed "111/111 persisted operations"; many of those replies used field names that no app reads, and about 900 operations weren't on the list. They have been replaced by resolvers built from the recovered response shapes.

## Left on the server
- [x] Try it on a headset: setup, sign-in, Store, installing apps, notifications and photo sync work on a Quest 3
- [ ] Friends, parties and invitations between two headsets
- [ ] Live updates: GraphQL subscriptions over a socket and MQTT push
- [ ] Messages in the headset's own chat screen. `SocialPlatform` syncs them with msys over MQTT (`edge-mqtt.facebook.com:443`, topics `/ls_req` and `/ls_resp`), not GraphQL. Notifications open the website's chat in the browser until then
- [ ] Reply fields of `/account_migration_status_query` and `/user_checks*` are a best guess
- [ ] Content ratings and age ratings for Store apps
- [ ] Rate limits per route, object storage, encrypted PKI at rest, dashboards
- [ ] Reverse proxy samples

## Website
- [x] Store, app pages, accounts, library, headsets with remote install, app management for administrators
- [x] Developer portal: apps owned by a team, builds, release channels, review, achievements, leaderboards, add-ons, destinations, statistics
- [x] People, parties, messages, notifications and photos; writing reviews; account settings; accounts, reports and system updates for administrators
- [ ] Release channels and SDK definitions haven't been tried with a real headset
- [x] Headset sign-in needs a certificate from this server; certificates need a signed-in owner
- [ ] Verify the factory key (DRK) of a headset. Until then somebody with an account could register a serial number before its owner does

## OTA build pipeline
- [x] `noculus-patcher` (`/images` on the website): build number in, checked images out, with server names and the server key changed (see `BUILD_IMAGE.md`)
- [x] Flash them to a headset: it starts and finishes setup
- [x] `noculus-patcher flash` on a headset
- [ ] `noculus-patcher restore` on a headset; so far only a simulated one
- [~] `tools/ota/build_image.py`: makes a verified one-line test image (see `BUILD_IMAGE.md`); `build_ram_boot.py`: a test image for `fastboot boot`. Next: try the RAM image on a headset, then patch server addresses, trust keys and app signatures
- [ ] `otacerts.zip` private OTA key support
- [ ] OTA self-hosting endpoint + client patching validation on sacrificial unit

## Explicit non-goals / safety boundaries
- Never touch controller pairing certs/NVRAM or instruct users to re-pair/reset controllers
- Never include `abl`, `xbl`, `modem`, `persist`, `secdata`, `connsec`, `keystore`, `storsec` in OTA payloads
- No DRM/license bypass for third-party paid content; private catalog is for homebrew/open-source/user-owned content
