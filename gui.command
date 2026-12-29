#!/bin/bash
# Opens the bot's dashboard in your browser - double-click, or run ./gui.command
# Installs nothing outside this folder. If you don't have Go, it downloads a copy into .deps/go.
cd "$(dirname "$0")" || exit 1

GO_VERSION="1.27.5"
fail() { echo; echo "  $1"; echo; read -r -p "Press Enter to close..." || true; exit 1; }

export PATH="/opt/homebrew/bin:/usr/local/bin:/usr/local/go/bin:$PATH:$PWD/.deps/go/bin"
if ! command -v go >/dev/null 2>&1; then
  case "$(uname -s)-$(uname -m)" in
    Darwin-arm64)  F="darwin-arm64"; SUM="fc3e42ad253316ca380b8c79650e5949a2070035240bcba14020400eef19d2b0" ;;
    Darwin-x86_64) F="darwin-amd64"; SUM="830cfc7aa9cac957f03908131bee2a0e0e5d5b22f1596e2b5dcdd8740e1ee597" ;;
    Linux-x86_64)  F="linux-amd64";  SUM="174b28eaedab04ef98bf14ee72d24122d14f66fcde618c76028b61d9f88fff91" ;;
    Linux-aarch64) F="linux-arm64";  SUM="6646f0fca41f88090aef3ebbfc2b93a80b33c329f16f8a140302809eea0ebbdb" ;;
    *) fail "Please install Go from https://go.dev/dl first." ;;
  esac
  echo "First start: downloading Go (about 70 MB)..."
  mkdir -p .deps
  curl -fL --progress-bar "https://go.dev/dl/go$GO_VERSION.$F.tar.gz" -o .deps/go.tar.gz || fail "Download failed. Check your internet connection and try again."
  if command -v shasum >/dev/null 2>&1; then GOT="$(shasum -a 256 .deps/go.tar.gz)"; else GOT="$(sha256sum .deps/go.tar.gz)"; fi
  [[ "${GOT%% *}" == "$SUM" ]] || { rm -f .deps/go.tar.gz; fail "The download was damaged. Try again."; }
  tar -xzf .deps/go.tar.gz -C .deps || fail "Could not unpack Go."
  rm -f .deps/go.tar.gz
fi

echo "Opening the dashboard..."
mkdir -p .deps/bin
CGO_ENABLED=0 go build -o .deps/bin/potatobot-gui ./launcher || fail "Could not start the dashboard, see the messages above."
exec .deps/bin/potatobot-gui
