// Package apksig finds the certificate that Android reports for an app
// package (PackageInfo.signatures[0]). It doesn't verify signatures; Android
// does that when it installs the app.
package apksig

import (
	"archive/zip"
	"crypto/sha1"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"path"
	"strings"
)

var le = binary.LittleEndian

// ErrUnsigned means that the package has no signature this code can read.
var ErrUnsigned = errors.New("the APK isn't signed")

const (
	schemeV2  = 0x7109871a
	schemeV3  = 0xf05368c0
	schemeV31 = 0x1b93ad61
	lineage   = 0x3ba06f8c // attribute with the certificates used before
	sdk       = 34         // Android version of the headset
)

// Hash returns the certificate's hash the way the headset's app manager
// (OCMS, ApkInstallTask.verifyApkSignature) compares it: SHA-1 in URL-safe
// base64 without padding.
func Hash(f io.ReaderAt, size int64) (string, error) {
	c, err := Certificate(f, size)
	if err != nil {
		return "", err
	}
	s := sha1.Sum(c)
	return base64.RawURLEncoding.EncodeToString(s[:]), nil
}

// Certificate returns the DER bytes of the first signer's certificate, the
// oldest one if the key was changed.
func Certificate(f io.ReaderAt, size int64) (cert []byte, err error) {
	defer func() {
		if recover() != nil { // a length pointed outside
			cert, err = nil, ErrUnsigned
		}
	}()
	blocks, err := signingBlocks(f, size)
	if err != nil {
		return nil, err
	}
	for _, id := range []uint32{schemeV31, schemeV3, schemeV2} {
		if b := blocks[id]; b != nil {
			if c := signer(b, id != schemeV2); c != nil {
				return c, nil
			}
		}
	}
	return jarCertificate(f, size)
}

// next splits off a part that starts with its 32-bit length.
func next(b []byte) (part, rest []byte) {
	n := le.Uint32(b)
	return b[4 : 4+n], b[4+n:]
}

func signingBlocks(f io.ReaderAt, size int64) (map[uint32][]byte, error) {
	tail := make([]byte, min(size, 22+65535))
	if _, err := f.ReadAt(tail, size-int64(len(tail))); err != nil && err != io.EOF {
		return nil, err
	}
	end := strings.LastIndex(string(tail), "PK\x05\x06")
	if end < 0 {
		return nil, ErrUnsigned
	}
	dir := int64(le.Uint32(tail[end+16:]))
	foot := make([]byte, 24)
	if dir < 32 || dir > size {
		return nil, nil
	}
	if _, err := f.ReadAt(foot, dir-24); err != nil {
		return nil, err
	}
	n := int64(le.Uint64(foot))
	if string(foot[8:]) != "APK Sig Block 42" || n < 24 || n > dir-8 || n > 64<<20 {
		return nil, nil
	}
	b := make([]byte, n-24)
	if _, err := f.ReadAt(b, dir-n); err != nil {
		return nil, err
	}
	out := map[uint32][]byte{}
	for len(b) >= 12 {
		n := le.Uint64(b)
		out[le.Uint32(b[8:])] = b[12 : 8+n]
		b = b[8+n:]
	}
	return out, nil
}

func signer(b []byte, v3 bool) []byte {
	all, _ := next(b)
	for len(all) > 0 {
		var one []byte
		one, all = next(all)
		signed, rest := next(one)
		if v3 && (le.Uint32(rest) > sdk || le.Uint32(rest[4:]) < sdk) {
			continue
		}
		_, signed = next(signed) // digests
		certs, attrs := next(signed)
		cert, _ := next(certs)
		if v3 {
			list, _ := next(attrs[8:])
			for len(list) > 0 {
				var a []byte
				a, list = next(list)
				if le.Uint32(a) == lineage {
					node, _ := next(a[8:])
					data, _ := next(node)
					cert, _ = next(data)
				}
			}
		}
		return cert
	}
	return nil
}

// jarCertificate reads the oldest scheme, a PKCS #7 file in META-INF.
func jarCertificate(f io.ReaderAt, size int64) ([]byte, error) {
	z, err := zip.NewReader(f, size)
	if err != nil {
		return nil, err
	}
	for _, e := range z.File {
		dir, name := path.Split(e.Name)
		ext := path.Ext(strings.ToUpper(name))
		if dir != "META-INF/" || ext != ".RSA" && ext != ".DSA" && ext != ".EC" {
			continue
		}
		r, err := e.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(r, 1<<20))
		r.Close()
		if err != nil {
			return nil, err
		}
		if c := firstCertificate(b); c != nil {
			return c, nil
		}
	}
	return nil, ErrUnsigned
}

// firstCertificate walks ContentInfo > SignedData > certificates.
func firstCertificate(b []byte) []byte {
	var outer, signed, v asn1.RawValue
	if _, err := asn1.Unmarshal(b, &outer); err != nil {
		return nil
	}
	rest, err := asn1.Unmarshal(outer.Bytes, &v) // type
	if err != nil {
		return nil
	}
	if _, err = asn1.Unmarshal(rest, &v); err != nil { // [0]
		return nil
	}
	if _, err = asn1.Unmarshal(v.Bytes, &signed); err != nil {
		return nil
	}
	for rest = signed.Bytes; len(rest) > 0; {
		if rest, err = asn1.Unmarshal(rest, &v); err != nil {
			return nil
		}
		if v.Class == asn1.ClassContextSpecific && v.Tag == 0 {
			var c asn1.RawValue
			if _, err = asn1.Unmarshal(v.Bytes, &c); err != nil {
				return nil
			}
			return c.FullBytes
		}
	}
	return nil
}
