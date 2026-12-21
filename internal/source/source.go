// Package source defines the cleanup targets and how to scan and delete them.
package source

import (
	"context"
	"sort"
)

// Item is a single deletable thing (a directory, a file, a cache, a model...).
type Item struct {
	Name string
	Path string
	Size int64
	// Note is extra information shown next to the item.
	Note string
	// Warn highlights the note (e.g. uncommitted changes, running app).
	Warn bool
	// Locked items are shown for information only and cannot be deleted.
	Locked bool
	// Action describes how the item is deleted (shown in the confirm dialog).
	Action string
	Delete func(ctx context.Context) error
}

// Source is a category of cleanup targets.
type Source struct {
	ID   string
	Name string
	Desc string
	Scan func(ctx context.Context) ([]Item, error)
}

// All returns every source in display order.
func All() []Source {
	return []Source{
		ghqSource(),
		downloadsSource(),
		npmSource(),
		yarnSource(),
		miseSource(),
		claudeSource(),
		ollamaSource(),
		uvSource(),
		huggingfaceSource(),
		puppeteerSource(),
		goModSource(),
		terraformCacheSource(),
		terraformRepoSource(),
		xcodeSource(),
		brewSource(),
		browserSource(),
		libraryCachesSource(),
	}
}

// Reclaimable returns the total size of deletable items.
func Reclaimable(items []Item) int64 {
	var n int64
	for _, it := range items {
		if !it.Locked {
			n += it.Size
		}
	}
	return n
}

func sortBySize(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Locked != items[j].Locked {
			return !items[i].Locked
		}
		return items[i].Size > items[j].Size
	})
}
