package widower

import (
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"
)

func TestAnalyzer(t *testing.T) {
	type tc struct {
		name string
		// settings changes the defaults.
		settings func(*Settings)
		// file is the file name; it defaults to a.go.
		file string
		// src is the file after "package p\n\n".
		src string
		// diags lists the expected diagnostics as "line: message
		// substring", counting lines of src from 1.
		diags []string
		// fixed is src after applying all fixes; it defaults to src.
		fixed string
	}
	width := func(n, k int) func(*Settings) {
		return func(s *Settings) { s.LineLength, s.MaxOverflow = n, k }
	}

	for _, c := range []tc{
		{
			name:     "long line",
			settings: width(12, 4),
			src: `// This is a long comment.
func F() {}
`,
			diags: []string{"1: longer than 12 columns"},
			fixed: `// This is a
// long comment.
func F() {}
`,
		},
		{
			name:     "widow joins the line above",
			settings: width(12, 4),
			src: `// This is a
// long comment.
func F() {}
`,
		},
		{
			name:     "widow beyond max-overflow stays alone",
			settings: width(12, 3),
			src: `// This is a long comment.
func F() {}
`,
			diags: []string{"1: longer than 12 columns"},
			fixed: `// This is a
// long
// comment.
func F() {}
`,
		},
		{
			name:     "widow is reported",
			settings: width(12, 4),
			src: `// This is a
// long
// comment.
func F() {}
`,
			diags: []string{"3: only the last word"},
			fixed: `// This is a
// long comment.
func F() {}
`,
		},
		{
			name:     "max-overflow 0 keeps widows",
			settings: width(12, 0),
			src: `// This is a
// long
// comment.
func F() {}
`,
		},
		{
			name:     "short line",
			settings: width(20, 10),
			src: `// Short
// line here.
func F() {}
`,
			diags: []string{"1: room for the next word"},
			fixed: `// Short line here.
func F() {}
`,
		},
		{
			name:     "exact fit",
			settings: width(20, 0),
			src: `// 1234567 901234567
// next
func F() {}
`,
		},
		{
			name:     "unindented list",
			settings: width(18, 10),
			src: `// List:
// - This is a long comment.
// - This is another long comment.
func F() {}
`,
			diags: []string{"2: longer than 18 columns"},
			fixed: `// List:
//   - This is a
//     long comment.
//   - This is
//     another
//     long comment.
func F() {}
`,
		},
		{
			name:     "unindented list in a function",
			settings: width(18, 3),
			src: `func F() {
	// List:
	// - This is a long comment.
}
`,
			diags: []string{"3: longer than 18 columns"},
			fixed: `func F() {
	// List:
	//   - This is
	//     a long
	//     comment.
}
`,
		},
		{
			name:     "list in gofmt layout",
			settings: width(16, 0),
			src: `// List:
//   - One.
//   - Two.
//
// Numbered:
//  1. One two
//     three.
//  2. Three.
func F() {}
`,
		},
		{
			name: "unindented lists are not reindented just for layout",
			src: `func F() {
	// List:
	// - One.
	// * Two.
}
`,
		},
		{
			name: "indented lists are laid out the way gofmt does",
			src: `func F() {
	// List:
	//  - One.
	//  * Two.
}
`,
			diags: []string{"3: not laid out the way gofmt"},
			fixed: `func F() {
	// List:
	//   - One.
	//   - Two.
}
`,
		},
		{
			name:     "numbered list",
			settings: width(20, 0),
			src: `// Steps:
//
//  1. Do one thing then another.
//  2. Done.
func F() {}
`,
			diags: []string{"3: longer than 20 columns"},
			fixed: `// Steps:
//
//  1. Do one thing
//     then another.
//  2. Done.
func F() {}
`,
		},
		{
			name:     "loose list",
			settings: width(20, 0),
			src: `// Items:
//
//   - First item is long.
//
//     Second paragraph.
//
//   - Two.
func F() {}
`,
			diags: []string{"3: longer than 20 columns"},
			fixed: `// Items:
//
//   - First item is
//     long.
//
//     Second
//     paragraph.
//
//   - Two.
func F() {}
`,
		},
		{
			name:     "paragraphs are wrapped separately",
			settings: width(30, 0),
			src: `// First paragraph is short
// here.
//
// Second
// one.
func F() {}
`,
			diags: []string{"4: room"},
			fixed: `// First paragraph is short
// here.
//
// Second one.
func F() {}
`,
		},
		{
			name:     "lines do not start with list markers",
			settings: width(31, 0),
			src: `// Five streams with urgency of
// 7. Since each stream receives
// bytes.
func F() {}
`,
			diags: []string{"1: next line would start with a list marker"},
			fixed: `// Five streams with urgency
// of 7. Since each stream
// receives bytes.
func F() {}
`,
		},
		{
			name:     "a list marker past the first word overflows",
			settings: width(8, 0),
			src: `// Wordy - word
func F() {}
`,
			diags: []string{"1: longer"},
			fixed: `// Wordy -
// word
func F() {}
`,
		},
		{
			name:     "a number starting a line of prose is prose",
			settings: width(40, 0),
			src: `func F() {
	// Five streams with urgency of
	// 7. Since each stream receives
	// bytes.
}
`,
			diags: []string{"2: room"},
			fixed: `func F() {
	// Five streams with urgency of 7.
	// Since each stream receives bytes.
}
`,
		},
		{
			name:     "two unindented items make a list",
			settings: width(30, 0),
			src: `func F() {
	// We should
	// - do this and then that thing
	// - and that
}
`,
			diags: []string{"3: longer than 30 columns"},
			fixed: `func F() {
	// We should
	//   - do this and then
	//     that thing
	//   - and that
}
`,
		},
		{
			name:     "joined lines that would read as a heading are left alone",
			settings: width(40, 0),
			src: `// Intro.
//
// Some Title
// Here
//
// Text.
func F() {}
`,
		},
		{
			name:     "an unindented item followed by indented text stays",
			settings: width(40, 0),
			src: `// 1. Step one.
//
//    a. Sub-step.
func F() {}
`,
		},
		{
			name:     "unindented lists of different kinds next to each other stay",
			settings: width(40, 0),
			src: `// 1. One.
//
// 2. Two.
//
// - Three.
func F() {}
`,
		},
		{
			name:     "unindented lists next to each other become one",
			settings: width(30, 0),
			src: `// Steps:
//
// 1. One.
// 2. Two.
//
// 3. Three is longer than it should be.
//
// Done.
func F() {}
`,
			diags: []string{"6: longer than 30 columns"},
			fixed: `// Steps:
//
//  1. One.
//
//  2. Two.
//
//  3. Three is longer than it
//     should be.
//
// Done.
func F() {}
`,
		},
		{
			name:     "an unindented list joins the indented list before it",
			settings: width(20, 0),
			src: `// Items:
//
//   - One.
//
// - Two is a long item.
// - Three.
func F() {}
`,
			diags: []string{"5: longer than 20 columns"},
			fixed: `// Items:
//
//   - One.
//
//   - Two is a long
//     item.
//
//   - Three.
func F() {}
`,
		},
		{
			name:     "joined lines that would read as a new-style heading are left alone",
			settings: width(40, 0),
			src: `// # Foo
// bar
func F() {}
`,
		},
		{
			name:     "joined lines that would read as a link definition are left alone",
			settings: width(40, 0),
			src: `// [Go]:
// https://go.dev
func F() {}
`,
		},
		{
			name:     "lists that touch are laid out as one",
			settings: width(24, 0),
			src: `func F() {
	// List:
	// - a is a long item text here
	// - c
	//   - b
	//   - d
}
`,
			diags: []string{"3: longer than 24 columns"},
			fixed: `func F() {
	// List:
	//   - a is a long
	//     item text
	//     here
	//   - c
	//   - b
	//   - d
}
`,
		},
		{
			name:     "lists indented as a whole are left alone",
			settings: width(20, 0),
			src: `func F() {
	//   Text:
	//     - b is a long list item
}
`,
		},
		{
			name:     "quoted strings whose spacing matters are one word",
			settings: width(72, 10),
			src: `// listLayout is a list laid out the way gofmt lays out lists: a bullet item
// starts with "  - ", a numbered one with " N. ", and any other line of an
// item is indented by four spaces.
type T struct{}
`,
			diags: []string{"1: longer than 72 columns"},
			fixed: `// listLayout is a list laid out the way gofmt lays out lists: a bullet
// item starts with "  - ", a numbered one with " N. ", and any other
// line of an item is indented by four spaces.
type T struct{}
`,
		},
		{
			name:     "quoted strings whose spacing does not matter break like prose",
			settings: width(20, 0),
			src: `// He said "this is fine" and left.
func F() {}
`,
			diags: []string{"1: longer than 20 columns"},
			fixed: `// He said "this is
// fine" and left.
func F() {}
`,
		},
		{
			name:     "quoted strings whose spacing matters stay whole",
			settings: width(20, 0),
			src:      "// Prefix lines with `  - ` to list them.\nfunc F() {}\n",
			diags:    []string{"1: longer than 20 columns"},
			fixed:    "// Prefix lines with\n// `  - ` to list\n// them.\nfunc F() {}\n",
		},
		{
			name:     "strings spanning lines do not pair with others",
			settings: width(40, 0),
			src: `// To combine holes like "l1
// = _" and "l2 = &_", we would need more.
func F() {}
`,
			diags: []string{"1: room"},
			fixed: `// To combine holes like "l1 = _" and
// "l2 = &_", we would need more.
func F() {}
`,
		},
		{
			name:     "code blocks and headings are left alone",
			settings: width(20, 0),
			src: `// # A heading that is too long
//
// Example:
//
//	x := someFunction(withArguments, thatAreLong)
//	y := 2
func F() {}
`,
		},
		{
			name:     "link definitions are left alone",
			settings: width(20, 0),
			src: `// See [Go].
//
// [Go]: https://go.dev/a/long/path/to/somewhere
// [Doc]: https://pkg.go.dev
func F() {}
`,
		},
		{
			name:     "long words stay on their own lines",
			settings: width(30, 0),
			src: `// See
// https://example.com/a/very/long/url/that/exceeds
// for details.
func F() {}
`,
		},
		{
			name:     "directives split paragraphs",
			settings: width(40, 0),
			src: `// F does
//go:generate echo
// things.
//
//go:noinline
func F() {}
`,
		},
		{
			name:     "trailing and block comments are left alone",
			settings: width(20, 0),
			src: `func F() {
	_ = 1 // A trailing comment that is far too long.
	/* A block comment that is far too long. */
}
`,
		},
		{
			name:     "example output is left alone",
			settings: width(20, 0),
			file:     "a_test.go",
			src: `func ExampleF() {
	// Output:
	// a
	// b
}
`,
		},
		{
			name:     "commented-out code is left alone",
			settings: width(40, 0),
			src: `func F() {
	// x := f()
	// return x
	// fmt.Println(x)
	// if err != nil {
	//	return err
	// }
}
`,
		},
		{
			name:     "prose that parses as Go is still prose",
			settings: width(40, 0),
			src: `// TODO: use
// a trade-off and/or pkg.Name
// return
func F() {}
`,
			diags: []string{"1: room"},
			fixed: `// TODO: use a trade-off and/or pkg.Name
// return
func F() {}
`,
		},
		{
			name:     "tables and drawings are left alone",
			settings: width(40, 0),
			src: `func F() {
	// +---+
	// | a |
	// +---+

	// Name    Meaning
	// foo     bar

	// ┌─┐
	// └─┘
}
`,
		},
		{
			name:     "two spaces after a sentence collapse when rewrapping",
			settings: width(40, 0),
			src: `// One.  Two
// three.
func F() {}
`,
			diags: []string{"1: room"},
			fixed: `// One. Two three.
func F() {}
`,
		},
		{
			name:     "two spaces after a sentence stay if the line fits",
			settings: width(12, 0),
			src: `// A.  Bb cc
// ddd.
func F() {}
`,
		},
		{
			name:     "two spaces after a sentence must fit too",
			settings: width(12, 0),
			src: `// A.  Bb ccc
// ddd.
func F() {}
`,
			diags: []string{"1: longer"},
			fixed: `// A. Bb ccc
// ddd.
func F() {}
`,
		},
		{
			name:     "preformatted comments are left alone",
			settings: width(20, 0),
			src: `func F() {
	//   indented as
	//   a whole
}
`,
		},
		{
			name:     "widower:ignore",
			settings: width(12, 0),
			src: `// This is a long comment.
//
//widower:ignore
func F() {}
`,
		},
		{
			name:     "cgo preamble is left alone",
			settings: width(40, 0),
			src: `// #include <stdio.h>
// #include <stdlib.h>
import "C"
`,
		},
		{
			name: "tab width",
			settings: func(s *Settings) {
				s.LineLength, s.TabWidth, s.MaxOverflow = 20, 8, 0
			},
			src: `func F() {
	// Six words of
	// text here.
}
`,
			diags: []string{"2: longer than 20 columns"},
			fixed: `func F() {
	// Six words
	// of text
	// here.
}
`,
		},
		{
			name:     "columns count runes",
			settings: width(14, 0),
			src: `// żółć gęś jaźń
// x
func F() {}
`,
			diags: []string{"1: longer"},
			fixed: `// żółć gęś
// jaźń x
func F() {}
`,
		},
		{
			name:     "doc comments count quotes the way gofmt prints them",
			settings: width(17, 0),
			src:      "// A ``b'' c d e\n// f.\nfunc F() {}\n\n// A ``b'' c d e\n// f.\n\nfunc G() {}\n",
			diags:    []string{"1: room"},
			fixed:    "// A ``b'' c d e f.\nfunc F() {}\n\n// A ``b'' c d e\n// f.\n\nfunc G() {}\n",
		},
		{
			name:     "CRLF line endings",
			settings: width(12, 0),
			src:      "// This is a long comment.\r\nfunc F() {}\r\n",
			diags:    []string{"1: longer"},
			fixed:    "// This is a\r\n// long\r\n// comment.\r\nfunc F() {}\r\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := DefaultSettings()
			if c.settings != nil {
				c.settings(&s)
			}
			if c.file == "" {
				c.file = "a.go"
			}
			if c.fixed == "" {
				c.fixed = c.src
			}
			const header = "package p\n\n"

			diags, fixed := runSource(t, s, c.file, header+c.src)
			var got []string
			for _, d := range diags {
				got = append(got, strconv.Itoa(d.line-2)+": "+d.msg)
			}
			if len(got) != len(c.diags) {
				t.Fatalf("got diagnostics %q, want %q", got, c.diags)
			}
			for i := range got {
				line, sub, _ := strings.Cut(c.diags[i], ": ")
				if !strings.HasPrefix(got[i], line+": ") || !strings.Contains(got[i], sub) {
					t.Errorf("got diagnostic %q, want %q", got[i], c.diags[i])
				}
			}
			if fixed != header+c.fixed {
				t.Fatalf("fixed:\n%s\nwant:\n%s", fixed, header+c.fixed)
			}

			// Fixing is idempotent and agrees with gofmt.
			if again, _ := runSource(t, s, c.file, fixed); len(again) > 0 {
				t.Errorf("fixed source still has diagnostics: %v", again)
			}
			if formatted, err := format.Source([]byte(header + c.src)); err == nil && string(formatted) == header+c.src {
				if formatted, err := format.Source([]byte(fixed)); err != nil || string(formatted) != fixed {
					t.Errorf("gofmt changes the fixed source:\n%s", formatted)
				}
			}
		})
	}
}

type diag struct {
	line int
	msg  string
}

// runSource runs the analyzer on a file and returns its diagnostics and
// the file with all suggested fixes applied.
func runSource(t *testing.T, s Settings, name, src string) ([]diag, string) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var (
		diags []diag
		edits []analysis.TextEdit
	)
	pass := &analysis.Pass{
		Fset:     fset,
		Files:    []*ast.File{f},
		ReadFile: func(string) ([]byte, error) { return []byte(src), nil },
		Report: func(d analysis.Diagnostic) {
			diags = append(diags, diag{fset.Position(d.Pos).Line, d.Message})
			for _, sf := range d.SuggestedFixes {
				edits = append(edits, sf.TextEdits...)
			}
		},
	}
	if _, err := (&checker{s: s}).run(pass); err != nil {
		t.Fatal(err)
	}
	slices.SortFunc(edits, func(a, b analysis.TextEdit) int { return int(b.Pos - a.Pos) })
	out := []byte(src)
	tf := fset.File(f.Pos())
	for _, e := range edits {
		start, end := tf.Offset(e.Pos), tf.Offset(e.End)
		out = slices.Concat(out[:start:start], e.NewText, out[end:])
	}
	return diags, string(out)
}

func TestWrap(t *testing.T) {
	words := func(s string) []word {
		ws, _, _ := splitWords([]string{s}, false)
		return ws
	}
	for _, c := range []struct {
		text        string
		first, rest int
		overflow    int
		want        []int
		widow       bool
	}{
		{"a b c", 5, 5, 0, []int{3}, false},
		{"a b c", 4, 4, 0, []int{2, 1}, false},
		{"a b c", 4, 4, 1, []int{3}, true},
		{"aaaaaa b", 3, 3, 0, []int{1, 1}, false},
		{"a b c d", 1, 3, 0, []int{1, 2, 1}, false},
		{"a b c d", 1, 3, 2, []int{1, 3}, true},
		{"a b", 1, 1, 2, []int{2}, true},
		{"a", 1, 1, 0, []int{1}, false},
	} {
		got, widow := unit{words: words(c.text), first: c.first, rest: c.rest}.wrap(c.overflow)
		if !slices.Equal(got, c.want) || widow != c.widow {
			t.Errorf("wrap(%q, %d, %d, %d) = %v, %v; want %v, %v", c.text, c.first, c.rest, c.overflow, got, widow, c.want, c.widow)
		}
	}
}

func TestSettings(t *testing.T) {
	if err := DefaultSettings().Validate(); err != nil {
		t.Error(err)
	}
	for _, s := range []Settings{
		{LineLength: 0, TabWidth: 4},
		{LineLength: 80, TabWidth: 0},
		{LineLength: 80, TabWidth: 4, MaxOverflow: -1},
	} {
		if s.Validate() == nil {
			t.Errorf("%+v is valid", s)
		}
	}
}

// TestAnalysistest runs the analyzer the way drivers do.
func TestAnalysistest(t *testing.T) {
	a := NewAnalyzer(Settings{LineLength: 30, TabWidth: 4, MaxOverflow: 5})
	analysistest.RunWithSuggestedFixes(t, analysistest.TestData(), a, "a")
}

func TestFileHeader(t *testing.T) {
	const (
		license = "// Copyright 2026 Someone. All rights reserved.\n// Use of this source code is governed by a license.\n\n"
		note    = "// A note\n// here.\n\n"
		doc     = "// Package p is\n// short.\n"
	)
	for _, c := range []struct {
		name, src string
		lines     []int
	}{
		{"license and package doc", license + doc + "package p\n", []int{4}},
		{"license, note and package doc", license + note + doc + "package p\n", []int{4, 7}},
		{"build constraint first", "//go:build linux\n\n" + license + "package p\n", nil},
		{"package doc only", doc + "package p\n", []int{1}},
	} {
		diags, _ := runSource(t, Settings{LineLength: 80, TabWidth: 4}, "a.go", c.src)
		var lines []int
		for _, d := range diags {
			lines = append(lines, d.line)
		}
		if !slices.Equal(lines, c.lines) {
			t.Errorf("%s: got diagnostics on lines %v, want %v", c.name, lines, c.lines)
		}
	}
}

func TestGenerated(t *testing.T) {
	src := "// Code generated by hand. DO NOT EDIT.\n\npackage p\n\n// This is a long comment.\nfunc F() {}\n"
	if diags, _ := runSource(t, Settings{LineLength: 12, TabWidth: 4}, "a.go", src); len(diags) > 0 {
		t.Errorf("got diagnostics in a generated file: %v", diags)
	}
}
