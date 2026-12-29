// Package web is the dashboard's website. Its source is in Rust (src/); dist/ has
// the finished files, so running the bot doesn't need Rust. After a change in
// src/, style.css or index.html, run web/build.sh.
package web

import "embed"

//go:embed dist
var Files embed.FS
