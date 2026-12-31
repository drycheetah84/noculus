package patcher

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path"
	"strings"
)

// Some system apps are packed in an APEX: a zip with a disk image that has its
// own hash tree, a signature of it, and the public key. For an APEX that comes
// with the system, Android takes the key from the file itself, so a changed one
// is signed with a new key of the same size. The container's own signature no
// longer fits, which Android doesn't check on the system partitions.

const apexKeyBits = 4096

// patchAPEX changes the apps in b in place.
func patchAPEX(b []byte, p *Patches) (done []Result, skipped []Skipped, err error) {
	files, err := zipFiles(b)
	if err != nil {
		return nil, nil, err
	}
	var payload, public *zipFile
	for i := range files {
		switch files[i].name {
		case "apex_payload.img":
			payload = &files[i]
		case "apex_pubkey":
			public = &files[i]
		}
	}
	if payload == nil || public == nil || payload.method != 0 {
		return nil, nil, errors.New("this bundle is packed in an unknown way")
	}
	key := apexKey(b, public)
	if key == nil {
		return nil, nil, errors.New("this bundle has an unknown kind of key")
	}
	img := b[payload.start : payload.start+payload.packed]
	if len(img) < 64 || !bytes.HasPrefix(img[len(img)-64:], []byte("AVBf")) {
		return nil, nil, errors.New("the bundle has no footer")
	}
	foot := img[len(img)-64:]
	at, size := be.Uint64(foot[20:]), be.Uint64(foot[28:])
	if at > uint64(len(img)) || size > uint64(len(img))-at || size < 256 {
		return nil, nil, errors.New("the bundle has a damaged footer")
	}
	seal := img[at : at+size]
	meta, err := parseVBMeta(seal)
	if err != nil {
		return nil, nil, err
	}
	auth, from := be.Uint64(seal[12:]), be.Uint64(seal[64:])
	if auth != 576 || be.Uint32(seal[28:]) != 2 || !bytes.HasPrefix(seal[min(256+auth+from, size):], key) {
		return nil, nil, errors.New("the bundle is signed in an unknown way")
	}

	f, err := os.CreateTemp("", "noculus-bundle-*.img")
	if err != nil {
		return nil, nil, err
	}
	defer func() { f.Close(); os.Remove(f.Name()) }()
	if _, err := f.Write(img); err != nil {
		return nil, nil, err
	}
	if err := verify(f, "", meta); err != nil {
		return nil, nil, errors.New("the bundle is damaged")
	}
	done, skipped, err = patchImage(f, p)
	if err != nil {
		return nil, nil, err
	}
	if len(done) == 0 || len(skipped) > 0 {
		// Half of the names would leave the app talking to two servers.
		return nil, nil, fmt.Errorf("the apps in it can't be changed: %v", skipped)
	}
	t, err := meta.tree("")
	if err != nil {
		return nil, nil, err
	}
	root, tree, err := hashTree(f, t.size, t.kind, t.salt)
	if err != nil {
		return nil, nil, err
	}
	if int64(len(tree)) != t.length {
		return nil, nil, errors.New("unexpected hash tree size")
	}
	if _, err := f.WriteAt(tree, t.at); err != nil {
		return nil, nil, err
	}
	if err := meta.set("", root); err != nil {
		return nil, nil, err
	}
	private, err := rsa.GenerateKey(rand.Reader, apexKeyBits)
	if err != nil {
		return nil, nil, err
	}
	var desc []byte
	for _, d := range meta.desc {
		desc = be.AppendUint64(desc, d.tag)
		desc = be.AppendUint64(desc, uint64(len(d.data)))
		desc = append(desc, d.data...)
	}
	now := bytes.Clone(seal)
	aux := now[256+auth:]
	copy(aux[be.Uint64(now[96:]):], desc)
	fresh := avbKey(&private.PublicKey)
	copy(aux[from:], fresh)
	sum := sha256.Sum256(append(bytes.Clone(now[:256]), aux...))
	sig, err := rsa.SignPKCS1v15(rand.Reader, private, crypto.SHA256, sum[:])
	if err != nil {
		return nil, nil, err
	}
	copy(now[256:], sum[:])
	copy(now[256+32:], sig)
	if _, err := f.WriteAt(now, int64(at)); err != nil {
		return nil, nil, err
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, nil, err
	}
	if _, err := io.ReadFull(f, img); err != nil {
		return nil, nil, err
	}
	copy(key, fresh)
	for z, data := range map[*zipFile][]byte{payload: img, public: key} {
		crc, end := crc32.ChecksumIEEE(data), z.start+z.packed
		le.PutUint32(b[z.central+16:], crc)
		if le.Uint16(b[z.local+6:])&8 == 0 {
			le.PutUint32(b[z.local+14:], crc)
		} else if bytes.HasPrefix(b[end:], []byte("PK\x07\x08")) {
			le.PutUint32(b[end+4:], crc)
		}
	}
	return done, nil, checkAPEX(b)
}

// apexKey is the public key in a bundle. A key doesn't compress, so inside a
// compressed entry it still stands as it is, after a header of five bytes.
func apexKey(b []byte, z *zipFile) []byte {
	const size = 8 + apexKeyBits/4
	data := b[z.start : z.start+z.packed]
	if z.method == 8 && len(data) == size+5 && data[0] == 1 && le.Uint16(data[1:]) == size {
		data = data[5:]
	} else if z.method != 0 {
		return nil
	}
	if len(data) != size || be.Uint32(data) != apexKeyBits {
		return nil
	}
	return data
}

// checkAPEX checks a bundle the way Android does when it starts.
func checkAPEX(b []byte) error {
	files, err := zipFiles(b)
	if err != nil {
		return err
	}
	var img, key []byte
	for i, z := range files {
		switch z.name {
		case "apex_payload.img":
			img = b[z.start : z.start+z.packed]
		case "apex_pubkey":
			key = apexKey(b, &files[i])
		}
	}
	foot := img[len(img)-64:]
	seal := img[be.Uint64(foot[20:]) : be.Uint64(foot[20:])+be.Uint64(foot[28:])]
	aux := seal[256+be.Uint64(seal[12:]):]
	if !bytes.HasPrefix(aux[be.Uint64(seal[64:]):], key) {
		return errors.New("the bundle is signed with another key")
	}
	sum := sha256.Sum256(append(bytes.Clone(seal[:256]), aux...))
	if !bytes.Equal(sum[:], seal[256:256+32]) {
		return errors.New("the bundle's description is damaged")
	}
	if err := rsa.VerifyPKCS1v15(parseAVBKey(key), crypto.SHA256, sum[:], seal[256+32:256+32+apexKeyBits/8]); err != nil {
		return err
	}
	meta, err := parseVBMeta(seal)
	if err != nil {
		return err
	}
	return verify(bytes.NewReader(img), "", meta)
}

// bundles changes the APEX files that the patches name.
func (im *image) bundles(p *Patches) (done []Result, err error) {
	if len(p.Bundles) == 0 {
		return nil, nil
	}
	err = im.files(".apex", func(name string, n int) error {
		more, ok := p.Bundles[strings.TrimSuffix(path.Base(name), ".apex")]
		if !ok {
			return nil
		}
		q := *p
		q.Bundles, q.squeeze, q.Hosts = nil, true, map[string]string{}
		for _, m := range []map[string]string{p.Hosts, more} {
			for k, v := range m {
				q.Hosts[k] = v
			}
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
		in, _, err := patchAPEX(now, &q)
		if err != nil {
			return err
		}
		if err := im.write(old, now, ex); err != nil {
			return err
		}
		for _, r := range in {
			done = append(done, Result{name + "!" + r.Path, r.Changes})
		}
		return nil
	})
	return done, err
}
