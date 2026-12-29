#!/bin/bash
# Starts the bot and its dashboard: double-click in Finder, or run ./start.command
# Rebuilds if the code changed, and restarts the bot if it crashes. Ctrl+C to stop.
cd "$(dirname "$0")" || exit 1

[[ -x /opt/homebrew/bin/brew ]] && eval "$(/opt/homebrew/bin/brew shellenv)"
[[ -x /usr/local/bin/brew ]] && eval "$(/usr/local/bin/brew shellenv)"
export PATH="$PATH:/usr/local/go/bin:$PWD/.deps/go/bin"   # .deps has the copy gui.command may have downloaded

if ! command -v go >/dev/null 2>&1 || [[ ! -f "$HOME/.local/lib/libdave.dylib" && ! -f "$HOME/.local/lib/libdave.so" ]]; then
  echo "The bot isn't installed yet, running install.command first..."
  ./install.command || exit 1
fi

mkdir -p .deps/bin
CGO_ENABLED=0 go build -o .deps/bin/potatobot-gui ./launcher || {
  echo "Build failed."
  [[ -x .deps/bin/potatobot-gui ]] || exit 1
  echo "Starting the previous build."
}
exec .deps/bin/potatobot-gui -start
