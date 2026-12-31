package patcher

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"io"
	"math/big"
	"os"
	"runtime"
	"sync"
)

var be = binary.BigEndian

// treeHashes are the kinds of hash trees that Quest updates use: SHA-1 on the
// Quest 2. Its hashes take 32 bytes in the tree as well, filled up with zeros.
var treeHashes = map[string]func() hash.Hash{"sha256": sha256.New, "sha1": sha1.New}

// hashTree returns the root and the tree of the first size bytes, laid out
// like avbtool does.
func hashTree(f io.ReaderAt, size int64, kind string, salt []byte) (root, tree []byte, err error) {
	digest := treeHashes[kind]
	if digest == nil {
		return nil, nil, errKind
	}
	leaf := func(b []byte) []byte {
		h := digest()
		h.Write(salt)
		h.Write(b)
		return h.Sum(nil)
	}
	pad := func(n int64) int64 { return (n + block - 1) / block * block }
	level := make([]byte, pad(size/block*32))
	const span = 256 // blocks in one piece of work
	jobs := make(chan int64)
	var wg sync.WaitGroup
	var once sync.Once
	for i := 0; i < runtime.NumCPU(); i++ {
		wg.Go(func() {
			b := make([]byte, span*block)
			for at := range jobs {
				n := min(span, size/block-at)
				if _, e := f.ReadAt(b[:n*block], at*block); e != nil {
					once.Do(func() { err = e })
					continue
				}
				for k := int64(0); k < n; k++ {
					s := leaf(b[k*block : (k+1)*block])
					copy(level[(at+k)*32:], s)
				}
			}
		})
	}
	for at := int64(0); at < size/block; at += span {
		jobs <- at
	}
	close(jobs)
	wg.Wait()
	if err != nil {
		return nil, nil, err
	}
	for {
		tree = append(bytes.Clone(level), tree...)
		n := len(level) / block
		if n == 1 {
			s := leaf(level)
			return s, tree, nil
		}
		up := make([]byte, pad(int64(n)*32))
		for i := 0; i < n; i++ {
			s := leaf(level[i*block : (i+1)*block])
			copy(up[i*32:], s)
		}
		level = up
	}
}

type descriptor struct {
	tag  uint64
	data []byte
}

type vbmeta struct {
	head []byte // 256 bytes
	desc []descriptor
}

func parseVBMeta(b []byte) (v *vbmeta, err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("damaged vbmeta")
		}
	}()
	if !bytes.HasPrefix(b, []byte("AVB0")) {
		return nil, errors.New("not a vbmeta image")
	}
	v = &vbmeta{head: bytes.Clone(b[:256])}
	at := 256 + be.Uint64(b[12:]) + be.Uint64(b[96:])
	d := b[at : at+be.Uint64(b[104:])]
	for len(d) > 0 {
		n := be.Uint64(d[8:])
		v.desc = append(v.desc, descriptor{be.Uint64(d), bytes.Clone(d[16 : 16+n])})
		d = d[16+n:]
	}
	return v, nil
}

var errKind = errors.New("unknown kind of hash tree")

type treeInfo struct {
	kind                  string
	size, at, length, end int64 // data, tree, and the end of the error correction data
	salt, root            []byte
	data                  []byte
}

// tree finds the hash tree of a partition.
func (v *vbmeta) tree(name string) (*treeInfo, error) {
	for _, d := range v.desc {
		if d.tag != 1 {
			continue
		}
		b := d.data
		n, s, r := be.Uint32(b[88:]), be.Uint32(b[92:]), be.Uint32(b[96:])
		if string(b[164:164+n]) != name {
			continue
		}
		kind := string(bytes.TrimRight(b[56:88], "\x00"))
		if treeHashes[kind] == nil || int(r) != treeHashes[kind]().Size() || be.Uint32(b[28:]) != block || be.Uint32(b[32:]) != block {
			return nil, errKind
		}
		t := &treeInfo{kind: kind, size: int64(be.Uint64(b[4:])), at: int64(be.Uint64(b[12:])), length: int64(be.Uint64(b[20:])), data: b}
		t.end = max(t.at+t.length, int64(be.Uint64(b[40:])+be.Uint64(b[48:])))
		t.salt, t.root = b[164+n:164+n+s], b[164+n+s:164+n+s+r]
		return t, nil
	}
	return nil, fmt.Errorf("no hash tree for %s", name)
}

// set stores a new root and drops the error correction data, which no longer fits.
func (v *vbmeta) set(name string, root []byte) error {
	t, err := v.tree(name)
	if err != nil {
		return err
	}
	copy(t.root, root)
	clear(t.data[36:56])
	return nil
}

func (v *vbmeta) pack(key *rsa.PrivateKey) ([]byte, error) {
	var aux []byte
	for _, d := range v.desc {
		aux = be.AppendUint64(aux, d.tag)
		aux = be.AppendUint64(aux, uint64(len(d.data)))
		aux = append(aux, d.data...)
	}
	n := uint64(len(aux))
	var pub []byte
	sig, hash, algo := uint64(0), uint64(0), uint32(0)
	if key != nil {
		if key.N.BitLen() != 2048 {
			return nil, errors.New("the key must have 2048 bits")
		}
		pub, sig, hash, algo = avbKey(&key.PublicKey), 256, 32, 1
	}
	aux = append(aux, pub...)
	aux = append(aux, make([]byte, -len(aux)&63)...)
	auth := (hash + sig + 63) &^ 63
	h := bytes.Clone(v.head)
	be.PutUint64(h[12:], auth)
	be.PutUint64(h[20:], uint64(len(aux)))
	be.PutUint32(h[28:], algo)
	for i, x := range []uint64{0, hash, hash, sig, n, uint64(len(pub)), n + uint64(len(pub)), 0, 0, n} {
		be.PutUint64(h[32+8*i:], x)
	}
	if key == nil {
		return append(h, aux...), nil
	}
	sum := sha256.Sum256(append(bytes.Clone(h), aux...))
	s, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return nil, err
	}
	out := append(h, sum[:]...)
	out = append(out, s...)
	out = append(out, make([]byte, 256+int(auth)-len(out))...)
	return append(out, aux...), nil
}

// avbKey writes a public key the way the bootloader reads it.
func avbKey(k *rsa.PublicKey) []byte {
	word := new(big.Int).Lsh(big.NewInt(1), 32)
	inv := new(big.Int).ModInverse(k.N, word)
	inv.Sub(word, inv)
	rr := new(big.Int).Lsh(big.NewInt(1), uint(2*k.N.BitLen()))
	rr.Mod(rr, k.N)
	out := be.AppendUint32(nil, uint32(k.N.BitLen()))
	out = be.AppendUint32(out, uint32(inv.Uint64()))
	size := k.N.BitLen() / 8
	out = append(out, k.N.FillBytes(make([]byte, size))...)
	return append(out, rr.FillBytes(make([]byte, size))...)
}

// parseAVBKey reads what avbKey wrote.
func parseAVBKey(b []byte) *rsa.PublicKey {
	size := int(be.Uint32(b)) / 8
	return &rsa.PublicKey{N: new(big.Int).SetBytes(b[8 : 8+size]), E: 65537}
}

// reseal rebuilds the hash tree of a changed partition and stores the new root
// in meta and in the partition's own description.
func reseal(f *os.File, name string, meta *vbmeta) error {
	t, err := meta.tree(name)
	if err != nil {
		return err
	}
	root, tree, err := hashTree(f, t.size, t.kind, t.salt)
	if err != nil {
		return err
	}
	if int64(len(tree)) != t.length {
		return errors.New("unexpected hash tree size")
	}
	if _, err = f.WriteAt(tree, t.at); err != nil {
		return err
	}
	if _, err = f.WriteAt(make([]byte, t.end-t.at-t.length), t.at+t.length); err != nil {
		return err
	}
	if err = meta.set(name, root); err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		return err
	}
	foot := make([]byte, 64)
	if _, err = f.ReadAt(foot, st.Size()-64); err != nil {
		return err
	}
	if !bytes.HasPrefix(foot, []byte("AVBf")) {
		return errors.New("the partition has no footer")
	}
	own := make([]byte, be.Uint64(foot[28:]))
	at := int64(be.Uint64(foot[20:]))
	if _, err = f.ReadAt(own, at); err != nil {
		return err
	}
	v, err := parseVBMeta(own)
	if err != nil {
		return err
	}
	if err = v.set(name, root); err != nil {
		return err
	}
	b, err := v.pack(nil)
	if err != nil {
		return err
	}
	if len(b) != len(own) {
		return errors.New("the partition's description changed size")
	}
	_, err = f.WriteAt(b, at)
	return err
}

// verify checks a partition against its description.
func verify(f io.ReaderAt, name string, meta *vbmeta) error {
	t, err := meta.tree(name)
	if err != nil {
		return err
	}
	root, tree, err := hashTree(f, t.size, t.kind, t.salt)
	if err != nil {
		return err
	}
	have := make([]byte, t.length)
	if _, err = f.ReadAt(have, t.at); err != nil {
		return err
	}
	if !bytes.Equal(root, t.root) || !bytes.Equal(tree, have) {
		return fmt.Errorf("%s does not verify", name)
	}
	return nil
}
