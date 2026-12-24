package organs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"

	"threads/internal/memory"
	"threads/internal/steer"
)

func TestWeb(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "text/html")
		w.Write([]byte("<script>x()</script><p>a &amp; b</p>"))
	}))
	defer srv.Close()
	b := &Body{Mem: &memory.Store{Root: t.TempDir()}, Web: true}
	if _, err := b.fetch(context.Background(), "a", srv.URL); err == nil {
		t.Fatal("reached a local address")
	}
	if _, err := b.fetch(context.Background(), "a", "file:///etc/passwd"); err == nil {
		t.Fatal("read a file")
	}
	was := public
	defer func() { public = was }()
	public = func(netip.Addr) bool { return true }
	out, err := b.fetch(context.Background(), "a", srv.URL)
	if err != nil || out != "a & b" {
		t.Fatal(out, err)
	}
	b.Web = false
	if _, err := b.fetch(context.Background(), "a", srv.URL); err == nil {
		t.Fatal("fetched without asking")
	}
}

func TestGrow(t *testing.T) {
	dir := t.TempDir()
	if !Sandboxed(dir) {
		t.Skip("bwrap unavailable")
	}
	hub := &steer.Hub{Save: func(string) error { return nil }}
	mem := &memory.Store{Root: dir}
	os.MkdirAll(mem.Path(""), 0o700)
	b := &Body{Mem: mem, Box: true, Hub: hub}
	ctx := context.Background()
	offer := func(script, test, answer string) error {
		done := make(chan error, 1)
		go func() {
			_, err := b.Do(ctx, "a", "propose_organ", []byte(`{"name":"shout","description":"d","params":"word","script":`+script+`,"test":`+test+`}`))
			done <- err
		}()
		for {
			select {
			case err := <-done:
				return err
			default:
				hub.Line(answer)
			}
		}
	}
	good, test := `"echo \"$ARG_word\" | tr a-z A-Z"`, `"test \"$(ARG_word=hi organ)\" = HI"`
	if err := offer(good, `"true"`, "y"); err == nil || !strings.Contains(err.Error(), "proves nothing") {
		t.Fatal(err)
	}
	if err := offer(`"echo no"`, test, "y"); err == nil {
		t.Fatal("failing organ accepted")
	}
	if err := offer(good, test, "y"); err != nil {
		t.Fatal(err)
	}
	out, err := b.Do(ctx, "a", "shout", []byte(`{"word":"$(touch x) yo"}`))
	if err != nil || out != "$(TOUCH X) YO\n" {
		t.Fatal(out, err)
	}
	if err := offer(`"echo \"$ARG_word\" | tr a-z A-Z; true"`, test, "y"); err != nil {
		t.Fatal(err)
	}
	if err := Rollback(mem, "shout"); err != nil {
		t.Fatal(err)
	}
	if o, _ := load(mem, "shout"); strings.HasSuffix(o.Script, "true") {
		t.Fatal("not rolled back")
	}
	if err := Rollback(mem, "shout"); err != nil {
		t.Fatal(err)
	}
	if _, err := load(mem, "shout"); err == nil {
		t.Fatal("still there")
	}
}
