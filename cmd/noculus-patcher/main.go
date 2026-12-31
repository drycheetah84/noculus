// Command noculus-patcher makes Quest system images for a Noculus server.
// Give it a build number; it downloads the stock update, gets the server's
// patches and writes checked images. "flash" puts them on the connected
// headset after a lot of checks and questions, "restore" undoes it. Those two
// only know the Quest 3.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/quest-private/meta-backend/internal/patcher"
)

// archives has the stock updates of each model.
var archives = []archive{
	{"Quest 3", "https://files.cocaine.trade/firmware/meta/Quest%203/", "q3_"},
	{"Quest 2", "https://files.cocaine.trade/firmware/meta/Quest%202/", "q2_"},
}

type archive struct{ model, folder, prefix string }

func (a archive) build(number string) string { return a.folder + a.prefix + number + ".zip" }

var (
	buildRe = regexp.MustCompile(`^\d{15,20}$`)
	entryRe = regexp.MustCompile(`href="q[23]_(\d{15,20})\.zip"`)
	client  = &http.Client{Timeout: 5 * time.Minute}
)

func main() {
	server := flag.String("server", "https://noculus.fluxless.net", "address of the Noculus server")
	ota := flag.String("ota", "", "use an update file you already have")
	out := flag.String("out", "", "folder for the images (default noculus-BUILD)")
	flag.BoolVar(&presence, "presence", false, "EXPERIMENTAL: also change the system bundle for online status and calls. If the headset doesn't start, you have to flash other images from the bootloader")
	list := flag.Bool("list", false, "list the builds in the archive")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage:\n  %[1]s [options] flash     make the images for the connected headset and install them\n  %[1]s [options] restore   put the stock system back\n  %[1]s [options] bridge    let somebody help you with the connected headset\n  %[1]s [options] BUILD     only make the images\n\nBUILD is what this prints:\n  adb shell getprop ro.build.version.incremental\n\n", filepath.Base(os.Args[0]))
		flag.PrintDefaults()
	}
	flag.Parse()
	asked := flag.NArg() == 0 && *ota == "" && !*list
	*server = strings.TrimSuffix(*server, "/")
	what := flag.Arg(0)
	if asked {
		what = menu()
	}
	var err error
	switch {
	case flag.NArg() > 1:
		err = errors.New("too many words. Options go first, and flash reads the build from the headset")
	case (what == "flash" || what == "restore" || what == "bridge") && (*ota != "" || *list):
		err = errors.New(what + " doesn't take --ota or --list")
	case what == "flash":
		err = flash(*server, *out)
	case what == "restore":
		err = restore(*out)
	case what == "bridge":
		err = runBridge(*server)
	default:
		err = run(*server, *ota, *out, what, *list)
	}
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

// menu is for people who just open the program.
func menu() string {
	fmt.Print("Noculus system images\n\n  1  Install them on the connected Quest 3\n  2  Only make the images (Quest 3 or Quest 2)\n  3  Put the stock system back\n  4  Let somebody help me with the headset\n\nNumber: ")
	in := bufio.NewReader(os.Stdin)
	a, _ := in.ReadString('\n')
	switch strings.TrimSpace(a) {
	case "1":
		return "flash"
	case "3":
		return "restore"
	case "4":
		return "bridge"
	case "2":
		fmt.Print("Build number (from: adb shell getprop ro.build.version.incremental): ")
		a, _ = in.ReadString('\n')
		return strings.TrimSpace(a)
	}
	return ""
}

func run(server, file, out, build string, list bool) error {
	if list {
		for _, a := range archives {
			builds, err := a.builds()
			if err != nil {
				return err
			}
			fmt.Printf("%s\n%s\n\n", a.model, strings.Join(builds, "\n"))
		}
		return nil
	}
	if file == "" {
		if !buildRe.MatchString(build) {
			return fmt.Errorf("%q isn't a build number, it should look like 53145330037100520", build)
		}
	}
	p, err := fetchPatches(server)
	if err != nil {
		return err
	}
	if file != "" {
		return makeImages(p, file, build, out)
	}
	for _, a := range archives {
		if err = makeImages(p, a.build(build), build, out); !errors.Is(err, patcher.ErrNoBuild) {
			return err
		}
	}
	return err
}

// makeImages works with any build if build is "".
func makeImages(p *patcher.Patches, where, build, out string) error {
	o, err := patcher.OpenOTA(where)
	if err != nil {
		return err
	}
	if build != "" && o.Build != build {
		return fmt.Errorf("the update is build %s, not %s", o.Build, build)
	}
	if !buildRe.MatchString(o.Build) {
		return errors.New("the update doesn't say which build it is")
	}
	out = folder(out, o.Build)
	last := int64(-1)
	err = patcher.Build(o, p, out, say, func(done, total int64) {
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
	full, _ := filepath.Abs(out)
	fmt.Printf("\nThe images are in %s\n", full)
	if o.Device != "eureka" {
		fmt.Printf("\nDON'T FLASH THEM YET. No %s has ever started with images like these.\n", patcher.Models[o.Device])
	}
	return nil
}

// presence is whether to change the bundles that are only done on request.
var presence bool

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
	if !presence {
		p.Bundles = nil
	} else if len(p.Bundles) == 0 {
		return nil, errors.New("the server has nothing for --presence")
	}
	return p, p.Check()
}

func get(address string) ([]byte, error) { return getUpTo(address, 8<<20) }

func getUpTo(address string, most int64) ([]byte, error) {
	r, err := client.Get(address)
	if err != nil {
		return nil, err
	}
	defer r.Body.Close()
	if r.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", address, r.Status)
	}
	return io.ReadAll(io.LimitReader(r.Body, most))
}

func (a archive) builds() ([]string, error) {
	b, err := get(a.folder)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range entryRe.FindAllSubmatch(b, -1) {
		out = append(out, string(m[1]))
	}
	return out, nil
}
