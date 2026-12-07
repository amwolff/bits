// Package widower defines an analyzer that reports // comments that are
// not wrapped to a fixed width, and suggests rewrapping them. See
// README.md for the rules.
package widower

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
)

// Settings configures the analyzer.
type Settings struct {
	// LineLength is the number of columns comment lines are wrapped at.
	LineLength int `json:"line-length"`
	// TabWidth is the number of columns a tab counts as.
	TabWidth int `json:"tab-width"`
	// MaxOverflow is the number of columns past LineLength a line may
	// take when it absorbs the last word of its paragraph, so that the
	// word is not left alone on the last line. Zero keeps every line
	// within LineLength.
	MaxOverflow int `json:"max-overflow"`
}

// DefaultSettings returns the settings the analyzer uses unless told otherwise.
func DefaultSettings() Settings {
	return Settings{LineLength: 72, TabWidth: 4, MaxOverflow: 45}
}

// Validate reports whether the settings are usable.
func (s Settings) Validate() error {
	var errs []error
	if s.LineLength < 1 {
		errs = append(errs, fmt.Errorf("line-length must be positive, got %d", s.LineLength))
	}
	if s.TabWidth < 1 {
		errs = append(errs, fmt.Errorf("tab-width must be positive, got %d", s.TabWidth))
	}
	if s.MaxOverflow < 0 {
		errs = append(errs, fmt.Errorf("max-overflow must not be negative, got %d", s.MaxOverflow))
	}
	return errors.Join(errs...)
}

// Analyzer reports comments that are not wrapped, using the default
// settings unless its flags change them.
var Analyzer = NewAnalyzer(DefaultSettings())

// NewAnalyzer returns an analyzer that uses s, unless its flags change it.
func NewAnalyzer(s Settings) *analysis.Analyzer {
	c := &checker{s: s}
	a := &analysis.Analyzer{
		Name: "widower",
		Doc:  doc,
		URL:  "https://github.com/amwolff/bits/tree/main/widower",
		Run:  c.run,
	}
	a.Flags.IntVar(&c.s.LineLength, "line-length", s.LineLength, "number of columns comment lines are wrapped at")
	a.Flags.IntVar(&c.s.TabWidth, "tab-width", s.TabWidth, "number of columns a tab counts as")
	a.Flags.IntVar(&c.s.MaxOverflow, "max-overflow", s.MaxOverflow, "number of columns past line-length a line may take to keep the last word of its paragraph company")
	return a
}

const doc = `report // comments that are not wrapped to a fixed width

Every paragraph and list item of a // comment must be filled greedily:
each line holds as many words as fit within the line length. Rather than
be left alone on the last line, the last word joins the line above if
that line then takes at most the maximum overflow more columns. Lists
are laid out the way gofmt lays them out in doc comments. For what is
left alone, see https://github.com/amwolff/bits/tree/main/widower.`

type checker struct {
	s Settings
}

func (c *checker) run(pass *analysis.Pass) (any, error) {
	if err := c.s.Validate(); err != nil {
		return nil, err
	}
	for _, f := range pass.Files {
		if ast.IsGenerated(f) {
			continue
		}
		tf := pass.Fset.File(f.Pos())
		if tf == nil {
			continue
		}
		src, err := readFile(pass, tf.Name())
		if err != nil || len(src) != tf.Size() {
			continue // not the file that was parsed, e.g. cgo output
		}
		fc := &fileChecker{
			pass: pass,
			s:    c.s,
			tf:   tf,
			src:  src,
			test: strings.HasSuffix(tf.Name(), "_test.go"),
		}
		fc.check(f)
	}
	return nil, nil
}

func readFile(pass *analysis.Pass, name string) ([]byte, error) {
	if pass.ReadFile != nil {
		return pass.ReadFile(name)
	}
	return os.ReadFile(name) //nolint:gosec // the file being analyzed
}

type fileChecker struct {
	pass *analysis.Pass
	s    Settings
	tf   *token.File
	src  []byte
	test bool
}

// outputRE matches the comment that starts the expected output of an
// example, the way the testing package does.
var outputRE = regexp.MustCompile(`(?i)^[[:space:]]*(unordered )?output:`)

// A commentLine is a // comment on its own line.
type commentLine struct {
	// start and end are the offsets of the comment's "//" and of the
	// end of its line, excluding any "\r".
	start, end int
	// indent is the source text before the "//".
	indent string
	// text is the comment text after the "//".
	text string
}

func (fc *fileChecker) check(f *ast.File) {
	// gofmt reformats doc comments: the comments that start at column 1
	// and directly precede a top-level declaration or the package clause.
	docs := map[*ast.CommentGroup]bool{f.Doc: true}
	skip := make(map[*ast.CommentGroup]bool)
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			docs[d.Doc] = true
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				skip[d.Doc] = true // may be a cgo preamble
			} else {
				docs[d.Doc] = true
			}
		}
	}

	header := fileHeader(f)
	for _, g := range f.Comments {
		if g == header || skip[g] || ignored(g) {
			continue
		}
		var run []commentLine
		flush := func() {
			if len(run) > 0 {
				fc.checkRun(run, docs[g] && run[0].indent == "")
			}
			run = nil
		}
		for _, c := range g.List {
			l, ok := fc.line(c)
			if !ok {
				flush() // a /* */ comment or a trailing comment
				continue
			}
			if fc.test && outputRE.MatchString(l.text) {
				break // the rest of the group is the output of an example
			}
			if !isProse(l.text) {
				flush() // a directive
				continue
			}
			if len(run) > 0 && l.indent != run[0].indent {
				flush()
			}
			run = append(run, l)
		}
		flush()
	}
}

// fileHeader returns the comment that opens f, which typically holds a
// license, unless it is the package doc: the first comment group before
// the package clause that has any text, unlike //go:build and other directives.
func fileHeader(f *ast.File) *ast.CommentGroup {
	for _, g := range f.Comments {
		if g.Pos() > f.Package {
			break
		}
		if slices.ContainsFunc(g.List, hasText) {
			if g == f.Doc {
				return nil
			}
			return g
		}
	}
	return nil
}

// hasText reports whether c is a /* */ comment or a // comment with
// text other than a directive.
func hasText(c *ast.Comment) bool {
	text, ok := strings.CutPrefix(c.Text, "//")
	return !ok || strings.TrimSpace(text) != "" && isProse(text)
}

// ignored reports whether g has a //widower:ignore directive.
func ignored(g *ast.CommentGroup) bool {
	return slices.ContainsFunc(g.List, func(c *ast.Comment) bool {
		return strings.TrimRight(c.Text, " \t") == "//widower:ignore"
	})
}

// isProse reports whether text, which follows "//", can be part of a
// paragraph rather than being a directive like //go:generate, //nolint
// or // +build.
func isProse(text string) bool {
	return text == "" || indented(text) && !strings.HasPrefix(text, " +build")
}

// line returns c as a comment line, or false if it is a /* */ comment
// or follows code on its line.
func (fc *fileChecker) line(c *ast.Comment) (commentLine, bool) {
	if !strings.HasPrefix(c.Text, "//") {
		return commentLine{}, false
	}
	start := fc.tf.Offset(c.Slash)
	indent := fc.src[bytes.LastIndexByte(fc.src[:start], '\n')+1 : start]
	if len(bytes.TrimLeft(indent, " \t")) > 0 {
		return commentLine{}, false
	}
	end := bytes.IndexByte(fc.src[start:], '\n')
	if end < 0 {
		end = len(fc.src)
	} else {
		end += start
	}
	if end > start && fc.src[end-1] == '\r' {
		end--
	}
	return commentLine{
		start:  start,
		end:    end,
		indent: string(indent),
		text:   string(fc.src[start+2 : end]),
	}, true
}

// width returns the number of columns s takes.
func (fc *fileChecker) width(s string) int {
	w := 0
	for _, r := range s {
		if r == '\t' {
			w += fc.s.TabWidth
		} else {
			w++
		}
	}
	return w
}

// checkRun checks consecutive // comment lines with the same
// indentation. gofmtQuotes is set for doc comments, in which gofmt
// turns pairs of quotes into curly quotes.
func (fc *fileChecker) checkRun(lines []commentLine, gofmtQuotes bool) {
	after := make([]string, len(lines))
	for i, l := range lines {
		after[i] = l.text
	}
	texts, lo, hi, allIndented := commentText(after)
	// A comment indented as a whole is preformatted text, which gofmt
	// would only take for paragraphs and lists because nothing in it is
	// less indented.
	if lo == hi || allIndented {
		return
	}
	rc := &runChecker{
		fileChecker: fc,
		lines:       lines[lo:hi],
		texts:       texts,
		blocks:      parseSpans(texts),
		avail:       fc.s.LineLength - fc.width(lines[0].indent) - len("// "),
		gofmtQuotes: gofmtQuotes,
	}
	rc.check()
}

// A runChecker checks consecutive // comment lines with the same indentation.
type runChecker struct {
	*fileChecker
	lines []commentLine
	// texts holds the text of each line the way go/doc/comment reads
	// it, and blocks the spans it parses it into.
	texts  []string
	blocks []span
	// avail is the number of columns after the indentation and "// ".
	avail       int
	gofmtQuotes bool
}

func (rc *runChecker) check() {
	// gofmt takes unindented list items for paragraph text unless an
	// indented line follows them. They are lists all the same, split
	// off into spans of their own, when they start a paragraph, follow
	// a line ending in a colon, or come at least two in a row.
	var spans []span
	for _, s := range rc.blocks {
		if s.kind == spanPara {
			if m := s.start + unindentedListAt(rc.texts[s.start:s.end]); m < s.end {
				if m > s.start {
					spans = append(spans, span{s.start, m, spanPara})
				}
				spans = append(spans, span{m, s.end, spanUnindentedList})
				continue
			}
		}
		spans = append(spans, s)
	}

	// Once indented, such a list joins any indented text it is
	// separated from by blank lines only. Indent them in a copy, and
	// let the parser say what they join.
	conv := slices.Clone(rc.texts)
	for _, s := range spans {
		if s.kind == spanUnindentedList {
			for i := s.start; i < s.end; i++ {
				conv[i] = "  " + conv[i]
			}
		}
	}
	for _, g := range parseSpans(conv) {
		var in []span // the spans g is made of
		for _, s := range spans {
			if s.start >= g.start && s.end <= g.end {
				in = append(in, s)
			}
		}
		if g.kind == spanList && rc.checkJoined(g, conv, in) {
			continue
		}
		for _, s := range in {
			switch s.kind {
			case spanPara:
				rc.checkPara(s)
			case spanList:
				rc.reportList(rc.layoutList(s, rc.texts))
			}
		}
	}
}

// unindentedListAt returns the index of the first line of a paragraph
// that starts a list, or len(lines) if none does.
func unindentedListAt(lines []string) int {
	for i, line := range lines {
		num, _, ok := listMarker(line)
		if !ok {
			continue
		}
		if i == 0 || strings.HasSuffix(lines[i-1], ":") {
			return i
		}
		for _, next := range lines[i+1:] {
			if n, _, ok := listMarker(next); ok && (n != "") == (num != "") {
				return i
			}
		}
	}
	return len(lines)
}

// checkJoined checks list g of conv, made of the spans in, once the
// unindented lists among them are indented. They are indented only if
// one of them needs rewrapping and if that keeps every item as it was;
// g is then laid out as a whole. It reports whether it did that.
func (rc *runChecker) checkJoined(g span, conv []string, in []span) bool {
	var (
		want []listItem
		need bool
	)
	for _, s := range in {
		switch s.kind {
		case spanUnindentedList:
			l := rc.layoutList(s, rc.texts)
			if l == nil {
				return false
			}
			need = need || l.msg != ""
		case spanList:
		default:
			return false
		}
		items, _ := parseList(rc.texts[s.start:s.end])
		want = append(want, items...)
	}
	if got, _ := parseList(conv[g.start:g.end]); !need || !sameItems(got, want) {
		return false
	}
	l := rc.layoutList(g, conv)
	if l == nil {
		return false
	}
	rc.reportList(l)
	return true
}

func sameItems(a, b []listItem) bool {
	return slices.EqualFunc(a, b, func(x, y listItem) bool {
		return x.num == y.num && slices.EqualFunc(x.paras, y.paras, func(p, q listPara) bool {
			return slices.Equal(p.lines, q.lines)
		})
	})
}

// A filling is a paragraph filled the way it should be.
type filling struct {
	words []word
	// want is the number of words each line should hold.
	want []int
	// at is the first line not filled the way it should be and msg says
	// why; msg is empty if every line is.
	at  int
	msg string
}

// fill fills the paragraph made of the given lines, with first and rest
// columns available to the text of its first and following lines. It
// returns nil if there is no room or the text is aligned by hand.
func (rc *runChecker) fill(lines []string, first, rest int) *filling {
	if first < 1 {
		return nil
	}
	words, counts, ok := splitWords(lines, rc.gofmtQuotes)
	if !ok {
		return nil
	}
	u := unit{words: words, lines: counts, first: first, rest: rest}
	want, widow := u.wrap(rc.s.MaxOverflow)
	at, msg := rc.compare(u, want, widow)
	return &filling{words: words, want: want, at: at, msg: msg}
}

// checkPara checks paragraph s.
func (rc *runChecker) checkPara(s span) {
	texts := rc.texts[s.start:s.end]
	f := rc.fill(texts, rc.avail, rc.avail)
	if f == nil || f.msg == "" || verbatim(texts) || isLinkDefs(texts) {
		return
	}
	out := render(f.words, f.want)
	if !rc.sameBlocks(s, out) {
		return // rewrapping would change what gofmt takes the text for
	}
	rc.report(rc.lines[s.start:s.end], f.at, f.msg, out)
}

// sameBlocks reports whether replacing the lines of paragraph s with
// out leaves the blocks gofmt finds as they were, but for the
// paragraph's length.
func (rc *runChecker) sameBlocks(s span, out []string) bool {
	texts := slices.Concat(rc.texts[:s.start], out, rc.texts[s.end:])
	blocks := parseSpans(texts)
	if len(blocks) != len(rc.blocks) {
		return false
	}
	delta := len(out) - (s.end - s.start)
	for i, b := range rc.blocks {
		if b.start >= s.end {
			b.start += delta
		}
		if b.end > s.start {
			b.end += delta
		}
		if blocks[i] != b || b.kind == spanPara && b.start <= s.start && s.start < b.end && isLinkDefs(texts[b.start:b.end]) {
			return false
		}
	}
	return true
}

// listLayout is a list laid out the way gofmt lays out lists: a bullet
// item starts with "  - ", a numbered one with " N. ", and any other
// line of an item is indented by four spaces.
type listLayout struct {
	lines []commentLine
	// out is the text of each line, following its "//".
	out []string
	// at is the first line not wrapped the way it should be and msg
	// says why; msg is empty if every line is.
	at  int
	msg string
}

// layoutList lays out list s of texts. It returns nil if the list is to
// be left alone.
func (rc *runChecker) layoutList(s span, texts []string) *listLayout {
	const indent = "    "
	items, loose := parseList(texts[s.start:s.end])
	l := &listLayout{lines: rc.lines[s.start:s.end]}
	for i, it := range items {
		if i > 0 && loose {
			l.out = append(l.out, "")
		}
		marker := "  - "
		if it.num != "" {
			marker = " " + it.num + ". "
		}
		for j, p := range it.paras {
			first := rc.avail - len(indent)
			if j == 0 {
				first = rc.avail - len(marker)
			}
			if verbatim(p.lines) || isLinkDefs(p.lines) {
				return nil
			}
			f := rc.fill(p.lines, first, rc.avail-len(indent))
			if f == nil {
				return nil
			}
			if l.msg == "" && f.msg != "" {
				l.at, l.msg = p.start+f.at, f.msg
			}
			if j > 0 {
				l.out = append(l.out, "")
			}
			for k, t := range render(f.words, f.want) {
				if j == 0 && k == 0 {
					l.out = append(l.out, marker+t)
				} else {
					l.out = append(l.out, indent+t)
				}
			}
		}
	}
	return l
}

// reportList reports a list that is not laid out the way it should be.
func (fc *fileChecker) reportList(l *listLayout) {
	if l == nil {
		return
	}
	at, msg := l.at, l.msg
	if msg == "" {
		if at = layoutDiff(l.lines, l.out); at < 0 {
			return
		}
		msg = "comment list is not laid out the way gofmt lays out lists"
	}
	fc.report(l.lines, at, msg, l.out)
}

// layoutDiff returns the first of lines whose text differs from the
// corresponding one of out, ignoring trailing space, or -1 if none does.
func layoutDiff(lines []commentLine, out []string) int {
	for i, l := range lines {
		want := ""
		if i < len(out) && out[i] != "" {
			want = " " + out[i]
		}
		if i >= len(out) || strings.TrimRight(l.text, " \t") != want {
			return i
		}
	}
	if len(out) > len(lines) {
		return len(lines) - 1
	}
	return -1
}

// compare compares the lines of a unit with the layout it should have.
// If they differ, it returns the first line that does and why. Lines
// with the words they should have are fine as long as they fit, even if
// they are wider than they would be with one space between words.
func (fc *fileChecker) compare(u unit, want []int, widow bool) (at int, msg string) {
	got, words := u.lines, u.words
	for i := 0; i < len(got) && i < len(want); i++ {
		avail := u.rest
		if i == 0 {
			avail = u.first
		}
		switch {
		case got[i] >= want[i] && origWidth(words[:got[i]]) > max(avail, lineWidth(words[:want[i]])):
			return i, fmt.Sprintf("comment line is longer than %d columns", fc.s.LineLength)
		case got[i] > want[i]:
			return i, "comment line should end earlier: the next line would start with a list marker"
		case got[i] < want[i] && widow && i == len(want)-1 && got[i] == want[i]-1:
			return i + 1, "comment line holds only the last word of its paragraph, which fits on the line above"
		case got[i] < want[i] && lineWidth(words[:got[i]+1]) <= avail:
			return i, fmt.Sprintf("comment line has room for the next word within %d columns", fc.s.LineLength)
		case got[i] < want[i]:
			return i, "comment line should hold the next word: the next line would start with a list marker"
		}
		words = words[got[i]:]
	}
	return 0, ""
}

// report reports line at of lines and suggests replacing lines with
// out, the text of each following its "//".
func (fc *fileChecker) report(lines []commentLine, at int, msg string, out []string) {
	nl := "\n"
	if bytes.HasPrefix(fc.src[lines[0].end:], []byte("\r\n")) {
		nl = "\r\n"
	}
	var b strings.Builder
	for i, t := range out {
		if i > 0 {
			b.WriteString(nl)
			b.WriteString(lines[0].indent)
		}
		b.WriteString("//")
		if t != "" {
			b.WriteString(" ")
			b.WriteString(t)
		}
	}
	fc.pass.Report(analysis.Diagnostic{
		Pos:     fc.tf.Pos(lines[at].start),
		End:     fc.tf.Pos(lines[at].end),
		Message: msg,
		SuggestedFixes: []analysis.SuggestedFix{{
			Message: "Rewrap the comment",
			TextEdits: []analysis.TextEdit{{
				Pos:     fc.tf.Pos(lines[0].start),
				End:     fc.tf.Pos(lines[len(lines)-1].end),
				NewText: []byte(b.String()),
			}},
		}},
	})
}
