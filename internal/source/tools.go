package source

import (
	"context"
	"encoding/json"
	"errors"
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
		Name: "Downloads",
		Desc: "Files and folders directly under ~/Downloads",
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
				it := Item{Name: e.Name(), Path: p, Action: "remove", Delete: removeAllFn(p)}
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
		return "today"
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%d days ago", int(d.Hours()/24))
	case d < 2*365*24*time.Hour:
		return fmt.Sprintf("%d months ago", int(d.Hours()/24/30))
	default:
		return fmt.Sprintf("%d years ago", int(d.Hours()/24/365))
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
		Desc: "Caches in ~/.npm (_cacache via npm cache clean --force, others removed as directories)",
		Scan: func(ctx context.Context) ([]Item, error) {
			var items []Item
			for _, name := range subdirs(dir) {
				p := filepath.Join(dir, name)
				it := Item{Name: name, Path: p, Action: "remove directory", Delete: removeAllFn(p)}
				switch name {
				case "_cacache":
					it.Note = "package cache"
					it.Action, it.Delete = cmdOrRemove(removeAllFn(p), "npm", "cache", "clean", "--force")
				case "_npx":
					it.Note = "temporary npx installs"
				case "_logs":
					it.Note = "logs"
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
		Desc: "Global cache in ~/.yarn/berry/cache (re-downloaded when needed)",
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
				Name:   "global cache",
				Path:   dir,
				Note:   fmt.Sprintf("%d files", len(entries)),
				Action: "remove contents of the cache directory",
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
		Desc: "Versions not used by any config (mise ls --prunable), removed with mise uninstall",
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
		Desc: "Old versions in ~/.local/share/claude/versions (the version in use cannot be deleted)",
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
				it := Item{Name: name, Path: p, Action: "remove", Delete: removeAllFn(p)}
				if i == 0 {
					it.Note = "latest"
				}
				if current[p] || current[rp] {
					it.Locked, it.Note = true, "in use"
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
		Name: "Ollama models",
		Desc: "Models from ollama list, removed with ollama rm (the ollama server must be running)",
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
					it.Note = "modified " + f[3]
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
		Desc: "uv cache (~/.cache/uv). prune removes unused entries only, clean removes everything",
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
				return []Item{{Name: "whole cache", Path: dir, Size: size, Action: "remove contents of the cache directory", Delete: removeContentsFn(dir)}}, nil
			}
			items := []Item{
				{Name: "uv cache clean (everything)", Path: dir, Size: size, Action: "uv cache clean", Delete: uvCacheFn("clean")},
				{Name: "uv cache prune (unused only)", Path: dir, Note: "size unknown until run", Action: "uv cache prune", Delete: uvCacheFn("prune")},
			}
			// uv waits forever while another uv process (e.g. a long-running
			// `uv run`) holds the cache, so flag it before deleting.
			if ps := processes(ctx, "uv"); len(ps) > 0 {
				for i := range items {
					items[i].Note, items[i].Warn = "cache in use by "+describeProcesses(ps), true
				}
			}
			return items, nil
		},
	}
}

// uvInUseMessage is printed by uv when another uv process holds the cache.
const uvInUseMessage = "Cache is currently in-use"

// uvCacheFn runs `uv cache <sub>` but fails immediately instead of waiting
// when the cache is in use by another uv process.
func uvCacheFn(sub string) func(context.Context) error {
	return func(ctx context.Context) error {
		return runAbortOn(ctx, home(), "uv", []string{"cache", sub}, []string{uvInUseMessage}, func() error {
			msg := "the uv cache is in use by another uv process"
			if ps := processes(ctx, "uv"); len(ps) > 0 {
				msg += ": " + describeProcesses(ps)
			}
			return errors.New(msg + "; stop it and retry")
		})
	}
}

func huggingfaceSource() Source {
	return Source{
		ID:   "huggingface",
		Name: "Hugging Face",
		Desc: "Models and datasets (hub) and other caches in ~/.cache/huggingface",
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
					Action: "remove directory (same as hf cache delete)",
					Delete: removeAllFn(p),
				})
			}
			for _, name := range subdirs(hfHome) {
				p := filepath.Join(hfHome, name)
				if p == hub {
					continue
				}
				items = append(items, Item{Name: name + "/", Path: p, Note: "other cache", Action: "remove directory", Delete: removeAllFn(p)})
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
		Desc: "Browsers downloaded to ~/.cache/puppeteer",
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
					it := Item{Name: browser + "/" + v, Path: p, Action: "remove directory", Delete: removeAllFn(p)}
					if i == 0 {
						it.Note = "latest"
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
		Name: "Go module cache",
		Desc: "GOMODCACHE (~/go/pkg/mod), removed with go clean -modcache (re-downloaded when needed)",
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
			items := []Item{{Name: "whole module cache", Path: dir, Action: action, Delete: del}}
			fillSizes(ctx, items)
			return items, nil
		},
	}
}
