# Installing Noculus on a Quest 3

Read all of this before you start. Plan an hour, most of it waiting.

> [!CAUTION]
> **Your headset may never start again**, and nobody will fix it for you. Don't count on the warranty. Only go on if the headset is yours and you can afford to lose it.

**Only the Quest 3.** Not the 3S, Pro or 2. The tool refuses them, and images for one model break another.

## Before you start

- [ ] A Quest 3 on a build that [Quest3Unlocker](https://github.com/GoshaByte/Quest3Unlocker) supports. Its README lists them. Turn off automatic updates, so that it stays there
- [ ] **Everything you want to keep is copied off the headset. Unlocking erases it**
- [ ] A computer with 4 GB of free space, and a USB cable that carries data
- [ ] A battery of at least 50 %
- [ ] An account at [noculus.fluxless.net](https://noculus.fluxless.net)
- [ ] The Noculus phone app, see [step 3](#3-set-it-up-with-your-phone)

## 1. Unlock it

Follow the README of [Quest3Unlocker](https://github.com/GoshaByte/Quest3Unlocker). It isn't part of Noculus and has its own risks. **The first unlock erases the headset.**

You're done when the headset starts again and this prints `0`:

```
adb shell id -u
```

If your computer doesn't know `adb`, get Google's [platform tools](https://developer.android.com/tools/releases/platform-tools).

## 2. Install Noculus

Leave the headset on and connected.

**Windows**

```powershell
curl.exe -o noculus-patcher.exe https://noculus.fluxless.net/downloads/noculus-patcher-windows.exe
.\noculus-patcher.exe flash
```

**Mac and Linux:** the commands are at [noculus.fluxless.net/images](https://noculus.fluxless.net/images).

The tool

1. reads which build your headset runs, and stops if anything is different from what it knows to work,
2. downloads about 550 MB of Meta's update for that build and changes 33 of its apps on your computer,
3. asks you a few questions. Read them. You can't skip them,
4. writes two parts of the system, `product` and `system_ext`. This takes about 10 minutes. **Don't unplug the headset,**
5. offers to remove Meta's newer versions of the changed apps. **Answer yes**, or they keep hiding the changed ones. Those apps lose their own settings, so copy photos off the headset first if you want to keep them.

The first start takes longer than usual.

## 3. Set it up with your phone

The phone app takes the place of Meta's. The headset only gets its certificate through it.

- **Android:** install the APK `noculus-android`.
- **iPhone:** `noculus-ios-unsigned` has to be signed first, for example with [Sideloadly](https://sideloadly.io) or [AltStore](https://altstore.io) and your Apple ID. With a free Apple ID that lasts seven days, then you do it again.

Both are at the bottom of the newest green run under **Actions → Phone app**. You need to be signed in to GitHub. If you can't see it, ask whoever invited you.

Then:

1. Sign in with your Noculus account.
2. Turn the headset on, keep it next to the phone and tap **Headsets → Set up a headset**.
3. Pick the one whose five digits match the headset, choose your Wi-Fi and wait until everything is ticked.

If the headset asks for a code instead, enter it in the app under **Enter a headset code** or at [noculus.fluxless.net/device](https://noculus.fluxless.net/device).

## Never do these

- **Don't install a system update from Meta.** It takes Noculus off again and may not start.
- **Don't lock the bootloader** while Noculus is installed. The headset won't start.
- **Don't factory reset it.** It may lose something that only Meta can put back. Nobody has tested it.
- **Don't flash files from another build or another headset.**

## Updating Noculus

When we add another address, headsets have to be installed again to use it. Download the tool again and run `flash`. Your apps, photos and sign-in should stay.

## If something goes wrong

| What happens | What to do |
|---|---|
| The tool stops | Read what it says. Until it says that it is writing, nothing was changed |
| **Writing failed** | **Don't unplug the headset.** Run `noculus-patcher restore` in the same folder |
| The headset doesn't start | Hold power and volume down until the bootloader shows, connect it, run `noculus-patcher restore` in the same folder |
| The Store loads forever | Meta's newer Store hides the changed one: `adb shell pm uninstall com.oculus.store`, then `adb reboot` |
| "Your server can't be reached" in the phone app | Check that the headset's Wi-Fi has internet, then start `flash` again with a fresh download of the tool |
| Chats stay empty | Flash again with a fresh download of the tool. New messages can take up to a minute to show up. [noculus.fluxless.net/chats](https://noculus.fluxless.net/chats) in the headset's browser also works |

## Experimental: `-presence`

`noculus-patcher -presence -out OTHER-FOLDER flash` also changes the system bundle behind online status, parties and calls, so that it asks Noculus. The server answers its live questions (who is online, parties, groups), but **this has not been confirmed on a headset yet, and calls don't work yet**. If you flashed it before 2027, flash it again: the older one didn't sign in. The bundle is signed with a new key, and if Android refuses it, the headset may not start until you flash other images from the bootloader. Only use it if you know how to do that, and keep the folder of the images that work.

## Let somebody help you

`noculus-patcher bridge` lets one person look at the connected headset over the internet, without opening your computer to them. It shows a code; whoever you give it to can read the headset's state, log and app list until you close the window. The log can contain private things.

Anything that could change the headset, and every picture of what it shows, waits for your yes. Commands that could keep it from starting never run. Nothing can run on your computer itself, and each command shows up in the window.

## Going back to Meta

```
noculus-patcher restore
```

Run it in the folder where you ran `flash`: it uses the unchanged images that were saved there. It has only been tested with a simulated headset so far. The bootloader stays unlocked; leave it that way.
