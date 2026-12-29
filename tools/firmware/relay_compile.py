#!/usr/bin/env python3
"""Turn relay_extract.py output into internal/graphapi/relay.json.gz.

Usage: python3 -I relay_compile.py relay.json out.json.gz

Client-only parts of the compiled queries are dropped, @defer/@stream are
inlined (the server sends complete answers), module fragments are merged into
the query, and equal selections are stored once. A selection is one of
  "name"                      scalar
  {"n","a","g","t","p","s"}   field: name, alias, args, type, plural, set
  {"on","x","s"}              fragment: type, abstract key, set
  {"if","is","s"}             condition: variable, passing value, set
  {"k"}                       type discriminator key (__isNode)
Args are {"v": literal}, {"$": variable}, {"o": fields} or {"l": items}.
"""
import gzip, json, sys

src = json.load(open(sys.argv[1]))
sets, index = [], {}


def arg(a):
    k = a["kind"]
    if k == "Literal":
        return {"v": a["value"]}
    if k == "Variable":
        return {"$": a["variableName"]}
    if k == "ObjectValue":
        return {"o": args(a["fields"])}
    return {"l": [arg(i) if i else {"v": None} for i in a["items"]]}


def args(l):
    return {a["name"]: arg(a) for a in l or []}


def intern(sel):
    out = []
    collect(sel, out)
    uniq, seen = [], set()
    for s in out:
        k = json.dumps(s, sort_keys=True)
        if k not in seen:
            seen.add(k)
            uniq.append(s)
    key = json.dumps(uniq, sort_keys=True)
    if key not in index:
        index[key] = len(sets)
        sets.append(uniq)
    return index[key]


def collect(sel, out):
    for s in sel or []:
        k = s["kind"] if s else None
        if k in (None, "LinkedHandle", "ScalarHandle", "ClientExtension"):
            continue
        if k in ("Defer", "Stream"):
            collect(s["selections"], out)
        elif k == "ModuleImport":
            collect(src["modules"][s["fragmentName"] + "$normalization"]["selections"], out)
        elif k == "Condition":
            out.append({"if": s["condition"], "is": s["passingValue"], "s": intern(s["selections"])})
        elif k == "TypeDiscriminator":
            out.append({"k": s["abstractKey"]})
        elif k == "InlineFragment":
            e = {"on": s["type"], "s": intern(s["selections"])}
            if s.get("abstractKey"):
                e["x"] = s["abstractKey"]
            out.append(e)
        elif k in ("ScalarField", "LinkedField"):
            e = {"n": s["name"]}
            if s.get("alias"):
                e["a"] = s["alias"]
            if s.get("args"):
                e["g"] = args(s["args"])
            if k == "LinkedField":
                if s.get("concreteType"):
                    e["t"] = s["concreteType"]
                if s.get("plural"):
                    e["p"] = 1
                e["s"] = intern(s["selections"])
            out.append(s["name"] if len(e) == 1 else e)
        else:
            raise SystemExit("unknown selection kind " + k)


ops = {}
for name, o in sorted(src["operations"].items()):
    for v in o["variants"]:
        ops[v["id"]] = {
            "name": name,
            "kind": o["kind"],
            "apps": sorted(v["apps"]),
            "vars": {a["name"]: a.get("defaultValue") for a in v["args"] or [] if a},
            "s": intern(v["selections"]),
        }
data = json.dumps({"ops": ops, "sets": sets}, separators=(",", ":"), sort_keys=True).encode()
with open(sys.argv[2], "wb") as f:
    f.write(gzip.compress(data, 9, mtime=0))
print(len(ops), "documents,", len(sets), "sets,", len(data), "bytes")
