package organs

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Clone copies a project without .git, .threads, .env files or node_modules.
func Clone(src, dst string) error { return Sync(src, dst, nil) }

// Sync makes dst match src, leaving the files in keep as they are in dst.
func Sync(src, dst string, keep []string) error {
	src, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	dst, err = filepath.Abs(dst)
	if err != nil {
		return err
	}
	for i := range keep {
		keep[i] = filepath.Clean(keep[i])
	}
	skip := func(n string) bool { return n == ".git" || n == ".threads" }
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dst {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			if p != src && skip(d.Name()) {
				return filepath.SkipDir
			}
			if err := os.MkdirAll(to, 0o755); err != nil {
				return err
			}
			if d.Name() == "node_modules" && p != src {
				return filepath.SkipDir // empty mount point
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".env") || slices.Contains(keep, rel) {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			// relative links that stay inside come along
			link, err := os.Readlink(p)
			if err != nil || filepath.IsAbs(link) || !filepath.IsLocal(filepath.Join(filepath.Dir(rel), link)) {
				return nil
			}
			os.Remove(to)
			return os.Symlink(link, to)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if old, err := os.Lstat(to); err == nil {
			if have, err := os.ReadFile(to); err == nil && old.Mode() == info.Mode() && bytes.Equal(have, data) {
				return nil
			}
			if err := os.Remove(to); err != nil {
				return err
			}
		}
		return os.WriteFile(to, data, info.Mode().Perm())
	})
	if err != nil {
		return err
	}
	// drop what the source no longer has
	return filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dst && (skip(d.Name()) || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(dst, p)
		if _, err := os.Lstat(filepath.Join(src, rel)); os.IsNotExist(err) && !slices.Contains(keep, rel) {
			return os.Remove(p)
		}
		return nil
	})
}

// Try runs a command that may write to dir, a copy of the project at deps.
func Try(ctx context.Context, dir, deps, command string, env ...string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := sandbox(ctx, dir, deps, command, true, env...)
	cmd.WaitDelay = 5 * time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v\n%s", err, clip(string(out)))
	}
	return nil
}

// Take writes the files that differ in from, through the same checks as any write.
func (b *Body) Take(task string, from *Body, files []string) error {
	for _, f := range files {
		p, err := from.safe(f)
		if err != nil {
			return err
		}
		if i, err := os.Lstat(p); os.IsNotExist(err) {
			continue
		} else if err != nil || !i.Mode().IsRegular() {
			return fmt.Errorf("not a regular file: %s", f)
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		mine, err := b.safe(f)
		if err != nil {
			return err
		}
		if old, err := os.ReadFile(mine); err == nil && bytes.Equal(old, data) {
			continue
		}
		if err := b.change(task, f, string(data)); err != nil {
			return err
		}
	}
	return nil
}
