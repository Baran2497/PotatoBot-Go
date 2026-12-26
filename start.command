#!/bin/bash
# Starts PotatoBot (Go) — double-click in Finder, or run ./start.command
# Rebuilds if the code changed, and restarts the bot if it crashes. Ctrl+C to stop.
cd "$(dirname "$0")"

[[ -x /opt/homebrew/bin/brew ]] && eval "$(/opt/homebrew/bin/brew shellenv)"
[[ -x /usr/local/bin/brew ]] && eval "$(/usr/local/bin/brew shellenv)"
export PKG_CONFIG_PATH="$HOME/.local/lib/pkgconfig:$(brew --prefix 2>/dev/null)/lib/pkgconfig:${PKG_CONFIG_PATH:-}"

if ! command -v go >/dev/null 2>&1 || [[ ! -f "$HOME/.local/lib/libdave.dylib" && ! -f "$HOME/.local/lib/libdave.so" ]]; then
  echo "PotatoBot isn't installed yet — running install.command first..."
  ./install.command || exit 1
fi

# Rebuild (Go only recompiles what changed, so this is quick)
go build -tags nolibopusfile -trimpath -ldflags "-s -w" -o potatobot . || {
  echo "Build failed."
  [[ -x ./potatobot ]] || exit 1
  echo "Starting the previous build."
}

stopping=false
trap 'stopping=true' INT TERM

while true; do
  ./potatobot
  code=$?
  # if the bot crashed, don't leave its web-panel tunnel running
  pkill -f "cloudflared tunnel --no-autoupdate --url http://127.0.0.1:" 2>/dev/null
  # 0 = stopped normally, 130 = Ctrl+C, 78 = config problem (bad token, missing intents)
  if $stopping || [[ $code -eq 0 ]] || [[ $code -eq 130 ]] || [[ $code -eq 78 ]]; then
    echo "PotatoBot stopped."
    break
  fi
  echo "PotatoBot exited with code $code — restarting in 5 seconds (Ctrl+C to cancel)"
  sleep 5 || break
  $stopping && break
done
