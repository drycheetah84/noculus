package flasher

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fake is a headset on a cable.
type fake struct {
	devices   string
	shell     map[string]string // answers by command
	vars      map[string]string // fastboot variables
	mode      string            // android, bootloader, fastbootd or gone
	stuck     bool              // never reaches fastbootd
	failFlash int               // how many writes fail
	dead      bool              // doesn't start after writing
	refuses   string            // app whose update can't be removed
	flashed   []string
	log       []string
}

func (h *fake) ADB(_ time.Duration, args ...string) (string, error) {
	h.log = append(h.log, "adb "+strings.Join(args, " "))
	if args[0] == "devices" {
		return h.devices, nil
	}
	if h.mode != "android" {
		return "", errors.New("no device")
	}
	if args[2] == "reboot" {
		h.mode = "fastbootd"
		if h.stuck {
			h.mode = "gone"
		}
		return "", nil
	}
	if strings.HasPrefix(args[3], "cmd package uninstall-system-updates ") {
		return "", nil // does nothing on a real headset
	}
	if p, ok := strings.CutPrefix(args[3], "pm uninstall "); ok {
		if p == h.refuses {
			return "Failure [DELETE_FAILED_INTERNAL_ERROR]", errors.New("exit status 1")
		}
		l := strings.Split(h.shell["pm list packages -s -f"], "\n")
		for i := range l {
			if strings.HasSuffix(l[i], "="+p) {
				l[i] = "package:/system_ext/app/X/X.apk=" + p
			}
		}
		h.shell["pm list packages -s -f"] = strings.Join(l, "\n")
		return "Success", nil
	}
	v, ok := h.shell[args[3]]
	if !ok {
		return "", fmt.Errorf("unexpected command %q", args[3])
	}
	return v + "\r\n", nil
}

func (h *fake) Fastboot(_ time.Duration, args ...string) (string, error) {
	h.log = append(h.log, "fastboot "+strings.Join(args, " "))
	if h.mode != "fastbootd" && h.mode != "bootloader" {
		return "", nil
	}
	if args[0] == "devices" {
		return "SER123456\t" + h.mode + "\n", nil
	}
	switch args[2] {
	case "getvar":
		v, ok := h.vars[args[3]]
		if args[3] == "is-userspace" && h.mode == "bootloader" {
			v = "no"
		}
		if !ok {
			return "getvar:" + args[3] + " FAILED", errors.New("exit status 1")
		}
		return args[3] + ": " + v + "\r\nFinished. Total time: 0.001s\r\n", nil
	case "reboot":
		h.mode = "android"
		if len(args) > 3 {
			h.mode = "fastbootd"
		} else if h.dead {
			h.mode = "gone"
		}
		return "", nil
	case "flash":
		if h.failFlash > 0 {
			h.failFlash--
			return "FAILED (remote: 'broken')", errors.New("exit status 1")
		}
		h.flashed = append(h.flashed, args[3]+"="+filepath.Base(filepath.Dir(args[4])))
		return "OKAY", nil
	}
	return "", errors.New("unexpected fastboot command")
}

const build = "53145330037100520"

func setup(t *testing.T) (*fake, *Flasher, string) {
	t.Helper()
	dir := t.TempDir()
	for _, set := range []string{"stock", "modified"} {
		_ = os.Mkdir(filepath.Join(dir, set), 0o755)
		for name, size := range map[string]int{"product": 4096, "system_ext": 8192, "vbmeta_system": 4096} {
			_ = os.WriteFile(filepath.Join(dir, set, name+".img"), []byte(strings.Repeat(set[:1], size)), 0o644)
		}
	}
	sum := sha256.Sum256([]byte(strings.Repeat("s", 4096)))
	h := &fake{
		mode: "android", devices: "List of devices attached\r\nSER123456\tdevice\r\n\r\n",
		shell: map[string]string{
			"getprop ro.product.device": "eureka", "getprop sys.boot_completed": "1",
			"getprop ro.build.version.incremental": build, "getprop ro.boot.slot_suffix": "_a",
			"dumpsys battery": "Current Battery Service state:\n  level: 80\n  scale: 100", "id -u": "0",
			"dd if=/dev/block/by-name/vbmeta_a bs=1 skip=120 count=4 2>/dev/null | od -An -tx1": " 00 00 00 03",
			"head -c 4096 /dev/block/by-name/vbmeta_system_a | sha256sum":                       fmt.Sprintf("%x  -", sum),
			"pm list packages -s -f": "package:/data/app/~~a==/com.oculus.store-b==/base.apk=com.oculus.store\npackage:/data/app/~~c==/com.oculus.browser-d==/base.apk=com.oculus.browser\npackage:/system_ext/app/Horizon/Horizon.apk=com.oculus.horizon",
		},
		vars: map[string]string{"is-userspace": "yes", "product": "eureka", "unlocked": "yes", "snapshot-update-status": "none", "current-slot": "a",
			"partition-size:product_a": "0x1000", "partition-size:system_ext_a": "0x2000"},
	}
	return h, &Flasher{Tools: h, Say: func(string) {}, Wait: func(time.Duration) {}}, dir
}

func all(f *Flasher, dir string) error {
	h, err := f.Find()
	if err != nil {
		return err
	}
	if err := f.Match(h, dir, build); err != nil {
		return err
	}
	if err := f.Flash(h, dir, "modified"); err != nil {
		return err
	}
	return f.WaitForStart(h)
}

func TestFlash(t *testing.T) {
	h, f, dir := setup(t)
	h.failFlash = 1 // one failure is tried again
	if err := all(f, dir); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(h.flashed, " "); got != "product_a=modified system_ext_a=modified" {
		t.Fatal(got)
	}
	hs, _ := f.Find()
	old, err := f.Overridden(hs)
	if err != nil || strings.Join(old, " ") != "com.oculus.store" {
		t.Fatal(old, err)
	}
	h.refuses = "com.oculus.store"
	if left, err := f.RemoveUpdates(hs, old); err != nil || len(left) != 1 {
		t.Fatal("a refusal isn't reported:", left, err)
	}
	h.refuses = ""
	if left, err := f.RemoveUpdates(hs, old); err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
	if _, err := f.RemoveUpdates(hs, []string{"com.oculus.browser"}); err == nil {
		t.Fatal("removed the update of an app that isn't patched")
	}
}

func TestNothingIsWritten(t *testing.T) {
	flags := "dd if=/dev/block/by-name/vbmeta_a bs=1 skip=120 count=4 2>/dev/null | od -An -tx1"
	for name, change := range map[string]func(h *fake){
		"no headset":            func(h *fake) { h.devices = "List of devices attached\n\n" },
		"two devices":           func(h *fake) { h.devices += "OTHER\tdevice\n" },
		"not allowed":           func(h *fake) { h.devices = "SER123456\tunauthorized\n" },
		"another model":         func(h *fake) { h.shell["getprop ro.product.device"] = "panther" },
		"another build":         func(h *fake) { h.shell["getprop ro.build.version.incremental"] = "53145330044500520" },
		"still starting":        func(h *fake) { h.shell["getprop sys.boot_completed"] = "" },
		"no slot":               func(h *fake) { h.shell["getprop ro.boot.slot_suffix"] = "" },
		"low battery":           func(h *fake) { h.shell["dumpsys battery"] = "  level: 49" },
		"unknown battery":       func(h *fake) { h.shell["dumpsys battery"] = "" },
		"no root":               func(h *fake) { h.shell["id -u"] = "2000" },
		"verity on":             func(h *fake) { h.shell[flags] = " 00 00 00 00" },
		"verity unknown":        func(h *fake) { h.shell[flags] = "" },
		"another system":        func(h *fake) { h.shell["head -c 4096 /dev/block/by-name/vbmeta_system_a | sha256sum"] = "00ff  -" },
		"no driver":             func(h *fake) { h.stuck = true },
		"in the bootloader":     func(h *fake) { h.vars["is-userspace"] = "no" },
		"another model there":   func(h *fake) { h.vars["product"] = "hollywood" },
		"locked":                func(h *fake) { h.vars["unlocked"] = "no" },
		"half an update":        func(h *fake) { h.vars["snapshot-update-status"] = "snapshotted" },
		"update unknown":        func(h *fake) { delete(h.vars, "snapshot-update-status") },
		"other slot":            func(h *fake) { h.vars["current-slot"] = "b" },
		"other size":            func(h *fake) { h.vars["partition-size:system_ext_a"] = "0x3000" },
		"size of the first":     func(h *fake) { h.vars["partition-size:product_a"] = "0x0" },
		"partition isn't there": func(h *fake) { delete(h.vars, "partition-size:system_ext_a") },
	} {
		h, f, dir := setup(t)
		change(h)
		if err := all(f, dir); err == nil {
			t.Errorf("%s: accepted", name)
		}
		for _, l := range h.log {
			if strings.Contains(l, " flash ") {
				t.Errorf("%s: %s", name, l)
			}
		}
	}
}

func TestBrokenWriteAndRescue(t *testing.T) {
	h, f, dir := setup(t)
	hs, err := f.Find()
	if err != nil {
		t.Fatal(err)
	}
	h.failFlash = 2
	if err := f.Flash(hs, dir, "modified"); err == nil || !strings.Contains(err.Error(), "restore") || h.mode != "fastbootd" {
		t.Fatalf("a failed write must leave the headset where restore works: %v, %s", err, h.mode)
	}
	h.mode = "bootloader" // somebody restarted it
	if err := f.Rescue(hs, dir); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(h.flashed, " "); got != "product_a=stock system_ext_a=stock" {
		t.Fatal(got)
	}
	h.mode, h.dead = "android", true
	if err := all(f, dir); err == nil || !strings.Contains(err.Error(), "restore") {
		t.Fatal("a headset that doesn't start isn't reported:", err)
	}
	hs.Serial = "OTHER"
	h.mode, h.flashed = "fastbootd", nil
	if f.Rescue(hs, dir) == nil || h.flashed != nil {
		t.Fatal("rescued another headset")
	}
}

func TestOnlyTwoPartitions(t *testing.T) {
	if strings.Join(Partitions, " ") != "product system_ext" {
		t.Fatal("this tool must not write other partitions")
	}
}
