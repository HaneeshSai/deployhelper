package caddycfg

import (
	"fmt"
	"strings"
)

// Entry kinds found at the top level of a Caddyfile.
const (
	KindGlobal  = "global"  // the options block: a lone { ... } at the top
	KindSnippet = "snippet" // (name) { ... }, reusable with `import name`
	KindSite    = "site"    // addresses { ... }
)

// Entry is one top-level block of a Caddyfile, found by scanning the real
// file, whether deployhelper wrote it or a person did.
type Entry struct {
	Kind      string   `json:"kind"`
	Head      string   `json:"head"`      // the text before the opening brace
	Addresses []string `json:"addresses"` // sites only
	Body      string   `json:"body"`      // what is inside the braces
	Raw       string   `json:"raw"`       // the whole block, with the comment lines directly above it
	Managed   bool     `json:"managed"`   // inside deployhelper's marked section
	Braceless bool     `json:"braceless"` // a one-site file without braces; shown but not edited block by block

	// What the site does, read from its directives.
	Upstreams []string `json:"upstreams"` // reverse_proxy targets
	Roots     []string `json:"roots"`     // file_server folders
	Redirects []string `json:"redirects"`
	Features  []string `json:"features"` // proxy, static, redirect, respond, php, ...

	Start int `json:"-"` // byte offsets of Raw within the file
	End   int `json:"-"`
}

// isSpace reports whether b separates Caddyfile tokens.
func isSpace(b byte) bool { return b == ' ' || b == '\t' || b == '\r' || b == '\n' }

// scanBraces walks content and calls onOpen/onClose at each block brace. A brace
// is a block brace only when it stands alone as a token: `{path}` and
// `{$DOMAIN}` are placeholders, and quotes and comments are skipped.
func scanBraces(content string, onOpen, onClose func(i int)) {
	n := len(content)
	for i := 0; i < n; i++ {
		c := content[i]
		prevSpace := i == 0 || isSpace(content[i-1])
		switch {
		case c == '#' && prevSpace:
			for i < n && content[i] != '\n' {
				i++
			}
		case c == '"':
			for i++; i < n && content[i] != '"'; i++ {
				if content[i] == '\\' {
					i++
				}
			}
		case c == '`':
			for i++; i < n && content[i] != '`'; i++ {
			}
		case c == '\\' && i+1 < n:
			i++ // an escaped character, e.g. "\{"
		case c == '{' && prevSpace && (i+1 >= n || isSpace(content[i+1])):
			onOpen(i)
		case c == '}' && prevSpace && (i+1 >= n || isSpace(content[i+1])):
			onClose(i)
		}
	}
}

// Parse splits a Caddyfile into its top-level blocks. It never fails on text it
// doesn't understand; Caddy's own validation is the judge of correctness.
func Parse(content string) []Entry {
	type span struct{ open, close int }
	var spans []span
	depth, open := 0, 0
	scanBraces(content,
		func(i int) {
			if depth == 0 {
				open = i
			}
			depth++
		},
		func(i int) {
			if depth == 0 {
				return
			}
			depth--
			if depth == 0 {
				spans = append(spans, span{open, i})
			}
		})

	mbegin, mend := markerRange(content)
	var blocks []Entry
	prevEnd := 0
	for _, sp := range spans {
		// The head starts after the previous block, skipping blank lines and
		// comments that aren't directly attached to this block.
		headStart, rawStart := attachedStart(content, prevEnd, sp.open)
		head := strings.TrimSpace(content[headStart:sp.open])
		end := sp.close + 1
		// Keep the rest of the closing line with the block (a trailing comment).
		b := Entry{
			Head:  head,
			Body:  strings.Trim(content[sp.open+1:sp.close], "\n"),
			Raw:   content[rawStart:end],
			Start: rawStart,
			End:   end,
		}
		switch {
		case head == "":
			b.Kind = KindGlobal
		case strings.HasPrefix(head, "(") && strings.HasSuffix(head, ")"):
			b.Kind = KindSnippet
		default:
			b.Kind = KindSite
			b.Addresses = splitAddresses(head)
		}
		b.Managed = mbegin >= 0 && rawStart >= mbegin && end <= mend
		describe(&b)
		blocks = append(blocks, b)
		prevEnd = end
	}

	// A file that is just `example.com` followed by directives, no braces.
	if rest := content[prevEnd:]; len(spans) == 0 || strings.TrimSpace(stripComments(rest)) != "" {
		if tail := strings.TrimSpace(stripComments(rest)); tail != "" && len(spans) == 0 {
			first, body, _ := strings.Cut(strings.TrimLeft(stripLeadingComments(rest), "\n"), "\n")
			b := Entry{Kind: KindSite, Head: strings.TrimSpace(first), Addresses: splitAddresses(first),
				Body: body, Raw: rest, Start: prevEnd, End: len(content), Braceless: true}
			describe(&b)
			blocks = append(blocks, b)
		}
	}
	return blocks
}

func splitAddresses(head string) []string {
	var out []string
	for _, a := range strings.FieldsFunc(head, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
		if a != "" {
			out = append(out, a)
		}
	}
	return out
}

// markerRange returns the byte range of deployhelper's managed section, or -1.
func markerRange(content string) (int, int) {
	begin, end := -1, -1
	off := 0
	for _, l := range strings.SplitAfter(content, "\n") {
		switch strings.TrimSpace(l) {
		case BeginMarker:
			begin = off
		case EndMarker:
			end = off + len(l)
		}
		off += len(l)
	}
	if begin < 0 || end < begin {
		return -1, -1
	}
	return begin, end
}

// attachedStart finds where a block's text begins after `from`: the head (the
// addresses) starts on the first non-blank, non-comment line; the raw text also
// includes comment lines sitting directly above that line.
func attachedStart(content string, from, open int) (headStart, rawStart int) {
	lines := strings.SplitAfter(content[from:open], "\n")
	offs := make([]int, len(lines))
	o := from
	for i, l := range lines {
		offs[i] = o
		o += len(l)
	}
	first := -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t != "" && !strings.HasPrefix(t, "#") {
			first = i
			break
		}
	}
	if first < 0 {
		return open, open
	}
	headStart, rawStart = offs[first], offs[first]
	for i := first - 1; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(t, "#") || t == BeginMarker || t == EndMarker {
			break
		}
		rawStart = offs[i]
	}
	return headStart, rawStart
}

func stripComments(s string) string {
	var b strings.Builder
	for _, l := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "#") {
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

func stripLeadingComments(s string) string {
	lines := strings.Split(s, "\n")
	for len(lines) > 0 {
		t := strings.TrimSpace(lines[0])
		if t == "" || strings.HasPrefix(t, "#") {
			lines = lines[1:]
			continue
		}
		break
	}
	return strings.Join(lines, "\n")
}

// describe fills in what a site does by reading its directives.
func describe(b *Entry) {
	if b.Kind != KindSite {
		return
	}
	add := func(list *[]string, v string) {
		for _, x := range *list {
			if x == v {
				return
			}
		}
		*list = append(*list, v)
	}
	feat := func(f string) { add(&b.Features, f) }
	for _, line := range strings.Split(b.Body, "\n") {
		f := strings.Fields(strings.TrimSpace(line))
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		args := f[1:]
		switch f[0] {
		case "reverse_proxy":
			feat("proxy")
			for _, a := range args {
				if a == "{" || strings.HasPrefix(a, "#") {
					break
				}
				// the first argument may be a path matcher, which is not an upstream
				if strings.HasPrefix(a, "/") || strings.HasPrefix(a, "*") || strings.HasPrefix(a, "@") {
					continue
				}
				add(&b.Upstreams, a)
			}
		case "file_server":
			feat("static")
		case "root":
			if len(args) >= 1 {
				add(&b.Roots, args[len(args)-1])
			}
		case "redir":
			feat("redirect")
			for _, a := range args {
				if !strings.HasPrefix(a, "/") || len(args) == 1 {
					add(&b.Redirects, a)
					break
				}
			}
		case "respond":
			feat("respond")
		case "php_fastcgi":
			feat("php")
			for _, a := range args {
				if a == "{" {
					break
				}
				add(&b.Upstreams, a)
			}
		case "handle", "handle_path", "route":
			// nested directives are found on the following lines
		}
	}
	if len(b.Roots) > 0 {
		feat("static")
	}
	if len(b.Features) == 0 && b.Body != "" {
		feat("custom")
	}
}

// ---- editing ----

// Find returns the block whose Raw text is exactly original. It fails when the
// text isn't there (the file changed since it was read) or appears twice.
func Find(content, original string) (Entry, error) {
	var found []Entry
	for _, b := range Parse(content) {
		if b.Raw == original {
			found = append(found, b)
		}
	}
	switch len(found) {
	case 0:
		return Entry{}, fmt.Errorf("that block isn't in the Caddyfile any more; it changed since the page loaded. Reload and try again")
	case 1:
		return found[0], nil
	}
	return Entry{}, fmt.Errorf("that block appears more than once in the Caddyfile; edit the file directly")
}

// ReplaceBlock swaps one block's text for replacement. Managed (deployhelper's)
// blocks are refused: they are regenerated from the apps.
func ReplaceBlock(content, original, replacement string) (string, error) {
	b, err := Find(content, original)
	if err != nil {
		return "", err
	}
	if b.Managed {
		return "", fmt.Errorf("this site is managed by an app and is rewritten from its Publish settings; change it on the app's page")
	}
	if b.Braceless {
		return "", fmt.Errorf("this Caddyfile is a single site written without braces; edit the whole file instead")
	}
	replacement = strings.TrimRight(replacement, "\n") + "\n"
	end := b.End
	if end < len(content) && content[end] == '\n' {
		end++ // the newline that closed the block
	}
	return content[:b.Start] + replacement + content[end:], nil
}

// RemoveBlock deletes one block and the blank line it leaves behind.
func RemoveBlock(content, original string) (string, error) {
	b, err := Find(content, original)
	if err != nil {
		return "", err
	}
	if b.Managed {
		return "", fmt.Errorf("this site is managed by an app; remove it by unpublishing the app")
	}
	if b.Braceless {
		return "", fmt.Errorf("this Caddyfile is a single site written without braces; edit the whole file instead")
	}
	end := b.End
	if end < len(content) && content[end] == '\n' {
		end++
	}
	out := content[:b.Start] + content[end:]
	// collapse the blank lines left where the block was
	for strings.Contains(out, "\n\n\n") {
		out = strings.ReplaceAll(out, "\n\n\n", "\n\n")
	}
	return out, nil
}

// AppendBlock adds a new block at the end of the file, before nothing of
// deployhelper's: it goes after the last block, whether or not that is the
// managed section.
func AppendBlock(content, block string) string {
	block = strings.TrimSpace(block) + "\n"
	if strings.TrimSpace(content) == "" {
		return block
	}
	return strings.TrimRight(content, "\n") + "\n\n" + block
}

// CheckSingleBlock makes sure text is exactly one top-level block, so an edit
// can't smuggle in extra ones or leave the braces unbalanced.
func CheckSingleBlock(text string) error {
	bs := Parse(text)
	if len(bs) != 1 || bs[0].Braceless {
		return fmt.Errorf("write exactly one block, like:  example.com {  …  }  (found %d)", len(bs))
	}
	rest := text[bs[0].End:]
	if strings.TrimSpace(stripComments(rest)) != "" {
		return fmt.Errorf("there is text after the closing brace; a block must end at its closing brace")
	}
	return nil
}
