#!/usr/bin/env python3
"""Build modified Quest 3 partitions from a stock full OTA.

Usage: python3 build_image.py OTA.zip OUTDIR [--key KEY.pem]

For now it makes the smallest possible test: product.img with one harmless
extra property (ro.noculus.test=1), and the vbmeta_system.img that goes with it.
OUTDIR gets
  stock/     untouched product.img and vbmeta_system.img, for going back
  modified/  the changed pair

The file is patched in place without changing its length, so the file system,
its labels and all other files stay byte for byte the same. The hash tree is
rebuilt, error correction data (which would no longer match) is switched off,
and vbmeta_system is signed with a key made on first use. Only an unlocked
bootloader accepts that. Nothing below the system partitions is ever written.

Needs Python 3.8+ and the openssl command.
"""
import argparse, bz2, hashlib, lzma, os, struct, subprocess, sys, zipfile

BLOCK = 4096
ALLOWED = {"system", "system_ext", "product", "vbmeta_system", "boot"}  # boot: only for build_ram_boot.py
OLD = b"# how long bootanimation is allowed to run after surfaceflinger started\n"
NEW = b"ro.noculus.test=1\n"
NEW += b"#" * (len(OLD) - len(NEW) - 1) + b"\n"


def need(ok, why):
    if not ok:
        sys.exit("error: " + why)


# ---------- payload.bin ----------

def varint(b, i):
    r = s = 0
    while True:
        c = b[i]
        i += 1
        r |= (c & 127) << s
        s += 7
        if c < 128:
            return r, i


def proto(b):
    i, out = 0, {}
    while i < len(b):
        k, i = varint(b, i)
        w = k & 7
        if w == 0:
            x, i = varint(b, i)
        else:
            if w == 2:
                n, i = varint(b, i)
            else:
                n = {1: 8, 5: 4}[w]
            x, i = b[i:i + n], i + n
        out.setdefault(k >> 3, []).append(x)
    return out


def extract(f, names, outdir):
    """Write partitions from payload.bin, checked against its own hashes."""
    base = f.tell()
    head = f.read(24)
    need(head[:4] == b"CrAU", "payload.bin is not an Android update")
    size, sig = struct.unpack(">QI", head[12:24])
    parts = {p[1][0].decode(): p for p in map(proto, proto(f.read(size))[13])}
    data = base + 24 + size + sig
    for name in names:
        need(name in ALLOWED, "refusing to touch " + name)
        need(name in parts, "the OTA has no " + name)
        p, path = parts[name], os.path.join(outdir, name + ".img")
        info = proto(p[7][0])
        with open(path, "wb+") as out:
            out.truncate(info[1][0])
            for op in map(proto, p[8]):
                kind, d = op[1][0], b""
                need(kind in (0, 1, 6, 7, 8), "this is an incremental OTA; a full one is needed")
                if kind in (0, 1, 8):
                    f.seek(data + op.get(2, [0])[0])
                    d = f.read(op[3][0])
                    d = {0: bytes, 1: bz2.decompress, 8: lzma.decompress}[kind](d)
                for e in map(proto, op[6]):
                    n = e[2][0] * BLOCK
                    out.seek(e.get(1, [0])[0] * BLOCK)
                    out.write(d[:n] if d else bytes(n))
                    d = d[n:]
        need(sha256(path) == info[2][0], name + " is damaged")
        print("extracted", name)


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for b in iter(lambda: f.read(1 << 22), b""):
            h.update(b)
    return h.digest()


# ---------- verified boot ----------

HEADER = ">4sIIQQI11QII"
HASHTREE = ">IQQQIIIQQ32sIIII"


def hashtree(f, size, salt):
    """Return (root digest, tree) of the first size bytes, like avbtool."""
    levels = []
    f.seek(0)
    blocks = (f.read(BLOCK) for _ in range(size // BLOCK))
    while True:
        lvl = b"".join(hashlib.sha256(salt + b).digest() for b in blocks)
        if len(lvl) == 32:
            return lvl, b"".join(reversed(levels))
        lvl += bytes(-len(lvl) % BLOCK)
        levels.append(lvl)
        blocks = [lvl[i:i + BLOCK] for i in range(0, len(lvl), BLOCK)]


class VBMeta:
    def __init__(self, b):
        self.h = list(struct.unpack(HEADER, b[:128]))
        need(self.h[0] == b"AVB0", "not a vbmeta image")
        self.release = b[128:176]
        aux = 256 + self.h[3]
        d = b[aux + self.h[14]:aux + self.h[14] + self.h[15]]
        self.desc, i = [], 0
        while i < len(d):
            tag, n = struct.unpack(">QQ", d[i:i + 16])
            self.desc.append((tag, d[i + 16:i + 16 + n]))
            i += 16 + n

    def tree(self, name):
        """Return (index, fields, salt, root) of a partition's hash tree."""
        for i, (tag, d) in enumerate(self.desc):
            if tag == 1:
                q = list(struct.unpack(HASHTREE, d[:104]))
                n, s, r = q[10:13]
                if d[164:164 + n].decode() == name:
                    return i, q, d[164 + n:164 + n + s], d[164 + n + s:164 + n + s + r]
        sys.exit("error: no hash tree for " + name)

    def set_tree(self, name, root):
        i, q, salt, _ = self.tree(name)
        q[6] = q[7] = q[8] = 0  # no error correction data
        d = struct.pack(HASHTREE, *q) + bytes(60) + name.encode() + salt + root
        self.desc[i] = (1, d + bytes(-len(d) % 8))

    def pack(self, key=None):
        desc = b"".join(struct.pack(">QQ", t, len(d)) + d for t, d in self.desc)
        pub = public_key(key) if key else b""
        aux = desc + pub
        aux += bytes(-len(aux) % 64)
        h = self.h[:]
        algo = {256: 1, 512: 2, 1024: 3}[(len(pub) - 8) // 2] if key else 0
        sig = (len(pub) - 8) // 2 if key else 0
        auth = (32 + sig + 63) // 64 * 64 if key else 0
        h[3:16] = [auth, len(aux), algo, 0, 32 if key else 0, 32 if key else 0, sig, len(desc), len(pub), len(desc) + len(pub), 0, 0, len(desc)]
        head = (struct.pack(HEADER, *h) + self.release).ljust(256, b"\0")
        if not key:
            return head + aux
        digest = hashlib.sha256(head + aux).digest()
        s = subprocess.run(["openssl", "dgst", "-sha256", "-sign", key], input=head + aux, stdout=subprocess.PIPE, check=True).stdout
        return head + (digest + s).ljust(auth, b"\0") + aux


def public_key(path):
    t = subprocess.run(["openssl", "rsa", "-in", path, "-noout", "-modulus"], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=True).stdout
    n = int(t.decode().strip().split("=")[1], 16)
    bits = n.bit_length()
    need(bits in (2048, 4096, 8192), "the key must be RSA with 2048, 4096 or 8192 bits")
    size = bits // 8
    return struct.pack(">II", bits, -pow(n, -1, 1 << 32) % (1 << 32)) + n.to_bytes(size, "big") + pow(2, 2 * bits, n).to_bytes(size, "big")


# ---------- the change ----------

def find_once(f, want, size):
    f.seek(0)
    pos, tail, hits = 0, b"", []
    while pos < size:
        b = f.read(min(1 << 22, size - pos))
        buf, i = tail + b, -1
        while (i := buf.find(want, i + 1)) >= 0:
            hits.append(pos - len(tail) + i)
        pos += len(b)
        tail = buf[-(len(want) - 1):]
    need(len(hits) == 1, "expected the text to replace exactly once, found it %d times" % len(hits))
    return hits[0]


def modify(src, dst, name, meta):
    """Copy a partition with the change, and update meta to match."""
    _, q, salt, root = meta.tree(name)
    size, tree_at, tree_size, end = q[1], q[2], q[3], q[7] + q[8]
    with open(src, "rb") as f:
        need(hashtree(f, size, salt)[0] == root, "the stock hash tree doesn't match")
        at = find_once(f, OLD, size)
        f.seek(0)
        with open(dst, "wb+") as out:
            for b in iter(lambda: f.read(1 << 22), b""):
                out.write(b)
            out.seek(at)
            out.write(NEW)
            out.flush()
            new_root, tree = hashtree(out, size, salt)
            need(len(tree) == tree_size, "unexpected hash tree size")
            out.seek(tree_at)
            out.write(tree)
            out.write(bytes(end - tree_at - tree_size))  # old error correction data
            meta.set_tree(name, new_root)
            # The partition's own copy of the description, behind the footer.
            out.seek(-64, 2)
            foot = out.read(64)
            need(foot[:4] == b"AVBf", "the partition has no footer")
            off, n = struct.unpack(">QQ", foot[20:36])
            out.seek(off)
            own = VBMeta(out.read(n))
            own.set_tree(name, new_root)
            b = own.pack()
            need(len(b) == n, "the partition's description changed size")
            out.seek(off)
            out.write(b)


def verify(folder, name):
    meta = VBMeta(open(os.path.join(folder, "vbmeta_system.img"), "rb").read())
    _, q, salt, root = meta.tree(name)
    with open(os.path.join(folder, name + ".img"), "rb") as f:
        got, tree = hashtree(f, q[1], salt)
        f.seek(q[2])
        need(got == root and f.read(q[3]) == tree, folder + " does not verify")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("ota")
    ap.add_argument("out")
    ap.add_argument("--key", help="RSA private key (default: OUTDIR/avb.pem, made if missing)")
    a = ap.parse_args()
    stock, mod = os.path.join(a.out, "stock"), os.path.join(a.out, "modified")
    os.makedirs(stock, exist_ok=True)
    os.makedirs(mod, exist_ok=True)
    key = a.key or os.path.join(a.out, "avb.pem")
    if not os.path.exists(key):
        need(not a.key, "no such key: " + key)
        subprocess.run(["openssl", "genrsa", "-out", key, "2048"], check=True, stderr=subprocess.DEVNULL)
        os.chmod(key, 0o600)
    with zipfile.ZipFile(a.ota) as z:
        info = dict(l.split("=", 1) for l in z.read("META-INF/com/android/metadata").decode().split("\n") if "=" in l)
        need(info.get("pre-device") == "eureka", "this OTA is not for the Quest 3")
        with z.open("payload.bin") as f:
            extract(f, ["product", "vbmeta_system"], stock)
    path = os.path.join(stock, "vbmeta_system.img")
    meta = VBMeta(open(path, "rb").read())
    modify(os.path.join(stock, "product.img"), os.path.join(mod, "product.img"), "product", meta)
    b = meta.pack(key)
    room = os.path.getsize(path)
    need(len(b) <= room, "vbmeta_system is too large")
    with open(os.path.join(mod, "vbmeta_system.img"), "wb") as f:
        f.write(b.ljust(room, b"\0"))
    verify(stock, "product")
    verify(mod, "product")
    print("both sets verify. Made for build", info["post-build-incremental"])


if __name__ == "__main__":
    main()
