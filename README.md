# stel

不要なファイルやフォルダを、各ツールの正しい方法で選んで削除する TUI ツール (macOS 向け)。

## Install

```sh
go install github.com/yteraoka/stel@latest
```

## Usage

```sh
stel              # TUI を起動
stel --dry-run    # 削除せずに確認だけ
stel --list       # TUI を使わず削除候補を一覧表示
stel --only npm,mise
```

| キー | 動作 |
| --- | --- |
| `↑/↓` `j/k` | 移動 |
| `enter` | カテゴリを開く / 選択項目を削除 |
| `space` | 選択切り替え |
| `a` / `A` | 全選択 / 全解除 |
| `d` | 選択項目を削除 (確認あり) |
| `r` / `R` | 再スキャン / 全カテゴリ再スキャン |
| `esc` | 戻る |
| `q` | 終了 |

## 対象と削除方法

| ID | 対象 | 削除方法 |
| --- | --- | --- |
| `ghq` | `$(ghq root)` 配下の 10MB 以上のリポジトリ。未コミット・未 push・stash を警告 | ディレクトリ削除 (空になった親ディレクトリも削除) |
| `downloads` | `~/Downloads` 直下 | 削除 |
| `npm` | `~/.npm` (`_cacache`, `_npx`, `_logs` …) | `_cacache` は `npm cache clean --force`、他は削除 |
| `yarn` | `~/.yarn/berry/cache` | 中身を削除 |
| `mise` | `mise ls --prunable` のバージョン | `mise uninstall tool@version` |
| `claude` | `~/.local/share/claude/versions` (使用中は削除不可) | 削除 |
| `ollama` | `ollama list` のモデル | `ollama rm` |
| `uv` | uv のキャッシュ | `uv cache clean` / `uv cache prune` |
| `huggingface` | `~/.cache/huggingface/hub` のモデル・データセット等 | 削除 |
| `puppeteer` | `~/.cache/puppeteer` のブラウザ | 削除 |
| `gomod` | `GOMODCACHE` (`~/go/pkg/mod`) | `go clean -modcache` |
| `terraform-cache` | `TF_PLUGIN_CACHE_DIR` / `~/.terraformrc` の `plugin_cache_dir` 内の最新以外の provider | 削除 |
| `terraform-repo` | ghq 配下の `.terraform/providers` | 削除 (`terraform init` で再取得) |
| `xcode` | `~/Library/Developer/Xcode/*DeviceSupport/*` | 削除 |
| `brew` | Homebrew のキャッシュと古いバージョン | `brew cleanup --prune=all -s` |
| `browser` | Brave / Chrome / Edge / Vivaldi / Chromium / Firefox の各プロファイルのキャッシュ (起動中は警告) | 中身を削除 |
| `library-caches` | `~/Library/Caches` の `ms-playwright`, `go-build`, `lima/download`, `pip`, `disktree`, `pnpm`, `mise`, `us.zoom.xos`, `pypoetry` | `go clean -cache`, `limactl prune`, `pip cache purge`, `mise cache clear`、他は削除 |

コマンドが見つからない場合はファイル削除にフォールバックします。
