#!/bin/bash
set -euo pipefail

readonly USER_DATA=/var/lib/cloud/seed/nocloud/user-data
readonly USER_DATA_LOG=/var/log/cloud-init-output.log
readonly DAEMON_USER=infer
readonly DAEMON_HOME=/home/infer
readonly SCREEN=1280x800
readonly LOGIN_MANAGER=org.freedesktop.login1
readonly EXTENSION_DIR=/opt/opentask
readonly BROWSER_POLICY=/etc/chromium/policies/managed/opentask.json
readonly PROJECT_DIR=/workspace
readonly DEFAULT_BRIDGE_PORT=52790
readonly X11_SOCKET_DIR=/tmp/.X11-unix
readonly BROWSER_SANDBOX_FLAGS=/etc/chromium.d/sandbox
readonly PHOTOS=https://picsum.photos
readonly WALLPAPER_DIR=/home/infer/.local/share/backgrounds
readonly WALLPAPER_FETCH_SECONDS=15
readonly SHELL_LOG=/tmp/gnome-shell.log

run_user_data() {
  if [ "$(head -c 2 "$USER_DATA")" != '#!' ]; then
    echo "user-data must be a script starting with #!, cloud-config is not supported" >&2
    exit 1
  fi
  local script
  script=$(mktemp)
  cp "$USER_DATA" "$script"
  chmod 0700 "$script"
  "$script" 2>&1 | tee -a "$USER_DATA_LOG"
  rm -f "$script"
}

extension_id() {
  printf %s "$EXTENSION_DIR" | sha256sum | cut -c1-32 | tr 0-9a-f a-p
}

mint_bridge_token() {
  head -c 16 /dev/urandom | od -An -tx1 | tr -d ' \n'
}

pair_browser() {
  : "${INFER_BROWSER_USE_EXTENSION_PORT:=$DEFAULT_BRIDGE_PORT}"
  : "${INFER_BROWSER_USE_EXTENSION_TOKEN:=$(mint_bridge_token)}"
  export INFER_BROWSER_USE_ENABLED=true
  export INFER_BROWSER_USE_BACKEND=extension
  export INFER_BROWSER_USE_EXTENSION_PORT INFER_BROWSER_USE_EXTENSION_TOKEN
  install -m 0644 /dev/null "$BROWSER_POLICY"
  cat >"$BROWSER_POLICY" <<EOF
{
  "3rdparty": {
    "extensions": {
      "$(extension_id)": {
        "bridge-port": "$INFER_BROWSER_USE_EXTENSION_PORT",
        "bridge-token": "$INFER_BROWSER_USE_EXTENSION_TOKEN",
        "bridge-project-dir": "$PROJECT_DIR"
      }
    }
  },
  "BrowserSignin": 0,
  "SyncDisabled": true,
  "DefaultBrowserSettingEnabled": false,
  "MetricsReportingEnabled": false,
  "PromotionalTabsEnabled": false
}
EOF
  python3 -m json.tool "$BROWSER_POLICY" >/dev/null
}

namespaces_allowed() {
  setpriv --reuid="$DAEMON_USER" --regid="$DAEMON_USER" --init-groups unshare --user --pid --net true 2>/dev/null
}

relax_browser_sandbox() {
  if namespaces_allowed; then
    rm -f "$BROWSER_SANDBOX_FLAGS"
    return
  fi
  echo "unprivileged namespaces are denied here, so Chromium runs without its sandbox" >&2
  echo 'export CHROMIUM_FLAGS="$CHROMIUM_FLAGS --no-sandbox"' >"$BROWSER_SANDBOX_FLAGS"
}

answers_on_bus() {
  gdbus call "--$1" --dest org.freedesktop.DBus --object-path /org/freedesktop/DBus \
    --method org.freedesktop.DBus.NameHasOwner "$2" 2>/dev/null | grep -q true
}

start_login_manager() {
  install -d /run/dbus
  dbus-daemon --system --fork
  python3 -m dbusmock --system --template logind >/dev/null 2>&1 &
  until answers_on_bus system "$LOGIN_MANAGER"; do sleep 0.1; done
}

boot_as_root() {
  if [ -r "$USER_DATA" ]; then
    run_user_data
  fi
  pair_browser
  relax_browser_sandbox
  start_login_manager
  install -d -m 1777 "$X11_SOCKET_DIR"
  install -d -m 0700 -o "$DAEMON_USER" -g "$DAEMON_USER" "$XDG_RUNTIME_DIR"
  HOME=$DAEMON_HOME exec setpriv --reuid="$DAEMON_USER" --regid="$DAEMON_USER" --init-groups "$0" "$@"
}

photo_credit() {
  curl -fsS --max-time "$WALLPAPER_FETCH_SECONDS" "$PHOTOS/id/$1/info" |
    python3 -c 'import json, sys; print(json.load(sys.stdin)["author"], "(Unsplash)")'
}

set_wallpaper() {
  local headers photo_id
  install -d "$WALLPAPER_DIR"
  headers=$(mktemp)
  if ! curl -fsSL --max-time "$WALLPAPER_FETCH_SECONDS" -D "$headers" -o "$WALLPAPER_DIR/photo.jpg" "$PHOTOS/${SCREEN/x//}"; then
    rm -f "$headers"
    return
  fi
  photo_id=$(tr -d '\r' <"$headers" | awk 'tolower($1) == "picsum-id:" {print $2}' | tail -1)
  rm -f "$headers"
  photo_credit "$photo_id" >"$WALLPAPER_DIR/credit" 2>/dev/null || true
  gsettings set org.gnome.desktop.background picture-uri "file://$WALLPAPER_DIR/photo.jpg"
  gsettings set org.gnome.desktop.background picture-uri-dark "file://$WALLPAPER_DIR/photo.jpg"
  gsettings set org.gnome.desktop.background picture-options zoom
}

start_desktop() {
  install -d "$HOME/Desktop"
  export DBUS_SESSION_BUS_ADDRESS="unix:path=$XDG_RUNTIME_DIR/bus"
  dbus-daemon --session --address="$DBUS_SESSION_BUS_ADDRESS" --fork
  set_wallpaper
  pipewire >/dev/null 2>&1 &
  wireplumber >/dev/null 2>&1 &
  gnome-shell --headless --wayland --virtual-monitor "$SCREEN" >"$SHELL_LOG" 2>&1 &
  until answers_on_bus session org.gnome.Shell.Screenshot; do sleep 0.1; done
}

if [ "$(id -u)" = 0 ]; then
  boot_as_root "$@"
fi
start_desktop
exec infer "$@"
