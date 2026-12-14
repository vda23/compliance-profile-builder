#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export LC_ALL=C TZ=UTC GOTOOLCHAIN=local GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0
[[ $(go env GOVERSION) == go1.27.5 ]] || { echo 'Use Go 1.27.5 for release builds' >&2; exit 1; }
version=1.2.0
name=compliance-profile-builder
prefix="$name-$version-linux-amd64"
mkdir -p dist
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
pkg="$stage/$prefix"
mkdir "$pkg"
go mod verify
go build -mod=readonly -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o "$pkg/$name" .
readelf -h "$pkg/$name" | grep -q 'Advanced Micro Devices X86-64'
install -m 0755 install.sh uninstall.sh update.sh "$pkg/"
install -m 0644 README.md AGENTS.md SECURITY.md THIRD_PARTY_NOTICES.txt "$pkg/"
cp -R data "$pkg/data"
go version -m -json "$pkg/$name" | jq --arg v "$version" '{
  bomFormat:"CycloneDX",specVersion:"1.5",version:1,
  metadata:{component:{type:"application",name:.Path,version:$v,supplier:{name:"Kaspersky Presales Russia Team"}}},
  components:([{type:"framework",name:"Go standard library and runtime",version:.GoVersion}] +
    [.Deps[] | {type:"library",name:.Path,version:.Version,purl:("pkg:golang/"+.Path+"@"+.Version),
     properties:[{name:"go:module:sum",value:.Sum}]}])
}' > "$pkg/sbom.cdx.json"
(cd "$pkg" && find . -type f -print0 | sort -z | xargs -0 sha256sum) > "$stage/MANIFEST.sha256"
mv "$stage/MANIFEST.sha256" "$pkg/"
# Git checkouts and umasks may differ. Normalize metadata for identical tar/gzip bytes.
tar --sort=name --owner=0 --group=0 --numeric-owner --mtime=@0 --mode='u=rwX,go=rX' \
  -C "$stage" -cf - "$prefix" | gzip -n -9 > "$stage/$prefix.tar.gz"
install -m 0644 "$stage/$prefix.tar.gz" "$pkg/sbom.cdx.json" dist/
install -m 0755 update.sh dist/update.sh
(cd dist && sha256sum "$prefix.tar.gz" sbom.cdx.json update.sh > SHA256SUMS)
