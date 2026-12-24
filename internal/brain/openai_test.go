package brain

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOpenAI(t *testing.T) {
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent = append(sent, string(b))
		w.Write([]byte(`{"choices":[{"message":{"content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"read","arguments":"{\"path\":\"a\"}"}},{"id":"c2","type":"function","function":{"name":"read","arguments":"{broken"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":100,"completion_tokens":10,"prompt_tokens_details":{"cached_tokens":40}}}`))
	}))
	defer srv.Close()
	o := OpenAI{URL: srv.URL, Model: "m"}
	msgs := []Message{{Role: "user", Content: "go"}}
	r, err := o.Think(context.Background(), "sys", msgs, []Tool{{Name: "read", Schema: json.RawMessage(`{"type":"object"}`)}})
	if err != nil || r.Spent != 70 || len(r.Blocks) != 2 || r.Blocks[0].Name != "read" || !json.Valid(r.Blocks[1].Input) {
		t.Fatal(err, r)
	}
	msgs = append(msgs, Message{Role: "assistant", Content: r.Raw}, Message{Role: "user", Content: []map[string]any{
		{"type": "tool_result", "tool_use_id": "c1", "content": "A"}, {"type": "tool_result", "tool_use_id": "c2", "content": "ERROR: x"}, {"type": "text", "text": "note"}}})
	if _, err := o.Think(context.Background(), "sys", msgs, nil); err != nil {
		t.Fatal(err)
	}
	var req struct{ Messages []struct{ Role string } }
	if err := json.Unmarshal([]byte(sent[1]), &req); err != nil {
		t.Fatal(err)
	}
	var roles []string
	for _, m := range req.Messages {
		roles = append(roles, m.Role)
	}
	if got := strings.Join(roles, " "); got != "system user assistant tool tool user" {
		t.Fatal(got, sent[1])
	}
}
