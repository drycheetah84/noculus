// Package patcher makes Quest system images that use a Noculus server: it
// takes a stock full update, changes server names and a public key inside the
// system apps, and renews the hashes. Sizes and positions never change.
package patcher

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Partitions with apps that talk to the server.
var Partitions = []string{"product", "system_ext"}

// Models that images can be made for, by the code name in the update.
var Models = map[string]string{"eureka": "Quest 3", "hollywood": "Quest 2"}

var errOld = errors.New("builds this old are laid out differently and don't work with this tool")

// flashFor is the text that goes with the images.
func flashFor(o *OTA) string {
	text := flashText
	if o.Device != "eureka" {
		text = holdText
	}
	return strings.NewReplacer("BUILD", o.Build, "MODEL", Models[o.Device]).Replace(text)
}

// Build fills dir with stock and modified images and FLASH.txt.
func Build(o *OTA, p *Patches, dir string, say func(string), progress func(done, total int64)) error {
	if err := p.Check(); err != nil {
		return err
	}
	if Models[o.Device] == "" {
		return fmt.Errorf("this update is for %q; only the Quest 3 (eureka) and Quest 2 (hollywood) work so far", o.Device)
	}
	stock, mod := filepath.Join(dir, "stock"), filepath.Join(dir, "modified")
	_ = os.Remove(filepath.Join(dir, "images.json")) // written again at the end
	for _, d := range []string{stock, mod} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	img := func(d, name string) string { return filepath.Join(d, name+".img") }
	all := append([]string{"vbmeta_system"}, Partitions...)
	for _, name := range all {
		if o.parts[name] == nil {
			return errOld
		}
	}
	if err := o.Extract("vbmeta_system", img(stock, "vbmeta_system"), func(int64) {}); err != nil {
		return err
	}
	raw, err := os.ReadFile(img(stock, "vbmeta_system"))
	if err != nil {
		return err
	}
	before, err := parseVBMeta(raw)
	if err != nil {
		return err
	}
	for _, name := range Partitions {
		if _, err := before.tree(name); err != nil {
			return errOld
		}
	}
	total := o.Size(all...)
	say(fmt.Sprintf("Downloading %d MB of build %s", total>>20, o.Build))
	count := make(chan int64)
	finished := make(chan struct{})
	go func() {
		var n int64
		for c := range count {
			n += c
			progress(n, total)
		}
		close(finished)
	}()
	for _, name := range all {
		if err = o.Extract(name, img(stock, name), func(n int64) { count <- n }); err != nil {
			break
		}
	}
	close(count)
	<-finished
	if err != nil {
		return err
	}

	after, _ := parseVBMeta(raw)
	keys, report := 0, &strings.Builder{}
	for _, name := range Partitions {
		say("Checking and patching " + name)
		if err := patchPartition(img(stock, name), img(mod, name), name, p, before, after, report); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		n, err := countKeys(img(mod, name), p)
		if err != nil {
			return err
		}
		keys += n
	}
	if len(p.Bundles) > 0 && !strings.Contains(report.String(), ".apex!") {
		return errors.New("this build doesn't have the system bundle to change. Nothing was made")
	}
	if keys == 0 {
		return errors.New("Meta's server key isn't in this build, so its headsets wouldn't trust the server. Nothing was made")
	}
	key, err := signingKey(filepath.Join(dir, "avb.pem"))
	if err != nil {
		return err
	}
	b, err := after.pack(key)
	if err != nil {
		return err
	}
	if len(b) > len(raw) {
		return errors.New("vbmeta_system is too large")
	}
	b = append(b, make([]byte, len(raw)-len(b))...)
	if err := os.WriteFile(img(mod, "vbmeta_system"), b, 0o644); err != nil {
		return err
	}

	say("Checking the result")
	final, err := parseVBMeta(b)
	if err != nil {
		return err
	}
	for _, name := range Partitions {
		f, err := os.Open(img(mod, name))
		if err != nil {
			return err
		}
		err = verify(f, name, final)
		f.Close()
		if err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "changes.txt"), []byte(report.String()), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "FLASH.txt"), []byte(flashFor(o)), 0o644); err != nil {
		return err
	}
	return describe(dir, o.Build, p)
}

func patchPartition(from, to, name string, p *Patches, before, after *vbmeta, report io.Writer) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := verify(in, name, before); err != nil {
		return err
	}
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	done, skipped, err := patchImage(out, p)
	if err != nil {
		return err
	}
	if len(done) == 0 {
		return errors.New("found nothing to change")
	}
	for _, d := range done {
		fmt.Fprintf(report, "%s%s: %d changes\n", name, d.Path, d.Changes)
	}
	for _, s := range skipped {
		fmt.Fprintf(report, "%s%s: %s was left alone, %s\n", name, s.App, s.File, s.Why)
	}
	if err := reseal(out, name, after); err != nil {
		return err
	}
	return out.Sync()
}

// countKeys looks for the new public key in a finished image.
func countKeys(path string, p *Patches) (n int, err error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	for _, to := range p.Keys {
		c, err := count(f, []byte(to))
		if err != nil {
			return 0, err
		}
		n += c
	}
	return n, nil
}

func count(r io.Reader, want []byte) (n int, err error) {
	buf, have := make([]byte, 4<<20), 0
	for {
		k, err := io.ReadFull(r, buf[have:])
		have += k
		n += strings.Count(string(buf[:have]), string(want))
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return n, nil
			}
			return n, err
		}
		keep := len(want) - 1
		copy(buf, buf[have-keep:have])
		have = keep
	}
}

func signingKey(path string) (*rsa.PrivateKey, error) {
	if b, err := os.ReadFile(path); err == nil {
		if blk, _ := pem.Decode(b); blk != nil {
			if k, err := x509.ParsePKCS1PrivateKey(blk.Bytes); err == nil {
				return k, nil
			}
		}
		return nil, errors.New("avb.pem isn't a key this tool made")
	}
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	b := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)})
	return k, os.WriteFile(path, b, 0o600)
}

// Made describes a finished folder of images, in images.json.
type Made struct {
	Build   string            `json:"build"`
	Patches string            `json:"patches"` // checksum of the patches used
	Sums    map[string]string `json:"sums"`    // of "modified/product" and so on
}

// ReadMade returns the description of a folder.
func ReadMade(dir string) (m Made, err error) {
	b, err := os.ReadFile(filepath.Join(dir, "images.json"))
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	return m, err
}

// ID tells different lists of patches apart.
func (p *Patches) ID() string {
	b, _ := json.Marshal(p) // maps are sorted
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func describe(dir, build string, p *Patches) error {
	m := Made{Build: build, Patches: p.ID(), Sums: map[string]string{}}
	for _, set := range []string{"modified", "stock"} {
		for _, name := range append([]string{"vbmeta_system"}, Partitions...) {
			f, err := os.Open(filepath.Join(dir, set, name+".img"))
			if err != nil {
				return err
			}
			h := sha256.New()
			_, err = io.Copy(h, f)
			f.Close()
			if err != nil {
				return err
			}
			m.Sums[set+"/"+name] = fmt.Sprintf("%x", h.Sum(nil))
		}
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "images.json"), b, 0o644)
}
