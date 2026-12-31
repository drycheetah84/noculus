package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/flasher"
	"github.com/quest-private/meta-backend/internal/patcher"
)

// flash makes the images for the connected headset and puts them on it. The
// build always comes from the headset, never from the person.
func flash(server, out string) error {
	a, err := newAsker()
	if err != nil {
		return err
	}
	t, err := findTools(a)
	if err != nil {
		return err
	}
	f := &flasher.Flasher{Tools: t, Say: say, Wait: time.Sleep}
	say("Checking the headset")
	h, err := f.Find()
	if err != nil {
		return err
	}
	fmt.Printf("Quest 3 %s, build %s, battery %d %%\n", h.Serial, h.Build, h.Battery)
	if !buildRe.MatchString(h.Build) {
		return fmt.Errorf("the headset runs an unusual build: %q", h.Build)
	}
	dir := folder(out, h.Build)
	p, err := fetchPatches(server)
	if err != nil {
		return err
	}
	if m, err := patcher.ReadMade(dir); err != nil || m.Build != h.Build || m.Patches != p.ID() || flasher.CheckImages(dir, m.Sums) != nil {
		if err := makeImages(p, archive+"q3_"+h.Build+".zip", h.Build, dir); err != nil {
			return err
		}
	}
	m, err := patcher.ReadMade(dir)
	if err != nil {
		return err
	}
	say("Comparing the images with the headset")
	if err := flasher.CheckImages(dir, m.Sums); err != nil {
		return err
	}
	if err := f.Match(h, dir, m.Build); err != nil {
		return err
	}
	if err := a.flash(h.Serial, h.Build, h.Battery); err != nil {
		return err
	}
	// Somebody may have swapped the headset while reading.
	if now, err := f.Find(); err != nil {
		return err
	} else if now.Serial != h.Serial || now.Build != h.Build || now.Slot != h.Slot {
		return errors.New("this isn't the headset from before. Start again")
	}
	if err := remember(dir, h); err != nil {
		return err
	}
	if err := f.Flash(h, dir, "modified"); err != nil {
		return err
	}
	if err := f.WaitForStart(h); err != nil {
		return err
	}
	fmt.Println("\nThe headset runs the new system.")
	old, err := f.Overridden(h)
	if err != nil || len(old) == 0 {
		return err
	}
	if !a.yes("Older updates from Meta hide these patched apps:\n  " + strings.Join(old, "\n  ") + "\nRemove the updates? The apps lose their own data, such as sign-ins and settings. Copy photos you care about off the headset first.") {
		fmt.Println("They stay. These apps keep using Meta's servers.")
		return nil
	}
	left, err := f.RemoveUpdates(h, old)
	if err != nil {
		return err
	}
	if len(left) < len(old) {
		fmt.Println("Removed. Restart the headset once.")
	}
	if len(left) > 0 {
		fmt.Println("These updates are still there and keep using Meta's servers:\n  " + strings.Join(left, "\n  ") + "\nRestart the headset, then try for each of them:  adb shell pm uninstall NAME")
	}
	return nil
}

// restore puts the stock images back, also on a headset that doesn't start.
func restore(out string) error {
	a, err := newAsker()
	if err != nil {
		return err
	}
	t, err := findTools(a)
	if err != nil {
		return err
	}
	f := &flasher.Flasher{Tools: t, Say: say, Wait: time.Sleep}
	h, findErr := f.Find()
	running := findErr == nil
	if !running { // use what flash saved
		dirs := []string{out}
		if out == "" {
			dirs, _ = filepath.Glob("noculus-*")
		}
		found := 0
		for _, d := range dirs {
			if s, err := remembered(d); err == nil {
				h, out = s, d
				found++
			}
		}
		if found != 1 {
			return fmt.Errorf("can't tell which headset this is: %w. Run restore where you ran flash, with --out FOLDER if there are several", findErr)
		}
		fmt.Printf("The headset isn't running normally (%v).\nUsing what was saved when it was flashed.\n", findErr)
	}
	dir := folder(out, h.Build)
	m, err := patcher.ReadMade(dir)
	if err != nil {
		return fmt.Errorf("the stock images aren't in %s: %w", dir, err)
	}
	if err := flasher.CheckImages(dir, m.Sums); err != nil {
		return err
	}
	if m.Build != h.Build {
		return fmt.Errorf("the images are for build %s, the headset had %s", m.Build, h.Build)
	}
	if running {
		if err := f.Match(h, dir, m.Build); err != nil {
			return err
		}
	}
	if err := a.restore(h.Serial, h.Build); err != nil {
		return err
	}
	if running {
		err = f.Flash(h, dir, "stock")
	} else {
		err = f.Rescue(h, dir)
	}
	if err != nil {
		return err
	}
	if err := f.WaitForStart(h); err != nil {
		return errors.New("the stock system is written, but the headset didn't finish starting in 8 minutes")
	}
	fmt.Println("\nThe headset runs the stock system again.")
	return nil
}

func folder(out, build string) string {
	if out != "" {
		return out
	}
	return "noculus-" + build
}

func remember(dir string, h flasher.Headset) error {
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "headset.json"), b, 0o600)
}

func remembered(dir string) (h flasher.Headset, err error) {
	b, err := os.ReadFile(filepath.Join(dir, "headset.json"))
	if err == nil {
		err = json.Unmarshal(b, &h)
	}
	if err == nil && (h.Serial == "" || h.Build == "" || h.Slot == "") {
		err = errors.New("incomplete")
	}
	return h, err
}

func say(s string) { fmt.Println(s) }
