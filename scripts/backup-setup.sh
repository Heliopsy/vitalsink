#!/usr/bin/env bash
# Stores the public key and starts the nightly timer of this user.
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/backup-common.sh

[ $# = 1 ] || fail "usage: just backup-setup <public key>, see docs/backup.md"
case "$1" in
    AGE-SECRET-KEY-*) fail "this is the private key. Keep it off this machine and pass the public one, it starts with age1" ;;
esac
age -r "$1" </dev/null >/dev/null || fail "this is not a public age key"
scripts/setup.sh
if [ -s secrets/backup_recipient ] && [ "$(cat secrets/backup_recipient)" != "$1" ]; then
    echo "replacing the key. Keep the old private key as long as you keep older backups"
fi
printf '%s\n' "$1" >secrets/backup_recipient

units="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user"
mkdir -p "$units"
script="$PWD/scripts/backup.sh"
cat >"$units/vitalsink-backup.service" <<UNIT
[Unit]
Description=Encrypted backup of vitalsink

[Service]
Type=oneshot
ExecStart="${script//%/%%}"
UNIT
cat >"$units/vitalsink-backup.timer" <<'UNIT'
[Unit]
Description=Nightly backup of vitalsink

[Timer]
OnCalendar=*-*-* 03:00
# Makes up for a night when the machine was off.
Persistent=true

[Install]
WantedBy=timers.target
UNIT
systemctl --user daemon-reload
systemctl --user enable --now vitalsink-backup.timer
[ "$(loginctl show-user "$(id -un)" -p Linger --value 2>/dev/null)" = yes ] ||
    echo "the timer stops when you log out, unless you run: loginctl enable-linger"
echo "a backup runs every night at 3:00. Make the first one now: just backup"
