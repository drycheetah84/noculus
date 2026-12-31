#!/bin/bash
# Installs the APK on the running emulator, makes an account on the server that
# listens on this computer's port 8080, uploads a picture and looks at the other
# pages. Fails if something doesn't appear. Usage: emulator.sh app.apk
set -u
app=net.noculus.phone
mkdir -p screens
adb install -r "$1" || exit 1
adb logcat -c
# A slow emulator says that System UI isn't responding, on top of the app.
adb shell settings put global hide_error_dialogs 1
adb shell am broadcast -a android.intent.action.CLOSE_SYSTEM_DIALOGS > /dev/null
adb shell am start -W -n $app/.MainActivity || exit 1

dump() { adb shell uiautomator dump /sdcard/ui.xml > /dev/null 2>&1; adb exec-out cat /sdcard/ui.xml; }
fail() {
  echo "missing on the screen: $1"
  adb exec-out screencap -p > screens/failed.png
  adb logcat -d | grep -E 'ReactNativeJS|AndroidRuntime|FATAL' | tail -60
  exit 1
}
see() {
  for _ in $(seq 30); do dump | grep -qF "$1" && return; sleep 1; done
  fail "$1"
}
tap() {
  see "$1"
  read -r x y < <(dump | tr '>' '\n' | grep -F "\"$1\"" | tail -1 | sed -E 's/.*bounds="\[([0-9]+),([0-9]+)\]\[([0-9]+),([0-9]+)\]".*/\1 \2 \3 \4/' | awk '{print int(($1+$3)/2), int(($2+$4)/2)}')
  adb shell input tap "$x" "$y"
}

shot() { adb exec-out screencap -p > "screens/$1.png"; }
write() { # label, text without spaces
  tap "$1"; sleep 1
  adb shell input keycombination 113 29 # everything in the field
  adb shell input text "$2"
  sleep 1
}

# A picture of 12 MB, which goes up in two pieces.
python3 - <<'P'
import os, struct, zlib
side = 2000
raw = b''.join(b'\0' + os.urandom(side * 3) for _ in range(side))
part = lambda t, d: struct.pack('>I', len(d)) + t + d + struct.pack('>I', zlib.crc32(t + d))
open('noise.png', 'wb').write(b'\x89PNG\r\n\x1a\n' + part(b'IHDR', struct.pack('>IIBBBBB', side, side, 8, 2, 0, 0, 0)) + part(b'IDAT', zlib.compress(raw, 0)) + part(b'IEND', b''))
P
adb push noise.png /sdcard/Pictures/noise.png > /dev/null
adb shell content call --uri content://media --method scan_file --arg /sdcard/Pictures/noise.png > /dev/null

see 'Email or username'
shot sign-in
tap 'Create an account'
see 'I already have an account'
write Server 10.0.2.2:8080
write Email emma@example.test
write Username emma
write Password correct-horse-battery
adb shell input keyevent 4 # hides the keyboard
sleep 1
shot register
tap 'Create account'
see 'There are no apps yet'
shot store
tap Photos
tap 'Upload from this phone'
sleep 6
shot picker
read -r x y < <(dump | tr '>' '\n' | grep -E 'content-desc="(Photo|noise|Image)[^"]*"|text="noise.png"' | head -1 | sed -E 's/.*bounds="\[([0-9]+),([0-9]+)\]\[([0-9]+),([0-9]+)\]".*/\1 \2 \3 \4/' | awk '{print int(($1+$3)/2), int(($2+$4)/2)}')
[ -n "${x:-}" ] || { dump | tr '>' '\n' | grep -oE '(text|content-desc)="[^"]+"' | head -40; fail 'a picture in the picker'; }
adb shell input tap "$x" "$y"
sleep 2
read -r x y < <(dump | tr '>' '\n' | grep -E 'text="(Add|Done|Select|Open|ADD|SELECT|OPEN)[^"]*"' | tail -1 | sed -E 's/.*bounds="\[([0-9]+),([0-9]+)\]\[([0-9]+),([0-9]+)\]".*/\1 \2 \3 \4/' | awk '{print int(($1+$3)/2), int(($2+$4)/2)}')
[ -n "${x:-}" ] && adb shell input tap "$x" "$y"
see 'GB used'
sleep 3
shot photos
tap Messages
see 'No messages yet'
tap Headsets
see 'Enter a headset code'
shot headsets
tap You
see 'Developer portal'
shot you
tap Privacy
see 'Private profile'
shot privacy
adb logcat -d | grep -E 'FATAL EXCEPTION' && fail 'a running app'
echo 'the app works'
