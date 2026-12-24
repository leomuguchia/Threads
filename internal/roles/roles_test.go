package roles

import "testing"

func TestModes(t *testing.T) {
	for _, k := range [][3]string{{"a", "", "claude"}, {"", "d", "deepseek"}, {"a", "d", "claude"}} {
		t.Setenv("ANTHROPIC_API_KEY", k[0])
		t.Setenv("DEEPSEEK_API_KEY", k[1])
		c, err := Load("none")
		if err != nil || c.Roles["lead"].Provider != k[2] {
			t.Fatal(k, c.Roles["lead"], err)
		}
		for r := range c.Roles {
			if _, err := c.Brain(r, false); err != nil {
				t.Fatal(k, err)
			}
		}
	}
	t.Setenv("OLLAMA_API_KEY", "")
	if c := Demo(""); c.Roles["worker"].Model != "qwen3:4b" {
		t.Fatal(c)
	}
}
