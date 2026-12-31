# Building and flashing a modified image

## The patcher

`noculus-patcher` makes images whose system apps use your server. `/images` on the website has it for Windows, Mac and Linux. **One Quest 3 (build 53145330037100520, unlocked with Quest3Unlocker) has started with them and finished its setup.**

```bash
noculus-patcher 53145330037100520                       # the build that is on the headset
noculus-patcher --list                                  # builds in the archive
noculus-patcher --ota q3.zip --server https://my.server # own file, own server
```

`noculus-patcher flash` also puts them on the headset and `noculus-patcher restore` undoes it. `flash` has worked on one real headset; `restore` has only been tested with a simulated one. It

- takes the build from the headset, never from the person, and compares the headset's `vbmeta_system` with the one of that build;
- wants a Quest 3 with root over adb, verity switched off (`vbmeta` flags 3), 50 % battery, no pending update and partitions of the right size, and checks again in fastbootd before it writes;
- writes only `product` and `system_ext`, and starts the headset normally if a check fails;
- asks questions that can't be answered with Enter or `yes`, too fast, or from a script. There is no option to skip them;
- offers to remove older updates of the patched apps, which otherwise keep using Meta's servers.

To make the images it

1. reads the update for that build from `files.cocaine.trade` and fetches only `product`, `system_ext` and `vbmeta_system` (about 550 MB instead of 1.3 GB), checked against the update's own hashes;
2. gets `/patches.json` from the server: which names stand in for Meta's, and the server's public key;
3. changes the names in apps, native libraries and app bundles, and `FRL_EUREKA_SERVER_KEY`, where they are. No file moves or grows. Dex files sort their strings, so references to strings that change places are renumbered;
4. renews the checksums and hash trees, signs `vbmeta_system` with a key of its own (`avb.pem`), and verifies the result;
5. writes `stock`, `modified`, `changes.txt` and `FLASH.txt` with the commands for flashing and for going back.

It can't write other partitions than those three.

What the server needs: a name of the same length for each of Meta's, all leading to the same server, with a certificate from a public authority that Meta's apps pin (Let's Encrypt is one; if Cloudflare picks another, apps refuse the connection). Set them in `META_PATCH_HOSTS`; `deploy/remote.sh` has the ones for `noculus.fluxless.net`. A name should sort close to the one it replaces, because Horizon has more strings than some instructions can count to; the patcher stops if it doesn't fit.

Known limits:

- Changed apps start slower until Android compiles them again, because their precompiled code no longer fits.
- The bundle in `Integrity` stays as it is: it doesn't fit after compressing. That app's own screens still ask Meta.
- `TransportManager` still uploads to Meta: its compressed code doesn't fit after the change.
- Images made before 31 December 2026, 15:30 UTC, send photos of the headset's sync to Meta (`rupload.facebook.com`), which refuses them. Even older ones leave `graph.facebook-hardware.com` alone, so the headset can't sign itself in (`DeviceAuthServer`) and nothing installs. Make and flash them again.
- MQTT and gateway addresses for live updates still point to Meta.
- Tried with builds 53145330037100520, 53145330044500520 and 52641960034500520. 2024 builds such as 50105190000000510 are refused.
- Newer versions of system apps in `/data` win over the ones in the image; `FLASH.txt` says how to remove them.

## Quest 2

The tool also makes images for the Quest 2 (`hollywood`), but **nobody has started one with them yet, so don't flash them**. `flash` and `restore` refuse the Quest 2, and FLASH.txt says the same.

- `noculus-patcher 52371960023100150` makes them for the only build that Quest3Unlocker can unlock on a Quest 2. 33 apps change; dexdump and e2fsck find nothing wrong.
- The Quest 2 uses SHA-1 for its hash trees and an ARM filter in the update's compression.
- `TransportManager` and the JavaScript of `Integrity` still know Meta's addresses, because the changed files don't fit.
- Before `flash` can support it: check partition sizes and the state after the unlock on a real Quest 2, and try images and `restore` on one that its owner can afford to lose.

## The first test image

`tools/ota/build_image.py` turns the stock full OTA into a modified set of partitions. At the moment it makes only the first test: `product` with one extra line in `/product/etc/build.prop`. **It has been checked offline but not yet flashed to a headset.**

```bash
python3 tools/ota/build_image.py q3_53145330037100520.zip out
```

It needs Python 3.8+ and `openssl` (on Windows use WSL). `out/stock` holds the untouched partitions, `out/modified` the changed ones. Both pairs are verified before the script reports success. Don't commit or share them: they contain Meta's software. Keep `out/avb.pem` private.

## Headsets unlocked with Quest3Unlocker

[Quest3Unlocker](https://github.com/GoshaByte/Quest3Unlocker) 1.0.2 does more than unlock. Read from its code and compared with this OTA, for build 53145330037100520:

| Partition (active slot) | After the tool |
| --- | --- |
| `vbmeta` | Meta's, flashed with verity and verification switched off |
| `vbmeta_system` | Meta's, unchanged |
| `boot` | stock kernel; `enforcing=0` on the command line; `ro.secure=0`, `ro.adb.secure=0`, `ro.debuggable=1`; one byte of the recovery's `init` |
| `system` | the same four properties, and `/system/bin/init` changed so that it can open the encrypted storage |

So for such a headset:

- Make the RAM test from the installed `boot`, not the stock one: `build_ram_boot.py OTA.zip ram installed-boot.img`, and skip `stock-boot.img`. Stock `boot` with the changed `system` is untested.
- Verity is off, so flash **only `product` and `system_ext`** (for the first test image only `product`). Leave `vbmeta_system` alone, both ways.
- Never flash the stock `vbmeta`, `boot` or `system` on its own: they only fit together.
- Don't install system updates. They bring stock partitions.
- `adb` has root without asking. Anyone with a cable has it too.

Check first that the tool finished: `ro.debuggable` is 1, `getenforce` says `Permissive`, and the SHA-256 of `boot` is `70e5658327dfe65153e13fe99338d73fc1c582f27e4acfbf988b65b60b126538`.

The rest of this page is for a headset with stock partitions.

## Test from RAM first

`fastboot boot` starts a boot image from RAM without flashing a partition. The command is in this build's bootloader; **whether it works on a headset has not been tried yet.**

```bash
python3 tools/ota/build_ram_boot.py q3_53145330037100520.zip ram
adb shell getprop ro.build.version.incremental   # must be 53145330037100520
adb reboot bootloader                            # the bootloader, not fastbootd
fastboot getvar unlocked                         # must say yes
fastboot boot ram/stock-boot.img                 # first the untouched image
```

If the headset starts normally, repeat with `ram/ram-boot.img` and check:

```bash
adb shell getprop ro.boot.noculus                # prints ram
```

After a normal reboot the property is gone. Type `fastboot boot`, never `fastboot flash boot`: that partition also holds the recovery. If the headset hangs, hold the power button until it restarts. Android still writes its data as usual, and the bootloader may update the slot's boot flags.

The changed image has one extra file in its ramdisk, `/system/etc/ramdisk/build.prop`, which init reads during startup. Replacing apps from RAM needs more than this and isn't built yet.

## Before flashing

- The bootloader must be unlocked, and `critical` alone may not be enough: `fastboot getvar unlocked` should say `yes`.
- The headset must run exactly the build that the OTA is for (`adb shell getprop ro.build.version.incremental`). `vbmeta_system` describes `system` and `system_ext` too, so with another build it won't boot.
- No update may be half installed: in fastbootd `fastboot getvar snapshot-update-status` must say `none`.
- Copy off anything you want to keep, and charge the headset.

## Flash

```bash
adb reboot fastboot                  # fastbootd, not the bootloader
fastboot getvar is-userspace         # must say yes
fastboot getvar snapshot-update-status
fastboot flash product out/modified/product.img
fastboot flash vbmeta_system out/modified/vbmeta_system.img
fastboot reboot
adb shell grep noculus /product/etc/build.prop
```

The last command prints `ro.noculus.test=1` if it worked.

## Go back

Start the bootloader, run `fastboot reboot fastboot`, and repeat both flash commands with `out/stock`. Always flash the two files as a pair.

- **Never relock the bootloader while modified files are installed.** The headset may not start again.
- Stop if a command fails or a check gives another answer. Don't work around it by flashing other partitions.

## How it works

- `product`, `system` and `system_ext` are ext4 with shared blocks, so files can't simply be rewritten. The test replaces a comment with text of the same length and leaves the file system as it is.
- Their hash trees are described in `vbmeta_system`, which `vbmeta` ties to a Meta key. The script signs a new `vbmeta_system` with its own key; an unlocked bootloader accepts the difference.
- `fastbootd` is part of the recovery in `boot`, which stays stock, so a broken `product` doesn't take away the way back.
