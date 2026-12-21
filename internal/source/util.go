package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

// sizeSem limits the number of concurrent directory walks across all sources.
var sizeSem = make(chan struct{}, max(4, runtime.NumCPU()))

func home() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return os.Getenv("HOME")
	}
	return h
}

func homePath(elem ...string) string {
	return filepath.Join(append([]string{home()}, elem...)...)
}

// expandPath expands ~, $HOME and other environment variables.
func expandPath(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" {
		return home()
	}
	if strings.HasPrefix(p, "~/") {
		p = filepath.Join(home(), p[2:])
	}
	return os.ExpandEnv(p)
}

// shortPath replaces the home directory prefix with ~.
func shortPath(p string) string {
	h := home()
	if p == h {
		return "~"
	}
	if strings.HasPrefix(p, h+string(filepath.Separator)) {
		return "~" + p[len(h):]
	}
	return p
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func isDir(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// DiskUsage returns the disk usage (allocated blocks) of path.
// Hard-linked files are counted once.
func DiskUsage(ctx context.Context, path string) int64 {
	select {
	case sizeSem <- struct{}{}:
	case <-ctx.Done():
		return 0
	}
	defer func() { <-sizeSem }()

	type inode struct{ dev, ino uint64 }
	seen := map[inode]bool{}
	var total int64
	count := 0
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		count++
		if count%1024 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		st, ok := fi.Sys().(*syscall.Stat_t)
		if !ok {
			total += fi.Size()
			return nil
		}
		if st.Nlink > 1 && !fi.IsDir() {
			k := inode{uint64(st.Dev), uint64(st.Ino)}
			if seen[k] {
				return nil
			}
			seen[k] = true
		}
		total += int64(st.Blocks) * 512
		return nil
	})
	return total
}

// fillSizes computes the size of every item that has a path and no size yet.
func fillSizes(ctx context.Context, items []Item) {
	var wg sync.WaitGroup
	for i := range items {
		if items[i].Size != 0 || items[i].Path == "" {
			continue
		}
		wg.Add(1)
		go func(it *Item) {
			defer wg.Done()
			it.Size = DiskUsage(ctx, it.Path)
		}(&items[i])
	}
	wg.Wait()
}

// removeAll removes path, making read-only directories writable if needed
// (e.g. Go module cache).
func removeAll(path string) error {
	err := os.RemoveAll(path)
	if err == nil || !errors.Is(err, fs.ErrPermission) {
		return err
	}
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o755)
		}
		return nil
	})
	return os.RemoveAll(path)
}

// removeContents removes everything inside dir but keeps dir itself.
func removeContents(dir string) error {
	return removeContentsCtx(context.Background(), dir)
}

// removeContentsCtx is removeContents that stops between entries when ctx is canceled.
func removeContentsCtx(ctx context.Context, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	var errs []error
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		if err := removeAll(filepath.Join(dir, e.Name())); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func removeAllFn(path string) func(context.Context) error {
	return func(context.Context) error { return removeAll(path) }
}

func removeContentsFn(dir string) func(context.Context) error {
	return func(ctx context.Context) error { return removeContentsCtx(ctx, dir) }
}

// removeEmptyParents removes empty parent directories of path up to (not including) stop.
func removeEmptyParents(path, stop string) {
	stop = filepath.Clean(stop)
	for dir := filepath.Dir(path); dir != stop && strings.HasPrefix(dir, stop+string(filepath.Separator)); dir = filepath.Dir(dir) {
		if err := os.Remove(dir); err != nil {
			return
		}
	}
}

func hasCmd(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// output runs a command and returns its stdout.
func output(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return stdout.String(), fmt.Errorf("%s: %w", name, err)
		}
		return stdout.String(), fmt.Errorf("%s: %w: %s", name, err, lastLine(msg))
	}
	return stdout.String(), nil
}

// combined runs a command and returns stdout and stderr combined.
func combined(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "CLICOLOR=0")
	out, err := cmd.CombinedOutput()
	if err != nil && ctx.Err() != nil {
		return string(out), ctx.Err()
	}
	if err != nil {
		return string(out), fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, lastLine(string(out)))
	}
	return string(out), nil
}

func runFn(dir, name string, args ...string) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := combined(ctx, dir, name, args...)
		return err
	}
}

// cmdOrRemove runs the command if it exists, otherwise falls back to fn.
func cmdOrRemove(fallback func(context.Context) error, name string, args ...string) (string, func(context.Context) error) {
	if hasCmd(name) {
		return name + " " + strings.Join(args, " "), runFn(home(), name, args...)
	}
	return "remove files", fallback
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// subdirs returns the names of sub directories of dir.
func subdirs(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names
}

// CompareVersions compares version-like strings (1.10.0 > 1.9.2).
func CompareVersions(a, b string) int {
	pa, pb := versionParts(a), versionParts(b)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		switch {
		case ea == nil && eb == nil:
			if na != nb {
				if na < nb {
					return -1
				}
				return 1
			}
		case ea == nil: // numeric > textual (1.0.0 > 1.0.0-beta)
			return 1
		case eb == nil:
			return -1
		default:
			if c := strings.Compare(pa[i], pb[i]); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(pa) == len(pb):
		return 0
	case len(pa) > len(pb):
		// 1.0.0-beta < 1.0.0
		if _, err := strconv.Atoi(pa[len(pb)]); err != nil {
			return -1
		}
		return 1
	default:
		if _, err := strconv.Atoi(pb[len(pa)]); err != nil {
			return 1
		}
		return -1
	}
}

func versionParts(v string) []string {
	v = strings.TrimPrefix(v, "v")
	var parts []string
	var cur strings.Builder
	digit := false
	flush := func() {
		if cur.Len() > 0 {
			parts = append(parts, cur.String())
			cur.Reset()
		}
	}
	for _, r := range v {
		switch {
		case unicode.IsDigit(r):
			if !digit {
				flush()
			}
			digit = true
			cur.WriteRune(r)
		case unicode.IsLetter(r):
			if digit {
				flush()
			}
			digit = false
			cur.WriteRune(r)
		default:
			flush()
			digit = false
		}
	}
	flush()
	return parts
}

// FormatSize formats bytes in decimal units like Finder.
func FormatSize(n int64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp])
}

type process struct {
	PID     int
	Command string
}

// processes returns the running processes whose executable name is exactly name.
func processes(ctx context.Context, name string) []process {
	if !hasCmd("pgrep") {
		return nil
	}
	out, err := output(ctx, home(), "pgrep", "-x", name)
	if err != nil {
		return nil
	}
	var ps []process
	for _, f := range strings.Fields(out) {
		pid, err := strconv.Atoi(f)
		if err != nil || pid == os.Getpid() {
			continue
		}
		cmd, _ := output(ctx, home(), "ps", "-o", "command=", "-p", f)
		ps = append(ps, process{PID: pid, Command: strings.ReplaceAll(strings.TrimSpace(cmd), home(), "~")})
	}
	return ps
}

func describeProcesses(ps []process) string {
	var s []string
	for _, p := range ps {
		s = append(s, fmt.Sprintf("PID %d (%s)", p.PID, p.Command))
	}
	return strings.Join(s, ", ")
}

// abortWriter collects command output and cancels the command as soon as
// the output contains one of the patterns.
type abortWriter struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	patterns []string
	matched  bool
	cancel   context.CancelFunc
}

func (w *abortWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf.Write(p)
	if !w.matched {
		for _, pat := range w.patterns {
			if bytes.Contains(w.buf.Bytes(), []byte(pat)) {
				w.matched = true
				w.cancel()
				break
			}
		}
	}
	return len(p), nil
}

// runAbortOn runs a command and kills it as soon as its output contains one
// of patterns (e.g. a message saying it is waiting for a lock), returning
// the error from onAbort instead of waiting forever.
func runAbortOn(ctx context.Context, dir, name string, args, patterns []string, onAbort func() error) error {
	cmdCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	w := &abortWriter{patterns: patterns, cancel: cancel}
	cmd := exec.CommandContext(cmdCtx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "CLICOLOR=0")
	cmd.Stdout = w
	cmd.Stderr = w
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()

	w.mu.Lock()
	matched, out := w.matched, w.buf.String()
	w.mu.Unlock()
	switch {
	case matched:
		return onAbort()
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, lastLine(out))
	}
	return nil
}

// processRunning reports whether a process with the exact name is running.
func processRunning(ctx context.Context, name string) bool {
	if !hasCmd("pgrep") {
		return false
	}
	return exec.CommandContext(ctx, "pgrep", "-x", name).Run() == nil
}
