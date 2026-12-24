// Package scan is the work behind cmd/i18n: it finds the texts marked for
// translation in Go and templ sources, keeps the catalogs in step with them,
// and counts the texts in templ files that nobody marked.
//
// It reads through an fs.FS and returns data; the command reads the disk and
// writes the files.
package scan

import (
	"fmt"
	"go/scanner"
	"go/token"
	"io/fs"
	"reflect"
	"strconv"
	"strings"

	"github.com/a-h/templ/parser/v2"
)

// Found is a text marked for translation.
type Found struct {
	Context string
	Source  string
	Plural  string // N's plural; empty for T, C and Mark
	Pos     string // file:line
}

// Dynamic is a call whose text is not a literal, such as T(ctx, label): the
// text cannot be extracted there, and should be marked with i18n.Mark where
// it is written.
type Dynamic struct {
	Func string
	Pos  string
}

// skipDir reports whether a directory holds no sources of the application.
func skipDir(name string) bool {
	if name == "." {
		return false
	}
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") ||
		name == "vendor" || name == "node_modules" || name == "testdata"
}

// Extract walks fsys and returns the texts marked with pkg.T, pkg.N, pkg.C
// and pkg.Mark in .go files (not tests, not generated templ code) and .templ
// files, in the order found.
func Extract(fsys fs.FS, pkg string) ([]Found, []Dynamic, error) {
	var found []Found
	var dynamic []Dynamic
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		var f []Found
		var dy []Dynamic
		switch {
		case strings.HasSuffix(p, "_test.go"), strings.HasSuffix(p, "_templ.go"):
			return nil
		case strings.HasSuffix(p, ".go"):
			src, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			f, dy = calls(pkg, p, 0, src)
		case strings.HasSuffix(p, ".templ"):
			src, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			if f, dy, err = templCalls(pkg, p, string(src)); err != nil {
				return err
			}
		default:
			return nil
		}
		found = append(found, f...)
		dynamic = append(dynamic, dy...)
		return nil
	})
	return found, dynamic, err
}

// templCalls finds the calls in the Go expressions of a templ file: { … },
// {{ … }}, attributes, conditions, and the Go code between templates.
func templCalls(pkg, name, src string) ([]Found, []Dynamic, error) {
	tf, err := parser.ParseString(src)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", name, err)
	}
	var found []Found
	var dynamic []Dynamic
	expressions(reflect.ValueOf(tf), func(e parser.Expression) {
		f, d := calls(pkg, name, int(e.Range.From.Line), []byte(e.Value))
		found = append(found, f...)
		dynamic = append(dynamic, d...)
	})
	return found, dynamic, nil
}

var expressionType = reflect.TypeFor[parser.Expression]()

// expressions calls fn with every parser.Expression in the tree, in source
// order. Walking by reflection covers every node type templ has, including
// those a later templ adds.
func expressions(v reflect.Value, fn func(parser.Expression)) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			expressions(v.Elem(), fn)
		}
	case reflect.Struct:
		if v.Type() == expressionType {
			fn(v.Interface().(parser.Expression))
			return
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				expressions(v.Field(i), fn)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			expressions(v.Index(i), fn)
		}
	}
}

// literal arguments each function takes, by position: T(ctx, s), C(ctx,
// context, s), N(ctx, one, other, n), Mark(s).
var literals = map[string][]int{"T": {1}, "C": {1, 2}, "N": {1, 2}, "Mark": {0}}

type tok struct {
	tok token.Token
	lit string
	pos token.Pos
}

// calls finds pkg.T, pkg.C, pkg.N and pkg.Mark calls in Go source. line is
// added to the line numbers: the line, counted from 0, where src starts in
// the file.
func calls(pkg, name string, line int, src []byte) ([]Found, []Dynamic) {
	fset := token.NewFileSet()
	file := fset.AddFile(name, -1, len(src))
	var s scanner.Scanner
	s.Init(file, src, func(token.Position, string) {}, 0)
	var toks []tok
	for {
		pos, t, lit := s.Scan()
		if t == token.EOF {
			break
		}
		if t == token.SEMICOLON && lit == "\n" {
			continue
		}
		toks = append(toks, tok{t, lit, pos})
	}
	where := func(p token.Pos) string {
		return fmt.Sprintf("%s:%d", name, fset.Position(p).Line+line)
	}
	var found []Found
	var dynamic []Dynamic
	for i := 0; i+3 < len(toks); i++ {
		if toks[i].tok != token.IDENT || toks[i].lit != pkg || toks[i+1].tok != token.PERIOD ||
			toks[i+2].tok != token.IDENT || toks[i+3].tok != token.LPAREN {
			continue
		}
		fn := toks[i+2].lit
		want, ok := literals[fn]
		if !ok {
			continue
		}
		args := arguments(toks[i+4:])
		var texts []string
		for _, a := range want {
			if a >= len(args) {
				texts = nil
				break
			}
			text, ok := stringLiteral(args[a])
			if !ok {
				texts = nil
				break
			}
			texts = append(texts, text)
		}
		pos := where(toks[i].pos)
		if texts == nil {
			dynamic = append(dynamic, Dynamic{Func: pkg + "." + fn, Pos: pos})
			continue
		}
		f := Found{Pos: pos}
		switch fn {
		case "C":
			f.Context, f.Source = texts[0], texts[1]
		case "N":
			f.Source, f.Plural = texts[0], texts[1]
		default:
			f.Source = texts[0]
		}
		if f.Source == "" {
			continue
		}
		found = append(found, f)
	}
	return found, dynamic
}

// arguments splits the tokens after a call's opening parenthesis into its
// arguments, up to the closing one.
func arguments(toks []tok) [][]tok {
	var args [][]tok
	var cur []tok
	depth := 0
	for _, t := range toks {
		switch t.tok {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			depth++
		case token.RPAREN, token.RBRACK, token.RBRACE:
			if depth == 0 {
				if len(cur) > 0 {
					args = append(args, cur)
				}
				return args
			}
			depth--
		case token.COMMA:
			if depth == 0 {
				args = append(args, cur)
				cur = nil
				continue
			}
		}
		cur = append(cur, t)
	}
	return args
}

// stringLiteral returns the value of an argument made of string literals
// joined with +, the only thing a text can be extracted from.
func stringLiteral(toks []tok) (string, bool) {
	if len(toks) == 0 || len(toks)%2 == 0 {
		return "", false
	}
	var b strings.Builder
	for i, t := range toks {
		if i%2 == 1 {
			if t.tok != token.ADD {
				return "", false
			}
			continue
		}
		if t.tok != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(t.lit)
		if err != nil {
			return "", false
		}
		b.WriteString(s)
	}
	return b.String(), true
}
