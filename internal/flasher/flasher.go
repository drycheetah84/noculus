// Package flasher puts images made by package patcher on a Quest 3, or the
// stock ones back. It only goes ahead on a headset whose state is known to
// work, and nothing here can write another partition than product and
// system_ext.
package flasher

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Tools runs adb and fastboot. Output has both streams, since fastboot
// answers on the error stream.
type Tools interface {
	ADB(limit time.Duration, args ...string) (string, error)
	Fastboot(limit time.Duration, args ...string) (string, error)
}

// Partitions, in the order they are written.
var Partitions = []string{"product", "system_ext"}

const (
	device     = "eureka"
	minBattery = 50
	short      = 30 * time.Second
)

// Flasher works on one headset.
type Flasher struct {
	Tools Tools
	Say   func(string)
	Wait  func(time.Duration) // time.Sleep
}

// Headset is what a running headset says about itself.
type Headset struct {
	Serial, Build, Slot string
	Battery             int
}

func (f *Flasher) shell(serial, command string) (string, error) {
	out, err := f.Tools.ADB(short, "-s", serial, "shell", command)
	return strings.TrimSpace(strings.ReplaceAll(out, "\r", "")), err
}

var deviceLine = regexp.MustCompile(`(?m)^(\S+)\s+(device|unauthorized|offline|recovery|sideload|no permissions.*)\s*$`)

// Find looks at the one connected headset and refuses everything that isn't a
// Quest 3 in the state these images were made for. It changes nothing.
func (f *Flasher) Find() (Headset, error) {
	var h Headset
	out, err := f.Tools.ADB(short, "devices")
	if err != nil {
		return h, fmt.Errorf("adb doesn't work: %w", err)
	}
	found := deviceLine.FindAllStringSubmatch(strings.ReplaceAll(out, "\r", ""), -1)
	switch {
	case len(found) == 0:
		return h, errors.New("no headset found. Connect it with a cable, turn it on, and allow USB debugging when it asks")
	case len(found) > 1:
		return h, errors.New("more than one device is connected. Leave only the headset")
	case found[0][2] != "device":
		return h, fmt.Errorf("the headset is %q. Put it on and allow USB debugging", found[0][2])
	}
	h.Serial = found[0][1]
	prop := func(name string) string {
		if err != nil {
			return ""
		}
		var v string
		v, err = f.shell(h.Serial, "getprop "+name)
		return v
	}
	model, booted := prop("ro.product.device"), prop("sys.boot_completed")
	h.Build, h.Slot = prop("ro.build.version.incremental"), prop("ro.boot.slot_suffix")
	if err != nil {
		return h, fmt.Errorf("the headset stopped answering: %w", err)
	}
	if model != device {
		return h, fmt.Errorf("this is a %q, not a Quest 3. Images for one model break another", model)
	}
	if booted != "1" {
		return h, errors.New("the headset is still starting. Try again when it's done")
	}
	if h.Slot != "_a" && h.Slot != "_b" {
		return h, errors.New("the headset doesn't say which system it runs")
	}
	battery, err := f.shell(h.Serial, "dumpsys battery")
	if err != nil {
		return h, err
	}
	m := regexp.MustCompile(`(?m)^\s*level: (\d+)`).FindStringSubmatch(battery)
	if m == nil {
		return h, errors.New("the headset doesn't say how full its battery is")
	}
	if h.Battery, _ = strconv.Atoi(m[1]); h.Battery < minBattery {
		return h, fmt.Errorf("the battery is at %d %%. Charge it to at least %d %% first", h.Battery, minBattery)
	}
	if id, err := f.shell(h.Serial, "id -u"); err != nil || id != "0" {
		return h, errors.New("adb has no root on this headset, so its state can't be checked. Flash it by hand with FLASH.txt if you know what you're doing")
	}
	// 1: hash trees off, 2: verification off. With them on, changed
	// partitions need a vbmeta_system of their own and the headset may not start.
	flags, err := f.shell(h.Serial, "dd if=/dev/block/by-name/vbmeta"+h.Slot+" bs=1 skip=120 count=4 2>/dev/null | od -An -tx1")
	if err != nil || strings.Join(strings.Fields(flags), "") != "00000003" {
		return h, errors.New("verified boot isn't switched off on this headset. Automatic flashing only works on headsets unlocked with Quest3Unlocker")
	}
	return h, nil
}

// Match proves that the images in dir belong to the headset: same build
// number, and the headset's own vbmeta_system, which describes the whole
// system, is byte for byte the one of that build.
func (f *Flasher) Match(h Headset, dir, build string) error {
	if h.Build != build {
		return fmt.Errorf("the headset runs build %s, but these images are for %s. Flashing them would stop it from starting", h.Build, build)
	}
	b, err := os.ReadFile(filepath.Join(dir, "stock", "vbmeta_system.img"))
	if err != nil {
		return err
	}
	want := sha256.Sum256(b)
	got, err := f.shell(h.Serial, fmt.Sprintf("head -c %d /dev/block/by-name/vbmeta_system%s | sha256sum", len(b), h.Slot))
	if err != nil {
		return err
	}
	if sum, _, _ := strings.Cut(got, " "); sum != hex.EncodeToString(want[:]) {
		return errors.New("the system on the headset isn't the original one of its build. Nothing was changed")
	}
	return nil
}

func (f *Flasher) getvar(serial, name string) (string, error) {
	out, err := f.Tools.Fastboot(short, "-s", serial, "getvar", name)
	if err != nil {
		return "", err
	}
	for _, l := range strings.Split(strings.ReplaceAll(out, "\r", ""), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimPrefix(l, "(bootloader) "), name+":"); ok {
			return strings.TrimSpace(v), nil
		}
	}
	return "", fmt.Errorf("the headset doesn't answer %s", name)
}

// ErrUntouched marks failures from before the first write.
var ErrUntouched = errors.New("nothing was written to the headset")

// Flash restarts the headset into fastbootd, checks it again and writes the
// images from dir/set. set is "modified" or "stock".
func (f *Flasher) Flash(h Headset, dir, set string) error {
	untouched := func(err error) error {
		_, _ = f.Tools.Fastboot(short, "-s", h.Serial, "reboot")
		return fmt.Errorf("%w. %w, and it restarts normally", err, ErrUntouched)
	}
	f.Say("Restarting the headset into flashing mode. Don't unplug it")
	if _, err := f.Tools.ADB(short, "-s", h.Serial, "reboot", "fastboot"); err != nil {
		return fmt.Errorf("the headset doesn't restart: %w. %w", err, ErrUntouched)
	}
	if !f.waitFastboot(h.Serial, 2*time.Minute) {
		return fmt.Errorf("the headset doesn't show up in flashing mode. On Windows this is often a missing driver. %w. Hold its power button until it restarts", ErrUntouched)
	}
	if err := f.checkFastbootd(h, dir, set); err != nil {
		return untouched(err)
	}
	return f.write(h, dir, set)
}

// Rescue writes the stock images to a headset that doesn't start any more and
// is in the bootloader or fastbootd. Its build can't be asked there, so the
// caller must pass what Flash saved.
func (f *Flasher) Rescue(h Headset, dir string) error {
	out, err := f.Tools.Fastboot(short, "devices")
	if err != nil {
		return err
	}
	if !strings.Contains(out, h.Serial) {
		return fmt.Errorf("the headset %s isn't in flashing mode. Hold power and volume down until the bootloader shows, then try again", h.Serial)
	}
	if v, err := f.getvar(h.Serial, "is-userspace"); err != nil || v != "yes" {
		f.Say("Going from the bootloader to flashing mode")
		if _, err := f.Tools.Fastboot(short, "-s", h.Serial, "reboot", "fastboot"); err != nil {
			return err
		}
		f.Wait(10 * time.Second)
		if !f.waitFastboot(h.Serial, 2*time.Minute) {
			return errors.New("the headset doesn't come back in flashing mode")
		}
	}
	if err := f.checkFastbootd(h, dir, "stock"); err != nil {
		return err
	}
	return f.write(h, dir, "stock")
}

func (f *Flasher) waitFastboot(serial string, limit time.Duration) bool {
	for t := time.Duration(0); t < limit; t += 3 * time.Second {
		if out, err := f.Tools.Fastboot(short, "devices"); err == nil && strings.Contains(out, serial) {
			return true
		}
		f.Wait(3 * time.Second)
	}
	return false
}

func (f *Flasher) checkFastbootd(h Headset, dir, set string) error {
	for _, c := range [][3]string{
		{"is-userspace", "yes", "the headset is in the bootloader, not in fastbootd"},
		{"product", device, "this isn't a Quest 3"},
		{"unlocked", "yes", "the bootloader is locked"},
		{"snapshot-update-status", "none", "a system update is half installed. Let it finish or remove it first"},
		{"current-slot", strings.TrimPrefix(h.Slot, "_"), "the headset switched to its other system"},
	} {
		v, err := f.getvar(h.Serial, c[0])
		if err != nil {
			return err
		}
		if v != c[1] {
			return fmt.Errorf("%s (%s: %s)", c[2], c[0], v)
		}
	}
	for _, p := range Partitions {
		st, err := os.Stat(filepath.Join(dir, set, p+".img"))
		if err != nil {
			return err
		}
		v, err := f.getvar(h.Serial, "partition-size:"+p+h.Slot)
		if err != nil {
			return err
		}
		if n, err := strconv.ParseInt(strings.TrimPrefix(v, "0x"), 16, 64); err != nil || n != st.Size() {
			return fmt.Errorf("%s has another size on the headset (%s) than the image", p, v)
		}
	}
	return nil
}

func (f *Flasher) write(h Headset, dir, set string) error {
	for _, p := range Partitions {
		var err error
		for try := range 2 {
			f.Say(fmt.Sprintf("Writing %s. Don't unplug the headset", p))
			var out string
			if out, err = f.Tools.Fastboot(15*time.Minute, "-s", h.Serial, "flash", p+h.Slot, filepath.Join(dir, set, p+".img")); err == nil {
				break
			}
			err = fmt.Errorf("%w: %s", err, lastLine(out))
			if try == 0 {
				f.Say("That failed, trying once more")
				f.Wait(5 * time.Second)
			}
		}
		if err != nil {
			return fmt.Errorf("writing %s failed: %w. DON'T unplug or restart the headset. Run this tool with \"restore\" now", p, err)
		}
	}
	if _, err := f.Tools.Fastboot(short, "-s", h.Serial, "reboot"); err != nil {
		return fmt.Errorf("everything is written, but the headset doesn't restart by itself: %w. Hold its power button", err)
	}
	return nil
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(strings.ReplaceAll(s, "\r", "")), "\n")
	return l[len(l)-1]
}

// WaitForStart waits until Android runs again.
func (f *Flasher) WaitForStart(h Headset) error {
	f.Say("Waiting for the headset to start. This can take a few minutes")
	for t := time.Duration(0); t < 8*time.Minute; t += 5 * time.Second {
		if v, err := f.shell(h.Serial, "getprop sys.boot_completed"); err == nil && v == "1" {
			return nil
		}
		f.Wait(5 * time.Second)
	}
	return errors.New("the headset didn't finish starting in 8 minutes. Run this tool with \"restore\" to put the stock system back")
}

// patched are the packages of the apps that the patcher changes.
var patched = strings.Fields(`com.facebook.spatial_persistence_service com.facebook.wearable.system.location.service com.meta.rl.trust.service
	com.oculus.appsafety com.oculus.avatareditor com.oculus.backuptransportservice com.oculus.bugreportuploader com.oculus.companion.server
	com.oculus.deviceauthserver com.oculus.extrapermissions com.oculus.firsttimenux com.oculus.horizon com.oculus.hzosgallery
	com.oculus.identitymanagement.service com.oculus.integrity com.oculus.metacam com.oculus.nux.ota com.oculus.ocms com.oculus.oemconfig
	com.oculus.os.cm com.oculus.panelapp.library com.oculus.panelapp.settings com.oculus.q4bservice com.oculus.quickpromotionservice
	com.oculus.socialplatform com.oculus.store com.oculus.systemutilities com.oculus.systemux com.oculus.updater com.oculus.userserver2
	com.oculus.vrshell com.oculus.websafety horizon.platform.providers`)

// Overridden lists the patched apps that an older update from Meta hides.
func (f *Flasher) Overridden(h Headset) (out []string, err error) {
	list, err := f.shell(h.Serial, "pm list packages -s -f")
	for _, l := range strings.Split(list, "\n") {
		if i := strings.LastIndexByte(l, '='); strings.HasPrefix(l, "package:/data/app/") && slices.Contains(patched, l[i+1:]) {
			out = append(out, l[i+1:])
		}
	}
	slices.Sort(out)
	return out, err
}

// RemoveUpdates goes back to the versions in the system image and returns the
// apps that refused.
func (f *Flasher) RemoveUpdates(h Headset, packages []string) (left []string, err error) {
	for _, p := range packages {
		if !slices.Contains(patched, p) {
			return nil, fmt.Errorf("%s isn't one of the patched apps", p)
		}
		// For an app of the system image this only removes the update. Android's
		// uninstall-system-updates left them all in place on a real Quest 3.
		if out, err := f.shell(h.Serial, "pm uninstall "+p); err != nil || !strings.Contains(out, "Success") {
			_, _ = f.shell(h.Serial, "cmd package uninstall-system-updates "+p)
		}
	}
	now, err := f.Overridden(h)
	for _, p := range now {
		if slices.Contains(packages, p) {
			left = append(left, p)
		}
	}
	return left, err
}

// CheckImages compares the images with the checksums from when they were made.
func CheckImages(dir string, sums map[string]string) error {
	for _, set := range []string{"modified", "stock"} {
		for _, p := range append([]string{"vbmeta_system"}, Partitions...) {
			name := set + "/" + p
			f, err := os.Open(filepath.Join(dir, set, p+".img"))
			if err != nil {
				return err
			}
			h := sha256.New()
			_, err = io.Copy(h, f)
			f.Close()
			if err != nil {
				return err
			}
			if sums[name] == "" || sums[name] != hex.EncodeToString(h.Sum(nil)) {
				return fmt.Errorf("%s.img changed since it was made. Make the images again", name)
			}
		}
	}
	return nil
}
