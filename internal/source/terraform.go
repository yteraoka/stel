package source

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

var pluginCacheDirRe = regexp.MustCompile(`(?m)^\s*plugin_cache_dir\s*=\s*"([^"]+)"`)

// terraformPluginCacheDir returns TF_PLUGIN_CACHE_DIR or plugin_cache_dir from the CLI config.
func terraformPluginCacheDir() (string, string) {
	if d := os.Getenv("TF_PLUGIN_CACHE_DIR"); d != "" {
		return expandPath(d), "TF_PLUGIN_CACHE_DIR"
	}
	rc := homePath(".terraformrc")
	if f := os.Getenv("TF_CLI_CONFIG_FILE"); f != "" {
		rc = expandPath(f)
	}
	b, err := os.ReadFile(rc)
	if err != nil {
		return "", ""
	}
	if m := pluginCacheDirRe.FindSubmatch(b); m != nil {
		return expandPath(string(m[1])), shortPath(rc)
	}
	return "", ""
}

func terraformCacheSource() Source {
	return Source{
		ID:   "terraform-cache",
		Name: "Terraform provider cache",
		Desc: "Non-latest provider versions in TF_PLUGIN_CACHE_DIR or plugin_cache_dir of ~/.terraformrc",
		Scan: func(ctx context.Context) ([]Item, error) {
			dir, from := terraformPluginCacheDir()
			if dir == "" || !isDir(dir) {
				return nil, nil
			}
			// <dir>/<hostname>/<namespace>/<type>/<version>/<os_arch>
			providers, _ := filepath.Glob(filepath.Join(dir, "*", "*", "*"))
			var items []Item
			for _, prov := range providers {
				vers := subdirs(prov)
				if len(vers) == 0 {
					continue
				}
				sort.Slice(vers, func(i, j int) bool { return CompareVersions(vers[i], vers[j]) > 0 })
				name, _ := filepath.Rel(dir, prov)
				for i, v := range vers {
					p := filepath.Join(prov, v)
					it := Item{
						Name:   name + " " + v,
						Path:   p,
						Note:   "latest: " + vers[0],
						Action: "remove directory",
						Delete: func(context.Context) error {
							if err := removeAll(p); err != nil {
								return err
							}
							removeEmptyParents(p, dir)
							return nil
						},
					}
					if i == 0 {
						it.Locked, it.Note = true, fmt.Sprintf("latest (cache dir from %s)", from)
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

var skipWalkDirs = map[string]bool{".git": true, "node_modules": true, ".venv": true, "venv": true}

func terraformRepoSource() Source {
	return Source{
		ID:   "terraform-repo",
		Name: ".terraform in repositories",
		Desc: ".terraform/providers under $(ghq root) (re-downloaded by terraform init)",
		Scan: func(ctx context.Context) ([]Item, error) {
			root := ghqRoot(ctx)
			var items []Item
			err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
				if err != nil {
					return nil
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if !d.IsDir() {
					return nil
				}
				if skipWalkDirs[d.Name()] {
					return filepath.SkipDir
				}
				if d.Name() != ".terraform" {
					return nil
				}
				prov := filepath.Join(p, "providers")
				if isDir(prov) {
					name, _ := filepath.Rel(root, filepath.Dir(p))
					items = append(items, Item{
						Name:   name,
						Path:   prov,
						Action: "remove .terraform/providers",
						Delete: removeAllFn(prov),
					})
				}
				return filepath.SkipDir
			})
			if err != nil {
				return nil, err
			}
			fillSizes(ctx, items)
			sortBySize(items)
			return items, nil
		},
	}
}
