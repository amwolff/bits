# widower

A Go analyzer, usable as a [golangci-lint](https://golangci-lint.run) module plugin or as a standalone command, that keeps `//` comments filled to a fixed width.

Every paragraph and list item must be filled greedily: each line holds as many words as fit within `line-length` columns, counted from the start of the line, with a tab counted as `tab-width` columns.
The one exception is the last word: rather than being left alone on the last line (a widow), it joins the line above if that line then stays within `line-length` + `max-overflow` columns.

With `line-length: 12`,

```go
// This is a long comment.
```

is reported, and the suggested fix rewraps it to

```go
// This is a
// long comment.
```

Lists are rewrapped too, in the layout gofmt gives them in doc comments, so the two never fight:

```go
// List:
//   - This is a
//     long comment.
//   - This is
//     another
//     long comment.
```

Unindented items (`// - item`) are lists to widower, though gofmt takes them for paragraph text: they get indented once one of them needs rewrapping.

## What is left alone

- code blocks, headings and link definitions, as [go/doc/comment](https://pkg.go.dev/go/doc/comment) parses them
- directives (`//go:generate`, `//nolint`, …), trailing comments (`x := 1 // …`) and `/* */` comments
- comments above the package clause, other than the package doc: licenses and build constraints
- the doc comment of an import, which may be a cgo preamble
- example output (`// Output:` and what follows, in `_test.go` files)
- text that looks like commented-out code, tables or drawings, or that is aligned by hand
- comments indented as a whole, after the `// `
- generated files
- comment groups with a `//widower:ignore` line; with golangci-lint, `//nolint:widower` works as usual

Rewrapping never starts a line with a word that reads as a list marker (`-`, `7.`), never splits a quoted string whose spacing matters (`"  - "`), and never joins lines into one that go doc would take for a heading.

## Settings

| Setting        | Default | Meaning                                                                                    |
|----------------|---------|--------------------------------------------------------------------------------------------|
| `line-length`  | 80      | Columns lines are filled to.                                                               |
| `tab-width`    | 4       | Columns a tab counts as.                                                                   |
| `max-overflow` | 10      | Columns past `line-length` a line may take to keep the last word company; 0 allows widows. |

## With golangci-lint

Add a `.custom-gcl.yml`:

```yaml
version: v2.15.0
plugins:
  - module: github.com/amwolff/bits/widower
    import: github.com/amwolff/bits/widower/plugin
    version: v0.1.0 # the module's tags are widower/vX.Y.Z
```

and enable the linter in `.golangci.yml`:

```yaml
version: "2"
linters:
  enable:
    - widower
  settings:
    custom:
      widower:
        type: module
        description: Keeps comments filled to a fixed width.
        settings:
          line-length: 80
          tab-width: 4
          max-overflow: 10
```

Then `golangci-lint custom` builds `./custom-gcl`, which runs like golangci-lint, `--fix` included.
golangci-lint-action builds it by itself when it finds `.custom-gcl.yml`.
To try local changes, replace `version:` with `path: /path/to/bits/widower`.

## Standalone

```
go install github.com/amwolff/bits/widower/cmd/widower@latest
widower -line-length 80 ./...
widower -fix ./...
```
