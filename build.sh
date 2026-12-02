#!/bin/sh
set -e
cd "$(dirname "$0")"
mkdir -p dist

# Embed the app icon and version info into a windows/amd64 COFF .syso so the
# resulting PE carries RT_GROUP_ICON / RT_ICON (Explorer, taskbar, title bar).
go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.7.0 \
	-64 -o rsrc_windows_amd64.syso versioninfo.json

go vet ./...
go test ./...
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H windowsgui" -o dist/QuakeDesktop.exe .
cp -f README.txt dist/README.txt
file dist/QuakeDesktop.exe
sha256sum dist/QuakeDesktop.exe | tee dist/QuakeDesktop.exe.sha256
wc -c dist/QuakeDesktop.exe
echo "built dist/QuakeDesktop.exe"
