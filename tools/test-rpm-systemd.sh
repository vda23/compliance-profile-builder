#!/usr/bin/env bash
set -euo pipefail
files=$(realpath "$1")
work=$(mktemp -d)
container=cpb-rpm-test-$$
cleanup() {
    if (( $? )); then sudo podman logs "$container" || true; fi
    sudo podman rm -f "$container" >/dev/null 2>&1 || true
    rm -rf -- "$work"
}
trap cleanup EXIT
cat > "$work/Containerfile" <<'IMAGE'
FROM registry.fedoraproject.org/fedora:43
RUN dnf -y install systemd iproute hostname findutils && dnf clean all
CMD ["/sbin/init"]
IMAGE
sudo podman build -q -t "localhost/$container" "$work"
# The container init process mounts private filesystems for ProtectSystem and PrivateTmp.
sudo podman run -d --name "$container" --systemd=always --cgroupns=private --cap-add=SYS_PTRACE --cap-add=SYS_ADMIN \
    --security-opt apparmor=unconfined --env SYSTEMD_LOG_TARGET=console \
    -v "$files:/packages:ro" -v "$PWD/tools/test-native.sh:/lifecycle.sh:ro" "localhost/$container"
sudo podman exec "$container" timeout 90 bash -c 'until systemctl is-active --quiet basic.target; do sleep 1; done'
sudo podman exec "$container" bash /lifecycle.sh rpm /packages
