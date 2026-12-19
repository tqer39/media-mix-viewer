# media-mix-viewer

漫画・動画・音声を1つで見られる自前ビューワ。段階1では漫画（CBZ）を読めるところまでを作る。

- `server/`: Go のサーバー。ライブラリの走査、SQLite のカタログ、API、ページ画像の縮小とキャッシュ、画面の配信
- `web/`: Vite + TypeScript + Preact の画面。ビルド結果はサーバーの実行ファイルに埋め込む
- `api/openapi.yaml`: サーバーと画面の約束。画面の型はここから生成し、サーバーはテストでこの文書と照合する

元の CBZ は読むだけで、変更しない。

## できること（段階1）

- ライブラリのフォルダ（読み取り専用）を走査して CBZ を一覧化し、各ページの縦横サイズを DB に保存する。
  サイズと更新時刻が変わっていない CBZ は読み直さない
- 一覧（フォルダ＝シリーズ単位、サムネイル付き）と、シリーズごとの巻の一覧
- リーダー
  - 右綴じ。`←` キー・画面の左側のクリック/タップ・指を左から右へ動かすスワイプ（紙をめくる向き）で進む。`→` キー・右側のクリック/タップ・右から左へのスワイプで戻る。中央のタップでメニュー
  - 横向きの画面（PC、スマホの横向き）は見開き、縦向きは1ページ。表紙と横長のページは単独で表示する
  - 見開きの「ずらし」を作品ごとに切り替えて記憶する
  - 前後のページを先読みする
- 続きから読む: ページをめくるたびに位置を保存し、次に開いたときにそこから表示する。ホームに「続きから読む」を出す
- 区切り（話・短編）: 1冊の中に名前とページ範囲の区切りを付けられる（作品詳細で一覧・追加・編集・削除）。
  リーダーのメニューに今の区切りを出し、区切り単位で移動できる。区切りは ID を持ち、同じ本の中で重ならない
- 見開きの確認: 作品ごとに見開きのペアを縮小版で一覧し、ずれていればその場で「ずらし」と「単独で表示するページ」を直して保存できる。
  組み方はリーダーと同じ処理（`web/src/spread.ts`）を使う
- 表示用の縮小版を WebP か AVIF で作ってキャッシュする（どちらを使うかは設定）
- API はトークン（`Authorization: Bearer`）で保護する

## 起動方法

```sh
docker run -d --name media-mix-viewer \
  -p 8080:8080 \
  -v /data/comics:/data/comics:ro \
  -v media-mix-viewer-state:/state \
  -v media-mix-viewer-cache:/cache \
  -e MMV_API_TOKEN='<長いランダムな文字列>' \
  ghcr.io/tqer39/media-mix-viewer:edge
```

ブラウザで `http://<ホスト>:8080/` を開き、「設定」で接続先のトークンを入れる。
トークンは端末の localStorage にだけ保存される。

イメージは非 root ユーザー（UID 65532）で動く。`/state` と `/cache` はこのユーザーが書き込めるようにする。

### データの置き場所

サーバーが書き込むのは `MMV_DB_PATH` のフォルダ（DB）と `MMV_CACHE_DIR`（縮小版）だけで、ログは標準エラー出力に出す。
OS の一時フォルダ（`/tmp` など）、ホーム、イメージの書き込み層には書かない（SQLite の一時表もメモリに置く）。
そのため、ルートファイルシステムを読み取り専用にして動かせる。CI でも `--read-only` で起動して確かめている。

```sh
docker run -d --read-only ... ghcr.io/tqer39/media-mix-viewer:edge
```

今は作業用のフォルダを使う処理がない。後で取り込みなどで途中のファイルが要るようになったら、
`MMV_WORK_DIR` のような設定を足して、その下にだけ置く。

### 置き場を追加する

従来の設定だけで使う場合は変更不要。既存の `MMV_LIBRARY_DIR` は ID が `library` のまま残る。
移行前にサーバーを止め、SQLite の保存先をバックアップする。同じ DB で起動すると登録用の表と
閲覧用のビューが加わり、既存の作品 ID、進捗、区切り、見開き設定を引き継ぐ。

追加するフォルダを読み取り専用でマウントし、サーバーから見える絶対パスを環境変数に指定する。
たとえば、次の設定で 2 つの置き場を追加できる。

```sh
export MMV_MOUNTS='[{"id":"books","name":"単行本","path":"/data/books"},{"id":"magazines","name":"雑誌","path":"/data/magazines"}]'
```

1. 閲覧用の `MMV_API_TOKEN` と別の `MMV_ADMIN_TOKEN` を安全な方法で設定して再起動する。
   ID は英小文字で始まる 64 文字以内の英小文字・数字・ハイフン・下線とし、置き場を入れ子にしない。
   表示名は閲覧者にも見える。同じ作品を移設するときは ID と相対パスを維持し、別の置き場に ID を使い回さない。
2. 「設定」で管理者トークンを保存し、「ライブラリの走査」→「置き場の管理」で「登録」を押す。
   「この置き場を走査」を押すと一覧に作品が並ぶ。管理者はここで空き容量も更新できる。
   同じボリューム上の置き場では空き容量が重複する。取得できない場合はその旨を表示する。
3. 「登録を解除」すると作品は非表示になる。ファイルと読書記録は残り、再登録で元に戻せる。
   設定から外した場合も非表示になり、同じ ID を設定に戻すと以前の登録状態に戻る。

走査中に置き場が読めなくなった場合や、以前の作品が 1 冊も見つからない場合は、古い一覧を削除しない。
全作品を意図的に移動・削除した場合も同じ扱いになる。接続とマウント先を確認してから再走査する。
ほかの置き場の走査は続行する。管理者トークンを設定すると、再走査は管理者だけが実行できる。
管理者トークンは端末に保存されるため、共有端末には保存しない。

### 環境変数

| 変数 | 既定値 | 内容 |
| --- | --- | --- |
| `MMV_LIBRARY_DIR` | `/data/comics` | CBZ を置いたフォルダ。読み取り専用でよい |
| `MMV_MOUNTS` | `[]` | 追加を許可する置き場の JSON 配列。追加時は管理者トークンが必要 |
| `MMV_ADMIN_TOKEN` | なし | 管理用 Bearer トークン（16 文字以上）。未設定時は置き場の管理と容量確認を無効にする |
| `MMV_DB_PATH` | `/state/library.db`（イメージ） | SQLite のファイル |
| `MMV_CACHE_DIR` | `/cache`（イメージ） | 縮小版のキャッシュ置き場。消しても作り直される |
| `MMV_LISTEN` | `:8080` | 待ち受けるアドレス |
| `MMV_API_TOKEN` | なし | API のトークン（16文字以上）。未設定だと閲覧用 API は誰でも使える（起動時に警告を出す） |
| `MMV_CORS_ORIGINS` | なし | 別の場所から API を呼ぶことを許す接続元（カンマ区切り、例 `https://viewer.example.test`）。未設定なら同じ場所からだけ |
| `MMV_IMAGE_FORMAT` | `webp` | 縮小版の形式。`webp` か `avif` |
| `MMV_IMAGE_QUALITY` | WebP は 75、AVIF は 55 | 縮小版の画質（1〜100） |
| `MMV_DISPLAY_MAX_EDGE` | `2048` | リーダー用の縮小版の長辺（px） |
| `MMV_THUMB_MAX_EDGE` | `360` | サムネイルの長辺（px） |
| `MMV_SCAN_ON_STARTUP` | `true` | 起動時にライブラリを走査する |
| `MMV_STATIC_DIR` | なし | 埋め込みの画面の代わりに配信するフォルダ（開発用） |

走査は `POST /api/v1/scan` でも始められる。状態（実行中か、見た冊数・追加・失敗、開始と終了の時刻、かかった時間）は
`GET /api/v1/scan` で返し、画面では「設定」の各接続先の「ライブラリの走査」に出る。

## 開発

ツールの版は `mise.toml` で固定している。

```sh
mise trust
mise run standards:install  # 初回のみ、ロックされた CLI を取得する
mise run repo:bootstrap
mise run repo:lint
mise run repo:test
mise run repo:build      # web をビルドして埋め込み、bin/ に実行ファイルを作る
```

画面だけを動かすときは、モックの API で起動できる（サーバー不要）。

```sh
mise run web:dev         # = pnpm --dir web run dev:mock
```

実際のサーバーにつなぐときは `pnpm --dir web run dev`。`/api` は `MMV_DEV_API`（既定 `http://localhost:8080`）へ中継する。

`api/openapi.yaml` を変えたら `pnpm --dir web run gen:api` で画面の型を作り直す。
CI は生成物が古いと失敗し、サーバー側はテスト（`server/internal/httpapi`）でリクエストとレスポンスを文書と照合する。

### WebP と AVIF の比較

実際の CBZ で縮小版の大きさと生成時間を比べるコマンドがある。出力は集計値だけで、ファイル名は出さない。

```sh
cd server && go run ./cmd/imagebench -max-edge 2048 /data/comics/some-series/*.cbz
```

## 設計メモ

- 画像の縮小は純 Go（`golang.org/x/image/draw`）、WebP と AVIF の出力は libwebp / libavif を WebAssembly にしたもの
  （`github.com/gen2brain/webp`、`github.com/gen2brain/avif`）を使う。cgo もシステムのライブラリも要らないので、
  実行ファイル1つと distroless のイメージで動き、arm64 にもクロスコンパイルできる
- SQLite は cgo を使わない `modernc.org/sqlite`
- 本やシリーズの ID は「ルート＋相対パス」から作るので、走査し直しても変わらない。別の置き場に同じ相対パスの本があっても区別できる
- 画面は接続先のサーバーを実行中に切り替えられ、複数のサーバーを登録できる。端末側に持つ状態（続きの位置など）は
  「サーバー ID＋作品 ID」で区別する
- ページ画像は `fetch` で `Authorization` ヘッダーを付けて取り、blob URL で表示する。トークンを URL に載せない
- 画面はブラウザ専用の仕組み（Service Worker など）に頼らず、ハッシュでルーティングするので、どこから配信しても
  （将来 Electron や Capacitor で包んでも）そのまま動く

## 由来

CBZ の読み出し（ページ一覧、ページの読み出し、ライブラリの外へのパスを拒む処理）とサムネイルのキャッシュの考え方は、
同じ作者の [tqer39/media-server](https://github.com/tqer39/media-server) の `komga_packager/webui`
（`archive.py`、`thumbs.py`）を Go に移したもの。
