#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
name=compliance-profile-builder
deb=dist/${name}_1.2.0-1_amd64.deb
rpm=dist/$name-1.2.0-1.x86_64.rpm
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
[[ $(dpkg-deb -f "$deb" Architecture) == amd64 && $(dpkg-deb -f "$deb" Version) == 1.2.0-1 ]]
[[ $(rpm -qp --qf '%{ARCH}:%{VERSION}-%{RELEASE}' "$rpm") == x86_64:1.2.0-1 ]]
rpmkeys -K "$rpm"
dpkg-deb -x "$deb" "$stage/deb"
mkdir "$stage/rpm" "$stage/tar"
rpm2cpio "$rpm" | (cd "$stage/rpm" && cpio -idm --quiet --no-absolute-filenames)
tar -xzf "dist/$name-1.2.0-linux-amd64.tar.gz" --strip-components=1 -C "$stage/tar"
diff -qr "$stage/deb" "$stage/rpm"
for format in deb rpm; do
    payload="$stage/$format/usr/lib/$name"
    cmp "$stage/tar/MANIFEST.sha256" "$payload/MANIFEST.sha256"
    (cd "$payload" && sha256sum --strict --status --check MANIFEST.sha256)
    cmp packaging/transaction "$payload/transaction"
    cmp packaging/preflight "$payload/preflight"
    [[ -x $payload/transaction && -x $payload/$name ]]
done
echo 'PASS: DEB and RPM metadata, payloads, scripts and exact archive manifest.'
