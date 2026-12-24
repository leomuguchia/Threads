package organs

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func sandbox(ctx context.Context, root, command string, write bool) *exec.Cmd {
	root, _ = filepath.Abs(root)
	home, _ := os.UserHomeDir()
	mod := filepath.Join(home, "go", "pkg", "mod")
	a := []string{"--unshare-all", "--die-with-parent", "--ro-bind", "/", "/",
		"--proc", "/proc", "--dev", "/dev",
		"--tmpfs", "/home", "--tmpfs", "/root", "--tmpfs", "/run", "--tmpfs", "/tmp",
		"--ro-bind-try", mod, mod,
		bind(write), root, root}
	// hide .env files
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() && strings.HasPrefix(d.Name(), ".env") {
			a = append(a, "--ro-bind", "/dev/null", p)
		}
		return nil
	})
	a = append(a, "--chdir", root, "--clearenv",
		"--setenv", "PATH", os.Getenv("PATH"), "--setenv", "HOME", "/tmp",
		"--setenv", "GOMODCACHE", mod, "sh", "-c", command)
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
	return sandbox(context.Background(), root, "true", false).Run() == nil
}
