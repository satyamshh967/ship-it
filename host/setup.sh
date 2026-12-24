#!/usr/bin/env bash
# Prepares an Ubuntu 24.04 machine to run ShipIt: Docker, gVisor, Caddy and the firewall.
# Safe to run again.
#
#   sudo ./host/setup.sh APPS_DOMAIN    apps will be served at NAME.APPS_DOMAIN
#   sudo ./host/setup.sh localhost      for trying it out, with a certificate only this machine trusts
set -euo pipefail

if [[ $EUID -ne 0 ]]; then
	echo "Run this as root: sudo $0" >&2
	exit 1
fi
# shellcheck source=/dev/null
. /etc/os-release
if [[ ${ID:-} != ubuntu || ${VERSION_ID:-} != 24.04 ]]; then
	echo "ShipIt supports Ubuntu 24.04. This is ${PRETTY_NAME:-unknown}." >&2
	exit 1
fi

domain=${1:-$(cat /etc/shipit/domain 2>/dev/null || true)}
if [[ ! $domain =~ ^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$ ]]; then
	echo "Usage: sudo $0 APPS_DOMAIN   (for example: apps.example.com, or localhost)" >&2
	exit 1
fi

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
arch=$(dpkg --print-architecture)
export DEBIAN_FRONTEND=noninteractive

# add_repo NAME KEY_URL "SOURCE": registers an apt repository trusted only for its own packages.
add_repo() {
	curl -fsSL --retry 3 "$2" | gpg --dearmor --yes -o "/etc/apt/keyrings/$1.gpg"
	chmod a+r "/etc/apt/keyrings/$1.gpg"
	echo "deb [arch=$arch signed-by=/etc/apt/keyrings/$1.gpg] $3" >"/etc/apt/sources.list.d/$1.list"
}

echo "Installing packages..."
apt-get update -q >/dev/null
apt-get install -yq ca-certificates curl git gnupg jq nftables >/dev/null
install -d -m 0755 /etc/apt/keyrings
packages=(runsc caddy)
add_repo gvisor https://gvisor.dev/archive.key "https://storage.googleapis.com/gvisor/releases release main"
add_repo caddy https://dl.cloudsmith.io/public/caddy/stable/gpg.key "https://dl.cloudsmith.io/public/caddy/stable/deb/debian any-version main"
if ! command -v docker >/dev/null; then
	add_repo docker https://download.docker.com/linux/ubuntu/gpg "https://download.docker.com/linux/ubuntu $VERSION_CODENAME stable"
	packages+=(docker-ce docker-ce-cli containerd.io docker-buildx-plugin)
fi
apt-get update -q >/dev/null

echo "Loading the firewall..."
# Before Docker is installed, so no container ever runs without it.
install -D -m 0644 "$here/firewall.nft" /etc/shipit/firewall.nft
install -m 0644 "$here/shipit-firewall.service" /etc/systemd/system/shipit-firewall.service
# Docker must not start if the firewall failed to load.
install -d /etc/systemd/system/docker.service.d
printf '[Unit]\nRequires=shipit-firewall.service\nAfter=shipit-firewall.service\n' \
	>/etc/systemd/system/docker.service.d/shipit.conf
systemctl daemon-reload
systemctl enable -q shipit-firewall
nft -f /etc/shipit/firewall.nft
systemctl start shipit-firewall

apt-get install -yq "${packages[@]}" >/dev/null

echo "Configuring Docker..."
# icc: containers cannot talk to each other. dns: the firewall blocks private resolvers.
wanted='{
  "runtimes": {"runsc": {"path": "/usr/bin/runsc"}},
  "icc": false,
  "dns": ["1.1.1.1", "9.9.9.9"],
  "log-driver": "json-file",
  "log-opts": {"max-size": "10m", "max-file": "3"}
}'
config=/etc/docker/daemon.json
install -d /etc/docker
[[ -s $config ]] || echo '{}' >"$config"
merged=$(jq -S --argjson wanted "$wanted" '. * $wanted' "$config")
if [[ $merged != "$(jq -S . "$config")" ]]; then
	echo "$merged" >"$config"
	systemctl restart docker
fi
systemctl enable -q --now docker

echo "Configuring Caddy..."
install -d -m 0755 /etc/caddy/apps
if ! cmp -s "$here/Caddyfile" /etc/caddy/Caddyfile; then
	install -m 0644 "$here/Caddyfile" /etc/caddy/Caddyfile
	systemctl restart caddy
fi
systemctl enable -q --now caddy
echo "$domain" >/etc/shipit/domain

docker info --format '{{json .Runtimes}}' | jq -e 'has("runsc")' >/dev/null
echo "Done: $(docker --version), $(runsc --version | head -1), Caddy $(caddy version | cut -d' ' -f1)"
echo "Apps will be served at https://NAME.$domain"
