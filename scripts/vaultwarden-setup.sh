#!/usr/bin/env bash
# Sets up Vaultwarden on the server under its own account, reachable only inside the
# tailnet over HTTPS (tailscale serve). Run as root there, for example from
# Windows: ssh -t <account>@<server> "sudo bash -s" < scripts/vaultwarden-setup.sh
#
#   container  vaultwarden/server, rootless podman, user "vaultwarden"
#   listens    127.0.0.1:8222 only (never on the tailnet or LAN directly)
#   HTTPS      https://<server>.<tailnet>.ts.net:8443 -> 127.0.0.1:8222 (tailnet only)
#   data       data/ in that account's home
#
# Signups start open so the first account can be created in the browser; run
# again with SIGNUPS=false afterwards to close them:
#   ssh -t <account>@<server> "sudo SIGNUPS=false bash -s" < scripts/vaultwarden-setup.sh
# The admin page stays disabled (no ADMIN_TOKEN). This script never sees a password.
set -euo pipefail
# Commands run as the vaultwarden user cannot enter the caller's home directory.
cd /

USER_NAME=vaultwarden
PORT=8222
HTTPS_PORT=8443
SIGNUPS=${SIGNUPS:-true}
IMAGE=docker.io/vaultwarden/server:latest

if [[ $EUID -ne 0 ]]; then
  echo "run as root (sudo)" >&2
  exit 1
fi
if [[ $SIGNUPS != true && $SIGNUPS != false ]]; then
  echo "SIGNUPS must be true or false" >&2
  exit 1
fi

# Own login-less account; a regular (non-system) user gets subuid/subgid ranges for rootless podman.
if ! id "$USER_NAME" >/dev/null 2>&1; then
  useradd --create-home --shell /usr/sbin/nologin "$USER_NAME"
fi
if ! grep -q "^$USER_NAME:" /etc/subuid; then
  usermod --add-subuids 200000-265535 --add-subgids 200000-265535 "$USER_NAME"
fi
home=$(getent passwd "$USER_NAME" | cut -d: -f6)
uid=$(id -u "$USER_NAME")

# Keep the user's systemd running without a login so the container starts at boot.
loginctl enable-linger "$USER_NAME"

install -d -o "$USER_NAME" -g "$USER_NAME" -m 700 "$home/data"
install -d -o "$USER_NAME" -g "$USER_NAME" -m 755 "$home/.config" "$home/.config/containers" "$home/.config/containers/systemd"

domain="https://$(tailscale status --json | python3 -c 'import json,sys; print(json.load(sys.stdin)["Self"]["DNSName"].rstrip("."))'):$HTTPS_PORT"

# Quadlet unit (podman >= 4.4): generates vaultwarden.service in the user's systemd.
cat >"$home/.config/containers/systemd/vaultwarden.container" <<EOF
[Unit]
Description=Vaultwarden

[Container]
Image=$IMAGE
ContainerName=vaultwarden
PublishPort=127.0.0.1:$PORT:80
Volume=$home/data:/data:Z
Environment=DOMAIN=$domain
Environment=SIGNUPS_ALLOWED=$SIGNUPS
Environment=INVITATIONS_ALLOWED=false
Environment=SHOW_PASSWORD_HINT=false
Environment=WEBSOCKET_ENABLED=true
AutoUpdate=registry

[Service]
Restart=always

[Install]
WantedBy=default.target
EOF
chown "$USER_NAME:$USER_NAME" "$home/.config/containers/systemd/vaultwarden.container"

as_user() {
  sudo -u "$USER_NAME" XDG_RUNTIME_DIR="/run/user/$uid" DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" "$@"
}
# linger starts the user manager; wait for its bus.
for _ in $(seq 1 20); do [[ -S /run/user/$uid/bus ]] && break; sleep 0.5; done

as_user podman pull "$IMAGE"
as_user systemctl --user daemon-reload
as_user systemctl --user restart vaultwarden.service
as_user systemctl --user enable podman-auto-update.timer >/dev/null 2>&1 || true

for _ in $(seq 1 30); do
  curl -fsS "http://127.0.0.1:$PORT/alive" >/dev/null 2>&1 && break
  sleep 1
done
curl -fsS "http://127.0.0.1:$PORT/alive" >/dev/null

# Adds a port; the dashboard's existing https:443 mapping is left as is.
tailscale serve --bg --https="$HTTPS_PORT" "http://127.0.0.1:$PORT" >/dev/null

echo "vaultwarden running: $domain (signups allowed: $SIGNUPS)"
