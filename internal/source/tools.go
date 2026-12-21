package source

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

func downloadsSource() Source {
	dir := homePath("Downloads")
	return Source{
		ID:   "downloads",
		Name: "ダウンロード",
		Desc: "~/Downloads 直下のファイルとフォルダ",
		Scan: func(ctx context.Context) ([]Item, error) {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return nil, err
			}
			var items []Item
			for _, e := range entries {
				if e.Name() == ".DS_Store" || e.Name() == ".localized" {
					continue
				}
				p := filepath.Join(dir, e.Name())
				it := Item{Name: e.Name(), Path: p, Action: "ファイル削除", Delete: removeAllFn(p)}
				if fi, err := e.Info(); err == nil {
					it.Note = age(fi.ModTime())
				}
				items = append(items, it)
			}
			fillSizes(ctx, items)
			sortBySize(items)
			return items, nil
		},
	}
}

func age(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < 24*time.Hour:
		return "今日"
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%d 日前", int(d.Hours()/24))
	case d < 2*365*24*time.Hour:
		return fmt.Sprintf("%d ヶ月前", int(d.Hours()/24/30))
	default:
		return fmt.Sprintf("%d 年前", int(d.Hours()/24/365))
	}
}

func npmSource() Source {
	dir := homePath(".npm")
	if c := os.Getenv("npm_config_cache"); c != "" {
		dir = expandPath(c)
	}
	return Source{
		ID:   "npm",
		Name: "npm",
		Desc: "~/.npm のキャッシュ (_cacache は npm cache clean --force、それ以外はディレクトリ削除)",
		Scan: func(ctx context.Context) ([]Item, error) {
			var items []Item
			for _, name := range subdirs(dir) {
				p := filepath.Join(dir, name)
				it := Item{Name: name, Path: p, Action: "ディレクトリ削除", Delete: removeAllFn(p)}
				switch name {
				case "_cacache":
					it.Note = "パッケージキャッシュ"
					it.Action, it.Delete = cmdOrRemove(removeAllFn(p), "npm", "cache", "clean", "--force")
				case "_npx":
					it.Note = "npx の一時インストール"
				case "_logs":
					it.Note = "ログ"
				}
				items = append(items, it)
			}
			fillSizes(ctx, items)
			sortBySize(items)
			return items, nil
		},
	}
}

func yarnSource() Source {
	dir := homePath(".yarn", "berry", "cache")
	return Source{
		ID:   "yarn",
		Name: "yarn (berry)",
		Desc: "~/.yarn/berry/cache のグローバルキャッシュ (必要になれば再ダウンロードされる)",
		Scan: func(ctx context.Context) ([]Item, error) {
			entries, err := os.ReadDir(dir)
			if err != nil {
				if os.IsNotExist(err) {
					return nil, nil
				}
				return nil, err
			}
			if len(entries) == 0 {
				return nil, nil
			}
			items := []Item{{
				Name:   "グローバルキャッシュ",
				Path:   dir,
				Note:   fmt.Sprintf("%d ファイル", len(entries)),
				Action: "キャッシュディレクトリの中身を削除",
				Delete: removeContentsFn(dir),
			}}
			fillSizes(ctx, items)
			return items, nil
		},
	}
}

func miseSource() Source {
	return Source{
		ID:   "mise",
		Name: "mise",
		Desc: "どの設定ファイルからも参照されていないバージョン (mise ls --prunable) を mise uninstall で削除",
		Scan: func(ctx context.Context) ([]Item, error) {
			if !hasCmd("mise") {
				return nil, nil
			}
			out, err := output(ctx, home(), "mise", "ls", "--prunable", "--json")
			if err != nil {
				return nil, err
			}
			var tools map[string][]struct {
				Version     string `json:"version"`
				InstallPath string `json:"install_path"`
			}
			if err := json.Unmarshal([]byte(out), &tools); err != nil {
				return nil, fmt.Errorf("mise ls --prunable --json: %w", err)
			}
			var items []Item
			for tool, vs := range tools {
				for _, v := range vs {
					tv := tool + "@" + v.Version
					items = append(items, Item{
						Name:   tv,
						Path:   v.InstallPath,
						Action: "mise uninstall " + tv,
						Delete: runFn(home(), "mise", "uninstall", tv),
					})
				}
			}
			fillSizes(ctx, items)
			sortBySize(items)
			return items, nil
		},
	}
}

func claudeSource() Source {
	dir := homePath(".local", "share", "claude", "versions")
	return Source{
		ID:   "claude",
		Name: "Claude Code",
		Desc: "~/.local/share/claude/versions の古いバージョン (使用中のバージョンは削除不可)",
		Scan: func(ctx context.Context) ([]Item, error) {
			entries, err := os.ReadDir(dir)
			if err != nil {
				if os.IsNotExist(err) {
					return nil, nil
				}
				return nil, err
			}
			current := map[string]bool{}
			for _, link := range []string{homePath(".local", "bin", "claude"), homePath(".claude", "local", "claude")} {
				if p, err := filepath.EvalSymlinks(link); err == nil {
					current[p] = true
				}
			}
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			sort.Slice(names, func(i, j int) bool { return CompareVersions(names[i], names[j]) > 0 })
			var items []Item
			for i, name := range names {
				p := filepath.Join(dir, name)
				rp, _ := filepath.EvalSymlinks(p)
				it := Item{Name: name, Path: p, Action: "ファイル削除", Delete: removeAllFn(p)}
				if i == 0 {
					it.Note = "最新"
				}
				if current[p] || current[rp] {
					it.Locked, it.Note = true, "使用中"
				}
				items = append(items, it)
			}
			fillSizes(ctx, items)
			return items, nil
		},
	}
}

func ollamaSource() Source {
	return Source{
		ID:   "ollama",
		Name: "Ollama モデル",
		Desc: "ollama list のモデルを ollama rm で削除 (ollama サーバーの起動が必要)",
		Scan: func(ctx context.Context) ([]Item, error) {
			if !hasCmd("ollama") {
				return nil, nil
			}
			out, err := output(ctx, home(), "ollama", "list")
			if err != nil {
				return nil, err
			}
			var items []Item
			sep := regexp.MustCompile(`\s{2,}`)
			for i, line := range strings.Split(out, "\n") {
				line = strings.TrimSpace(line)
				if i == 0 || line == "" {
					continue
				}
				f := sep.Split(line, -1)
				if len(f) < 3 {
					continue
				}
				it := Item{
					Name:   f[0],
					Path:   homePath(".ollama", "models"),
					Size:   parseHumanSize(f[2]),
					Action: "ollama rm " + f[0],
					Delete: runFn(home(), "ollama", "rm", f[0]),
				}
				if len(f) >= 4 {
					it.Note = "更新: " + f[3]
				}
				items = append(items, it)
			}
			sortBySize(items)
			return items, nil
		},
	}
}

func parseHumanSize(s string) int64 {
	f := strings.Fields(s)
	if len(f) != 2 {
		return 0
	}
	n, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	mul := map[string]float64{"B": 1, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12}[strings.ToUpper(f[1])]
	return int64(n * mul)
}

func uvSource() Source {
	return Source{
		ID:   "uv",
		Name: "uv",
		Desc: "uv のキャッシュ (~/.cache/uv)。prune は未使用エントリのみ、clean は全削除",
		Scan: func(ctx context.Context) ([]Item, error) {
			dir := homePath(".cache", "uv")
			if d := os.Getenv("UV_CACHE_DIR"); d != "" {
				dir = expandPath(d)
			} else if hasCmd("uv") {
				if out, err := output(ctx, home(), "uv", "cache", "dir"); err == nil && strings.TrimSpace(out) != "" {
					dir = strings.TrimSpace(out)
				}
			}
			if !isDir(dir) {
				return nil, nil
			}
			size := DiskUsage(ctx, dir)
			if !hasCmd("uv") {
				return []Item{{Name: "キャッシュ全体", Path: dir, Size: size, Action: "キャッシュディレクトリの中身を削除", Delete: removeContentsFn(dir)}}, nil
			}
			return []Item{
				{Name: "uv cache clean (全削除)", Path: dir, Size: size, Action: "uv cache clean", Delete: runFn(home(), "uv", "cache", "clean")},
				{Name: "uv cache prune (未使用分のみ)", Path: dir, Note: "削除量は実行するまで不明", Action: "uv cache prune", Delete: runFn(home(), "uv", "cache", "prune")},
			}, nil
		},
	}
}

func huggingfaceSource() Source {
	return Source{
		ID:   "huggingface",
		Name: "Hugging Face",
		Desc: "~/.cache/huggingface のモデル・データセット (hub) とその他のキャッシュ",
		Scan: func(ctx context.Context) ([]Item, error) {
			hfHome := homePath(".cache", "huggingface")
			if d := os.Getenv("HF_HOME"); d != "" {
				hfHome = expandPath(d)
			}
			hub := filepath.Join(hfHome, "hub")
			if d := os.Getenv("HF_HUB_CACHE"); d != "" {
				hub = expandPath(d)
			}
			var items []Item
			for _, name := range subdirs(hub) {
				kind, repo, ok := strings.Cut(name, "--")
				if !ok {
					continue
				}
				p := filepath.Join(hub, name)
				items = append(items, Item{
					Name:   fmt.Sprintf("%s: %s", strings.TrimSuffix(kind, "s"), strings.ReplaceAll(repo, "--", "/")),
					Path:   p,
					Action: "ディレクトリ削除 (hf cache delete 相当)",
					Delete: removeAllFn(p),
				})
			}
			for _, name := range subdirs(hfHome) {
				p := filepath.Join(hfHome, name)
				if p == hub {
					continue
				}
				items = append(items, Item{Name: name + "/", Path: p, Note: "その他のキャッシュ", Action: "ディレクトリ削除", Delete: removeAllFn(p)})
			}
			fillSizes(ctx, items)
			sortBySize(items)
			return items, nil
		},
	}
}

func puppeteerSource() Source {
	return Source{
		ID:   "puppeteer",
		Name: "Puppeteer",
		Desc: "~/.cache/puppeteer にダウンロードされたブラウザ",
		Scan: func(ctx context.Context) ([]Item, error) {
			dir := homePath(".cache", "puppeteer")
			if d := os.Getenv("PUPPETEER_CACHE_DIR"); d != "" {
				dir = expandPath(d)
			}
			var items []Item
			for _, browser := range subdirs(dir) {
				vers := subdirs(filepath.Join(dir, browser))
				sort.Slice(vers, func(i, j int) bool { return CompareVersions(vers[i], vers[j]) > 0 })
				for i, v := range vers {
					p := filepath.Join(dir, browser, v)
					it := Item{Name: browser + "/" + v, Path: p, Action: "ディレクトリ削除", Delete: removeAllFn(p)}
					if i == 0 {
						it.Note = "最新"
					}
					items = append(items, it)
				}
			}
			fillSizes(ctx, items)
			sortBySize(items)
			return items, nil
		},
	}
}

func goModSource() Source {
	return Source{
		ID:   "gomod",
		Name: "Go モジュールキャッシュ",
		Desc: "GOMODCACHE (~/go/pkg/mod)。go clean -modcache で全削除 (必要になれば再ダウンロード)",
		Scan: func(ctx context.Context) ([]Item, error) {
			dir := homePath("go", "pkg", "mod")
			if hasCmd("go") {
				if out, err := output(ctx, home(), "go", "env", "GOMODCACHE"); err == nil && strings.TrimSpace(out) != "" {
					dir = strings.TrimSpace(out)
				}
			}
			if !isDir(dir) {
				return nil, nil
			}
			action, del := cmdOrRemove(removeContentsFn(dir), "go", "clean", "-modcache")
			items := []Item{{Name: "モジュールキャッシュ全体", Path: dir, Action: action, Delete: del}}
			fillSizes(ctx, items)
			return items, nil
		},
	}
}
