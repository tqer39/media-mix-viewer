# 自動タグの移行と非公開の確認方法

初回起動の前にサーバーを停止し、旧版の state 全体を別の場所に退避してください。DB の付随ファイルも含めます。
失敗した場合はサーバーを停止し、退避した一式と旧バージョンに戻してください。
移行後の DB を旧版で開くと、保留のタグが外れて戻らないことがあります。手順は [前の版への戻し方](rollback.md) にあります。

起動時に FANZA 商品番号の処理に続いて、作品全体に自動で付いた「内容」「キャラクター」「原作」タグを DB 内で調べます。
この移行で書庫やフォルダーの走査は行いません。手動で付けたタグや各話のタグには触れません。

- 作品ごとの作者・サークル欄と保存済み ComicInfo の明示的な情報、既存のシリーズへの所属を使います。
  他の作品で同じ名前が使われていることや、「出版」などの文字だけからは判断しません。
- 一つの役割に確定でき、保存を確認した関連だけを解除します。既存の手直し、シリーズへの所属、巻順は変更しません。
  新たに読み取る Publisher と Imprint は「出版社」「レーベル」に分けます。
  旧版の ComicInfo で Teams と Publisher が合流した値は、由来を区別できないため自動で振り分けません。
- 根拠が足りない関連は保留し、人が決めるまで外さず、理由も変えません。後から ComicInfo を読んでも、再起動しても同じです。
  例外は、ComicInfo の Tags と専用欄の両方にあるために保留した名前（`content_conflict`）です。書庫の側でどちらかが消えた時は、それに合わせます。
  公開していたタグ階層を取り下げると、旧階層に由来する自動関連は閲覧対象から外し、確認用の記録だけを非公開で残します。
- ComicInfo を正常に読み直した後は訂正・削除を反映し、移行履歴から旧値を戻しません。
  読み込み失敗や不正な XML の場合は前回の取得内容を維持します。手直しは引き続き優先します。

旧版では Genre・Tags・LanguageISO が一つの配列に混在します。これだけではジャンルに振り分けません。保留になる前に正常な再収集で Genre を確認できた関連だけを移します。
Characters は同じ作品のキャラクタータグと照合します。別種のタグとの同名や明示的な内容タグとの重複は保留します。

## レーベルと原作

同じ起動トランザクションで旧版の制約を更新します。`meta_state.publication_v1`（key の値）で旧出版社欄の変換を一度に限ります。
旧版の混合配列は順番で分割しません。レーベルの根拠は同じ巻の ComicInfo の Imprint です。ファイル名やフォルダー名の `【…】` だけでは移しません。
不明な旧値は出版社欄に残し、解除済みでタグがない場合も `publisher_review` から確認できます。
`work_labels(work_id,name,publisher)` は明示された出版社が一つの時だけ親を返します。

原作の根拠は同じ作品の ComicInfo にある取得元独自の拡張要素 `OriginalWork` と `Parody` です。複数の要素やカンマ区切りを扱えます。
ファイル名の括弧、フォルダー名や original 階層、タグの種類だけでは原作へ移しません。明示情報がない作品ではレーベル・原作の移行は 0 件で、タグを維持します。
全半角・大小文字・空白・括弧・記号の違いを除いてタイトルやシリーズと一致する名前、根拠のない旧タグ、別名や承認済みの関連は保持します。
`work_tag_moves.source` が移行元です。管理者は下記の集計後、個別の関連と元情報を非公開で照合してください。
キャラクターと原作は同じ巻だけで対応を決めません。既存の手動指定は tag_links に維持します。
将来メタ情報同士を結ぶ場合は work_id、character、original の複合キーに出典と確認状態を持たせ、確認済みの組だけを表示します。

`GET /api/v1/facets?field=label` と `field=original` で公開中の候補を返します。
書籍とシリーズの一覧では `label` と `original` を完全一致で指定し、同じ巻の条件を組み合わせます。

## 保留を外す

どの理由の保留も、作品の詳細の「タグ」→「タグを編集」で × を押すと外れます。外したことを記録するので、再計算や読み直しでは戻りません。

`unknown` / `no_evidence` の内容タグは、「作品情報の候補」で同じ名前の候補を採用するときに、一緒に外すこともできます。
ただし候補は空欄にしか出せません。ComicInfo を読んで欄が埋まると、その欄の候補は出せず、先に出した候補も表示されなくなります。
例えば保留のタグ名と同じ作者を ComicInfo から読んだ後は、「タグを編集」で外してください。候補で外したいものは、読む前に決めます。

## 別名のあるタグと承認済みのタグ

別名は、管理者がタグをまとめたり改名したりした印です。同じ名前の作者やジャンルが見つかっても自動でその欄へ移さないように、`alias` として保留します。`accepted` も同じです。
次の条件では移す先がないので、保留しません。起動しただけで「内容」が不足に変わることもありません。

- Genre と Tags を分けて保存した ComicInfo を持つ
- その Tags に、タグの名前か別名がある
- 名前にも別名にも、同じ作品のほかの欄やシリーズ名と一致するものがない

Tags に根拠がない自動の内容タグ（ファイル名から付いたものなど）は、別名があれば `alias`、なければ `no_evidence` として、次の起動で保留になります。
保留中のタグは「内容」に数えないため、その作品のほかに内容タグがなければ「内容」が不足に変わります。この条件ができる前に付いた保留は、そのまま残ります。

## 作者とサークルの向きを確認する

作者欄の `名前(中身)` は、中身をサークルとして分けます。書庫の側が「サークル(作者)」の順で書いていると逆になります。
1冊だけでは見分けられないため、全冊を読んだ後に、作者とサークルの両方に現れる自動の名前を調べてください。結果には実際の名前が含まれます。

```sql
SELECT c.name, count(DISTINCT c.work_id) AS as_circle, count(DISTINCT a.work_id) AS as_author
FROM work_people c JOIN work_people a ON a.role='author' AND a.manual=0 AND a.name=c.name
WHERE c.role='circle' AND c.manual=0 AND c.source='comicinfo' GROUP BY c.name ORDER BY as_circle DESC;
```

## 件数を確認する

停止中に取得した整合性のある移行後 DB のコピーを、管理者だけが使える端末で読み取り専用で開きます。

```sql
SELECT role, count(DISTINCT work_id) AS works, count(*) AS current_values FROM work_facets GROUP BY role;
SELECT role, added, matched, detached, held FROM private_tag_counts ORDER BY role;
```

`author` は作者、`circle` はサークル、`series` はシリーズ、`publisher` は出版社、`label` はレーベル、`original` は原作、`genre` はジャンル、`character` はキャラクター、`unknown` は役割未確定です。
`added` は移行による新規保存、`matched` は既存一致、`detached` は両者の合計です。
この3列は作品・役割・名前の組を重複なく数えた累積値です。`held` は現在保留中の関連数です。
起動ログの件数はその回の処理分だけです。

## 保留を確認する

次の結果には実際のタグ名が含まれます。公開のチャット、Issue、PR、ログには貼らず、管理者の手元で確認してください。

```sql
SELECT name, role, reason, links FROM private_tag_review ORDER BY role, reason, links DESC;
```

| reason | 保留理由 |
| --- | --- |
| legacy_publisher_or_label | 旧出版社欄の値をレーベルと区別できない |
| ambiguous_original | 記号や数字だけの値 |
| title_or_series | 原作候補が作品自身のタイトルやシリーズと一致 |
| missing_meta / invalid_cache | 作品情報がない、または保存済みの情報を読めない |
| no_evidence / multiple_roles | 同じ作品内に根拠がない、または複数の役割に一致 |
| tags_or_genre | 内容タグとジャンルを区別できない |
| character_homonym | 内容タグとキャラクターが同名 |
| content_conflict | 内容、キャラクター、原作にも同名の明示情報がある |
| legacy_team_or_publisher | 旧版のサークルと出版社を区別できない |
| series_conflict / manual_override | 既存シリーズや手直しと競合 |
| alias / accepted | 別名がある、または利用者が承認済み |
| layout_withdrawn | 以前公開されていたタグ階層を非公開に変更 |
