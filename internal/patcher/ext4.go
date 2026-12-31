package patcher

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

const block = 4096

// image reads the ext4 file system of a partition and rewrites blocks of its
// files where they are. It never changes the file system itself.
type image struct {
	f                   *os.File
	perGroup, inodeSize int
	inodes, groups      int
	tables              []int64 // first block of each group's inode table
	users               map[int64]int
}

type extent struct{ logical, count, physical int64 }

func openImage(f *os.File) (*image, error) {
	sb := make([]byte, 1024)
	if _, err := f.ReadAt(sb, 1024); err != nil {
		return nil, err
	}
	if le.Uint16(sb[56:]) != 0xef53 || le.Uint32(sb[24:]) != 2 {
		return nil, errors.New("not an ext4 image with 4 KB blocks")
	}
	// 64-bit descriptors, inline data and encryption aren't used by Meta.
	if le.Uint32(sb[96:])&(0x80|0x8000|0x10000) != 0 {
		return nil, errors.New("the ext4 image has unknown features")
	}
	im := &image{f: f, perGroup: int(le.Uint32(sb[40:])), inodeSize: int(le.Uint16(sb[88:])), inodes: int(le.Uint32(sb[0:]))}
	im.groups = (im.inodes + im.perGroup - 1) / im.perGroup
	gd := make([]byte, 32*im.groups)
	if _, err := f.ReadAt(gd, block); err != nil {
		return nil, err
	}
	for i := 0; i < im.groups; i++ {
		im.tables = append(im.tables, int64(le.Uint32(gd[32*i+8:])))
	}
	return im, nil
}

func (im *image) inode(n int) ([]byte, error) {
	b := make([]byte, im.inodeSize)
	g, i := (n-1)/im.perGroup, (n-1)%im.perGroup
	if n < 1 || g >= len(im.tables) {
		return nil, errors.New("damaged file system")
	}
	_, err := im.f.ReadAt(b, im.tables[g]*block+int64(i*im.inodeSize))
	return b, err
}

func (im *image) extents(node []byte) (out []extent, err error) {
	if le.Uint32(node[32:])&0x80000 == 0 {
		return nil, errors.New("a file has no extents")
	}
	var walk func(b []byte, depth int) error
	walk = func(b []byte, depth int) error {
		if le.Uint16(b) != 0xf30a || depth > 5 {
			return errors.New("damaged extents")
		}
		for i := 0; i < int(le.Uint16(b[2:])); i++ {
			e := b[12+12*i:]
			if le.Uint16(b[6:]) == 0 {
				n := int64(le.Uint16(e[4:]))
				if n > 32768 {
					return errors.New("a file has unwritten blocks")
				}
				out = append(out, extent{int64(le.Uint32(e)), n, int64(le.Uint16(e[6:]))<<32 | int64(le.Uint32(e[8:]))})
				continue
			}
			next := make([]byte, block)
			if _, err := im.f.ReadAt(next, (int64(le.Uint16(e[8:]))<<32|int64(le.Uint32(e[4:])))*block); err != nil {
				return err
			}
			if err := walk(next, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return out, walk(node[40:100], 0)
}

func (im *image) read(node []byte) ([]byte, []extent, error) {
	size := int64(le.Uint32(node[4:])) | int64(le.Uint32(node[108:]))<<32
	ex, err := im.extents(node)
	if err != nil {
		return nil, nil, err
	}
	b := make([]byte, (size+block-1)/block*block)
	for _, e := range ex {
		if (e.logical+e.count)*block > int64(len(b)) {
			return nil, nil, errors.New("a file is longer than its size")
		}
		if _, err := im.f.ReadAt(b[e.logical*block:(e.logical+e.count)*block], e.physical*block); err != nil {
			return nil, nil, err
		}
	}
	return b[:size], ex, nil
}

// files calls fn for every file with this ending, in order of its path.
func (im *image) files(ending string, fn func(path string, node int) error) error {
	found := map[string]int{}
	var walk func(path string, n, depth int) error
	walk = func(path string, n, depth int) error {
		node, err := im.inode(n)
		if err != nil {
			return err
		}
		if depth > 12 {
			return errors.New("damaged folders")
		}
		b, _, err := im.read(node)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		for i := 0; i+8 <= len(b); {
			child, step, size, kind := int(le.Uint32(b[i:])), int(le.Uint16(b[i+4:])), int(b[i+6]), b[i+7]
			if step < 8 || i+8+size > len(b) {
				return errors.New("damaged folder")
			}
			name := string(b[i+8 : i+8+size])
			i += step
			if child == 0 || name == "." || name == ".." {
				continue
			}
			if kind == 2 {
				if err := walk(path+"/"+name, child, depth+1); err != nil {
					return err
				}
			} else if kind == 1 && len(name) > len(ending) && strings.HasSuffix(name, ending) {
				found[path+"/"+name] = child
			}
		}
		return nil
	}
	if err := walk("", 2, 0); err != nil {
		return err
	}
	var paths []string
	for p := range found {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if err := fn(p, found[p]); err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
	}
	return nil
}

// owners counts how many files use each block. Meta's images share equal ones.
func (im *image) owners() error {
	im.users = map[int64]int{}
	table := make([]byte, im.perGroup*im.inodeSize)
	for g := 0; g < im.groups; g++ {
		n := min(im.perGroup, im.inodes-g*im.perGroup)
		if _, err := im.f.ReadAt(table[:n*im.inodeSize], im.tables[g]*block); err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			node := table[i*im.inodeSize:]
			mode := le.Uint16(node) & 0xf000
			if le.Uint16(node[26:]) == 0 || mode != 0x8000 && mode != 0x4000 || le.Uint32(node[32:])&0x80000 == 0 {
				continue
			}
			ex, err := im.extents(node)
			if err != nil {
				return err
			}
			for _, e := range ex {
				for k := int64(0); k < e.count; k++ {
					im.users[e.physical+k]++
				}
			}
		}
	}
	return nil
}

var errShared = errors.New("another file shares the part to change")

// write puts back the blocks that differ. It touches nothing if one of them
// also belongs to another place.
func (im *image) write(old, now []byte, ex []extent) error {
	type change struct{ from, to int64 }
	var list []change
	for _, e := range ex {
		for k := int64(0); k < e.count; k++ {
			a := (e.logical + k) * block
			z := min(a+block, int64(len(old)))
			if a >= z || bytes.Equal(old[a:z], now[a:z]) {
				continue
			}
			if im.users[e.physical+k] != 1 {
				return errShared
			}
			list = append(list, change{a, (e.physical + k) * block})
		}
	}
	for _, c := range list {
		if _, err := im.f.WriteAt(now[c.from:min(c.from+block, int64(len(now)))], c.to); err != nil {
			return err
		}
	}
	return nil
}

// Result says what happened to one app.
type Result struct {
	Path    string
	Changes int
}

// skipApps are left alone: Chrome's engine isn't used to reach the server.
func skipApp(path string) bool { return bytes.Contains([]byte(path), []byte("/TriChrome")) }

func patchImage(f *os.File, p *Patches) (done []Result, skipped []Skipped, err error) {
	im, err := openImage(f)
	if err != nil {
		return nil, nil, err
	}
	if err = im.owners(); err != nil {
		return nil, nil, err
	}
	err = im.files(".apk", func(path string, n int) error {
		if skipApp(path) {
			return nil
		}
		node, err := im.inode(n)
		if err != nil {
			return err
		}
		old, ex, err := im.read(node)
		if err != nil {
			return err
		}
		now := bytes.Clone(old)
		c, s, err := p.PatchAPK(path, now)
		if err != nil {
			return err
		}
		skipped = append(skipped, s...)
		if c == 0 {
			return nil
		}
		if err := im.write(old, now, ex); err != nil {
			return err
		}
		done = append(done, Result{path, c})
		return nil
	})
	if err != nil {
		return done, skipped, err
	}
	in, err := im.bundles(p)
	return append(done, in...), skipped, err
}
