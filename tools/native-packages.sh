#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
name=compliance-profile-builder
version=1.2.0
revision=2
vendor='Kaspersky Presales Russia Team'
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
export LC_ALL=C TZ=UTC SOURCE_DATE_EPOCH=1797206400
payload=$stage/root/usr/lib/$name
control=$stage/root/DEBIAN
mkdir -p "$payload" "$control"
tar -xzf "dist/$name-$version-linux-amd64.tar.gz" --strip-components=1 -C "$payload"
(cd "$payload" && sha256sum --strict --status -c MANIFEST.sha256)
install -m0755 packaging/transaction packaging/preflight "$payload/"
cat > "$control/control" <<CONTROL
Package: $name
Version: $version-$revision
Architecture: amd64
Section: admin
Priority: optional
Maintainer: $vendor <vda23@users.noreply.github.com>
Origin: $vendor
Vendor: $vendor
Homepage: https://github.com/vda23/compliance-profile-builder
Pre-Depends: bash, coreutils, systemd, grep
Depends: iproute2, util-linux, passwd, openssl, hostname, mawk | gawk, sed, diffutils, tar, gzip, curl
Description: XCCDF and OVAL compliance profile editor for Kaspersky Vulnerability Management
CONTROL
install -m0755 packaging/preflight "$control/preinst"
cat > "$control/postinst" <<'SCRIPT'
#!/bin/sh
set -e
if [ "$1" = configure ]; then exec /usr/lib/compliance-profile-builder/transaction configure; fi
SCRIPT
cat > "$control/prerm" <<'SCRIPT'
#!/bin/sh
set -e
if [ "$1" = remove ]; then exec /usr/lib/compliance-profile-builder/transaction remove; fi
SCRIPT
chmod 0755 "$control/"{postinst,prerm}
find "$stage/root" -exec touch -h -d "@$SOURCE_DATE_EPOCH" {} +
deb=${name}_${version}-${revision}_amd64.deb
rpm=$name-$version-$revision.x86_64.rpm
dpkg-deb --root-owner-group -Zxz --build "$stage/root" "dist/$deb"
rpmbuild -bb --target x86_64 --define "_topdir $stage/rpm" --define "payload $payload" \
    --define "pkg_vendor $vendor" --define "pkg_version $version" --define "pkg_revision $revision" \
    --define "_buildhost reproducible" --define "use_source_date_epoch_as_buildtime 1" \
    --define "clamp_mtime_to_source_date_epoch 1" "packaging/$name.spec"
cp "$stage/rpm/RPMS/x86_64/$rpm" dist/
(cd dist && sha256sum "$name-$version-linux-amd64.tar.gz" sbom.cdx.json update.sh "$deb" "$rpm" > SHA256SUMS)
