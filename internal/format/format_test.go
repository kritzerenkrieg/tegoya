package format

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestHTML(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"plain & <tag>", "plain &amp; &lt;tag&gt;"},
		{"**bold** and __also__", "<b>bold</b> and <b>also</b>"},
		{"*it* and _it_ but snake_case_name and 2*3*4", "<i>it</i> and <i>it</i> but snake_case_name and 2*3*4"},
		{"~~gone~~", "<s>gone</s>"},
		{"run `rm -rf **x**` <now>", "run <code>rm -rf **x**</code> &lt;now&gt;"},
		{"[docs](https://example.com/a?b=1&c=2)", `<a href="https://example.com/a?b=1&amp;c=2">docs</a>`},
		{"[local](file:///etc/passwd)", "[local](file:///etc/passwd)"},
		{"# Title\n## Sub **x**", "<b>Title</b>\n<b>Sub <b>x</b></b>"},
		{"- one\n  * two", "• one\n  • two"},
		{"> quoted\n> more\nafter", "<blockquote>quoted\nmore</blockquote>\nafter"},
		{"```go\nif a < b && c {}\n```", `<pre><code class="language-go">if a &lt; b &amp;&amp; c {}</code></pre>`},
		{"```\n**not bold**\n```", "<pre>**not bold**</pre>"},
		{"```sh\nunclosed", `<pre><code class="language-sh">unclosed</code></pre>`},
		{"---", "──────────"},
	} {
		if got := HTML(c.in); got != c.want {
			t.Errorf("HTML(%q)\n got %q\nwant %q", c.in, got, c.want)
		}
	}
}

func TestSplitShort(t *testing.T) {
	if p := Split("  hello  ", 100); len(p) != 1 || p[0] != "hello" {
		t.Fatalf("%q", p)
	}
	if p := Split(" \n ", 100); p != nil {
		t.Fatalf("%q", p)
	}
}

func checkParts(t *testing.T, parts []string, limit int) {
	t.Helper()
	for i, p := range parts {
		if n := utf8.RuneCountInString(p); n > limit {
			t.Errorf("part %d has %d runes > %d", i, n, limit)
		}
		if strings.Count(p, "```")%2 != 0 {
			t.Errorf("part %d has an unbalanced fence:\n%s", i, p)
		}
	}
}

func TestSplitLines(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 300; i++ {
		b.WriteString("line number with some words in it\n")
	}
	parts := Split(b.String(), 1000)
	checkParts(t, parts, 1000)
	if len(parts) < 10 {
		t.Fatalf("%d parts", len(parts))
	}
	if got := strings.Join(parts, "\n"); got != strings.TrimSpace(b.String()) {
		t.Fatal("joined parts differ from the input")
	}
}

func TestSplitInsideCodeBlock(t *testing.T) {
	text := "intro\n```python\n" + strings.Repeat("print('x')\n", 200) + "```\noutro"
	parts := Split(text, 500)
	checkParts(t, parts, 500)
	for i, p := range parts[1:] {
		if strings.Contains(p, "print") && !strings.HasPrefix(p, "```python") {
			t.Errorf("part %d does not reopen the fence: %.40q", i+1, p)
		}
	}
	if !strings.HasSuffix(parts[len(parts)-1], "outro") {
		t.Fatal("lost the text after the code block")
	}
}

func TestSplitHugeLine(t *testing.T) {
	parts := Split(strings.Repeat("é", 2500), 1000)
	checkParts(t, parts, 1000)
	if len(parts) != 3 || utf8.RuneCountInString(strings.Join(parts, "")) != 2500 {
		t.Fatalf("%d parts", len(parts))
	}
}

// The recorded long answer splits into parts that each fit one message.
func TestSplitRecordedLongAnswer(t *testing.T) {
	b, err := os.ReadFile("../../testdata/streamjson/long-answer.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	var text string
	for _, l := range strings.Split(string(b), "\n") {
		var e struct{ Type, Result string }
		if json.Unmarshal([]byte(l), &e) == nil && e.Type == "result" {
			text = e.Result
		}
	}
	parts := Split(text, Limit)
	checkParts(t, parts, Limit)
	if len(parts) < 2 {
		t.Fatalf("%d parts for %d bytes", len(parts), len(text))
	}
	for _, p := range parts {
		if len([]rune(HTML(p))) > 4096 {
			t.Fatal("converted part exceeds Telegram's limit")
		}
	}
}
