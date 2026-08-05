#!/usr/bin/env bash
#
# Install pistat from GitHub Releases onto a Linux host.
#
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/felipefrizzo/pistat/main/scripts/install.sh | sudo bash
#   curl -fsSL ... | sudo bash -s -- --version v0.1.0
#   curl -fsSL ... | sudo bash -s -- --no-service

set -euo pipefail

readonly REPO="felipefrizzo/pistat"
readonly BINARY_PATH="/usr/local/bin/pistat"
readonly UNIT_PATH="/etc/systemd/system/pistat.service"
readonly UNIT_URL="https://raw.githubusercontent.com/${REPO}/main/packaging/pistat.service"

VERSION=""
INSTALL_SERVICE=1

usage() {
	cat <<'EOF'
Install pistat from GitHub Releases.

Options:
  --version VERSION   install a specific tag (default: latest)
  --no-service        install the binary only, skip systemd unit
  -h, --help          show this help
EOF
}

while [ $# -gt 0 ]; do
	case "$1" in
	--version)
		VERSION="${2:?--version requires an argument}"
		shift 2
		;;
	--no-service)
		INSTALL_SERVICE=0
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		printf 'unknown option: %s\n' "$1" >&2
		usage >&2
		exit 2
		;;
	esac
done

if [ "$(id -u)" -ne 0 ]; then
	printf 'run as root (sudo)\n' >&2
	exit 1
fi

arch="$(uname -m)"
case "${arch}" in
x86_64 | amd64) goarch="amd64" ;;
aarch64 | arm64) goarch="arm64" ;;
armv7l | armhf) goarch="armv7" ;;
*)
	printf 'unsupported architecture: %s\n' "${arch}" >&2
	exit 1
	;;
esac

if [ -z "${VERSION}" ]; then
	VERSION="$(curl -fsSL "https://api.github.com/repos/${REPO}/releases/latest" | sed -n 's/.*"tag_name": *"\([^"]*\)".*/\1/p' | head -n 1)"
	if [ -z "${VERSION}" ]; then
		printf 'could not resolve the latest release — pass --version\n' >&2
		exit 1
	fi
fi

# GoReleaser name template uses armv7 for GOARCH=arm GOARM=7.
asset="pistat_${VERSION#v}_linux_${goarch}.tar.gz"
if [ "${goarch}" = "armv7" ]; then
	asset="pistat_${VERSION#v}_linux_armv7.tar.gz"
fi

url="https://github.com/${REPO}/releases/download/${VERSION}/${asset}"
work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT

printf 'downloading %s\n' "${url}"
curl -fsSL -o "${work}/${asset}" "${url}"
tar -xzf "${work}/${asset}" -C "${work}"

install -m 0755 "${work}/pistat" "${BINARY_PATH}"
printf 'installed %s\n' "${BINARY_PATH}"

if [ "${INSTALL_SERVICE}" -eq 1 ]; then
	curl -fsSL -o "${UNIT_PATH}" "${UNIT_URL}"
	systemctl daemon-reload
	systemctl enable --now pistat
	printf 'service started — token is in the journal:\n'
	printf '  journalctl -u pistat | grep \"generated a new access token\"\n'
fi
