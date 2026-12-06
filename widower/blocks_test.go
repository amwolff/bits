package widower

import (
	"fmt"
	"go/ast"
	"go/build"
	"go/doc/comment"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestBlocksMatchGoDocComment checks that the blocks parseSpans and
// parseList find in the comments of part of the standard library are
// the ones go/doc/comment finds.
func TestBlocksMatchGoDocComment(t *testing.T) {
	root := filepath.Join(build.Default.GOROOT, "src")
	groups := 0
	for _, dir := range []string{"encoding", "fmt", "go", "net/http", "os", "strings", "sync", "testing"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, e fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case e.IsDir() && e.Name() == "testdata":
				return filepath.SkipDir
			case e.IsDir() || !strings.HasSuffix(path, ".go"):
				return nil
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, parser.ParseComments|parser.SkipObjectResolution)
			if err != nil {
				return nil
			}
			for _, g := range f.Comments {
				if got, want, ok := compareBlocks(g); ok {
					groups++
					if !slices.Equal(got, want) {
						t.Errorf("%s: got blocks %v, go/doc/comment found %v", fset.Position(g.Pos()), got, want)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if groups < 1000 {
		t.Fatalf("compared only %d comment groups", groups)
	}
}

// compareBlocks describes the blocks of a group of // comments found by
// widower and by go/doc/comment. It reports false for other groups.
func compareBlocks(g *ast.CommentGroup) (got, want []string, ok bool) {
	var afters []string
	for _, c := range g.List {
		after, ok := strings.CutPrefix(c.Text, "//")
		if !ok || !isProse(after) {
			return nil, nil, false
		}
		afters = append(afters, after)
	}

	texts, _, _, _ := commentText(afters)
	doc := new(comment.Parser).Parse(strings.Join(texts, "\n"))
	for _, b := range doc.Content {
		switch b := b.(type) {
		case *comment.Paragraph:
			want = append(want, "para")
		case *comment.Heading:
			want = append(want, "heading")
		case *comment.Code:
			want = append(want, "code")
		case *comment.List:
			var paras []int
			for _, it := range b.Items {
				paras = append(paras, len(it.Content))
			}
			want = append(want, fmt.Sprint("list", paras))
		}
	}

	for _, s := range parseSpans(texts) {
		lines := texts[s.start:s.end]
		switch s.kind {
		case spanPara:
			if !isLinkDefs(lines) {
				got = append(got, "para")
			}
		case spanHeading, spanOldHeading:
			got = append(got, "heading")
		case spanCode:
			got = append(got, "code")
		case spanList:
			items, _ := parseList(lines)
			var paras []int
			for _, it := range items {
				paras = append(paras, len(it.paras))
			}
			got = append(got, fmt.Sprint("list", paras))
		}
	}
	return got, want, true
}
