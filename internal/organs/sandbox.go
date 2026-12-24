package organs

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// sandbox runs a command that can see root and nothing of your home.
// deps is the real project, whose node_modules are lent to copies of it.
func sandbox(ctx context.Context, root, deps, command string, write bool, env ...string) *exec.Cmd {
	root, _ = filepath.Abs(root)
	deps, _ = filepath.Abs(deps)
	home, _ := os.UserHomeDir()
	mod := filepath.Join(home, "go", "pkg", "mod")
	a := []string{"--unshare-all", "--die-with-parent", "--ro-bind", "/", "/",
		"--proc", "/proc", "--dev", "/dev",
		"--tmpfs", "/home", "--tmpfs", "/root", "--tmpfs", "/run", "--tmpfs", "/tmp",
		"--ro-bind-try", mod, mod,
		bind(write), root, root}
	// hide .env files
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() && strings.HasPrefix(d.Name(), ".env") {
			a = append(a, "--ro-bind", "/dev/null", p)
		}
		if d.IsDir() && p != root {
			if d.Name() == ".threads" {
				return filepath.SkipDir
			}
			if d.Name() == "node_modules" {
				if rel, err := filepath.Rel(root, p); err == nil && root != deps {
					a = append(a, "--ro-bind-try", filepath.Join(deps, rel), p)
				}
				return filepath.SkipDir
			}
		}
		return nil
	})
	a = append(a, "--chdir", root, "--clearenv",
		"--setenv", "PATH", os.Getenv("PATH"), "--setenv", "HOME", "/tmp",
		"--setenv", "GOMODCACHE", mod)
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		a = append(a, "--setenv", k, v)
	}
	a = append(a, "sh", "-c", command)
	cmd := exec.CommandContext(ctx, "bwrap", a...)
	// bwrap is pid 1 inside, so no keys for it either
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	return cmd
}

func bind(write bool) string {
	if write {
		return "--bind"
	}
	return "--ro-bind"
}

func Sandboxed(root string) bool {
	return sandbox(context.Background(), root, root, "true", false).Run() == nil
}
