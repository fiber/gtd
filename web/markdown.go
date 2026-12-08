package web

import (
	"bytes"
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	goldhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"github.com/fiber/gtd/core"
)

// Links and images that point into gtd are written relative to the page's
// <base href> (the app's path prefix), so the HTML works wherever gtd is mounted.
//
// Markdown is rendered on the server with goldmark: CommonMark plus GFM
// tables, task lists, strikethrough and autolinks (SPEC §3.1). Raw HTML in
// the source is dropped and dangerous URLs are emptied (goldmark's safe
// mode). gtd's text tokens (SPEC §3.3) are an inline extension. An image
// that points to another site becomes a link: the page never loads anything
// from elsewhere.

// tokens resolves gtd's text tokens for one viewer.
type tokens struct {
	// link returns the title and state of an item the viewer may see.
	link func(id string) (title, state string, ok bool)
	// att returns the name and MIME type of an attachment of the rendered item.
	att func(sha string) (name, mime string, ok bool)
	// user returns the display name of a participant.
	user        func(id string) (name string, ok bool)
	unavailable string // localized "unavailable item"
	// doc finds the note a synced document's path stands for (tracked
	// documents, "gtdtool docs sync"), if the viewer has exactly one such.
	doc func(path string) (id, title string, ok bool)
}

var tokensKey = parser.NewContextKey()

var markdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(
		parser.WithInlineParsers(util.Prioritized(tokenParser{}, 100)), // before links (200)
		parser.WithASTTransformers(util.Prioritized(linkTransformer{}, 500)),
	),
	goldmark.WithRendererOptions(
		goldhtml.WithHardWraps(), // a line break in a note is a line break
		renderer.WithNodeRenderers(util.Prioritized(tokenRenderer{}, 100)),
	),
)

// anchorsKey asks for an id on every top-level block ("b0", "b1", …), so
// that a search hit can open a note at the passage that matched (blockOf).
// Only an item's own body gets them: a page shows one body, and ids must be
// unique on it.
var anchorsKey = parser.NewContextKey()

// renderBody renders an item's body with an anchor on every block.
func renderBody(src string, tk tokens) string { return render(src, tk, true) }

// renderMarkdown returns sanitized HTML for a Markdown text.
func renderMarkdown(src string, tk tokens) string { return render(src, tk, false) }

// blockOf says in which top-level block of a Markdown text a byte offset
// lies: the number renderBody gave that block. A block that is rendered
// without an id (code, raw HTML) counts as part of the one before.
func blockOf(src string, offset int) int {
	ctx := parser.NewContext()
	ctx.Set(tokensKey, tokens{})
	doc := markdown.Parser().Parse(text.NewReader([]byte(src)), parser.WithContext(ctx))
	block, i := 0, 0
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		if at, ok := firstLine(n); ok && at <= offset && anchored(n) {
			block = i
		}
		i++
	}
	return block
}

// anchored says whether goldmark writes a block's attributes.
func anchored(n ast.Node) bool {
	switch n.Kind() {
	case ast.KindFencedCodeBlock, ast.KindCodeBlock, ast.KindHTMLBlock:
		return false
	}
	return true
}

// firstLine is where the first line of text inside a block begins.
func firstLine(n ast.Node) (int, bool) {
	if n.Type() == ast.TypeBlock && n.Lines() != nil && n.Lines().Len() > 0 {
		return n.Lines().At(0).Start, true
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if at, ok := firstLine(c); ok {
			return at, true
		}
	}
	return 0, false
}

func render(src string, tk tokens, anchors bool) string {
	ctx := parser.NewContext()
	ctx.Set(tokensKey, tk)
	if anchors {
		ctx.Set(anchorsKey, true)
	}
	var buf bytes.Buffer
	if err := markdown.Convert([]byte(src), &buf, parser.WithContext(ctx)); err != nil {
		return "<pre>" + html.EscapeString(src) + "</pre>\n"
	}
	return buf.String()
}

// tokenNode is a resolved gtd token. Its HTML is built when it is parsed,
// from escaped values only.
type tokenNode struct {
	ast.BaseInline
	html string
}

var kindToken = ast.NewNodeKind("GtdToken")

func (n *tokenNode) Kind() ast.NodeKind { return kindToken }
func (n *tokenNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{"html": n.html}, nil)
}

var reTokenAt = regexp.MustCompile(`^(?:(!)?\[\[att:([0-9a-f]{64})\]\]|\[\[([0-9A-Za-z_-]{1,40})(?:\|([^\]\n]*))?\]\]|@\[user:([a-z0-9-]{1,64})\]|@\[agent:([^\]\n:]{1,60})\])`)

// reTokenIn is reTokenAt anywhere in a text.
var reTokenIn = regexp.MustCompile(reTokenAt.String()[1:])

// portable returns a text as Markdown to paste elsewhere: gtd's tokens,
// which mean nothing outside, become what the page shows for them: a
// linked item's title (or the label written for it), a file's name, a
// person's name.
func portable(src string, tk tokens) string {
	return reTokenIn.ReplaceAllStringFunc(src, func(tok string) string {
		m := reTokenIn.FindStringSubmatch(tok)
		switch {
		case m[2] != "":
			if tk.att != nil {
				if name, _, ok := tk.att(m[2]); ok {
					return name
				}
			}
			return tk.unavailable
		case m[3] != "":
			if m[4] != "" {
				return m[4]
			}
			if tk.link != nil {
				if title, _, ok := tk.link(m[3]); ok {
					return title
				}
			}
			return tk.unavailable
		}
		if m[6] != "" {
			return "@" + m[6] // an agent goes by the name written
		}
		if tk.user != nil {
			if name, ok := tk.user(m[5]); ok {
				return "@" + name
			}
		}
		return tok
	})
}

// portableItem is an item as Markdown to paste elsewhere: a capture as it
// was written, anything else as its title over its text.
func portableItem(it *core.Item, tk tokens) string {
	body := strings.TrimSpace(portable(it.Body, tk))
	head := it.Title
	if it.Kind == core.KindCapture && it.Original != "" {
		head = strings.TrimSpace(it.Original)
	} else if body != "" {
		head = "# " + head
	}
	if body == "" || body == head {
		return head + "\n"
	}
	return head + "\n\n" + body + "\n"
}

type tokenParser struct{}

func (tokenParser) Trigger() []byte { return []byte{'[', '!', '@'} }

func (tokenParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	line, _ := block.PeekLine()
	m := reTokenAt.FindSubmatch(line)
	if m == nil {
		return nil
	}
	tk, _ := pc.Get(tokensKey).(tokens)
	esc := html.EscapeString
	unavailable := `<span class="chip unavailable">` + esc(tk.unavailable) + `</span>`
	var out string
	switch {
	case len(m[2]) > 0: // attachment
		sha := string(m[2])
		name, mime, ok := "", "", false
		if tk.att != nil {
			name, mime, ok = tk.att(sha)
		}
		switch {
		case !ok:
			out = unavailable
		case len(m[1]) > 0 && strings.HasPrefix(mime, "image/") && mime != "image/heic" && mime != "image/heif":
			out = `<img class="att" src="api/v1/att/` + sha + `" alt="` + esc(name) + `" loading="lazy">`
		default:
			out = `<a class="chip file" href="api/v1/att/` + sha + `" download="` + esc(name) + `">` + esc(name) + `</a>`
		}
	case len(m[3]) > 0: // item link
		id := string(m[3])
		title, state, ok := "", "", false
		if tk.link != nil {
			title, state, ok = tk.link(id)
		}
		if !ok {
			out = unavailable
			break
		}
		if len(m[4]) > 0 {
			title = string(m[4])
		}
		out = `<a class="chip link" data-state="` + esc(state) + `" href="i/` + esc(id) + `">` + esc(title) + `</a>`
	case len(m[6]) > 0: // a question to an agent
		out = `<span class="chip mention agent">` + esc(string(m[6])) + `</span>`
	default: // mention
		if tk.user == nil {
			return nil
		}
		name, ok := tk.user(string(m[5]))
		if !ok {
			return nil // an unknown @[user:…] stays plain text
		}
		out = `<span class="chip mention">` + esc(name) + `</span>`
	}
	block.Advance(len(m[0]))
	return &tokenNode{html: out}
}

type tokenRenderer struct{}

func (tokenRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindToken, func(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			w.WriteString(n.(*tokenNode).html)
		}
		return ast.WalkContinue, nil
	})
}

// linkTransformer opens external links in a new tab without a referrer, and
// turns images into links to them.
type linkTransformer struct{}

func (linkTransformer) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	if on, _ := pc.Get(anchorsKey).(bool); on {
		i := 0
		for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
			n.SetAttributeString("id", []byte("b"+strconv.Itoa(i)))
			i++
		}
	}
	var images []*ast.Image
	var paths []*ast.CodeSpan
	tk, _ := pc.Get(tokensKey).(tokens)
	ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch x := n.(type) {
		case *ast.CodeSpan:
			if _, inLink := x.Parent().(*ast.Link); tk.doc != nil && !inLink {
				paths = append(paths, x)
			}
		case *ast.Image:
			images = append(images, x)
		case *ast.Link:
			external(x, x.Destination)
		case *ast.AutoLink:
			external(x, []byte("http"))
		}
		return ast.WalkContinue, nil
	})
	// A file path written as code that names one of the viewer's synced
	// documents opens that note: an agent's "full text: reviews/x.md" is then
	// one click away. Anything else stays code.
	for _, c := range paths {
		var b strings.Builder
		for t := c.FirstChild(); t != nil; t = t.NextSibling() {
			if seg, ok := t.(*ast.Text); ok {
				b.Write(seg.Segment.Value(reader.Source()))
			}
		}
		path := strings.TrimSpace(b.String())
		if !docPath(path) {
			continue
		}
		if id, title, ok := tk.doc(path); ok {
			esc := html.EscapeString
			c.Parent().ReplaceChild(c.Parent(), c, &tokenNode{html: `<a class="doc-link" href="i/` + esc(id) + `" title="` + esc(title) + `"><code>` + esc(path) + `</code></a>`})
		}
	}
	for _, img := range images {
		link := ast.NewLink()
		link.Destination, link.Title = img.Destination, img.Title
		for c := img.FirstChild(); c != nil; {
			next := c.NextSibling()
			link.AppendChild(link, c)
			c = next
		}
		external(link, link.Destination)
		img.Parent().ReplaceChild(img.Parent(), img, link)
	}
}

// docPath says whether a code span could be the path of a document: one
// word that ends like a text file.
func docPath(s string) bool {
	if len(s) < 4 || len(s) > 300 || strings.ContainsAny(s, " \t\n<>\"'`") {
		return false
	}
	for _, ext := range []string{".md", ".markdown", ".txt"} {
		if strings.HasSuffix(strings.ToLower(s), ext) {
			return true
		}
	}
	return false
}

func external(n ast.Node, dest []byte) {
	if bytes.HasPrefix(dest, []byte("/")) && !bytes.HasPrefix(dest, []byte("//")) || bytes.HasPrefix(dest, []byte("#")) {
		return // a link inside gtd
	}
	n.SetAttributeString("target", []byte("_blank"))
	n.SetAttributeString("rel", []byte("noopener noreferrer"))
}
