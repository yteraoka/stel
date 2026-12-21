package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/yteraoka/stel/internal/source"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func fakeSource(dir string) source.Source {
	return source.Source{
		ID: "fake", Name: "Test", Desc: "fake source",
		Scan: func(ctx context.Context) ([]source.Item, error) {
			var items []source.Item
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				p := filepath.Join(dir, e.Name())
				items = append(items, source.Item{
					Name: e.Name(), Path: p, Size: 1000, Action: "rm",
					Delete: func(context.Context) error { return os.RemoveAll(p) },
				})
			}
			items = append(items, source.Item{Name: "locked", Size: 5, Locked: true, Note: "in use"})
			return items, nil
		},
	}
}

// run executes a command and feeds resulting messages back (one level of batch).
func run(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	msg := cmd()
	switch msg := msg.(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			run(t, m, c)
		}
	case tickMsg:
	case nil:
	default:
		_, next := m.Update(msg)
		run(t, m, next)
	}
}

func press(t *testing.T, m *Model, keys ...string) {
	t.Helper()
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		default:
			msg = tea.KeyPressMsg{Code: rune(k[0]), Text: k}
		}
		_, cmd := m.Update(msg)
		run(t, m, cmd)
	}
}

func view(m *Model) string { return ansi.Strip(m.View().Content) }

func setup(t *testing.T, dryRun bool) (*Model, string) {
	dir := t.TempDir()
	for _, n := range []string{"a", "b", "c"} {
		must(t, os.WriteFile(filepath.Join(dir, n), []byte(n), 0o644))
	}
	m := New(context.Background(), []source.Source{fakeSource(dir)}, dryRun)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	run(t, m, m.Init())
	return m, dir
}

func TestDeleteFlow(t *testing.T) {
	m, dir := setup(t, false)
	if v := view(m); !strings.Contains(v, "Test") || !strings.Contains(v, "3.0 kB") {
		t.Fatalf("category view:\n%s", v)
	}
	press(t, m, "enter", "space", "space")
	v := view(m)
	if !strings.Contains(v, "Selected: 2 items / 2.0 kB") {
		t.Fatalf("items view:\n%s", v)
	}
	t.Logf("items view:\n%s", v)
	press(t, m, "d")
	v = view(m)
	if !strings.Contains(v, "Delete 2 items (2.0 kB)?") {
		t.Fatalf("confirm view:\n%s", v)
	}
	t.Logf("confirm view:\n%s", v)
	press(t, m, "y")
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "c" {
		t.Fatalf("unexpected remaining files: %v", entries)
	}
	v = view(m)
	if !strings.Contains(v, "Deleted 2 items") || len(m.cats[0].items) != 2 {
		t.Fatalf("after delete:\n%s", v)
	}
}

func TestDryRunAndLocked(t *testing.T) {
	m, dir := setup(t, true)
	// select all must skip the locked item
	press(t, m, "enter", "a")
	if n, _ := m.cats[0].selection(); n != 3 {
		t.Fatalf("selected %d, want 3", n)
	}
	press(t, m, "d", "y")
	if entries, _ := os.ReadDir(dir); len(entries) != 3 {
		t.Fatalf("dry-run deleted files: %v", entries)
	}
	if v := view(m); !strings.Contains(v, "[dry-run]") {
		t.Fatalf("view:\n%s", v)
	}
	// cancel
	press(t, m, "a", "d", "n")
	if m.mode != modeItems {
		t.Fatalf("mode = %v", m.mode)
	}
	press(t, m, "esc")
	if m.mode != modeCategories {
		t.Fatalf("mode = %v", m.mode)
	}
}
