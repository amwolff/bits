package widower

import (
	"slices"
	"strings"
)

// spanUnindentedList is a span kind of widower's own: list items that
// go/doc/comment takes for paragraph text, since no indented line
// follows them.
const spanUnindentedList = spanPara + 1

// commentText returns the text of comment lines the way go/doc/comment
// reads it, given the text after each "//": without the space that may
// follow "//", without leading and trailing blank lines, which leaves
// lines lo to hi, and without the indentation common to those.
// allIndented reports whether every one of them that is not blank is indented.
func commentText(after []string) (texts []string, lo, hi int, allIndented bool) {
	lines := make([]string, len(after))
	for i, t := range after {
		lines[i] = strings.TrimPrefix(t, " ")
	}
	lo, hi = 0, len(lines)
	for lo < hi && strings.TrimSpace(lines[lo]) == "" {
		lo++
	}
	for hi > lo && strings.TrimSpace(lines[hi-1]) == "" {
		hi--
	}
	allIndented = !slices.ContainsFunc(lines[lo:hi], func(l string) bool {
		return strings.TrimSpace(l) != "" && !indented(l)
	})
	return unindent(lines[lo:hi]), lo, hi, allIndented
}

// listItem is one item of a list span: its marker number ("" for a
// bullet) and its paragraphs.
type listItem struct {
	num   string
	paras []listPara
}

// listPara is a paragraph of a list item: the item's text lines, with
// the list marker and surrounding space removed, and the index of the
// first one within the list span.
type listPara struct {
	start int
	lines []string
}

// parseList splits the lines of a list span into items the way
// (*parseDoc).list in go/doc/comment does, keeping track of lines.
// loose reports whether the span has blank lines, which makes gofmt
// separate every pair of items with one.
func parseList(lines []string) (items []listItem, loose bool) {
	num, _, _ := listMarker(lines[0])
	var cur listPara
	flush := func() {
		if len(items) > 0 && len(cur.lines) > 0 {
			it := &items[len(items)-1]
			it.paras = append(it.paras, cur)
		}
		cur = listPara{}
	}
	for i, line := range lines {
		if n, after, ok := listMarker(line); ok && (n != "") == (num != "") {
			flush()
			items = append(items, listItem{num: n})
			line = after
		}
		line = strings.TrimSpace(line)
		if line == "" {
			loose = true
			flush()
			continue
		}
		if len(cur.lines) == 0 {
			cur.start = i
		}
		cur.lines = append(cur.lines, line)
	}
	flush()
	return items, loose
}

// isLinkDef reports whether line is a link definition, as parseLink in
// go/doc/comment would parse one:
//
//	[text]: url
func isLinkDef(line string) bool {
	if line == "" || line[0] != '[' {
		return false
	}
	i := strings.Index(line, "]:")
	if i < 0 || i+3 >= len(line) || (line[i+2] != ' ' && line[i+2] != '\t') {
		return false
	}
	url := strings.TrimSpace(line[i+3:])
	j := strings.Index(url, "://")
	return j >= 0 && isScheme(url[:j])
}

// isLinkDefs reports whether all lines are link definitions.
func isLinkDefs(lines []string) bool {
	return !slices.ContainsFunc(lines, func(l string) bool { return !isLinkDef(l) })
}
