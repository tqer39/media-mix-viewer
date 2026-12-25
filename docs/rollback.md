# 更新前の退避と、前の版への戻し方

**前の版に戻すときは、更新の前に退避した DB を使います。新しい版で一度でも開いた DB を、前の版で開かないでください。**

## 理由

起動はしますが、人が決めるまで残すはずのタグが、本から外れることがあります。
[保留](tag-fields.md#保留を確認する)のタグの扱いが、版によって違うためです。

- 今の版は、保留のタグを人が決めるまで外さず、理由も変えません。
- 以前の版は、起動のたびに保留を見直します。新しい版が作者とサークルを分けるなどして作品情報を直していると、それを根拠に、人の操作なしに保留のタグを外します。
- 外れた後で新しい版に上げ直しても、保留もタグも戻りません。

DB が壊れるわけではないので、整合性の検査では見つかりません。

## 更新の前

1. 走査と取り込みが終わったのを確かめ、サーバーを止めます。
2. DB(`MMV_DB_PATH`)を、同じ場所にある `-wal` と `-shm` ごと、別の場所に写します。状態ディレクトリ全体を写しても構いません。
3. 写しが壊れていないことを確かめます。退避した DB は直接開かず、それをもう一度写した方で `PRAGMA integrity_check` を実行し、`ok` と出れば読み出せています。打ち方の例は[下](#写しを確かめる)にあります。
4. 今動いているイメージの digest(`sha256:…`)か、`sha-<コミット>` のタグを控えます。それから更新します。

`:edge` は更新すると新しい版を指します。公開しているイメージの版の番号はどれも `edge` と出るので、番号を控えても前の版は選べません。
退避した DB は、新しい版で開かないでください。開くと、退避の役に立たなくなります。

## 前の版に戻す

更新の後に付けたタグ、読書の位置、取り込みなどは、戻すと見えなくなります。書庫のファイルは DB と一緒には戻りません。
更新の後にページを削除した巻は、戻した DB に記録がなく、画面から復元できなくなります。必要なら、止める前に復元しておきます。
[片付けが終わらない巻](page-edit.md#旧版に戻すとき)がある間は戻しません。

1. サーバーを止めます。
2. 今の DB を、`-wal` と `-shm` ごと別の場所に移します。消さずに残すと、上げ直すときに使えます。
3. 更新の前に退避した DB を、付随するファイルごと元の場所に置きます。退避した方に `-wal` や `-shm` がなければ、置かないままにします。違う時点のファイルを混ぜないでください。
4. 控えた digest か `sha-<コミット>` のタグでイメージを指定して起動します。`:edge` は使いません。

もう一度新しい版に上げるときは、戻した DB をそのまま使うか、手順2で残した DB を使うかを選びます。2つを合わせることはできません。

## Docker の名前付きボリュームを使う場合

README の起動例のように `media-mix-viewer-state` を `/state` に付けているときの例です。イメージにはシェルがないので、写すときは `docker cp` か別のイメージを使います。

更新の前に、止めて写し、digest を控えます。`state-backup` は、まだない名前にします。

```sh
docker stop media-mix-viewer
docker cp media-mix-viewer:/state ./state-backup
docker image inspect --format '{{json .RepoDigests}}' \
  "$(docker inspect --format '{{.Image}}' media-mix-viewer)"
```

### 写しを確かめる

退避した `state-backup` をもう一度写し、写した方だけを開きます。`sqlite3` の道具がなくても、Python のイメージで確かめられます。

```sh
cp -R state-backup state-check
docker run --rm -v "$PWD/state-check:/db" python:3-alpine \
  python -c 'import sqlite3; print(sqlite3.connect("file:/db/library.db?mode=rw", uri=True).execute("PRAGMA integrity_check").fetchone()[0])'
rm -r state-check
```

`ok` とだけ出れば読み出せています。ほかの表示やエラーが出たら、更新せずに退避をやり直します。

### 退避した DB に戻す

退避した DB を新しいボリュームに入れます。今のボリュームは触らずに残るので、手順2の代わりになります。
下の例の `media-mix-viewer-state-before` は、戻すたびに、まだ使っていない名前に変えます(`docker volume ls` で確かめられます)。
同じ名前を2回使うと、前に戻したときのファイルに上書きになり、違う時点の `-wal` が混ざって DB が壊れることがあります。
サーバーは UID 65532 で動くので、入れたファイルの持ち主も合わせます。

```sh
docker stop media-mix-viewer
docker rm media-mix-viewer
docker run --rm \
  -v "$PWD/state-backup:/from:ro" \
  -v media-mix-viewer-state-before:/to \
  busybox sh -c 'cp -R /from/. /to/ && chown -R 65532:65532 /to'
```

その後、いつもの `docker run` のうち次の2か所を変えて起動します。

- `-v media-mix-viewer-state:/state` を `-v media-mix-viewer-state-before:/state` にする
- イメージを、控えた `ghcr.io/tqer39/media-mix-viewer@sha256:…` にする
