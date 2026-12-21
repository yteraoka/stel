# stel

A TUI tool to select and delete unneeded files and folders using each tool's proper cleanup method (for macOS).

## Install

### Homebrew

```sh
brew tap yteraoka/cask
brew trust yteraoka/cask
brew install --cask stel
```

### mise

```sh
mise use -g github:yteraoka/stel
```

### go install

```sh
go install github.com/yteraoka/stel@latest
```

## Usage

```sh
stel              # start the TUI
stel --dry-run    # review only, never delete
stel --list       # print deletion candidates without the TUI
stel --only npm,mise
```

| Key | Action |
| --- | --- |
| `↑/↓` `j/k` | Move |
| `enter` | Open a category / delete selected items |
| `space` | Toggle selection |
| `a` / `A` | Select all / clear selection |
| `d` | Delete selected items (with confirmation) |
| `r` / `R` | Rescan / rescan all categories |
| `esc` | Back |
| `q` | Quit |

## Targets and how they are deleted

| ID | Target | Deleted with |
| --- | --- | --- |
| `ghq` | Repositories of 10 MB or more under `$(ghq root)`. Uncommitted changes, unpushed commits and stashes are flagged | Remove the directory (and parent directories left empty) |
| `downloads` | Entries directly under `~/Downloads` | Remove |
| `npm` | `~/.npm` (`_cacache`, `_npx`, `_logs`, ...) | `npm cache clean --force` for `_cacache`, remove the others |
| `yarn` | `~/.yarn/berry/cache` | Remove contents |
| `mise` | Versions listed by `mise ls --prunable` | `mise uninstall tool@version` |
| `claude` | `~/.local/share/claude/versions` (the version in use cannot be deleted) | Remove |
| `ollama` | Models from `ollama list` | `ollama rm` |
| `uv` | uv cache | `uv cache clean` / `uv cache prune` |
| `huggingface` | Models, datasets, etc. in `~/.cache/huggingface/hub` | Remove |
| `puppeteer` | Browsers in `~/.cache/puppeteer` | Remove |
| `gomod` | `GOMODCACHE` (`~/go/pkg/mod`) | `go clean -modcache` |
| `terraform-cache` | Non-latest provider versions in `TF_PLUGIN_CACHE_DIR` or `plugin_cache_dir` of `~/.terraformrc` | Remove |
| `terraform-repo` | `.terraform/providers` under ghq | Remove (re-downloaded by `terraform init`) |
| `xcode` | `~/Library/Developer/Xcode/*DeviceSupport/*` | Remove |
| `brew` | Homebrew cache and old versions | `brew cleanup --prune=all -s` |
| `browser` | Per-profile caches of Brave / Chrome / Edge / Vivaldi / Chromium / Firefox (flagged while the browser is running) | Remove contents |
| `library-caches` | `ms-playwright`, `go-build`, `lima/download`, `pip`, `disktree`, `pnpm`, `mise`, `us.zoom.xos`, `pypoetry` in `~/Library/Caches` | `go clean -cache`, `limactl prune`, `pip cache purge`, `mise cache clear`; others are removed |

If a command is not installed, stel falls back to removing the files.
