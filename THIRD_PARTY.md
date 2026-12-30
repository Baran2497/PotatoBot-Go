# What others made

PotatoBot itself is under the [MIT license](LICENSE). It contains or uses the work of others. All of it may be used
together with MIT code.

## In this project

| | made by | license |
| --- | --- | --- |
| Manrope font, `internal/ranking/fonts` | The Manrope Project Authors | [SIL Open Font License 1.1](internal/ranking/fonts/OFL.txt) |
| Most of `internal/filter/badwords.txt` | [badwords-list](https://www.npmjs.com/package/badwords-list) | MIT, see below |
| Rust packages and the Rust standard library in the finished website, `web/dist` | many | MIT, Zlib, Unicode-3.0 or BSL-1.0: [all texts](web/dist/licenses.txt), also in the dashboard under `/licenses.txt` |
| Film pictures in `docs/pictures`: Big Buck Bunny, Sintel, Tears of Steel | © Blender Foundation | [CC BY 3.0](https://creativecommons.org/licenses/by/3.0/) |

## Downloaded when you build it

Go packages, listed in `go.mod`. If you pass on a finished program instead of the code, add their license texts.

| license | packages |
| --- | --- |
| Apache 2.0 | `disgoorg/disgo`, `godave`, `golibdave`, `libdave`, `json`, `omit`, `snowflake`, `sasha-s/go-csync` |
| MIT | `fogleman/gg`, `dustin/go-humanize`, `mattn/go-isatty`, `ncruces/go-strftime`, `hraban/opus` |
| BSD | `golang.org/x/*`, `google/uuid`, `gorilla/websocket`, `klauspost/compress`, `remyoudompheng/bigfft`, `modernc.org/*` (with SQLite, public domain) |
| FreeType License | `golang/freetype`. Portions of this software are copyright © The FreeType Project (www.freetype.org). All rights reserved. |

## Programs it uses

The installer downloads these from their makers; they aren't part of this project: yt-dlp, FFmpeg, Deno, cloudflared,
Opus and Discord's libdave.

## badwords-list

```
The MIT License (MIT)

Copyright (c) 2013 Maurice Butler

Permission is hereby granted, free of charge, to any person obtaining a copy of
this software and associated documentation files (the "Software"), to deal in
the Software without restriction, including without limitation the rights to
use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of
the Software, and to permit persons to whom the Software is furnished to do so,
subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS
FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR
COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER
IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN
CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
```
