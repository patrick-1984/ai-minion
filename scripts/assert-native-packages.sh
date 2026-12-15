#!/usr/bin/env bash
# Check the three Debian and RPM variants in a snapshot or assembled release.
set -euo pipefail
[ "$#" -eq 1 ] || { echo "usage: $0 PACKAGE_DIR" >&2; exit 2; }
dir=$1
root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
unit=/usr/lib/systemd/system/minion-worker@.service

for deb in "$dir"/*_amd64.deb "$dir"/*_arm64.deb "$dir"/*_armhf.deb; do
	echo "== $deb"
	list=$(dpkg-deb -c "$deb")
	echo "$list" | grep -F ' ./usr/bin/minion'
	echo "$list" | grep -F ' ./usr/bin/mn -> minion'
	echo "$list" | grep -F " .$unit"
	dpkg-deb -f "$deb" Depends | grep -w tmux
	dpkg-deb --fsys-tarfile "$deb" | tar -xO ".$unit" | diff - "$root/deploy/systemd/minion-worker@.service"
	ctl=$work/$(basename "$deb")
	dpkg-deb -e "$deb" "$ctl"
	test -x "$ctl/postinst"
	test -x "$ctl/prerm"
done

for rpm in "$dir"/*.x86_64.rpm "$dir"/*.aarch64.rpm "$dir"/*.armv7hl.rpm; do
	echo "== $rpm"
	list=$(rpm -qlp "$rpm")
	echo "$list" | grep -Fx /usr/bin/minion
	echo "$list" | grep -Fx /usr/bin/mn
	echo "$list" | grep -Fx "$unit"
	rpm -qp --requires "$rpm" | grep -w tmux
done
