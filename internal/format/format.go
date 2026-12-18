// Package format turns the agent's Markdown into Telegram messages (C5):
// split into parts that fit one message, then convert each part to
// Telegram's HTML subset.
package format

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Limit is the most characters one part may have before conversion. Telegram
// allows 4096 after parsing; the margin leaves room for closing and reopening
// code fences across parts.
const Limit = 3800

var fenceRE = regexp.MustCompile("^\\s*(```+|~~~+)\\s*([A-Za-z0-9_+.#-]*)\\s*$")

// Split cuts text into parts of at most limit runes, at line ends where
// possible. A code block cut in two is closed at the end of one part and
// reopened, with the same language, at the start of the next.
func Split(text string, limit int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if limit < 100 {
		limit = 100
	}
	var parts []string
	var cur strings.Builder
	curLen, headLen := 0, 0 // headLen: the reopened fence at the start of cur
	inFence, mark, lang := false, "", ""
	add := func(s string) {
		cur.WriteString(s)
		cur.WriteByte('\n')
		curLen += utf8.RuneCountInString(s) + 1
	}
	flush := func() {
		if curLen > headLen {
			s := strings.TrimRight(cur.String(), "\n")
			if inFence {
				s += "\n" + mark
			}
			parts = append(parts, strings.TrimSpace(s))
		}
		cur.Reset()
		curLen, headLen = 0, 0
		if inFence {
			add(mark + lang)
			headLen = curLen
		}
	}
	// reserve is the room the closing fence needs while inside a code block
	reserve := func() int {
		if inFence {
			return utf8.RuneCountInString(mark) + 1
		}
		return 0
	}
	for _, line := range strings.Split(text, "\n") {
		m := fenceRE.FindStringSubmatch(line)
		closes := m != nil && inFence && m[2] == "" && strings.HasPrefix(m[1], mark[:3])
		// a hard cut for a line that can never fit in one part
		for {
			max := limit - headLen - reserve() - 1
			r := []rune(line)
			if len(r) <= max || max < 1 {
				break
			}
			if curLen > headLen {
				flush()
				continue
			}
			add(string(r[:max]))
			line = string(r[max:])
			flush()
		}
		need := utf8.RuneCountInString(line) + 1
		res := reserve()
		if closes {
			res = 0 // the closing line is itself the reserved room
		}
		if curLen+need+res > limit && curLen > headLen {
			flush()
		}
		add(line)
		switch {
		case closes:
			inFence = false
		case m != nil && !inFence:
			inFence, mark, lang = true, m[1], m[2]
		}
	}
	flush()
	return parts
}

var (
	headingRE = regexp.MustCompile(`^\s{0,3}#{1,6}\s+(.*?)\s*#*\s*$`)
	bulletRE  = regexp.MustCompile(`^(\s*)[-*+]\s+(.*)$`)
	quoteRE   = regexp.MustCompile(`^\s*>\s?(.*)$`)
	ruleRE    = regexp.MustCompile(`^\s*([-*_])(\s*[-*_]){2,}\s*$`)
	codeRE    = regexp.MustCompile("`([^`\n]+)`")
	linkRE    = regexp.MustCompile(`\[([^\]\n]+)\]\(([^)\s]+)\)`)
	boldRE    = regexp.MustCompile(`\*\*([^*\n]+?)\*\*|__([^_\n]+?)__`)
	italicRE  = regexp.MustCompile(`(^|[^\w*])\*([^*\s][^*\n]*?)\*($|[^\w*])|(^|[^\w])_([^_\s][^_\n]*?)_($|[^\w])`)
	strikeRE  = regexp.MustCompile(`~~([^~\n]+?)~~`)
)

// HTML converts one part of Markdown to Telegram HTML.
func HTML(md string) string {
	var out []string
	lines := strings.Split(md, "\n")
	var quote []string
	flushQuote := func() {
		if len(quote) > 0 {
			out = append(out, "<blockquote>"+strings.Join(quote, "\n")+"</blockquote>")
			quote = nil
		}
	}
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if m := fenceRE.FindStringSubmatch(line); m != nil {
			flushQuote()
			mark, lang := m[1], m[2]
			var code []string
			for i++; i < len(lines); i++ {
				if fm := fenceRE.FindStringSubmatch(lines[i]); fm != nil && fm[2] == "" && strings.HasPrefix(strings.TrimSpace(lines[i]), mark[:3]) {
					break
				}
				code = append(code, lines[i])
			}
			body := html.EscapeString(strings.Join(code, "\n"))
			if lang != "" {
				out = append(out, `<pre><code class="language-`+html.EscapeString(lang)+`">`+body+"</code></pre>")
			} else {
				out = append(out, "<pre>"+body+"</pre>")
			}
			continue
		}
		if m := quoteRE.FindStringSubmatch(line); m != nil {
			quote = append(quote, inline(m[1]))
			continue
		}
		flushQuote()
		switch {
		case ruleRE.MatchString(line):
			out = append(out, "──────────")
		case headingRE.MatchString(line):
			out = append(out, "<b>"+inline(headingRE.FindStringSubmatch(line)[1])+"</b>")
		case bulletRE.MatchString(line):
			m := bulletRE.FindStringSubmatch(line)
			out = append(out, m[1]+"• "+inline(m[2]))
		default:
			out = append(out, inline(line))
		}
	}
	flushQuote()
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// inline converts inline Markdown on one line. Code spans are cut out first
// so nothing inside them is formatted.
func inline(s string) string {
	var spans []string
	s = codeRE.ReplaceAllStringFunc(s, func(m string) string {
		spans = append(spans, "<code>"+html.EscapeString(m[1:len(m)-1])+"</code>")
		return "\x00" + string(rune(len(spans)-1+0xE000)) + "\x00"
	})
	var links []string
	s = linkRE.ReplaceAllStringFunc(s, func(m string) string {
		p := linkRE.FindStringSubmatch(m)
		u := p[2]
		if !(strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "tg://")) {
			return m
		}
		links = append(links, `<a href="`+html.EscapeString(u)+`">`+formatText(html.EscapeString(p[1]))+"</a>")
		return "\x01" + string(rune(len(links)-1+0xE000)) + "\x01"
	})
	s = formatText(html.EscapeString(s))
	for i, l := range links {
		s = strings.Replace(s, "\x01"+string(rune(i+0xE000))+"\x01", l, 1)
	}
	for i, c := range spans {
		s = strings.Replace(s, "\x00"+string(rune(i+0xE000))+"\x00", c, 1)
	}
	return s
}

func formatText(s string) string {
	s = boldRE.ReplaceAllStringFunc(s, func(m string) string {
		p := boldRE.FindStringSubmatch(m)
		return "<b>" + p[1] + p[2] + "</b>"
	})
	s = strikeRE.ReplaceAllString(s, "<s>$1</s>")
	s = italicRE.ReplaceAllStringFunc(s, func(m string) string {
		p := italicRE.FindStringSubmatch(m)
		if p[2] != "" {
			return p[1] + "<i>" + p[2] + "</i>" + p[3]
		}
		return p[4] + "<i>" + p[5] + "</i>" + p[6]
	})
	return s
}

// Plain is the fallback when Telegram rejects the HTML: the Markdown as written.
func Plain(md string) string { return strings.TrimSpace(md) }
