// Package history commits every step to a private git repository in .threads/git.
// Your own repository, hooks and git config are never touched.
package history

import (
	"crypto/sha256"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

type Log struct {
	mu  sync.Mutex
	dir string
}

// Open returns nil, which every method accepts, when git is missing.
func Open(root string) (*Log, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, nil
	}
	dir, err := filepath.Abs(filepath.Join(root, ".threads", "git"))
	if err != nil {
		return nil, err
	}
	l := &Log{dir: dir}
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil {
		if _, err := l.git("", "", "init", "-q", "--bare", "--initial-branch=main", dir); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "info"), 0o700); err != nil {
		return nil, err
	}
	return l, os.WriteFile(filepath.Join(dir, "info", "exclude"), []byte(".threads/\n.env*\n.git\nnode_modules/\n*.draft\n"), 0o600)
}

func (l *Log) git(tree, index string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.bare=false"}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + l.dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=threads", "GIT_AUTHOR_EMAIL=threads@localhost", "GIT_COMMITTER_NAME=threads", "GIT_COMMITTER_EMAIL=threads@localhost"}
	if tree != "" {
		cmd.Env = append(cmd.Env, "GIT_DIR="+l.dir, "GIT_WORK_TREE="+tree, "GIT_INDEX_FILE="+index)
		cmd.Dir = tree
	}
	out, err := cmd.Output()
	if err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			err = fmt.Errorf("git %s: %w: %s", args[0], err, e.Stderr)
		}
	}
	return strings.TrimSpace(string(out)), err
}

func ref(card string) string {
	if card == "" {
		return "refs/heads/main"
	}
	return "refs/heads/cards/" + fmt.Sprintf("%x", sha256.Sum256([]byte(card)))[:12]
}

// Commit saves tree. History is a record, so a failure is logged and the work goes on.
func (l *Log) Commit(card, tree, message string, files []string) {
	if err := l.commit(card, tree, message, files); err != nil {
		log.Println("step not committed:", err)
	}
}

// commit saves tree on main (card "") or on the card's own branch. files are added even if ignored.
func (l *Log) commit(card, tree, message string, files []string) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	tree, err := filepath.Abs(tree)
	if err != nil {
		return err
	}
	name := ref(card)
	index := filepath.Join(l.dir, "index-"+filepath.Base(name))
	if _, err := l.git(tree, index, "add", "-A", "."); err != nil {
		return err
	}
	for _, f := range files {
		if _, err := os.Lstat(filepath.Join(tree, f)); err == nil && filepath.IsLocal(f) {
			if _, err := l.git(tree, index, "add", "-f", "--", f); err != nil {
				return err
			}
		}
	}
	id, err := l.git(tree, index, "write-tree")
	if err != nil {
		return err
	}
	parent, err := l.git(tree, index, "rev-parse", "-q", "--verify", name)
	if err != nil {
		parent, _ = l.git(tree, index, "rev-parse", "-q", "--verify", ref(""))
	} else if old, err := l.git(tree, index, "rev-parse", parent+"^{tree}"); err == nil && old == id {
		return nil // nothing changed
	}
	args := []string{"commit-tree", id, "-m", message}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	commit, err := l.git(tree, index, args...)
	if err != nil {
		return err
	}
	_, err = l.git(tree, index, "update-ref", name, commit)
	return err
}
