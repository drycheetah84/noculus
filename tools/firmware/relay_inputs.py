#!/usr/bin/env python3
"""List the object keys that call sites of each Relay mutation build.

Usage: HERMES_DEC=<dir> python3 -I relay_inputs.py out.json Bundle.js.hbc

Relay documents name the variable ("input") but not its fields. This finds
the functions that require() the document's module and lists every constant
object shape and property written there, which contains the input's fields.
"""
import collections, json, os, sys

if os.environ.get("HERMES_DEC"):
    sys.path.insert(0, os.environ["HERMES_DEC"])
from hermes_dec.parsers.hbc_file_parser import HBCReader
from hermes_dec.parsers.hbc_bytecode_parser import parse_hbc_bytecode
from hermes_dec.parsers.serialized_literal_parser import unpack_slp_array, TagType

r = HBCReader()
r.read_whole_file(open(sys.argv[2], "rb"))
r.file_buffer = open(sys.argv[2], "rb")
S = r.strings
keys = [[k.strip("'\"") for k in ks] for ks in r.object_shape_keys]


def short(i):
    n = i.inst.name
    return n[:-4] if n.endswith("Long") else n


def objects(code):
    out = []
    for i in code:
        n = short(i)
        if n == "NewObjectWithBuffer":
            ks = keys[i.arg2]
            vals = unpack_slp_array(r.literal_values[i.arg3 : i.arg3 + 12 * len(ks) + 32], len(ks), r.header.version).items
            out.append([k if v.tag_type == TagType.NullTag else "%s=%s" % (k, S[v.value] if v.tag_type in (TagType.LongStringTag, TagType.ShortStringTag) else v.value) for k, v in zip(ks, vals)])
        elif n in ("PutById", "PutByIdStrict", "DefineOwnById", "PutByIdLoose"):
            out.append(["." + S[i.arg4]])
    return out


code = [list(parse_hbc_bytecode(h, r)) for h in r.function_headers]
loaders = set()
module, op, parent, uses = {}, {}, {}, collections.defaultdict(set)
for fid, c in enumerate(code):
    ints, clos = {}, {}
    for i in c:
        n = short(i)
        if n in ("LoadConstInt", "LoadConstUInt8"):
            ints[i.arg1] = i.arg2
            if i.arg2 > 255:
                uses[i.arg2].add(fid)
        elif n == "CreateClosure":
            clos[i.arg1] = i.arg3
            parent[i.arg3] = fid
        elif n == "Call3" and fid < 5 and i.arg4 in clos and i.arg5 in ints:
            module[clos[i.arg4]] = ints[i.arg5]  # define(factory, id)
            loaders.add(fid)
        elif n == "NewObjectWithBuffer" and "operationKind" in keys[i.arg2]:
            ks = keys[i.arg2]
            vals = unpack_slp_array(r.literal_values[i.arg3 : i.arg3 + 12 * len(ks) + 32], len(ks), r.header.version).items
            op[fid] = S[vals[ks.index("name")].value]
children = collections.defaultdict(list)
for c, p in parent.items():
    children[p].append(c)


def tree(f, depth=0):
    yield f
    if depth < 6:
        for c in children[f]:
            yield from tree(c, depth + 1)


def factory(f):
    """The module body that a function belongs to."""
    while f not in module and f in parent:
        f = parent[f]
    return f


def shapes(users):
    seen = []
    for u in sorted(users):
        near = [u] + ([parent[u]] if u in parent and u not in module and parent[u] not in module else [])
        group = set()
        for n in near:
            group |= set(tree(n))
        for g in sorted(group) if len(group) <= 400 else near:
            for o in objects(code[g]):
                if o not in seen:
                    seen.append(o)
    return seen


out = {}
for f, name in op.items():
    m = module.get(f)
    users = uses.get(m, set()) - loaders
    wrappers = {module.get(factory(u)) for u in users} - {None, m}
    callers = set()
    for w in wrappers:
        callers |= uses.get(w, set()) - loaders
    out[name] = {"module": m, "objects": shapes(users), "callers": shapes(callers) if len(callers) <= 12 else []}
json.dump(out, open(sys.argv[1], "w"), indent=0)
print(len(out), "documents,", sum(not v["objects"] for v in out.values()), "without call site, modules", len(module))
