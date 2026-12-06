#!/bin/sh
# Builds release archives of gpstudio into dist/, with SHA256SUMS:
#   sh scripts/release-build.sh v0.23.0
# Static binaries (CGO off), reproducible paths (-trimpath), the version
# stamped into internal/brand.Version. Windows gets a .zip, the rest .tar.gz.
set -eu

tag="${1:?usage: release-build.sh v<major>.<minor>.<patch>}"
printf '%s\n' "$tag" | grep -Eqx 'v[0-9]+\.[0-9]+\.[0-9]+' || { echo "Not a release tag: $tag" >&2; exit 1; }
version="${tag#v}"
pkg=github.com/magnuscloud/assets-gp-studio
rm -rf dist build
mkdir -p dist build

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  goos="${target%/*}" goarch="${target#*/}"
  name="gpstudio_${version}_${goos}_${goarch}"
  exe=gpstudio
  [ "$goos" = windows ] && exe=gpstudio.exe
  mkdir -p "build/$name"
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build -trimpath -buildvcs=false \
    -ldflags "-s -w -X $pkg/internal/brand.Version=$version" \
    -o "build/$name/$exe" ./cmd/gpstudio
  cp README.md "build/$name/"
  if [ "$goos" = windows ]; then
    (cd build && zip -qrX "../dist/$name.zip" "$name")
  else
    tar -C build --sort=name --owner=0 --group=0 --numeric-owner --mtime='2000-01-01 00:00Z' \
      -czf "dist/$name.tar.gz" "$name"
  fi
done
(cd dist && sha256sum ./* | sed 's# \./# #' > SHA256SUMS)
cat dist/SHA256SUMS
