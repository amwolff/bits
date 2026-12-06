// Command widower reports // comments that are not wrapped to a fixed
// width. With -fix, it rewraps them.
package main

import (
	"golang.org/x/tools/go/analysis/singlechecker"

	"github.com/amwolff/bits/widower"
)

func main() {
	singlechecker.Main(widower.Analyzer)
}
