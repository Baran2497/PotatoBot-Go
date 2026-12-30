#!/bin/bash
# PotatoBot (Go) installer — double-click in Finder, or run ./install.command
# Installs Go, the music tools and Discord's voice-encryption library (libdave),
# then builds the bot and runs its self-tests.
set -e
cd "$(dirname "$0")"

LIBDAVE_VERSION="v1.1.0"   # the version godave v0.3.0 expects

bold() { printf "\n\033[1m%s\033[0m\n" "$1"; }
ok()   { printf "  \033[32m✓\033[0m %s\n" "$1"; }
warn() { printf "  \033[33m!\033[0m %s\n" "$1"; }
# the dashboard (gui.command) shows the output itself, so there is nothing to wait for
wait_key() { [[ -n "${POTATOBOT_GUI:-}" ]] || read -r -p "Press Enter to close..." || true; }
fail() { printf "  \033[31m✗\033[0m %s\n" "$1"; echo; wait_key; exit 1; }

bold "🥔 PotatoBot (Go) installer"
[[ "$(uname)" == "Darwin" ]] || fail "This installer is for macOS. For Linux, see docs/install.md."

# ---------- build tools ----------
bold "1/5  Build tools"
if xcode-select -p >/dev/null 2>&1; then
  ok "Xcode command line tools found"
else
  warn "The Xcode command line tools are needed. A window will open — click Install."
  xcode-select --install || true
  fail "When that install finishes, run install.command again"
fi

# ---------- Homebrew ----------
bold "2/5  Homebrew"
[[ -x /opt/homebrew/bin/brew ]] && eval "$(/opt/homebrew/bin/brew shellenv)"
[[ -x /usr/local/bin/brew ]] && eval "$(/usr/local/bin/brew shellenv)"
if ! command -v brew >/dev/null 2>&1; then
  warn "Installing Homebrew (it may ask for your password)..."
  /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)" || fail "Could not install Homebrew"
  [[ -x /opt/homebrew/bin/brew ]] && eval "$(/opt/homebrew/bin/brew shellenv)"
  [[ -x /usr/local/bin/brew ]] && eval "$(/usr/local/bin/brew shellenv)"
fi
ok "$(brew --version | head -1)"

# ---------- Go + music tools ----------
bold "3/5  Go and music tools"
# go: the language. yt-dlp (+ deno, which YouTube needs): plays YouTube/SoundCloud/etc.
# ffmpeg: re-packages/decodes audio. opus + pkg-config: Discord's audio codec.
# cloudflared: makes the dashboard reachable from anywhere.
brew install go yt-dlp deno ffmpeg opus pkg-config cloudflared || fail "Could not install the tools"
brew upgrade yt-dlp >/dev/null 2>&1 || true   # YouTube changes often; newer yt-dlp keeps up
ok "$(go version | cut -d' ' -f3), yt-dlp $(yt-dlp --version), ffmpeg, opus, cloudflared"

# ---------- libdave ----------
bold "4/5  Discord voice encryption (libdave $LIBDAVE_VERSION)"
go mod download
if [[ -f "$HOME/.local/lib/libdave.dylib" ]] && grep -q "Version: $LIBDAVE_VERSION" "$HOME/.local/lib/pkgconfig/dave.pc" 2>/dev/null; then
  ok "libdave already installed"
else
  GODAVE_DIR="$(go list -m -f '{{.Dir}}' github.com/disgoorg/godave)"
  # Downloads Discord's official prebuilt libdave into ~/.local (doesn't change your shell profile)
  NON_INTERACTIVE=1 sh "$GODAVE_DIR/scripts/libdave_install.sh" "$LIBDAVE_VERSION" </dev/null >/dev/null || fail "Could not install libdave"
  case "$(shasum -a 256 "$HOME/.local/lib/libdave.dylib" | cut -d' ' -f1)" in # Apple chips, Intel
    977fb7ca310e5f3d65a95451fd7b98fd69543e59a82c2e58ff716c4d7e5b6162|37032dcd5097e81bf47b86931225d1c6295d2c33bd04651d6a32740c86420992) ;;
    *) rm -f "$HOME/.local/lib/libdave.dylib"; fail "The libdave download isn't the file Discord published. Run install.command again." ;;
  esac
  ok "libdave installed in ~/.local/lib"
fi

# ---------- build ----------
bold "5/5  Building PotatoBot"
export PKG_CONFIG_PATH="$HOME/.local/lib/pkgconfig:$(brew --prefix)/lib/pkgconfig:${PKG_CONFIG_PATH:-}"
go build -tags nolibopusfile -trimpath -ldflags "-s -w" -o potatobot . || fail "Build failed"
ok "built ./potatobot"
if go test -tags nolibopusfile . >/dev/null 2>&1; then
  ok "self-tests passed"
else
  warn "self-tests failed — run 'go test -tags nolibopusfile -v .' to see why"
fi

chmod +x start.command 2>/dev/null || true

if [[ ! -f config.json ]]; then
  cp config.example.json config.json
  chmod 600 config.json
  ok "created config.json from config.example.json"
fi

bold "Done! 🎉"
echo "  Before starting, make sure:"
echo "   • config.json has your bot TOKEN and your Discord user id as OWNER_ID"
echo "   • Message Content Intent and Server Members Intent are ON in the Discord Developer Portal"
echo
echo "  Start the bot with start.command (double-click) or ./start.command"
echo
wait_key
