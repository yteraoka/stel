package source

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func xcodeSource() Source {
	return Source{
		ID:   "xcode",
		Name: "Xcode DeviceSupport",
		Desc: "Device debug symbols in ~/Library/Developer/Xcode/*DeviceSupport (regenerated when a device is connected)",
		Scan: func(ctx context.Context) ([]Item, error) {
			dirs, _ := filepath.Glob(homePath("Library", "Developer", "Xcode", "*DeviceSupport"))
			var items []Item
			for _, d := range dirs {
				for _, name := range subdirs(d) {
					p := filepath.Join(d, name)
					items = append(items, Item{
						Name:   filepath.Base(d) + "/" + name,
						Path:   p,
						Action: "remove directory",
						Delete: removeAllFn(p),
					})
				}
			}
			fillSizes(ctx, items)
			sortBySize(items)
			return items, nil
		},
	}
}

func brewSource() Source {
	return Source{
		ID:   "brew",
		Name: "Homebrew",
		Desc: "Remove old versions and the download cache with brew cleanup",
		Scan: func(ctx context.Context) ([]Item, error) {
			if !hasCmd("brew") {
				return nil, nil
			}
			out, err := output(ctx, home(), "brew", "--cache")
			if err != nil {
				return nil, err
			}
			dir := strings.TrimSpace(out)
			items := []Item{
				{
					Name:   "brew cleanup --prune=all -s",
					Path:   dir,
					Note:   "whole cache + old formulae/casks (size shows cache only)",
					Action: "brew cleanup --prune=all -s",
					Delete: runFn(home(), "brew", "cleanup", "--prune=all", "-s"),
				},
			}
			fillSizes(ctx, items)
			return items, nil
		},
	}
}

type browser struct {
	name    string
	process string
	// globs of the per-browser cache directories that contain profile directories.
	globs []string
}

var browsers = []browser{
	{"Brave", "Brave Browser", []string{"BraveSoftware/Brave-Browser*"}},
	{"Chrome", "Google Chrome", []string{"Google/Chrome*"}},
	{"Chromium", "Chromium", []string{"Chromium"}},
	{"Edge", "Microsoft Edge", []string{"Microsoft Edge*"}},
	{"Vivaldi", "Vivaldi", []string{"Vivaldi"}},
	{"Firefox", "firefox", []string{"Firefox/Profiles"}},
}

func browserSource() Source {
	return Source{
		ID:   "browser",
		Name: "Browser caches",
		Desc: "Per-profile browser caches in ~/Library/Caches (quit the browser before deleting)",
		Scan: func(ctx context.Context) ([]Item, error) {
			caches := homePath("Library", "Caches")
			var items []Item
			for _, b := range browsers {
				running := processRunning(ctx, b.process)
				for _, g := range b.globs {
					bases, _ := filepath.Glob(filepath.Join(caches, g))
					for _, base := range bases {
						for _, prof := range subdirs(base) {
							p := filepath.Join(base, prof)
							label := filepath.Base(base) // Brave-Browser, Brave-Browser-Beta, Chrome Canary...
							if label == "Profiles" {
								label = b.name
							}
							it := Item{
								Name:   label + ": " + prof,
								Path:   p,
								Action: "remove contents of the profile cache directory",
								Delete: removeContentsFn(p),
							}
							if running {
								it.Note, it.Warn = b.process+" is running", true
							}
							items = append(items, it)
						}
					}
				}
			}
			fillSizes(ctx, items)
			sortBySize(items)
			return items, nil
		},
	}
}

func libraryCachesSource() Source {
	return Source{
		ID:   "library-caches",
		Name: "~/Library/Caches",
		Desc: "Caches of developer tools and apps (deleted with each tool's command where available)",
		Scan: func(ctx context.Context) ([]Item, error) {
			c := func(elem ...string) string { return homePath(append([]string{"Library", "Caches"}, elem...)...) }
			var items []Item
			add := func(it Item) {
				if isDir(it.Path) {
					items = append(items, it)
				}
			}

			// ms-playwright: one item per browser build
			pw := c("ms-playwright")
			if d := os.Getenv("PLAYWRIGHT_BROWSERS_PATH"); d != "" && d != "0" {
				pw = expandPath(d)
			}
			builds := subdirs(pw)
			newest := map[string]string{}
			for _, b := range builds {
				kind, rev, ok := cutLast(b, "-")
				if !ok {
					continue
				}
				if cur, ok := newest[kind]; !ok || CompareVersions(rev, cur) > 0 {
					newest[kind] = rev
				}
			}
			for _, b := range builds {
				p := filepath.Join(pw, b)
				it := Item{Name: "ms-playwright/" + b, Path: p, Action: "remove directory", Delete: removeAllFn(p)}
				if kind, rev, ok := cutLast(b, "-"); ok && newest[kind] == rev {
					it.Note = "latest"
				}
				add(it)
			}

			// go-build
			goCache := c("go-build")
			if hasCmd("go") {
				if out, err := output(ctx, home(), "go", "env", "GOCACHE"); err == nil && strings.TrimSpace(out) != "" {
					goCache = strings.TrimSpace(out)
				}
			}
			it := Item{Name: "go-build", Path: goCache, Note: "Go build cache"}
			it.Action, it.Delete = cmdOrRemove(removeContentsFn(goCache), "go", "clean", "-cache")
			add(it)

			// lima
			it = Item{Name: "lima/download", Path: c("lima", "download"), Note: "VM images"}
			it.Action, it.Delete = cmdOrRemove(removeContentsFn(it.Path), "limactl", "prune")
			add(it)

			// pip
			it = Item{Name: "pip", Path: c("pip")}
			if hasCmd("pip") {
				it.Action, it.Delete = "pip cache purge", func(ctx context.Context) error {
					if _, err := combined(ctx, home(), "pip", "cache", "purge"); err != nil {
						// e.g. pip shim without an active python: fall back to deleting files
						return removeContents(c("pip"))
					}
					return nil
				}
			} else {
				it.Action, it.Delete = "remove contents of the cache directory", removeContentsFn(it.Path)
			}
			add(it)

			// mise
			it = Item{Name: "mise", Path: c("mise"), Note: "download cache"}
			it.Action, it.Delete = cmdOrRemove(removeContentsFn(it.Path), "mise", "cache", "clear")
			add(it)

			// pypoetry: cache / artifacts, and each virtualenv
			poetry := c("pypoetry")
			for _, name := range subdirs(poetry) {
				p := filepath.Join(poetry, name)
				if name == "virtualenvs" {
					for _, venv := range subdirs(p) {
						vp := filepath.Join(p, venv)
						add(Item{Name: "pypoetry/virtualenvs/" + venv, Path: vp, Note: "recreated by poetry install", Warn: true, Action: "remove directory", Delete: removeAllFn(vp)})
					}
					continue
				}
				add(Item{Name: "pypoetry/" + name, Path: p, Action: "remove directory", Delete: removeAllFn(p)})
			}

			// simple caches
			for _, s := range []struct{ name, note, process string }{
				{"disktree", "", ""},
				{"pnpm", "metadata cache", ""},
				{"us.zoom.xos", "Zoom", "zoom.us"},
			} {
				it := Item{Name: s.name, Path: c(s.name), Note: s.note, Action: "remove contents of the cache directory", Delete: removeContentsFn(c(s.name))}
				if s.process != "" && processRunning(ctx, s.process) {
					it.Note, it.Warn = s.process+" is running", true
				}
				add(it)
			}

			fillSizes(ctx, items)
			sort.SliceStable(items, func(i, j int) bool { return items[i].Size > items[j].Size })
			return items, nil
		},
	}
}

func cutLast(s, sep string) (string, string, bool) {
	i := strings.LastIndex(s, sep)
	if i < 0 {
		return s, "", false
	}
	return s[:i], s[i+len(sep):], true
}
