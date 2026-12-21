// stel is a TUI tool to find and delete unneeded files the right way.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/yteraoka/stel/internal/source"
	"github.com/yteraoka/stel/internal/tui"
)

var version = "dev"

func main() {
	var (
		dryRun  = flag.Bool("dry-run", false, "show what would be deleted without deleting anything")
		list    = flag.Bool("list", false, "print deletion candidates without starting the TUI")
		only    = flag.String("only", "", "comma separated list of categories (e.g. npm,mise)")
		showVer = flag.Bool("version", false, "print version")
	)
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: stel [flags]\n\nFlags:\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nCategories: ")
		var ids []string
		for _, s := range source.All() {
			ids = append(ids, s.ID)
		}
		fmt.Fprintln(os.Stderr, strings.Join(ids, ", "))
	}
	flag.Parse()
	if *showVer {
		fmt.Println(version)
		return
	}

	sources, err := filterSources(source.All(), *only)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	if *list {
		printList(ctx, sources)
		return
	}

	if _, err := tea.NewProgram(tui.New(ctx, sources, *dryRun)).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func filterSources(all []source.Source, only string) ([]source.Source, error) {
	if only == "" {
		return all, nil
	}
	byID := map[string]source.Source{}
	for _, s := range all {
		byID[s.ID] = s
	}
	var out []source.Source
	for _, id := range strings.Split(only, ",") {
		id = strings.TrimSpace(id)
		s, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("unknown category: %s", id)
		}
		out = append(out, s)
	}
	return out, nil
}

func printList(ctx context.Context, sources []source.Source) {
	type result struct {
		items []source.Item
		err   error
	}
	results := make([]chan result, len(sources))
	for i, s := range sources {
		results[i] = make(chan result, 1)
		go func(s source.Source, ch chan result) {
			items, err := s.Scan(ctx)
			ch <- result{items, err}
		}(s, results[i])
	}
	var total int64
	for i, s := range sources {
		r := <-results[i]
		size := source.Reclaimable(r.items)
		total += size
		fmt.Printf("== %s [%s] %s\n", s.Name, s.ID, source.FormatSize(size))
		if r.err != nil {
			fmt.Printf("   error: %v\n", r.err)
		}
		for _, it := range r.items {
			mark := " "
			if it.Locked {
				mark = "-"
			} else if it.Warn {
				mark = "!"
			}
			line := fmt.Sprintf(" %s %10s  %s", mark, source.FormatSize(it.Size), it.Name)
			if it.Note != "" {
				line += "  (" + it.Note + ")"
			}
			fmt.Println(line)
		}
	}
	fmt.Printf("\nTotal: %s\n", source.FormatSize(total))
}
