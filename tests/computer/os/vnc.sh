#!/bin/bash
set -euo pipefail

readonly DESKTOP_USER=infer
readonly DESKTOP_HOME=/home/infer
readonly REMOTE_DESKTOP=org.gnome.Mutter.RemoteDesktop
readonly VNC_DAEMON=/usr/libexec/gnome-remote-desktop-daemon
readonly VNC_LOG=/tmp/vnc.log
readonly VNC_PORT=5900
readonly WEB_PORT=6080
readonly NOVNC_DIR=/usr/share/novnc

as_desktop_user() {
  HOME=$DESKTOP_HOME DBUS_SESSION_BUS_ADDRESS="unix:path=$XDG_RUNTIME_DIR/bus" \
    setpriv --reuid="$DESKTOP_USER" --regid="$DESKTOP_USER" --init-groups "$@"
}

remote_desktop_ready() {
  as_desktop_user gdbus call --session --dest org.freedesktop.DBus --object-path /org/freedesktop/DBus \
    --method org.freedesktop.DBus.NameHasOwner "$REMOTE_DESKTOP" 2>/dev/null | grep -q true
}

serve_vnc() {
  until remote_desktop_ready; do sleep 0.5; done
  as_desktop_user grdctl --headless vnc set-password "$VNC_PASSWORD"
  as_desktop_user grdctl --headless vnc set-auth-method password
  as_desktop_user grdctl --headless vnc disable-view-only
  as_desktop_user grdctl --headless vnc enable
  as_desktop_user websockify --web "$NOVNC_DIR" "$WEB_PORT" "localhost:$VNC_PORT" &
  as_desktop_user "$VNC_DAEMON" --headless
}

: "${VNC_PASSWORD:?set VNC_PASSWORD to at most 8 characters, the limit of VNC authentication}"
serve_vnc >"$VNC_LOG" 2>&1 &
exec computer-entrypoint "$@"
