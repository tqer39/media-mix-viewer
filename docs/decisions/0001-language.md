# 開発言語の選定

## 要件

漫画・動画・音声を1つで見られる自前ビューワを作る。
自宅サーバーのコンテナで動かし、画面のビルド結果もサーバーから配信する。
SQLite を使い、配布物は小さなコンテナイメージにしたい。
画面は将来 Electron や Capacitor で包めるようにする。

対象は server/（Go）と web/（TypeScript）の2つで、API の約束は api/openapi.yaml に置く。
検証範囲は server の gofmt・go vet・golangci-lint・go test、web の Biome・tsc・Vitest・ビルド、
コンテナイメージのビルドと起動確認。OS 固有の検査はない（CI は Ubuntu）。

## 候補

サーバーは Go と Python（FastAPI）を、配布方法、コンテナイメージの作りやすさ、保守性から比較する。
画面は Vite + TypeScript + Preact を使う。

## 選定理由

サーバーは Go を採用する。cgo を使わない SQLite ドライバ（modernc.org/sqlite）と、
WebAssembly 版の libwebp・libavif（github.com/gen2brain/webp、github.com/gen2brain/avif）を使えば、
画面を embed して1つの実行ファイルにでき、distroless のイメージでクロスコンパイルもできるため。
libvips（govips）は速いが cgo とシステムのライブラリが要り、イメージが大きくなるので見送った。
Python は将来の取り込みスクリプトにだけ使う。

画面は TypeScript を採用する。OpenAPI から型を生成でき、Preact で小さく作れるため。
