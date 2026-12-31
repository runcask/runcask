#!/bin/bash
# Run at the project root. Keep the app next to bin and Windows-C2C.
set -euo pipefail
umask 077
cd "$(dirname "$0")/.."
python3 -B tools/check-runtimes.py
export CGO_ENABLED=0
mkdir -p bin
build_program() {
  go build -trimpath -buildvcs=false -ldflags="-s -w $3" -o "$1" "$2"
  chmod 700 "$1"
}
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT
for tool in runcask studio pack; do
  pkg="$tool"
  if [ "$pkg" = runcask ]; then pkg=builder; fi
  for arch in arm64 amd64; do
    GOOS=darwin GOARCH="$arch" build_program "$stage/$arch" "./cmd/$pkg" ""
  done
  lipo -create "$stage/arm64" "$stage/amd64" -output "bin/$tool"
  chmod 700 "bin/$tool"
  codesign --force --sign - "bin/$tool"
done
for target in setup studio; do
  go run ./tools/icon --windows-syso "$target" "$stage/$target.syso"
  cp "$stage/$target.syso" "cmd/$target/resource_windows_amd64.syso"
done
GOOS=windows GOARCH=amd64 build_program bin/runcask.exe ./cmd/builder ""
GOOS=windows GOARCH=amd64 build_program bin/pack.exe ./cmd/pack ""
GOOS=windows GOARCH=amd64 build_program bin/studio.exe ./cmd/studio "-H=windowsgui"
GOOS=windows GOARCH=amd64 build_program bin/setup-stub.exe ./cmd/setup "-H=windowsgui"
go run ./tools/icon --verify-windows bin/setup-stub.exe
go run ./tools/icon --verify-windows bin/studio.exe
app=Runcask.app
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp desktop/mac/Info.plist "$app/Contents/Info.plist"
go run ./tools/icon "$app/Contents/Resources/Runcask.icns"
compat=()
headers=/Library/Developer/CommandLineTools/usr/include/swift
if grep -qs 'module SwiftBridging' "$headers/module.modulemap" && grep -qs 'module SwiftBridging' "$headers/bridging.modulemap"; then
  compat=(-vfsoverlay "$PWD/desktop/mac/compat.json" -Xcc -ivfsoverlay -Xcc "$PWD/desktop/mac/compat.json")
fi
for arch in arm64 x86_64; do
swiftc -target "$arch-apple-macosx13" -module-cache-path "${CLANG_MODULE_CACHE_PATH:-$TMPDIR/p2a-swift}" \
  ${compat[@]+"${compat[@]}"} -O desktop/mac/main.swift -o "$stage/$arch-ui"
done
lipo -create "$stage/arm64-ui" "$stage/x86_64-ui" -output "$app/Contents/MacOS/Runcask"
codesign --force --sign - "$app"
