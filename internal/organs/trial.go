package organs

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func Clone(src, dst string) error {
	abs, _ := filepath.Abs(dst)
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if a, _ := filepath.Abs(p); a == abs {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if d.IsDir() {
			if n := d.Name(); p != src && (n == ".git" || n == ".threads" || n == "node_modules") {
				return filepath.SkipDir
			}
			return os.MkdirAll(to, 0o755)
		}
		if !d.Type().IsRegular() || strings.HasPrefix(d.Name(), ".env") {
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
		return os.WriteFile(to, data, info.Mode().Perm())
	})
}

func Try(ctx context.Context, dir, command string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := sandbox(ctx, dir, command, true)
	cmd.WaitDelay = 5 * time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%v\n%s", err, clip(string(out)))
	}
	return nil
}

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
		if err := b.change(task, f, string(data)); err != nil {
			return err
		}
	}
	return nil
}
