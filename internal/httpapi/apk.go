package httpapi

import (
	"archive/zip"
	"encoding/binary"
	"errors"
	"io"
	"regexp"
	"unicode/utf16"
)

type apkInfo struct {
	Package     string
	Version     string // "" if the APK keeps it in its resources
	VersionCode int64
	Label       string // the same
}

var errNotAPK = errors.New("this file isn't a complete APK")

var packageRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)

// readAPK reads what the server needs to know from the APK's own manifest, so
// that the catalogue can't disagree with what Android will install.
func readAPK(f io.ReaderAt, size int64) (apkInfo, error) {
	z, err := zip.NewReader(f, size)
	if err != nil {
		return apkInfo{}, errNotAPK
	}
	for _, e := range z.File {
		if e.Name != "AndroidManifest.xml" {
			continue
		}
		r, err := e.Open()
		if err != nil {
			return apkInfo{}, errNotAPK
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, 8<<20))
		if err != nil {
			return apkInfo{}, errNotAPK
		}
		return readManifest(b)
	}
	return apkInfo{}, errNotAPK
}

const (
	axStrings   = 0x0001
	axResources = 0x0180
	axStart     = 0x0102

	typeString = 0x03
	typeInt    = 0x10
	typeHex    = 0x11

	attrLabel       = 0x01010001
	attrVersionCode = 0x0101021b
	attrVersionName = 0x0101021c
)

// readManifest reads Android's binary XML. Any offset may be wrong in a broken
// file; the slices then panic, which is turned into errNotAPK.
func readManifest(b []byte) (info apkInfo, err error) {
	defer func() {
		if recover() != nil {
			info, err = apkInfo{}, errNotAPK
		}
	}()
	u16 := func(b []byte, i int) int { return int(binary.LittleEndian.Uint16(b[i:])) }
	u32 := func(b []byte, i int) int { return int(binary.LittleEndian.Uint32(b[i:])) }
	var texts []string
	var ids []int
	text := func(i int) string {
		if i < len(texts) {
			return texts[i]
		}
		return ""
	}
	for at := u16(b, 2); at+8 <= len(b); {
		n := u32(b, at+4)
		if n < 8 {
			return apkInfo{}, errNotAPK
		}
		c, head := b[at:at+n], u16(b, at+2)
		switch u16(c, 0) {
		case axStrings:
			count, data, wide := u32(c, 8), c[u32(c, 20):], u32(c, 16)&(1<<8) == 0
			for i := 0; i < count; i++ {
				texts = append(texts, poolText(data[u32(c, head+4*i):], wide))
			}
		case axResources:
			for i := head; i+4 <= n; i += 4 {
				ids = append(ids, u32(c, i))
			}
		case axStart:
			tag := text(u32(c, head+4))
			step, count, first := u16(c, head+10), u16(c, head+12), head+u16(c, head+8)
			for i := 0; i < count; i++ {
				a := c[first+i*step:]
				name, id, kind, value := u32(a, 4), 0, int(a[15]), u32(a, 16)
				if name < len(ids) {
					id = ids[name]
				}
				s := ""
				if kind == typeString {
					s = text(value)
				}
				switch {
				case tag == "manifest" && id == 0 && text(name) == "package":
					info.Package = s
				case tag == "manifest" && id == attrVersionName:
					info.Version = s
				case tag == "manifest" && id == attrVersionCode && (kind == typeInt || kind == typeHex):
					info.VersionCode = int64(value)
				case tag == "application" && id == attrLabel:
					info.Label = s
				}
			}
		}
		at += n
	}
	if len(info.Package) > 200 || !packageRE.MatchString(info.Package) || info.VersionCode < 1 {
		return apkInfo{}, errNotAPK
	}
	info.Version, info.Label = clip(info.Version, 100), clip(info.Label, 100)
	return info, nil
}

func poolText(b []byte, wide bool) string {
	if wide {
		n, i := int(binary.LittleEndian.Uint16(b)), 2
		if n&0x8000 != 0 {
			n, i = (n&0x7fff)<<16|int(binary.LittleEndian.Uint16(b[2:])), 4
		}
		u := make([]uint16, 0, min(n, len(b)/2))
		for ; n > 0; n, i = n-1, i+2 {
			u = append(u, binary.LittleEndian.Uint16(b[i:]))
		}
		return string(utf16.Decode(u))
	}
	i := 1 // the length in characters, then the one in bytes
	if b[0]&0x80 != 0 {
		i = 2
	}
	n := int(b[i])
	i++
	if n&0x80 != 0 {
		n = (n&0x7f)<<8 | int(b[i])
		i++
	}
	return string(b[i : i+n])
}
