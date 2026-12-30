#!/bin/bash
# Builds what goes to the server: bundle.sh folder
set -euo pipefail
out=$1
mkdir -p "$out"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o "$out/meta-server" ./cmd/meta-server
cp deploy/remote.sh deploy/*.service "$out/"
