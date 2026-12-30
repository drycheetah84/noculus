#!/bin/bash
# Installs and starts an Android emulator on a GitHub runner.
[ "${GITHUB_ACTIONS:-}" = true ] || { echo 'this script is only for GitHub runners'; exit 1; }
sudo chmod 666 /dev/kvm
# The runner's disk is nearly full of tools that this job doesn't use.
sudo rm -rf /usr/share/dotnet /opt/ghc /usr/local/.ghcup /usr/share/swift "$ANDROID_HOME/ndk"
export PATH="$ANDROID_HOME/cmdline-tools/latest/bin:$ANDROID_HOME/platform-tools:$ANDROID_HOME/emulator:$PATH"
export ANDROID_AVD_HOME="$HOME/.android/avd"
mkdir -p "$ANDROID_AVD_HOME"
echo "$ANDROID_HOME/platform-tools" >> "$GITHUB_PATH"
image='system-images;android-34;google_apis;x86_64'
yes 2> /dev/null | sdkmanager --install emulator platform-tools "$image" > /dev/null
echo no | avdmanager create avd --force -n phone -k "$image" -d pixel_6
sed -i '/^disk.dataPartition.size/d' "$ANDROID_AVD_HOME/phone.avd/config.ini"
echo 'disk.dataPartition.size=2G' >> "$ANDROID_AVD_HOME/phone.avd/config.ini"
df -h "$HOME" | tail -1
nohup emulator -avd phone -no-window -no-audio -no-boot-anim -no-snapshot -no-metrics -gpu swiftshader_indirect -memory 3072 > emulator.log 2>&1 &
pid=$!
for _ in $(seq 120); do
  [ "$(timeout 5 adb shell getprop sys.boot_completed 2> /dev/null | tr -d '\r')" = 1 ] && echo 'emulator is up' && exit 0
  kill -0 $pid 2> /dev/null || { echo 'the emulator ended'; break; }
  sleep 3
done
tail -60 emulator.log
adb devices
exit 1
