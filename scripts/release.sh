#!/usr/bin/env bash
# Builds everything the installer downloads and puts it in site/public, next to
# install.sh, so deploying the site publishes the release too:
#
#   site/public/install.sh
#   site/public/dl/deployhelper-linux-{amd64,arm64}.tar.gz   (agent binary + console)
#   site/public/dl/SHA256SUMS, site/public/dl/VERSION
set -euo pipefail
cd "$(dirname "$0")/.."

VERSION="${VERSION:-$(date -u +%Y.%m.%d-%H%M)}"
OUT="site/public/dl"

echo "==> building the console"
npm run build -w web >/dev/null

echo "==> building the agent $VERSION"
rm -rf "$OUT"
mkdir -p "$OUT"
for arch in amd64 arm64; do
  stage="$(mktemp -d)"
  # Pure Go (no cgo), so one static binary per architecture runs on any distro.
  (cd agent && CGO_ENABLED=0 GOOS=linux GOARCH="$arch" \
     go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o "$stage/deployhelperd" ./cmd/deployhelperd)
  cp -R web/dist "$stage/web"
  echo "$VERSION" > "$stage/VERSION"
  tar --sort=name --owner=0 --group=0 --numeric-owner -czf "$OUT/deployhelper-linux-$arch.tar.gz" \
      -C "$stage" deployhelperd web VERSION
  rm -rf "$stage"
done

(cd "$OUT" && sha256sum deployhelper-linux-*.tar.gz > SHA256SUMS)
echo "$VERSION" > "$OUT/VERSION"
cp scripts/install.sh site/public/install.sh

echo "==> release $VERSION"
ls -lh "$OUT" | awk 'NR>1 {print "    " $5 "  " $9}'
