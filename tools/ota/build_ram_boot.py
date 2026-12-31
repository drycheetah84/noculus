#!/usr/bin/env python3
"""Build a boot image for `fastboot boot`, which runs from RAM without flashing.

Usage: python3 build_ram_boot.py OTA.zip OUTDIR [INSTALLED_BOOT.img]

OUTDIR gets
  stock-boot.img  untouched, as Meta shipped it
  ram-boot.img    the same with one more property, ro.boot.noculus=ram

A headset unlocked with Quest3Unlocker has its own boot image, which fits its
changed /system. Give that one as INSTALLED_BOOT.img; ram-boot.img is then made
from it, and stock-boot.img is not for that headset.

Android's init reads /system/etc/ramdisk/build.prop from the ramdisk. A copy
with the extra line goes in a second small archive behind the stock ramdisk,
where it replaces the first one. The kernel and the first ramdisk stay as they are.
Never flash ram-boot.img: `boot` also holds the recovery.

Needs Python 3.8+.
"""
import os, struct, sys, zipfile

import build_image as bi

PROP = "system/etc/ramdisk/build.prop"
LINE = b"ro.boot.noculus=ram\n"
LZ4 = b"\x02\x21\x4c\x18"


def lz4_block(b):
    out, i = bytearray(), 0

    def more(n, i):
        while n >= 15:
            n += b[i]
            i += 1
            if b[i - 1] != 255:
                break
        return n, i

    while i < len(b):
        t = b[i]
        n, i = more(t >> 4, i + 1)
        out += b[i:i + n]
        i += n
        if i >= len(b):
            break
        off = b[i] | b[i + 1] << 8
        n, i = more(t & 15, i + 2)
        n += 4
        s = len(out) - off
        bi.need(off and s >= 0, "damaged ramdisk")
        if off >= n:
            out += out[s:s + n]
        else:
            out += (bytes(out[s:]) * (n // off + 1))[:n]
    return bytes(out)


def lz4_read(b):
    bi.need(b[:4] == LZ4, "the ramdisk isn't compressed as expected")
    out, i = b"", 0
    while i < len(b):
        if b[i:i + 4] == LZ4:
            i += 4
            continue
        n = struct.unpack("<I", b[i:i + 4])[0]
        bi.need(0 < n <= len(b) - i - 4, "unexpected data in the ramdisk")
        out += lz4_block(b[i + 4:i + 4 + n])
        i += 4 + n
    return out


def lz4_write(b):
    """One block holding b uncompressed."""
    n, head = len(b), b""
    if n < 15:
        head = bytes([n << 4])
    else:
        head = b"\xf0" + b"\xff" * ((n - 15) // 255) + bytes([(n - 15) % 255])
    return LZ4 + struct.pack("<I", len(head) + n) + head + b


def cpio_read(b):
    """Yield (name, header fields, data) of each file."""
    i = 0
    while i < len(b):
        if b[i] == 0:
            i += 1
            continue
        bi.need(b[i:i + 6] == b"070701" and i % 4 == 0, "damaged file list in the ramdisk")
        h = [int(b[i + 6 + 8 * k:i + 14 + 8 * k], 16) for k in range(13)]
        d = (i + 110 + h[11] + 3) & ~3
        yield b[i + 110:i + 109 + h[11]].decode(), h, b[d:d + h[6]]
        i = (d + h[6] + 3) & ~3


def cpio_file(name, h, data):
    h = h[:]
    h[6], h[11] = len(data), len(name) + 1
    b = b"070701" + b"".join(b"%08x" % x for x in h) + name.encode() + b"\0"
    b += bytes(-len(b) % 4) + data
    return b + bytes(-len(b) % 4)


def patch(b):
    kernel, ramdisk = struct.unpack("<II", b[8:16])
    bi.need(b[:8] == b"ANDROID!" and struct.unpack("<I", b[40:44])[0] == 4, "unknown boot image version")
    start = 4096 + (kernel + 4095) // 4096 * 4096
    end = start + ramdisk
    raw = lz4_read(b[start:end])
    bi.need(len(raw) % 4 == 0, "the ramdisk isn't aligned")
    found = [(h, d) for n, h, d in cpio_read(raw) if n == PROP]
    bi.need(len(found) == 1, "expected exactly one " + PROP)
    h, old = found[0]
    extra = cpio_file(PROP, h, old.rstrip(b"\n") + b"\n" + LINE)
    extra += cpio_file("TRAILER!!!", [0] * 4 + [1] + [0] * 8, b"")
    add = lz4_write(extra)
    # Only the empty space up to the verified boot data behind it may be used.
    room = struct.unpack(">Q", b[-44:-36])[0] - end
    bi.need(b[-64:-60] == b"AVBf" and len(add) <= room and not any(b[end:end + room]), "no room behind the ramdisk")
    out = bytearray(b)
    out[end:end + len(add)] = add
    out[12:16] = struct.pack("<I", ramdisk + len(add))
    last = {n: d for n, _, d in cpio_read(lz4_read(bytes(out[start:end + len(add)])))}
    bi.need(last[PROP].endswith(LINE) and len(out) == len(b), "the result doesn't read back")
    return bytes(out)


def main():
    if len(sys.argv) not in (3, 4):
        sys.exit(__doc__)
    ota, out = sys.argv[1:3]
    os.makedirs(out, exist_ok=True)
    with zipfile.ZipFile(ota) as z:
        info = dict(l.split("=", 1) for l in z.read("META-INF/com/android/metadata").decode().split("\n") if "=" in l)
        bi.need(info.get("pre-device") == "eureka", "this OTA is not for the Quest 3")
        with z.open("payload.bin") as f:
            bi.extract(f, ["boot"], out)
    base = os.path.join(out, "stock-boot.img")
    os.replace(os.path.join(out, "boot.img"), base)
    with open(base, "rb") as f:
        b = f.read()
    if len(sys.argv) == 4:
        with open(sys.argv[3], "rb") as f:
            own = f.read()
        k = struct.unpack("<I", b[8:12])[0]
        bi.need(len(own) == len(b) and own[8:12] == b[8:12] and own[4096:4096 + k] == b[4096:4096 + k],
                "the installed boot image has another kernel than this OTA")
        b = own
    with open(os.path.join(out, "ram-boot.img"), "wb") as f:
        f.write(patch(b))
    print("done. Made for build", info["post-build-incremental"])


if __name__ == "__main__":
    main()
