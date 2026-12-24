package organs

import (
	"context"
	"os"
	"testing"

	"threads/internal/memory"
)

func TestSandbox(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(dir+"/.threads", 0o700)
	os.WriteFile(dir+"/.env", []byte("SECRET=1"), 0o600)
	if !Sandboxed(dir) {
		t.Skip("bwrap unavailable")
	}
	b := &Body{Mem: &memory.Store{Root: dir}, Box: true}
	for _, c := range []string{"touch new", "grep SECRET .env", "grep -z ANTHROPIC /proc/$PPID/environ"} {
		if out, err := b.Run(context.Background(), "a", c); err == nil {
			t.Error("should fail:", c, out)
		}
	}
}
