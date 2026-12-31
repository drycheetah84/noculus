package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type tools struct{ adb, fastboot string }

func (t tools) ADB(limit time.Duration, args ...string) (string, error) {
	return call(limit, t.adb, args...)
}

func (t tools) Fastboot(limit time.Duration, args ...string) (string, error) {
	return call(limit, t.fastboot, args...)
}

func call(limit time.Duration, name string, args ...string) (string, error) {
	ctx, stop := context.WithTimeout(context.Background(), limit)
	defer stop()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if ctx.Err() != nil {
		err = errors.New("no answer in time")
	}
	return string(out), err
}

// findTools uses the adb and fastboot of the computer or, if somebody agrees,
// downloads Google's.
func findTools(a *asker) (tools, error) {
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	here, err := filepath.Abs("platform-tools")
	if err != nil {
		return tools{}, err
	}
	own := tools{filepath.Join(here, "adb"+exe), filepath.Join(here, "fastboot"+exe)}
	if isFile(own.adb) && isFile(own.fastboot) {
		return own, nil
	}
	adb, err1 := exec.LookPath("adb")
	fastboot, err2 := exec.LookPath("fastboot")
	if err1 == nil && err2 == nil {
		return tools{adb, fastboot}, nil
	}
	name := map[string]string{"windows": "windows", "darwin": "darwin", "linux": "linux"}[runtime.GOOS]
	if name == "" || runtime.GOOS == "linux" && runtime.GOARCH != "amd64" {
		return tools{}, errors.New("adb and fastboot are missing. Install Android's platform tools first")
	}
	if !a.yes("This needs Google's adb and fastboot, which aren't on this computer. Download them from Google (about 15 MB) into the folder platform-tools?") {
		return tools{}, errNo
	}
	b, err := getUpTo("https://dl.google.com/android/repository/platform-tools-latest-"+name+".zip", 64<<20)
	if err != nil {
		return tools{}, err
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return tools{}, err
	}
	for _, f := range z.File {
		// Files right in platform-tools/ are all that adb and fastboot need.
		if dir, file := path.Split(f.Name); dir != "platform-tools/" || file == "" || strings.ContainsAny(file, `\:`) {
			continue
		} else if err := unpack(f, filepath.Join(here, file)); err != nil {
			return tools{}, err
		}
	}
	if !isFile(own.adb) || !isFile(own.fastboot) {
		return tools{}, fmt.Errorf("the download from Google has no adb")
	}
	return own, nil
}

func unpack(f *zip.File, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	w, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(w, io.LimitReader(r, 256<<20)); err != nil {
		w.Close()
		return err
	}
	return w.Close()
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}
