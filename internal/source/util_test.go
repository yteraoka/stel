package source

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"1.10.0", "1.9.2", 1},
		{"2.1.353", "2.1.348", 1},
		{"1.0.0", "1.0.0", 0},
		{"1.0.0-beta", "1.0.0", -1},
		{"v5.80.0", "5.79.1", 1},
		{"1.2", "1.2.1", -1},
	}
	for _, tt := range tests {
		if got := CompareVersions(tt.a, tt.b); got != tt.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestRemoveAllReadOnly(t *testing.T) {
	dir := t.TempDir()
	ro := filepath.Join(dir, "mod", "pkg@v1")
	if err := os.MkdirAll(ro, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ro, "a.go"), []byte("package a"), 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro, 0o555); err != nil {
		t.Fatal(err)
	}
	if err := removeAll(filepath.Join(dir, "mod")); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(dir, "mod")) {
		t.Fatal("not removed")
	}
}

func TestRemoveContentsAndEmptyParents(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	must(t, os.MkdirAll(filepath.Join(cache, "x", "y"), 0o755))
	must(t, os.WriteFile(filepath.Join(cache, "f"), []byte("data"), 0o644))
	if DiskUsage(context.Background(), cache) == 0 {
		t.Fatal("size should be > 0")
	}
	if err := removeContents(cache); err != nil {
		t.Fatal(err)
	}
	if e, _ := os.ReadDir(cache); len(e) != 0 || !isDir(cache) {
		t.Fatalf("contents not removed or dir removed: %v", e)
	}

	repo := filepath.Join(dir, "root", "host", "owner", "repo")
	must(t, os.MkdirAll(repo, 0o755))
	must(t, os.MkdirAll(filepath.Join(dir, "root", "host", "other"), 0o755))
	must(t, removeAll(repo))
	removeEmptyParents(repo, filepath.Join(dir, "root"))
	if exists(filepath.Join(dir, "root", "host", "owner")) {
		t.Fatal("empty parent not removed")
	}
	if !exists(filepath.Join(dir, "root", "host")) {
		t.Fatal("non-empty parent removed")
	}
}

func TestTerraformPluginCacheDir(t *testing.T) {
	dir := t.TempDir()
	rc := filepath.Join(dir, "terraformrc")
	must(t, os.WriteFile(rc, []byte("plugin_cache_dir = \"$HOME/.terraform.d/plugin-cache\"\n"), 0o644))
	t.Setenv("TF_PLUGIN_CACHE_DIR", "")
	t.Setenv("TF_CLI_CONFIG_FILE", rc)
	t.Setenv("HOME", dir)
	got, _ := terraformPluginCacheDir()
	if want := filepath.Join(dir, ".terraform.d", "plugin-cache"); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	t.Setenv("TF_PLUGIN_CACHE_DIR", "/tmp/x")
	if got, _ := terraformPluginCacheDir(); got != "/tmp/x" {
		t.Fatalf("env not preferred: %q", got)
	}
}

func TestTerraformCacheKeepsNewest(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"5.9.0", "5.10.0", "4.67.0"} {
		p := filepath.Join(dir, "registry.terraform.io", "hashicorp", "aws", v, "darwin_arm64")
		must(t, os.MkdirAll(p, 0o755))
		must(t, os.WriteFile(filepath.Join(p, "bin"), []byte("x"), 0o755))
	}
	t.Setenv("TF_PLUGIN_CACHE_DIR", dir)
	items, err := terraformCacheSource().Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("got %d items", len(items))
	}
	for _, it := range items {
		newest := it.Name == "registry.terraform.io/hashicorp/aws 5.10.0"
		if it.Locked != newest {
			t.Errorf("%s locked=%v", it.Name, it.Locked)
		}
	}
}

func TestRunAbortOn(t *testing.T) {
	ctx := context.Background()
	abortErr := errors.New("aborted")
	onAbort := func() error { return abortErr }

	start := time.Now()
	err := runAbortOn(ctx, t.TempDir(), "sh", []string{"-c", `echo "Cache is currently in-use, waiting"; sleep 30`}, []string{uvInUseMessage}, onAbort)
	if !errors.Is(err, abortErr) {
		t.Fatalf("err = %v, want abort error", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v, should abort immediately", d)
	}

	if err := runAbortOn(ctx, t.TempDir(), "sh", []string{"-c", "echo ok"}, []string{uvInUseMessage}, onAbort); err != nil {
		t.Fatalf("success: %v", err)
	}
	if err := runAbortOn(ctx, t.TempDir(), "sh", []string{"-c", "echo boom >&2; exit 3"}, []string{uvInUseMessage}, onAbort); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("failure: %v", err)
	}

	cctx, cancel := context.WithCancel(ctx)
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	if err := runAbortOn(cctx, t.TempDir(), "sh", []string{"-c", "sleep 30"}, nil, onAbort); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
}

func TestUVCacheInUse(t *testing.T) {
	// fake uv that behaves like uv waiting for the cache lock
	bin := t.TempDir()
	script := "#!/bin/sh\necho 'Cache is currently in-use, waiting for other uv processes to finish (use `--force` to override)' >&2\nsleep 30\n"
	must(t, os.WriteFile(filepath.Join(bin, "uv"), []byte(script), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	start := time.Now()
	err := uvCacheFn("prune")(context.Background())
	if err == nil || !strings.HasPrefix(err.Error(), "the uv cache is in use by another uv process") {
		t.Fatalf("err = %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v", d)
	}
}

func TestProcesses(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	must(t, cmd.Start())
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	time.Sleep(100 * time.Millisecond)
	for _, p := range processes(context.Background(), "sleep") {
		if p.PID == cmd.Process.Pid {
			if !strings.Contains(p.Command, "sleep 30") {
				t.Fatalf("command = %q", p.Command)
			}
			return
		}
	}
	t.Fatalf("pid %d not found", cmd.Process.Pid)
}

func TestRemoveContentsCanceled(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"a", "b"} {
		must(t, os.WriteFile(filepath.Join(dir, n), []byte(n), 0o644))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := removeContentsCtx(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if e, _ := os.ReadDir(dir); len(e) != 2 {
		t.Fatalf("removed entries after cancel: %v", e)
	}
}
