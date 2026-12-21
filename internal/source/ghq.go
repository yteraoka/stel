package source

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// minRepoSize hides small repositories from the list.
const minRepoSize = 10 * 1000 * 1000

func ghqRoot(ctx context.Context) string {
	if hasCmd("ghq") {
		if out, err := output(ctx, home(), "ghq", "root"); err == nil {
			if r := strings.TrimSpace(out); r != "" {
				return r
			}
		}
	}
	if r := os.Getenv("GHQ_ROOT"); r != "" {
		return expandPath(strings.Split(r, string(os.PathListSeparator))[0])
	}
	return homePath("ghq")
}

func ghqRepos(ctx context.Context) (string, []string, error) {
	root := ghqRoot(ctx)
	if hasCmd("ghq") {
		out, err := output(ctx, home(), "ghq", "list", "-p")
		if err != nil {
			return root, nil, err
		}
		var repos []string
		for _, l := range strings.Split(out, "\n") {
			if l = strings.TrimSpace(l); l != "" {
				repos = append(repos, l)
			}
		}
		return root, repos, nil
	}
	// Fallback: <root>/<host>/<owner>/<repo>
	matches, _ := filepath.Glob(filepath.Join(root, "*", "*", "*"))
	var repos []string
	for _, m := range matches {
		if isDir(m) {
			repos = append(repos, m)
		}
	}
	return root, repos, nil
}

func ghqSource() Source {
	return Source{
		ID:   "ghq",
		Name: "ghq repositories",
		Desc: "Large repositories (10 MB+) under $(ghq root). Repositories with uncommitted/unpushed changes are flagged",
		Scan: func(ctx context.Context) ([]Item, error) {
			root, repos, err := ghqRepos(ctx)
			if err != nil {
				return nil, err
			}
			items := make([]Item, len(repos))
			var wg sync.WaitGroup
			for i, repo := range repos {
				wg.Add(1)
				go func(i int, repo string) {
					defer wg.Done()
					name, _ := filepath.Rel(root, repo)
					it := Item{
						Name:   name,
						Path:   repo,
						Size:   DiskUsage(ctx, repo),
						Action: "remove repository directory (re-clone with ghq get)",
					}
					if it.Size >= minRepoSize {
						it.Note, it.Warn = gitState(ctx, repo)
					}
					it.Delete = func(context.Context) error {
						if err := removeAll(repo); err != nil {
							return err
						}
						removeEmptyParents(repo, root)
						return nil
					}
					items[i] = it
				}(i, repo)
			}
			wg.Wait()
			var big []Item
			for _, it := range items {
				if it.Size >= minRepoSize {
					big = append(big, it)
				}
			}
			sortBySize(big)
			return big, nil
		},
	}
}

// gitState returns a description of local-only changes in a repository.
func gitState(ctx context.Context, repo string) (string, bool) {
	if !exists(filepath.Join(repo, ".git")) {
		return "not a git repository", true
	}
	var notes []string
	if out, err := output(ctx, repo, "git", "status", "--porcelain"); err == nil && strings.TrimSpace(out) != "" {
		n := len(strings.Split(strings.TrimSpace(out), "\n"))
		notes = append(notes, fmt.Sprintf("uncommitted %d", n))
	}
	if out, err := output(ctx, repo, "git", "log", "--branches", "--not", "--remotes", "--oneline"); err == nil && strings.TrimSpace(out) != "" {
		n := len(strings.Split(strings.TrimSpace(out), "\n"))
		notes = append(notes, fmt.Sprintf("unpushed %d", n))
	}
	if out, err := output(ctx, repo, "git", "stash", "list"); err == nil && strings.TrimSpace(out) != "" {
		n := len(strings.Split(strings.TrimSpace(out), "\n"))
		notes = append(notes, fmt.Sprintf("stash %d", n))
	}
	if len(notes) == 0 {
		return "clean", false
	}
	return strings.Join(notes, ", "), true
}
