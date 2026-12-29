#!/usr/bin/env python3
"""Recover compiled Relay requests from React Native (Hermes) bundles.

Usage: PYTHONPATH=<hermes-dec> python3 -I relay_extract.py out.json Bundle.js.hbc...

Relay compiles every query to a constant object: doc id, arguments and the
complete selection tree. Hermes builds those objects with straight-line code,
which this script executes symbolically. Needs `pip install hermes-dec`
(0.1.8 knows bytecode version 99).
"""
import ast, json, os, sys

if os.environ.get("HERMES_DEC"):
    sys.path.insert(0, os.environ["HERMES_DEC"])
from hermes_dec.parsers.hbc_file_parser import HBCReader
from hermes_dec.parsers.hbc_bytecode_parser import parse_hbc_bytecode
from hermes_dec.parsers.serialized_literal_parser import unpack_slp_array, TagType

STR = (TagType.LongStringTag, TagType.ShortStringTag, TagType.ByteStringTag)


class Closure:
    def __init__(self, fid, env):
        self.fid, self.env = fid, env


class Env:
    def __init__(self, parent):
        self.parent, self.slots = parent, {}


class Bundle:
    def __init__(self, path):
        self.r = HBCReader()
        with open(path, "rb") as f:
            self.r.read_whole_file(f)
        self.file = open(path, "rb")
        self.r.file_buffer = self.file
        self.keys = [[ast.literal_eval(k) if k[:1] in "'\"" else k for k in ks] for ks in self.r.object_shape_keys]
        self.found, self.splits = [], {}

    def literals(self, off, n):
        out = []
        for v in unpack_slp_array(self.r.literal_values[off : off + 12 * n + 32], n, self.r.header.version).items:
            if v.tag_type in STR:
                out.append(self.r.strings[v.value])
            elif v.tag_type == TagType.IntegerTag and v.value >= 1 << 31:
                out.append(v.value - (1 << 32))
            else:
                out.append(v.value)
        return out

    def run(self, fid, env, params=(), depth=0):
        """Execute straight-line code; anything unknown becomes None."""
        R, S = {}, self.r.strings
        code = list(parse_hbc_bytecode(self.r.function_headers[fid], self.r))
        here = env
        for i in code:
            n = i.inst.name
            a = [getattr(i, "arg%d" % k, None) for k in range(1, 7)]
            base = n[:-4] if n.endswith("Long") else n
            if base == "NewObjectWithBuffer":
                ks = self.keys[a[1]]
                R[a[0]] = dict(zip(ks, self.literals(a[2], len(ks))))
            elif base == "NewArrayWithBuffer":
                R[a[0]] = self.literals(a[3], a[2])
            elif n == "NewObject":
                R[a[0]] = {}
            elif base == "NewArray":
                R[a[0]] = []
            elif n in ("DefineOwnInDenseArray", "DefineOwnInDenseArrayL"):
                l = R.get(a[0])
                if isinstance(l, list):
                    while len(l) <= a[2]:
                        l.append(None)
                    l[a[2]] = R.get(a[1])
            elif base == "PutOwnBySlotIdx":
                o = R.get(a[0])
                if isinstance(o, dict) and a[2] < len(o):
                    o[list(o)[a[2]]] = R.get(a[1])
            elif base in ("PutById", "PutByIdStrict", "PutByIdLoose", "DefineOwnById", "TryPutById", "TryPutByIdStrict"):
                o = R.get(a[0])
                if isinstance(o, dict):
                    o[S[a[3]]] = R.get(a[1])
            elif base in ("Mov",):
                R[a[0]] = R.get(a[1])
            elif base in ("LoadConstString",):
                R[a[0]] = S[a[1]]
            elif base in ("LoadConstUInt8", "LoadConstInt", "LoadConstDouble"):
                R[a[0]] = a[1]
            elif n == "LoadConstZero":
                R[a[0]] = 0
            elif n == "LoadConstTrue":
                R[a[0]] = True
            elif n == "LoadConstFalse":
                R[a[0]] = False
            elif base == "GetById" or n == "GetByIdShort":
                o = R.get(a[1])
                R[a[0]] = o.get(S[a[3]]) if isinstance(o, dict) else None
            elif base == "LoadParam":
                R[a[0]] = params[a[1] - 1] if 0 < a[1] <= len(params) else None
            elif n in ("CreateFunctionEnvironment", "CreateTopLevelEnvironment"):
                here = R[a[0]] = Env(env)
            elif n == "CreateEnvironment":
                here = R[a[0]] = Env(R.get(a[1]))
            elif n == "GetParentEnvironment":
                e = env
                for _ in range(a[1]):
                    e = e.parent if e else None
                R[a[0]] = e
            elif n in ("StoreToEnvironment", "StoreNPToEnvironment", "StoreToEnvironmentL", "StoreNPToEnvironmentL"):
                if isinstance(R.get(a[0]), Env):
                    R[a[0]].slots[a[1]] = R.get(a[2])
            elif n in ("LoadFromEnvironment", "LoadFromEnvironmentL"):
                e = R.get(a[1])
                R[a[0]] = e.slots.get(a[2]) if isinstance(e, Env) else None
            elif base == "CreateClosure":
                R[a[0]] = Closure(a[2], R.get(a[1]) if isinstance(R.get(a[1]), Env) else here)
            elif n in ("Call1", "Call2", "Call3", "Call4", "Call", "CallLong"):
                c = R.get(a[1])
                R[a[0]] = self.run(c.fid, c.env, (), depth + 1) if isinstance(c, Closure) and depth < 3 else None
            elif n == "Ret":
                self.collect(R)
                return R.get(a[0])
            elif i.inst.operands and i.inst.operands[0].operand_type.name == "Reg8" and n not in ("Throw",) and not n.startswith(("J", "Put", "Store", "Define")):
                R[a[0]] = None
            self.keep(R, a, n)
        self.collect(R)
        return None

    def keep(self, R, a, n):
        # Registers are reused, so look when something is attached or exported.
        if n.startswith(("PutOwnBySlotIdx", "PutById")):
            self.collect({0: R.get(a[0])})

    def collect(self, R):
        for v in R.values():
            if isinstance(v, dict) and v.get("kind") == "SplitOperation" and v.get("selections") is not None:
                self.splits[v["name"]] = v
            if isinstance(v, dict) and v.get("kind") == "Request" and isinstance(v.get("params"), dict) and v["params"].get("operationKind"):
                if not any(v is f for f in self.found):
                    self.found.append(v)


def functions(b):
    """Ids of functions that build an object with an operationKind key."""
    split = {"argumentDefinitions", "kind", "metadata", "name", "selections"}
    shapes = {i for i, k in enumerate(b.keys) if "operationKind" in k or split.issuperset(k) and {"kind", "metadata", "name"}.issubset(k)}
    for fid, h in enumerate(b.r.function_headers):
        for i in parse_hbc_bytecode(h, b.r):
            if i.inst.name.startswith("NewObjectWithBuffer") and i.arg2 in shapes:
                yield fid
                break


def main():
    out, splits = {}, {}
    for path in sys.argv[2:]:
        app = os.path.basename(path).split("Bundle")[0]
        b, seen, bad = Bundle(path), 0, []
        for fid in functions(b):
            n = len(b.found)
            b.run(fid, Env(None))
            seen += 1
            if len(b.found) == n:
                bad.append(fid)
        splits.update(b.splits)
        for f in b.found:
            p, op = f["params"], f.get("operation") or {}
            if not p.get("name"):
                continue
            e = out.setdefault(p["name"], {"name": p["name"], "kind": p["operationKind"], "variants": []})
            v = {"id": p.get("id") or p.get("cacheID"), "metadata": p.get("metadata"), "args": op.get("argumentDefinitions"), "selections": op.get("selections"), "apps": [app]}
            for w in e["variants"]:
                if {**w, "apps": 0} == {**v, "apps": 0}:
                    if app not in w["apps"]:
                        w["apps"].append(app)
                    break
            else:
                e["variants"].append(v)
        print("%-20s requests %4d, functions %4d, without selections %d" % (app, len(b.found), seen, len(bad)), file=sys.stderr)
    json.dump({"operations": out, "modules": splits}, open(sys.argv[1], "w"), indent=1, default=lambda o: None)
    print(len(out), "operations", len(splits), "modules", file=sys.stderr)


main()
