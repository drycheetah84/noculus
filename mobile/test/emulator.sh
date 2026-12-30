#!/bin/bash
# Installs the APK on the running emulator, walks through its first screens and
# fails if one of them doesn't appear. Usage: emulator.sh app.apk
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

see 'Email or username'
adb exec-out screencap -p > screens/sign-in.png
tap 'Create an account'
see 'I already have an account'
adb exec-out screencap -p > screens/register.png
adb logcat -d | grep -E 'FATAL EXCEPTION' && fail 'a running app'
echo 'the app runs'
