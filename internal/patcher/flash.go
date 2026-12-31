package patcher

const flashText = `System images for a Quest 3 on build BUILD
================================================

EXPERIMENTAL. One headset has run images like these so far. Yours may still
not start afterwards. Only go on with a headset you can afford to lose.

"noculus-patcher flash" does all of this for headsets unlocked with
Quest3Unlocker, with more checks than you can do by hand. These are the
commands for doing it yourself.

These work only if all of this is true:

  - The bootloader is unlocked:
      fastboot getvar unlocked                          must say yes
  - The headset runs exactly this build:
      adb shell getprop ro.build.version.incremental    must say BUILD
  - No update is half installed (checked again below).
  - The battery is above 50 percent and everything you want to keep is copied.

Never relock the bootloader while these images are installed.
Never flash anything from another build.

1. Go to fastbootd. This is not the bootloader screen.

      adb reboot fastboot
      fastboot getvar is-userspace                      must say yes
      fastboot getvar snapshot-update-status            must say none

2. Flash.

      fastboot flash product modified/product.img
      fastboot flash system_ext modified/system_ext.img

   Unlocked with Quest3Unlocker? Verity is off, so skip the next line and
   never touch vbmeta_system.
   Any other headset needs it:

      fastboot flash vbmeta_system modified/vbmeta_system.img

3. Start the headset. The first start takes longer than usual.

      fastboot reboot

4. Apps that Meta updated before still have the old address and hide the
   patched ones. List them:

      adb shell "pm list packages -s -f | grep /data/app"

   and remove the update of each one that changes.txt names. The app stays,
   but loses its own data:

      adb shell pm uninstall com.oculus.store

Going back
----------
If the headset doesn't start: hold the power and volume-down buttons for the
bootloader, run "fastboot reboot fastboot", and repeat step 2 with the files
in "stock" in place of "modified". On a headset that needed vbmeta_system,
flash that one from "stock" too.

Stop if a command fails or a check says something else. Don't flash other
partitions to get around it.
`

// holdText goes with images for models that nobody has tried yet.
const holdText = `System images for a MODEL on build BUILD
================================================

DON'T FLASH THESE. No MODEL has ever started with images like these. They
passed every check that works without a headset, and that isn't enough: the
Quest 3 showed problems that only a real one could show.

"noculus-patcher flash" refuses the MODEL for the same reason. This text gets
replaced with instructions once somebody tried it on a headset they can lose.

Never flash them on another model.
`
