package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"regexp"
	"slices"
	"strings"
	"time"
)

// bridge lets a helper look at the connected headset through the server. What
// may run is decided here and not by the helper or the server: only commands
// in the headset's shell, never on this computer. Those that can't change
// anything run at once, others after a yes, and some never.

const (
	bridgeOutput = 4 << 20
	bridgeTime   = 60 * time.Second
)

type verdict int

const (
	askFirst verdict = iota
	readOnly
	never
)

// forbidden can leave a headset that doesn't start or lose what only Meta can
// put back. A yes typed in a hurry must not be enough for that.
var forbidden = regexp.MustCompile(`(?i)/dev/|\bdd\b|mkfs|fastboot|bootloader|recovery|sideload|/persist|\bnvram\b|\bflash|\bwipe|master_clear|factory.?reset|\bmount\b|\bremount\b|verity|\bsetenforce\b|keystore|update_engine|locksettings|\brm\s.*\s/(\s|\*|system|vendor|product|data/?(\s|\*|$)|$)`)

// judge decides about a command for the headset's shell.
func judge(command string) verdict {
	if len(command) > 4000 || strings.ContainsFunc(command, func(r rune) bool { return r < ' ' || r == 0x7f }) || forbidden.MatchString(command) {
		return never
	}
	steps, ok := split(command)
	if !ok {
		return askFirst
	}
	for i, words := range steps {
		if len(words) == 0 || i == 0 && !harmless(words) || i > 0 && !filters(words) {
			return askFirst
		}
	}
	return readOnly
}

// split takes a pipeline of plain words apart. Anything else that a shell
// gives a meaning to makes it fail.
func split(command string) (steps [][]string, ok bool) {
	var words []string
	var word strings.Builder
	in, quote := false, rune(0)
	end := func() {
		if in {
			words = append(words, word.String())
		}
		in = false
		word.Reset()
	}
	for _, r := range command {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == '\'' || quote == '"' && !strings.ContainsRune("$`\\!", r):
			word.WriteRune(r)
		case quote != 0:
			return nil, false
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ':
			end()
		case r == '|':
			end()
			steps, words = append(steps, words), nil
		case strings.ContainsRune("$`\\;&<>(){}[]*?~!#^", r) || r > '~':
			return nil, false
		default:
			in = true
			word.WriteRune(r)
		}
	}
	end()
	return append(steps, words), quote == 0
}

var (
	numberRE  = regexp.MustCompile(`^-?[0-9]{1,6}$`)
	plainRE   = regexp.MustCompile(`^[A-Za-z0-9_.:/][A-Za-z0-9_.:/=-]*$`)
	grepRE    = regexp.MustCompile(`^-([EFivcown]+|[ABCm][0-9]{0,5})$`)
	dumpWith  = []string{"package", "activity", "meminfo"} // look at one app or part
	dumpAlone = []string{"battery", "window", "notification", "wifi", "connectivity", "power", "diskstats", "display", "cpuinfo", "media_session", "audio", "bluetooth_manager"}
)

func harmless(w []string) bool {
	rest := w[1:]
	plain := !slices.ContainsFunc(rest, func(s string) bool { return !plainRE.MatchString(s) })
	switch w[0] {
	case "id", "whoami", "uptime", "date":
		return len(rest) == 0
	case "getprop":
		return len(rest) <= 1 && plain
	case "df", "ps", "ls":
		return !slices.ContainsFunc(rest, func(s string) bool {
			return !plainRE.MatchString(s) && !regexp.MustCompile(`^-[A-Za-z]+$`).MatchString(s)
		})
	case "wm":
		return len(rest) == 1 && (rest[0] == "size" || rest[0] == "density")
	case "settings":
		return len(rest) >= 2 && (rest[0] == "get" || rest[0] == "list") && plain
	case "pm":
		return len(rest) > 0 && (rest[0] == "path" && plain || rest[0] == "list" && !slices.ContainsFunc(rest, func(s string) bool {
			return !plainRE.MatchString(s) && !regexp.MustCompile(`^-[fdes3iuU]$`).MatchString(s)
		}))
	case "dumpsys":
		return len(rest) > 0 && plain && (slices.Contains(dumpWith, rest[0]) || len(rest) == 1 && slices.Contains(dumpAlone, rest[0]))
	case "logcat":
		stops := false
		for i := 0; i < len(rest); i++ {
			switch s := rest[i]; {
			case s == "-d":
				stops = true
			case (s == "-t" || s == "-v" || s == "-b") && i+1 < len(rest) && plainRE.MatchString(rest[i+1]):
				stops = stops || s == "-t"
				i++
			case s == "-s", s == "*:S", regexp.MustCompile(`^--pid=[0-9]+$`).MatchString(s), regexp.MustCompile(`^[A-Za-z0-9_.*-]+:[VDIWEFS]$`).MatchString(s) && s[0] != '-':
			default:
				return false
			}
		}
		return stops
	}
	return false
}

// filters only pass text on. One that is given a file could read or write it.
func filters(w []string) bool {
	words := 0
	for i, s := range w[1:] {
		switch w[0] {
		case "grep":
			if !grepRE.MatchString(s) && !(numberRE.MatchString(s) && regexp.MustCompile(`^-[ABCm]$`).MatchString(w[i])) {
				if words++; words > 1 || strings.HasPrefix(s, "-") {
					return false
				}
			}
		case "head", "tail":
			if s != "-n" && !numberRE.MatchString(s) {
				return false
			}
		case "sort":
			if !regexp.MustCompile(`^-[urn]+$`).MatchString(s) {
				return false
			}
		case "uniq", "wc":
			if s != "-c" && s != "-l" {
				return false
			}
		}
	}
	return slices.Contains([]string{"grep", "head", "tail", "sort", "uniq", "wc"}, w[0])
}

type bridgeJob struct{ ID, Kind, Command string }

type bridgeResult struct {
	ID      string `json:"id"`
	OK      bool   `json:"ok"`
	Refused string `json:"refused,omitempty"`
	Output  []byte `json:"output"`
}

type bridgeClient struct {
	server, host string
	code         string
	until        time.Time
	a            *asker
	run          func(shell string) ([]byte, error) // in the headset
}

func (b *bridgeClient) call(ctx context.Context, method, path string, body, to any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, stop := context.WithTimeout(ctx, time.Minute)
	defer stop()
	r, err := http.NewRequestWithContext(ctx, method, b.server+path, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	if b.host != "" {
		r.Header.Set("Authorization", "Bearer "+b.host)
	}
	res, err := client.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		var e struct{ Error struct{ Message string } }
		_ = json.Unmarshal(out, &e)
		return bridgeError{res.StatusCode, e.Error.Message}
	}
	return json.Unmarshal(out, to)
}

type bridgeError struct {
	status  int
	message string
}

func (e bridgeError) Error() string {
	return fmt.Sprintf("the server answered %d: %s", e.status, e.message)
}

// do carries out one job, or says why not.
func (b *bridgeClient) do(j bridgeJob) bridgeResult {
	res, command, what := bridgeResult{ID: j.ID}, j.Command, ""
	v := never
	switch j.Kind {
	case "shell":
		v = judge(command)
		what = fmt.Sprintf("%q", command) // a command can't hide itself with control characters
	case "screenshot":
		v, command, what = askFirst, "screencap -p", "a picture of what the headset shows right now"
	}
	now := time.Now().Format("15:04:05")
	switch v {
	case never:
		fmt.Fprintf(b.a.out, "%s  refused  %s\n", now, what)
		res.Refused = "this tool never runs such commands"
		return res
	case askFirst:
		fmt.Fprint(b.a.out, "\a")
		if !b.a.yes("The helper wants to run something that can CHANGE the headset, or see it:\n\n  " + what + "\n\nAllow it once?") {
			res.Refused = "the owner said no"
			return res
		}
	default:
		fmt.Fprintf(b.a.out, "%s  looks at %s\n", now, what)
	}
	out, err := b.run(command)
	if len(out) > bridgeOutput {
		if j.Kind == "screenshot" {
			res.Refused = "the picture is too large"
			return res
		}
		out = out[len(out)-bridgeOutput:]
	}
	res.Output, res.OK = out, err == nil
	return res
}

func (b *bridgeClient) loop(ctx context.Context) error {
	var last bridgeResult
	for fails := 0; ctx.Err() == nil && time.Now().Before(b.until); {
		var j bridgeJob
		if err := b.call(ctx, "POST", "/bridge/next", last, &j); err != nil {
			var said bridgeError
			if errors.As(err, &said) && said.status == http.StatusNotFound && time.Now().Before(b.until) {
				// The server started again and forgot about us.
				again := *b
				again.host = ""
				if again.call(ctx, "POST", "/bridge", map[string]string{"host": b.host, "code": b.code}, &struct{}{}) == nil {
					fmt.Fprintf(b.a.out, "%s  connected again, same code\n", time.Now().Format("15:04:05"))
					last = bridgeResult{}
					continue
				}
			}
			if ctx.Err() == nil && !time.Now().Before(b.until) {
				return errors.New("the time is up. Start it again for a new code")
			}
			if fails++; fails > 60 && ctx.Err() == nil {
				return fmt.Errorf("the connection was lost: %w", err)
			}
			select {
			case <-time.After(3 * time.Second):
			case <-ctx.Done():
			}
			continue
		}
		fails, last = 0, bridgeResult{}
		if j.ID != "" {
			last = b.do(j)
		}
	}
	return nil
}

func runBridge(server string) error {
	if u, err := url.Parse(server); err != nil || u.Scheme != "https" && u.Hostname() != "127.0.0.1" {
		return errors.New("the server's address must start with https://")
	}
	a, err := newAsker()
	if err != nil {
		return errors.New("this needs a person at the keyboard. Run it in a terminal window")
	}
	t, err := findTools(a)
	if err != nil {
		return err
	}
	serial, model, err := questSerial(t)
	if err != nil {
		return err
	}
	b := &bridgeClient{server: server, a: a, run: func(shell string) ([]byte, error) {
		ctx, stop := context.WithTimeout(context.Background(), bridgeTime)
		defer stop()
		// exec-out keeps pictures as they are; a shell on Windows would not.
		out, err := exec.CommandContext(ctx, t.adb, "-s", serial, "exec-out", shell+" 2>&1").Output()
		if ctx.Err() != nil {
			out = append(out, "\n[stopped after a minute]"...)
		}
		return out, err
	}}
	var made struct {
		Host, Code string
		Minutes    int
	}
	if err := b.call(context.Background(), "POST", "/bridge", struct{}{}, &made); err != nil {
		return err
	}
	b.host, b.code, b.until = made.Host, made.Code, time.Now().Add(time.Duration(made.Minutes)*time.Minute)
	fmt.Printf(`
Connected: %s, serial number ending in %s

  Code:  %s

Give this code only to somebody you trust. As long as this window is open they
can look at the headset's state, its log and its list of apps. The log can
contain private things. Everything that could change something, and every
picture, needs your yes here first. Nothing can run on this computer itself.

Everything they do shows up below. Close this window or press Ctrl+C to stop.
It ends by itself after %d minutes.

`, model, last4(serial), made.Code, made.Minutes)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err = b.loop(ctx)
	_ = b.call(context.Background(), "DELETE", "/bridge", struct{}{}, &struct{}{})
	fmt.Println("\nThe bridge is closed.")
	return err
}

var bridgeLine = regexp.MustCompile(`(?m)^(\S+)\s+(device|unauthorized|offline)\b`)

// questSerial finds the one connected Quest, and no phone.
func questSerial(t tools) (serial, model string, err error) {
	out, err := t.ADB(30*time.Second, "devices")
	if err != nil {
		return "", "", fmt.Errorf("adb doesn't work: %w", err)
	}
	for _, m := range bridgeLine.FindAllStringSubmatch(strings.ReplaceAll(out, "\r", ""), -1) {
		if m[2] != "device" {
			err = fmt.Errorf("a device is %q. If it's the headset, put it on and allow USB debugging", m[2])
			continue
		}
		name, e := t.ADB(15*time.Second, "-s", m[1], "shell", "getprop ro.product.device")
		known := map[string]string{"eureka": "Quest 3", "hollywood": "Quest 2"}[strings.TrimSpace(name)]
		if e != nil || known == "" {
			continue
		}
		if serial != "" {
			return "", "", errors.New("more than one headset is connected. Leave only one")
		}
		serial, model = m[1], known
	}
	if serial == "" && err == nil {
		err = errors.New("no Quest found. Connect it with a cable, turn it on, and allow USB debugging when it asks")
	}
	if serial != "" {
		err = nil
	}
	return serial, model, err
}
