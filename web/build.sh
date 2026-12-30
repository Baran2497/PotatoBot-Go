#!/bin/sh
# Builds the dashboard into web/dist, which is part of the Go program.
# Only needed after changing something in web/ or internal/api.
# Needs Rust with the wasm32-unknown-unknown target, and Trunk: see docs/dashboard.md.
set -e
cd "$(dirname "$0")"
UPDATE=1 go test -count=1 ../internal/api
cargo fmt --check
cargo clippy --all-targets -- -D warnings
cargo clippy --target wasm32-unknown-unknown -- -D warnings
cargo test
# without the second flag, the paths on your computer (with your name) are in the website
CARGO_ENCODED_RUSTFLAGS="$(printf -- '--cfg\037erase_components\037--remap-path-prefix=%s=~' "$HOME")" trunk build --release
go run licenses.go
UPDATE=1 go test -count=1 .
