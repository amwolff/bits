package widower

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A word is an unbreakable piece of comment text.
type word struct {
	text string
	// width is the number of columns the word takes.
	width int
	// gap is the number of spaces before the word on its original line,
	// or 0 if it started the line. Rewrapped lines separate words by
	// one space.
	gap int
}

// A unit is text wrapped as a whole: a paragraph or a list item paragraph.
type unit struct {
	words []word
	// lines is the number of words on each original line.
	lines []int
	// first and rest are the columns available to the text of the first
	// and of the following lines.
	first, rest int
}

// splitWords splits the lines of a paragraph into words. A string in
// double quotes or backquotes whose spacing matters is one word, spaces
// included. splitWords reports false if the spacing suggests the text
// is aligned by hand: tabs, runs of three or more spaces, or two spaces
// anywhere but after the end of a sentence.
func splitWords(lines []string, gofmtQuotes bool) (words []word, counts []int, ok bool) {
	for _, line := range lines {
		if strings.Contains(line, "\t") {
			return nil, nil, false
		}
		quoted := quotedSpaces(line)
		n, gap := 0, 0
		for i := 0; i < len(line); {
			if line[i] == ' ' && !quoted[i] {
				gap++
				i++
				continue
			}
			j := i
			for j < len(line) && (line[j] != ' ' || quoted[j]) {
				j++
			}
			if n == 0 {
				gap = 0
			} else if prev := words[len(words)-1].text; gap >= 3 || gap == 2 && !strings.ContainsAny(prev[len(prev)-1:], ".!?:") {
				return nil, nil, false
			}
			words = append(words, word{text: line[i:j], width: textWidth(line[i:j], gofmtQuotes), gap: gap})
			n, gap, i = n+1, 0, j
		}
		counts = append(counts, n)
	}
	return words, counts, true
}

// quotedSpaces marks the bytes of line inside strings in double quotes
// or backquotes, closed on the same line, whose spacing matters:
// strings that start or end with a space or hold two in a row, like
// "  - ". A quote opens a string only at the start of the line or after
// a space or an opening bracket, and closes it only before a space,
// punctuation, or the end of the line, so that the ends of strings
// spanning lines pair with nothing.
func quotedSpaces(line string) []bool {
	quoted := make([]bool, len(line))
	for _, q := range []byte{'"', '`'} {
		open := -1
		for i := 0; i < len(line); i++ {
			switch {
			case line[i] != q:
			case open < 0:
				if i == 0 || strings.IndexByte(" ([{", line[i-1]) >= 0 {
					open = i
				}
			case i+1 == len(line) || strings.IndexByte(" .,;:!?)]}", line[i+1]) >= 0:
				if s := line[open+1 : i]; strings.HasPrefix(s, " ") || strings.HasSuffix(s, " ") || strings.Contains(s, "  ") {
					for k := open + 1; k < i; k++ {
						quoted[k] = true
					}
				}
				open = -1
			}
		}
	}
	return quoted
}

// textWidth returns the number of columns s takes. With gofmtQuotes, it
// counts a pair of backquotes or of single quotes as one column, since
// gofmt turns each into a curly quote in doc comments.
func textWidth(s string, gofmtQuotes bool) int {
	w := utf8.RuneCountInString(s)
	if !gofmtQuotes {
		return w
	}
	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "```"):
			// gofmt leaves runs of three or more backquotes alone.
			for i < len(s) && s[i] == '`' {
				i++
			}
		case strings.HasPrefix(s[i:], "``"), strings.HasPrefix(s[i:], "''"):
			w--
			i += 2
		default:
			i++
		}
	}
	return w
}

// wrap returns the number of words on each line of the unit's canonical
// layout: lines filled greedily, and a lone last word moved up to the
// previous line if that line then takes at most overflow more columns
// than are available to it. widow reports whether the last word was
// moved up.
//
// No line but the first starts with a word that reads as a list marker,
// like "-" or "7.", since that would turn the rest of the text into a
// list. Such a word moves down along with the word before it, or stays
// on the line before past its end if that word is all the line has.
func (u unit) wrap(overflow int) (counts []int, widow bool) {
	ws := u.words
	if len(ws) == 0 {
		return nil, false
	}
	start, avail, width := 0, u.first, ws[0].width
	for i := 1; i < len(ws); i++ {
		if width+1+ws[i].width <= avail {
			width += 1 + ws[i].width
			continue
		}
		b := i
		for b > start+1 && u.marker(b) {
			b--
		}
		if u.marker(b) {
			width += 1 + ws[i].width
			continue
		}
		counts = append(counts, b-start)
		start, avail, width = b, u.rest, lineWidth(ws[b:i+1])
	}
	counts = append(counts, len(ws)-start)

	k := len(counts)
	if k < 2 || counts[k-1] != 1 {
		return counts, false
	}
	prevAvail := u.rest
	if k == 2 {
		prevAvail = u.first
	}
	last := len(ws) - 1
	if lineWidth(ws[last-counts[k-2]:last+1]) > prevAvail+overflow {
		return counts, false
	}
	counts = counts[:k-1]
	counts[k-2]++
	return counts, true
}

// marker reports whether the i-th word would read as a list marker if
// it started a line: a bullet or a number followed by "." or ")", and
// more text.
func (u unit) marker(i int) bool {
	return i+1 < len(u.words) && isList(u.words[i].text+" x")
}

// lineWidth returns the number of columns words take on one line,
// separated by one space.
func lineWidth(words []word) int {
	w := len(words) - 1
	for _, x := range words {
		w += x.width
	}
	return w
}

// origWidth returns the number of columns words take on their original line.
func origWidth(words []word) int {
	w := 0
	for _, x := range words {
		w += x.gap + x.width
	}
	return w
}

// render returns the text of each line of a layout.
func render(words []word, counts []int) []string {
	out := make([]string, 0, len(counts))
	for _, n := range counts {
		texts := make([]string, n)
		for i, w := range words[:n] {
			texts[i] = w.text
		}
		out = append(out, strings.Join(texts, " "))
		words = words[n:]
	}
	return out
}

// verbatim reports whether the lines of a paragraph look like something
// other than prose that must keep its line breaks: separators, tables,
// drawings, or commented-out code.
func verbatim(lines []string) bool {
	return slices.ContainsFunc(lines, func(line string) bool {
		return strings.HasPrefix(line, "|") ||
			!strings.ContainsFunc(line, isAlnum) ||
			strings.ContainsFunc(line, isBoxDrawing) ||
			isCode(line)
	})
}

func isAlnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func isBoxDrawing(r rune) bool { return r >= 0x2500 && r <= 0x257f }

// isCode reports whether line looks like Go code: a statement or
// declaration that is more than a word or two of prose would parse as.
func isCode(line string) bool {
	switch {
	case strings.HasPrefix(line, "}"):
		return true
	case strings.HasSuffix(line, "{"):
		line += "}"
	}
	// Most prose starts with two words, the first not a keyword, which
	// parse as neither statements nor declarations.
	if first, rest, ok := strings.Cut(line, " "); ok && token.IsIdentifier(first) {
		if r, _ := utf8.DecodeRuneInString(rest); unicode.IsLetter(r) || r == '_' {
			return false
		}
	}
	fset := token.NewFileSet()
	if f, err := parser.ParseFile(fset, "", "package p\nfunc _() {\n"+line+"\n}\n", parser.SkipObjectResolution); err == nil {
		return slices.ContainsFunc(f.Decls[0].(*ast.FuncDecl).Body.List, func(s ast.Stmt) bool { return !proseStmt(s) })
	}
	if !startsDecl(line) {
		return false
	}
	f, err := parser.ParseFile(fset, "", "package p\n"+line+"\n", parser.SkipObjectResolution)
	return err == nil && len(f.Decls) > 0
}

// startsDecl reports whether line starts with a keyword that starts a
// top-level declaration.
func startsDecl(line string) bool {
	return slices.ContainsFunc([]string{"const", "func", "import", "type", "var"}, func(kw string) bool {
		return strings.HasPrefix(line, kw)
	})
}

// proseStmt reports whether s is a statement that ordinary prose can
// parse as, such as "word", "trade-off", "and/or", "pkg.Name", "TODO:
// word" or "return".
func proseStmt(s ast.Stmt) bool {
	switch s := s.(type) {
	case *ast.EmptyStmt:
		return true
	case *ast.LabeledStmt:
		return proseStmt(s.Stmt)
	case *ast.BranchStmt:
		return s.Label == nil
	case *ast.ReturnStmt:
		return len(s.Results) == 0
	case *ast.ExprStmt:
		return proseExpr(s.X)
	}
	return false
}

func proseExpr(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.Ident, *ast.BasicLit:
		return true
	case *ast.SelectorExpr:
		return proseExpr(e.X)
	case *ast.BinaryExpr:
		return proseExpr(e.X) && proseExpr(e.Y)
	case *ast.ParenExpr:
		return proseExpr(e.X)
	case *ast.UnaryExpr:
		return proseExpr(e.X)
	case *ast.StarExpr:
		return proseExpr(e.X)
	case *ast.IndexExpr:
		return proseExpr(e.X) && proseExpr(e.Index)
	}
	return false
}
