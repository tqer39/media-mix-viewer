# syntax=docker/dockerfile:1
# 1) 画面をビルド → 2) Go の実行ファイルに埋め込んでビルド → 3) 実行イメージ
# ベースイメージはダイジェストで固定する（Renovate で更新）。

FROM --platform=$BUILDPLATFORM node:26.15.1-bookworm-slim@sha256:91800df00693b328158b9ed5ed77eb28d63afdba500fed37789eed57dc17e214 AS web
WORKDIR /src/web
COPY web/package.json web/pnpm-lock.yaml ./
# Node 25 以降のイメージに corepack はない。版は package.json の packageManager に合わせる。
RUN npm install -g "$(node -p "require('./package.json').packageManager")"
RUN pnpm install --frozen-lockfile
COPY api/ /src/api/
COPY web/ ./
RUN pnpm run build

FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS server
WORKDIR /src/server
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
COPY --from=web /src/web/dist ./internal/webui/ui
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH
# cgo なし: SQLite は modernc.org/sqlite、WebP/AVIF は WebAssembly 版のエンコーダを使う。
# そのためエミュレーションなしでクロスコンパイルできる。nodynamic はエンコーダが共有ライブラリを
# 探しに行く仕組み（purego）を外すタグで、これがないと実行ファイルが動的リンクになり distroless で動かない。
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -tags nodynamic -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
      -o /out/media-mix-viewer ./cmd/media-mix-viewer
RUN mkdir /out/empty

FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
COPY --from=server /out/media-mix-viewer /usr/local/bin/media-mix-viewer
# 新しい名前付きボリュームは、ここの持ち主を引き継ぐ。ないと root のものになり、起動しない。
COPY --from=server --chown=65532:65532 /out/empty /state
COPY --from=server --chown=65532:65532 /out/empty /cache
COPY --from=server --chown=65532:65532 /out/empty /devices
ENV MMV_LIBRARY_DIR=/data/comics \
    MMV_DB_PATH=/state/library.db \
    MMV_CACHE_DIR=/cache \
    MMV_LISTEN=:8080
EXPOSE 8080
USER nonroot:nonroot
HEALTHCHECK --interval=30s --timeout=5s CMD ["/usr/local/bin/media-mix-viewer", "healthcheck"]
ENTRYPOINT ["/usr/local/bin/media-mix-viewer"]
