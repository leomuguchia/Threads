package memory

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSearch300k(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	var b strings.Builder
	for i := range 300_000 {
		l, _ := json.Marshal(map[string]string{"task": fmt.Sprint(i % 50), "kind": "run", "text": fmt.Sprintf("go test file%d => ok", i)})
		b.Write(l)
		b.WriteByte('\n')
	}
	s.Write("log.jsonl", b.String())
	start := time.Now()
	s.Search("warm", 1)
	t.Log("first index", time.Since(start))
	s.Log("7", "write", "unicorn => ERROR: boom")
	for _, q := range []string{"unicorn", "go test ok file299999"} {
		start = time.Now()
		if len(s.Search(q, 10)) == 0 {
			t.Fatal("nothing for", q)
		}
		t.Log(q, time.Since(start))
		if time.Since(start) > time.Second {
			t.Error("over 1 s:", q)
		}
	}
	if e := s.Recent("7", true, 5); len(e) != 1 {
		t.Fatal(e)
	}
	os.WriteFile(s.Path("log.jsonl"), nil, 0o600)
	if len(s.Search("unicorn", 1)) != 0 {
		t.Fatal("index not rebuilt")
	}
}

func TestProgress(t *testing.T) {
	s := &Store{Root: t.TempDir()}
	s.Note("../../x", "starting a")
	s.Note("../../x", "starting b")
	s.Note("../../x", "done a")
	if u := s.Unfinished("../../x"); len(u) != 1 || u[0] != "b" {
		t.Fatal(u)
	}
	if _, err := os.Stat(s.Root + "/x.md"); err == nil {
		t.Fatal("escaped")
	}
}
