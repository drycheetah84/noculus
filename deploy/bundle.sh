#!/bin/bash
# Builds what goes to the server: bundle.sh folder
set -euo pipefail
out=$1
mkdir -p "$out"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags='-s -w' -o "$out/meta-server" ./cmd/meta-server
tool() { CGO_ENABLED=0 GOOS=$1 GOARCH=$2 go build -trimpath -ldflags='-s -w' -o "$out/downloads/noculus-patcher-$3" ./cmd/noculus-patcher; }
tool windows amd64 windows.exe
tool darwin arm64 mac-apple
tool darwin amd64 mac-intel
tool linux amd64 linux
tool linux arm64 linux-arm
cp deploy/remote.sh deploy/*.service "$out/"
