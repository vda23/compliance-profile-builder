#!/usr/bin/env bash
# Hosted runners may grant the build account write access to /opt.
# Use a clean system root with the same ownership checks as a production host.
set -euo pipefail
files=$(realpath "$1")
work=$(mktemp -d)
container=cpb-deb-test-$$
cleanup() {
    if (( $? )); then sudo podman logs "$container" || true; fi
    sudo podman rm -f "$container" >/dev/null 2>&1 || true
    rm -rf -- "$work"
}
trap cleanup EXIT
cat > "$work/Containerfile" <<'IMAGE'
FROM docker.io/library/ubuntu:24.04
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update -qq && apt-get -y install --no-install-recommends systemd-sysv iproute2 ca-certificates
CMD ["/sbin/init"]
IMAGE
sudo podman build -q -t "localhost/$container" "$work"
# The container init process mounts private filesystems for ProtectSystem and PrivateTmp.
sudo podman run -d --name "$container" --systemd=always --cgroupns=private --cap-add=SYS_PTRACE --cap-add=SYS_ADMIN \
    --security-opt apparmor=unconfined --env SYSTEMD_LOG_TARGET=console \
    -v "$files:/packages:ro" -v "$PWD/tools/test-native.sh:/lifecycle.sh:ro" "localhost/$container"
sudo podman exec "$container" timeout 90 bash -c 'until systemctl is-active --quiet basic.target; do sleep 1; done'
sudo podman exec "$container" bash /lifecycle.sh deb /packages
