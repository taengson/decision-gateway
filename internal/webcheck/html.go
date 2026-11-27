package webcheck

import (
	"html"
	"net/url"
	"regexp"
	"strings"
)

type htmlHints struct {
	limited                bool
	root, external, frames int
	scripts                bool
}

var attrPattern = regexp.MustCompile(`(?i)([a-z_:][a-z0-9_.:-]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)

// This bounded scanner extracts hints, not a DOM or a compatibility verdict.
// Comments/raw script text are skipped so embedded strings aren't treated as
// actual links. Nothing from the document is executed or returned to the UI.
func analyzeHTML(body []byte, page *url.URL) (h htmlHints) {
	lower := append([]byte(nil), body...)
	for i, c := range lower {
		if c >= 'A' && c <= 'Z' {
			lower[i] = c + ('a' - 'A')
		}
	}
	source, folded := string(body), string(lower)
	tags := 0
	for i := 0; i < len(source); {
		if tags >= 4096 {
			h.limited = true
			break
		}
		off := strings.IndexByte(source[i:], '<')
		if off < 0 {
			break
		}
		i += off
		if strings.HasPrefix(folded[i:], "<!--") {
			end := strings.Index(folded[i+4:], "-->")
			if end < 0 {
				break
			}
			i += end + 7
			continue
		}
		start := i + 1
		end := start
		for end < len(source) && ((folded[end] >= 'a' && folded[end] <= 'z') || (folded[end] >= '0' && folded[end] <= '9')) {
			end++
		}
		if start == end {
			i++
			continue
		}
		name := folded[start:end]
		j := end
		var quote byte
		for ; j < len(source); j++ {
			c := source[j]
			if quote != 0 {
				if c == quote {
					quote = 0
				}
			} else if c == '\'' || c == '"' {
				quote = c
			} else if c == '>' {
				break
			}
		}
		if j == len(source) {
			break
		}
		tags++
		if j-end > 8192 {
			h.limited = true
			i = j + 1
			continue
		}
		switch name {
		case "link", "script", "img", "iframe", "frame", "base", "form", "a":
			if name == "script" {
				h.scripts = true
			}
			if name == "iframe" || name == "frame" {
				h.frames++
			}
			for _, match := range attrPattern.FindAllStringSubmatch(source[end:j], 64) {
				key := strings.ToLower(match[1])
				if key != "href" && key != "src" && key != "action" {
					continue
				}
				value := match[2] + match[3] + match[4]
				value = html.UnescapeString(value)
				if strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//") {
					h.root++
				}
				u, err := url.Parse(value)
				if err == nil && u.Host != "" {
					dest := page.ResolveReference(u)
					if origin(dest) != origin(page) {
						h.external++
					}
				}
			}
		}
		i = j + 1
		switch name {
		case "script", "style", "textarea", "title":
			if close := strings.Index(folded[i:], "</"+name); close >= 0 {
				i += close
			} else {
				return
			}
		}
	}
	return
}
