Name:           compliance-profile-builder
Version:        %{pkg_version}
Release:        %{pkg_revision}
Vendor:         %{pkg_vendor}
Packager:       %{pkg_vendor}
Summary:        XCCDF and OVAL compliance profile editor
License:        LicenseRef-Unspecified
URL:            https://github.com/vda23/compliance-profile-builder
ExclusiveArch:  x86_64
Requires(pre):  bash, coreutils, systemd, iproute, grep
Requires:       bash, coreutils, systemd, iproute, util-linux, shadow-utils, openssl, hostname, gawk, grep, sed, diffutils, tar, gzip, /usr/bin/curl
%global __os_install_post %{nil}
%global debug_package %{nil}
%global _build_id_links none

%description
Browser-based compliance profile editor for Kaspersky Vulnerability Management.

%install
mkdir -p %{buildroot}/usr/lib/%{name}
cp -a %{payload}/. %{buildroot}/usr/lib/%{name}/

%pre -p /bin/bash -f %{payload}/preflight

%post
/usr/lib/compliance-profile-builder/transaction configure

%preun
if [ "$1" -eq 0 ]; then
    /usr/lib/compliance-profile-builder/transaction remove
fi

%files
%defattr(-,root,root,-)
/usr/lib/%{name}
