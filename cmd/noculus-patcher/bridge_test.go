package main

import (
	"bufio"
	"strings"
	"testing"
	"time"
)

func TestJudge(t *testing.T) {
	for want, commands := range map[verdict][]string{
		readOnly: {"getprop ro.build.version.incremental", "logcat -d", "logcat -d -v time | grep -iE 'hzos|store' | tail -n 200", "logcat -d -s ActivityManager:I '*:S'", "logcat -t 500 --pid=123 | grep -A 3 \"a b\"",
			"dumpsys package com.oculus.store | grep -E \"codePath|versionName\"", "pm list packages -s -f", "pm path com.discord", "dumpsys battery", "ps -A | grep oculus | wc -l", "wm size", "settings get global adb_enabled", "ls -la /data/app", "id", "df -h", "getprop | sort -u"},
		askFirst: {"am force-stop com.oculus.store", "pm uninstall com.oculus.store", "reboot", "logcat -c", "logcat", "logcat -d -f /sdcard/x", "dumpsys battery set level 5", "dumpsys battery reset", "wm size 100x100", "settings put global a 1", "input tap 1 1",
			"getprop; reboot", "getprop && reboot", "getprop & reboot", "getprop $(reboot)", "getprop `reboot`", "getprop \"$(reboot)\"", "getprop > /sdcard/x", "getprop | sh", "getprop | sort -o /sdcard/x", "getprop | grep -f /sdcard/x a", "getprop | grep a /data/x",
			"getprop | tee /sdcard/x", "cat /data/data/x", "grep a /sdcard/x", "date 010100002030", "getprop 'a", "", "|", "getprop |", "GETPROP", "./getprop", "pm clear a", "pm list packages --user 0;x", "settings list", "screencap -p", "su", "find . -delete", "rm /sdcard/a.png", "ls\u00a0-l", "head /sdcard/x", "getprop | head /sdcard/x"},
		never: {"reboot bootloader", "reboot recovery", "reboot fastboot", "dd if=/dev/zero of=/sdcard/x", "cat x > /dev/block/sda", "rm -rf /", "rm -rf /data", "rm -rf /data/*", "rm -r /sdcard /system", "am broadcast -a android.intent.action.MASTER_CLEAR", "ls /persist", "ls /mnt/vendor/persist",
			"mount -o rw,remount /", "getprop\nreboot", "getprop\x1b[2K", "setenforce 0", strings.Repeat("a", 5000), "cmd recovery wipe", "locksettings clear"},
	} {
		for _, c := range commands {
			if got := judge(c); got != want {
				t.Errorf("%.60q: %d instead of %d", c, got, want)
			}
		}
	}
}

func TestBridgeAsks(t *testing.T) {
	ran := []string{}
	do := func(answer string, j bridgeJob) bridgeResult {
		p := &person{clock: time.Unix(0, 0), lines: []string{answer}}
		b := &bridgeClient{a: &asker{bufio.NewReaderSize(p, 256), p, time.Now}, run: func(s string) ([]byte, error) { ran = append(ran, s); return []byte("out"), nil }}
		j.ID = "1"
		return b.do(j)
	}
	if r := do("no", bridgeJob{Kind: "shell", Command: "id"}); !r.OK || string(r.Output) != "out" {
		t.Fatal(r)
	}
	for _, answer := range []string{"no", "", "y", "yes please"} {
		for _, j := range []bridgeJob{{Kind: "shell", Command: "reboot"}, {Kind: "screenshot"}} {
			if r := do(answer, j); r.OK || r.Refused == "" {
				t.Fatal(answer, r)
			}
		}
	}
	for _, j := range []bridgeJob{{Kind: "shell", Command: "reboot bootloader"}, {Kind: "local", Command: "id"}, {Kind: ""}} {
		if r := do("yes", j); r.OK || r.Refused == "" {
			t.Fatal(j, r)
		}
	}
	if r := do("yes", bridgeJob{Kind: "shell", Command: "reboot"}); !r.OK {
		t.Fatal(r)
	}
	if r := do("yes", bridgeJob{Kind: "screenshot", Command: "reboot"}); !r.OK {
		t.Fatal(r)
	}
	if got := strings.Join(ran, ","); got != "id,reboot,screencap -p" {
		t.Fatal(got)
	}
}
