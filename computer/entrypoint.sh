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

boot_as_root() {
  if [ -r "$USER_DATA" ]; then
    run_user_data
  fi
  exec setpriv --reuid="$DAEMON_USER" --regid="$DAEMON_USER" --init-groups "$0" "$@"
}

ensure_runtime_dir() {
  if ! install -d -m 0700 "$XDG_RUNTIME_DIR" 2>/dev/null; then
    export XDG_RUNTIME_DIR="/tmp/run-user-$(id -u)"
    install -d -m 0700 "$XDG_RUNTIME_DIR"
  fi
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
  export INFER_BROWSER_USE_EXTENSION_OPEN=chromium
  export INFER_BROWSER_USE_EXTENSION_PORT INFER_BROWSER_USE_EXTENSION_TOKEN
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
  unshare --user --pid --net true 2>/dev/null
}

relax_browser_sandbox() {
  if namespaces_allowed; then
    : >"$BROWSER_SANDBOX_FLAGS"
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
  export DBUS_SYSTEM_BUS_ADDRESS="unix:path=$XDG_RUNTIME_DIR/system_bus"
  dbus-daemon --session --address="$DBUS_SYSTEM_BUS_ADDRESS" --fork
  python3 -m dbusmock --system --template logind >/dev/null 2>&1 &
  until answers_on_bus system "$LOGIN_MANAGER"; do sleep 0.1; done
}

start_desktop() {
  install -d "$HOME/Desktop"
  export DBUS_SESSION_BUS_ADDRESS="unix:path=$XDG_RUNTIME_DIR/bus"
  dbus-daemon --session --address="$DBUS_SESSION_BUS_ADDRESS" --fork
  computer-wallpaper "$SCREEN"
  pipewire >/dev/null 2>&1 &
  wireplumber >/dev/null 2>&1 &
  gnome-shell --headless --wayland --virtual-monitor "$SCREEN" >"$SHELL_LOG" 2>&1 &
  until answers_on_bus session org.gnome.Shell.Screenshot; do sleep 0.1; done
}

if [ "$(id -u)" = 0 ]; then
  boot_as_root "$@"
fi
export HOME=$DAEMON_HOME
ensure_runtime_dir
install -d -m 1777 "$X11_SOCKET_DIR"
pair_browser
relax_browser_sandbox
start_login_manager
start_desktop
exec tini -- infer "$@"
