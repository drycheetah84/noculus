// Command noculus-patcher makes Quest 3 system images for a Noculus server.
// Give it a build number; it downloads the stock update, gets the server's
// patches and writes checked images. It never touches a headset by itself.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/patcher"
)

const archive = "https://files.cocaine.trade/firmware/meta/Quest%203/"

var (
	buildRe = regexp.MustCompile(`^\d{15,20}$`)
	entryRe = regexp.MustCompile(`href="q3_(\d{15,20})\.zip"`)
	client  = &http.Client{Timeout: time.Minute}
)

func main() {
	server := flag.String("server", "https://noculus.fluxless.net", "address of the Noculus server")
	ota := flag.String("ota", "", "use an update file you already have")
	out := flag.String("out", "", "folder for the images (default noculus-BUILD)")
	list := flag.Bool("list", false, "list the builds in the archive")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [options] BUILD\n\nBUILD is what this prints:\n  adb shell getprop ro.build.version.incremental\n\n", filepath.Base(os.Args[0]))
		flag.PrintDefaults()
	}
	flag.Parse()
	asked := flag.NArg() == 0 && *ota == "" && !*list
	err := run(strings.TrimSuffix(*server, "/"), *ota, *out, flag.Arg(0), *list, asked)
	if err != nil {
		fmt.Fprintln(os.Stderr, "\nStopped:", err)
	}
	if asked && runtime.GOOS == "windows" { // the window would close
		fmt.Print("\nPress Enter to close ")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	if err != nil {
		os.Exit(1)
	}
}

func run(server, file, out, build string, list, ask bool) error {
	if list {
		builds, err := builds()
		fmt.Println(strings.Join(builds, "\n"))
		return err
	}
	if ask {
		var err error
		if build, err = choose(); err != nil {
			return err
		}
	}
	where := file
	if file == "" {
		if !buildRe.MatchString(build) {
			return fmt.Errorf("%q isn't a build number, it should look like 53145330037100520", build)
		}
		where = archive + "q3_" + build + ".zip"
	}
	patches, err := fetchPatches(server)
	if err != nil {
		return err
	}
	o, err := patcher.OpenOTA(where)
	if err != nil {
		return err
	}
	if build != "" && o.Build != build {
		return fmt.Errorf("the update is build %s, not %s", o.Build, build)
	}
	if !buildRe.MatchString(o.Build) {
		return fmt.Errorf("the update doesn't say which build it is")
	}
	if out == "" {
		out = "noculus-" + o.Build
	}
	last := int64(-1)
	err = patcher.Build(o, patches, out, func(s string) { fmt.Println(s) }, func(done, total int64) {
		if p := done * 100 / max(total, 1); p != last {
			last = p
			fmt.Printf("\r  %d%%", p)
			if p >= 100 {
				fmt.Println()
			}
		}
	})
	if err != nil {
		return err
	}
	sums, err := patcher.Sums(out)
	if err != nil {
		return err
	}
	full, _ := filepath.Abs(out)
	fmt.Printf("\nDone. The images are in %s\n\n%s\nThey haven't been tried on a headset yet. Read FLASH.txt in that folder first.\n", full, sums)
	return nil
}

func fetchPatches(server string) (*patcher.Patches, error) {
	if u, err := url.Parse(server); err != nil || u.Scheme != "https" && u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" {
		return nil, fmt.Errorf("the server's address must start with https://")
	}
	b, err := get(server + "/patches.json")
	if err != nil {
		return nil, fmt.Errorf("can't get the patches: %w", err)
	}
	p := &patcher.Patches{}
	if err := json.Unmarshal(b, p); err != nil {
		return nil, fmt.Errorf("can't read the patches: %w", err)
	}
	return p, p.Check()
}

func get(address string) ([]byte, error) {
	r, err := client.Get(address)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", address, r.Status)
	}
	return io.ReadAll(io.LimitReader(r.Body, 8<<20))
}

func builds() ([]string, error) {
	b, err := get(archive)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range entryRe.FindAllSubmatch(b, -1) {
		out = append(out, string(m[1]))
	}
	return out, nil
}

// choose reads the build from a connected headset, or asks.
func choose() (string, error) {
	in := bufio.NewReader(os.Stdin)
	if b, err := exec.Command("adb", "shell", "getprop ro.product.device; getprop ro.build.version.incremental").Output(); err == nil {
		if f := strings.Fields(string(b)); len(f) == 2 && f[0] == "eureka" && buildRe.MatchString(f[1]) {
			fmt.Printf("The connected Quest 3 runs build %s. Use it? [Y/n] ", f[1])
			a, _ := in.ReadString('\n')
			if a = strings.ToLower(strings.TrimSpace(a)); a == "" || a == "y" || a == "yes" {
				return f[1], nil
			}
		}
	}
	fmt.Print("Build number of the headset (from: adb shell getprop ro.build.version.incremental): ")
	a, err := in.ReadString('\n')
	if err != nil && a == "" {
		return "", fmt.Errorf("no build number given")
	}
	return strings.TrimSpace(a), nil
}
