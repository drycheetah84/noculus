#!/bin/bash
# Builds what goes to the server: bundle.sh folder
set -euo pipefail
out=$1
pg=17.12.0-beta.19
mkdir -p "$out"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o "$out/meta-server" ./cmd/meta-server
cp deploy/remote.sh deploy/*.service "$out/"
curl -fsS --retry 3 -o "$out/pg.tgz" "https://registry.npmjs.org/@embedded-postgres/linux-x64/-/linux-x64-$pg.tgz"
echo "f9d4f8a45653a6cbebc1f988fcb0f07861723ce76908121bb5ad619ec7269ec9  $out/pg.tgz" | sha256sum -c --quiet
tar -xzf "$out/pg.tgz" -C "$out" package/native package/LICENSE.md
rm "$out/pg.tgz"
# npm packages can't hold symbolic links, so this one lists them.
python3 - "$out/package" <<'PY'
import json, os, sys
root = sys.argv[1]
for link in json.load(open(f'{root}/native/pg-symlinks.json')):
    target = f"{root}/{link['target']}"
    if not os.path.lexists(target):
        os.symlink(os.path.relpath(f"{root}/{link['source']}", os.path.dirname(target)), target)
PY
mv "$out/package/native" "$out/pg-$pg"
chmod +x "$out/pg-$pg/bin/"*
rm -r "$out/package"
