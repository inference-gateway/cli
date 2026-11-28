#!/bin/bash
set -euo pipefail

readonly PHOTOS=https://picsum.photos
readonly WALLPAPER_DIR=$HOME/.local/share/backgrounds
readonly FETCH_SECONDS=15
readonly SIZE=${1:-1280x800}

photo_credit() {
  curl -fsS --max-time "$FETCH_SECONDS" "$PHOTOS/id/$1/info" |
    python3 -c 'import json, sys; print(json.load(sys.stdin)["author"], "(Unsplash)")'
}

main() {
  local headers download photo_id photo
  install -d "$WALLPAPER_DIR"
  headers=$(mktemp)
  download=$(mktemp -p "$WALLPAPER_DIR")
  if ! curl -fsSL --max-time "$FETCH_SECONDS" -D "$headers" -o "$download" "$PHOTOS/${SIZE/x//}"; then
    rm -f "$headers" "$download"
    return
  fi
  photo_id=$(tr -d '\r' <"$headers" | awk 'tolower($1) == "picsum-id:" {print $2}' | tail -1)
  rm -f "$headers"
  photo="$WALLPAPER_DIR/photo-$photo_id.jpg"
  find "$WALLPAPER_DIR" -name 'photo*.jpg' ! -path "$photo" -delete
  mv "$download" "$photo"
  photo_credit "$photo_id" >"$WALLPAPER_DIR/credit" 2>/dev/null || true
  gsettings set org.gnome.desktop.background picture-uri "file://$photo"
  gsettings set org.gnome.desktop.background picture-uri-dark "file://$photo"
  gsettings set org.gnome.desktop.background picture-options zoom
}

main
