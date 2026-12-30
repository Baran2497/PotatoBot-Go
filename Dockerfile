# The bot in a container. How to use it: docs/hosting.md
FROM golang:1.27.5-trixie AS build
# libdave is installed in the home folder, and the bot looks for it at the same place later
ENV HOME=/bot
RUN apt-get update && apt-get install -y --no-install-recommends libopus-dev pkg-config unzip
WORKDIR /src
COPY go.mod go.sum ./
# the script stops without a SHELL, which isn't set while an image is built
RUN go mod download && SHELL=/bin/sh sh "$(go list -m -f '{{.Dir}}' github.com/disgoorg/godave)/scripts/libdave_install.sh" v1.1.0 \
 && sha256sum /bot/.local/lib/libdave.so | grep -E '^(04a0bfcf20b44b52bfb3585816495cabdb70d1a525317336c9533e5bbc07a229|5451079cc0a297fea98ae13a622f814b8c40b01361f00c369a8cc4743a6ff45e) ' # x86, ARM
COPY . .
RUN PKG_CONFIG_PATH=/bot/.local/lib/pkgconfig go build -tags nolibopusfile -trimpath -ldflags "-s -w" -o /out/potatobot . \
 && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/potatobot-gui ./launcher

FROM debian:trixie-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates ffmpeg libopus0 libstdc++6 python3 \
 && rm -rf /var/lib/apt/lists/*
COPY --from=denoland/deno:bin /deno /usr/local/bin/deno
COPY --from=cloudflare/cloudflared:latest /usr/local/bin/cloudflared /usr/local/bin/cloudflared
ADD --chmod=755 https://github.com/yt-dlp/yt-dlp/releases/latest/download/yt-dlp /usr/local/bin/yt-dlp
ENV HOME=/bot
WORKDIR /bot
COPY --from=build /bot/.local/lib/libdave.so .local/lib/
COPY --from=build /out/ ./
COPY config.example.json ./
# config.json and the database are both in data/, which stays outside the image
RUN mkdir data && ln -s data/config.json config.json && chown -R 1000:1000 /bot
USER 1000:1000
CMD ["./potatobot-gui", "-start"]
