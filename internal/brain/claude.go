package brain

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"time"

	"threads/internal/limit"
)

type Claude struct{ URL, Key, Model string }

func (c Claude) Think(ctx context.Context, system string, msgs []Message, tools []Tool) (Reply, error) {
	body, err := json.Marshal(map[string]any{
		"model": c.Model, "max_tokens": 16000, "system": system,
		"messages": msgs, "tools": tools,
		"cache_control": map[string]string{"type": "ephemeral"},
	})
	if err != nil {
		return Reply{}, err
	}
	data, h, err := post(ctx, c.URL, body, map[string]string{"x-api-key": c.Key, "anthropic-version": "2023-06-01"})
	if err != nil {
		return Reply{}, err
	}
	return parse(ctx, data, h)
}

func (c Claude) ModelName() string { return c.Model }

// post sends JSON, retrying rate limits and server errors.
func post(ctx context.Context, url string, body []byte, headers map[string]string) ([]byte, http.Header, error) {
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
		if err != nil {
			return nil, nil, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		req.Header.Set("content-type", "application/json")
		res, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
		if err != nil {
			return nil, nil, err
		}
		data, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			return nil, nil, err
		}
		if (res.StatusCode == 429 || res.StatusCode >= 500) && try < 8 {
			d := time.Duration(1<<try) * time.Second
			if s, err := strconv.Atoi(res.Header.Get("retry-after")); err == nil {
				d = time.Duration(s) * time.Second
			}
			log.Printf("API %d, waiting %s", res.StatusCode, d)
			if err := limit.Sleep(ctx, d); err != nil {
				return nil, nil, err
			}
			continue
		}
		if res.StatusCode != 200 {
			return nil, nil, fmt.Errorf("API %d: %s", res.StatusCode, data)
		}
		return data, res.Header, nil
	}
}

func parse(ctx context.Context, data []byte, h http.Header) (Reply, error) {
	var r struct {
		Content []json.RawMessage
		Stop    string `json:"stop_reason"`
		Usage   struct {
			In    int `json:"input_tokens"`
			Out   int `json:"output_tokens"`
			Write int `json:"cache_creation_input_tokens"`
			Read  int `json:"cache_read_input_tokens"`
		}
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return Reply{}, err
	}
	u := r.Usage
	out := Reply{Raw: r.Content, Stop: r.Stop, Spent: u.In + u.Write + u.Out, ContextLen: u.In + u.Write + u.Read + u.Out}
	for _, raw := range r.Content {
		var b Block
		if err := json.Unmarshal(raw, &b); err != nil {
			return Reply{}, err
		}
		out.Blocks = append(out.Blocks, b)
	}
	for _, kind := range []string{"requests", "input-tokens", "output-tokens"} {
		p := "anthropic-ratelimit-" + kind
		left, e1 := strconv.Atoi(h.Get(p + "-remaining"))
		full, e2 := strconv.Atoi(h.Get(p + "-limit"))
		reset, e3 := time.Parse(time.RFC3339, h.Get(p+"-reset"))
		if e1 == nil && e2 == nil && e3 == nil && left < full/20 {
			log.Printf("%s nearly used up, waiting until %s", kind, reset)
			if err := limit.Sleep(ctx, min(time.Until(reset), time.Minute)); err != nil {
				return out, err
			}
		}
	}
	return out, nil
}
