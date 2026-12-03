#!/bin/sh
# Installs (or updates) the status reporter for the account that runs this script, so the
# dashboard's server status can watch this account's user units and rootless Podman containers.
# Run once as that account, with the account(s) the dashboard server runs as:
#
#   deploy/status-report/install.sh <reader account>...
#
# No root: the reporter is a user service of this account, and the account needs lingering
# (loginctl enable-linger) for it to run without a login. Then add entries like
# user:<this account>/<unit> or podman:<this account>/<container> to DASHBOARD_STATUS_UNITS.
set -eu

die() {
	echo "install.sh: $*" >&2
	exit 1
}

[ "$#" -ge 1 ] || die "usage: install.sh <reader account>..."
[ "$(id -u)" -ne 0 ] || die "run it as the account whose services are reported, not root"
for reader in "$@"; do
	printf '%s\n' "$reader" | grep -Eq '^[a-z_][a-z0-9_-]{0,31}$' || die "not an account name: $reader"
	getent passwd "$reader" >/dev/null || die "no account $reader"
done
command -v python3 >/dev/null || die "python3 is missing"

here=$(cd "$(dirname "$0")" && pwd)
lib="$HOME/.local/lib/dashboard-status-report"
units="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
name=dashboard-status-report.service

install -d -m 0755 "$lib" "$units"
install -m 0644 "$here/report.py" "$lib/report.py"
sed "s/@READERS@/$*/" "$here/$name" >"$units/$name.tmp"
mv "$units/$name.tmp" "$units/$name"

# One report now: a broken systemctl or podman shows up as null here.
python3 "$lib/report.py" --print | python3 -c 'import json, sys
r = json.load(sys.stdin)
print("report: %s units, %s containers" % tuple("unreadable" if r[k] is None else len(r[k]) for k in ("units", "containers")))'

if ! loginctl show-user "$(id -un)" -p Linger 2>/dev/null | grep -qx 'Linger=yes'; then
	echo "install.sh: lingering is off; the reporter stops at logout (loginctl enable-linger $(id -un))" >&2
fi
systemctl --user daemon-reload
systemctl --user enable "$name" >/dev/null
systemctl --user restart "$name"
sleep 1
systemctl --user is-active "$name"
