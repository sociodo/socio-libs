// Package policy_test enforces, as tests, the rules that keep library code
// free of surprises: which packages each directory may import, no init
// functions, no linkname tricks, and no invisible or bidirectional Unicode
// anywhere in the repository.
//
// The point is that a backdoor has to break a test to get in. A stray
// os/exec, an http.Post hidden in a helper or a line whose displayed order
// differs from its real order fails here, instead of depending on someone
// noticing it in review.
//
// Changing an allowlist below is a change to the security policy of the
// repository: it needs the maintainer's explicit approval in the pull request.
package policy_test

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

const module = "github.com/sociodo/socio-libs"

// denied may not be imported by any library package.
var denied = map[string]string{
	"os":                "libraries take a Config; reading the environment or files is the application's job",
	"os/exec":           "libraries never run programs",
	"unsafe":            "no memory tricks in library code",
	"syscall":           "no raw system calls in library code",
	"plugin":            "no dynamic code loading",
	"net/rpc":           "libraries do not open network services",
	"net/smtp":          "a network client needs the maintainer's approval",
	"net/http/httputil": "no proxies or request dumping in library code",
	"crypto/tls":        "a network client needs the maintainer's approval",
	"debug/buildinfo":   "no build introspection in library code",
}

// commands are the directories (relative to the repository root) that hold a
// program, not library code: a tool an application runs with go run. A
// program reads its arguments and files and exits with a status, so it may
// import os; every other rule here still applies to it.
var commands = []string{"i18n/cmd/i18n"}

// restricted may only be imported by the listed directories (relative to the
// repository root). net/http is for handlers, cookies and request parsing;
// none of these packages may make outbound requests (checked below), except
// notify/webpush: posting to the browsers' push services is what it is for. It
// needs net to check the address after resolving it, right before connecting,
// and its third-party client may not be imported from anywhere else.
var restricted = map[string][]string{
	"net":      {"auth/throttle", "notify/webpush"},
	"net/http": {"auth/throttle", "auth/session", "fail", "i18n", "nitro", "notify/webpush"},

	"github.com/SherClockHolmes/webpush-go": {"notify/webpush"},
}

// restrictedModules are like restricted, for every package of a module: only
// the listed directories may import any of them. golang.org/x/text is the
// plural rules, number and currency formats and language matching of i18n;
// anything else that wants it asks first.
//
// github.com/a-h/parse is only for the i18n command. Nothing imports it by
// name: it comes in through templ's parser, which reads .templ files for the
// command's scanner. So the whole chain is closed, or an application that
// imports i18n would end up building it: only the scanner imports the parser,
// and only the command imports the scanner.
var restrictedModules = map[string][]string{
	"golang.org/x/text":            {"i18n"},
	"github.com/a-h/parse":         {"i18n/cmd/i18n"},
	"github.com/a-h/templ/parser":  {"i18n/internal/scan"},
	module + "/i18n/internal/scan": {"i18n/cmd/i18n"},
}

// thirdParty is every module outside the standard library that library code
// may import. A new dependency is added here only with the maintainer's
// approval, in the same pull request that adds it to go.mod.
var thirdParty = []string{
	module,
	"github.com/jackc/pgx/v5",
	"github.com/uptrace/bun",
	"github.com/pressly/goose/v3",
	"github.com/a-h/templ",
	"golang.org/x/crypto",
	"github.com/SherClockHolmes/webpush-go",
	"golang.org/x/text",
	"github.com/a-h/parse",
}

// outbound are selector calls that would make a library talk to the network
// on its own.
var outbound = []string{
	"http.Get", "http.Post", "http.PostForm", "http.Head",
	"http.DefaultClient", "http.DefaultTransport", "http.NewRequest",
	"http.NewRequestWithContext", "net.Dial", "net.DialTimeout", "net.Listen",
	"net.ListenPacket", "net.DialTCP", "net.DialUDP",
}

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}

// libraryFiles yields every non-test .go file outside .git and this package.
func libraryFiles(t *testing.T, root string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if d.IsDir() {
			if rel == ".git" || rel == filepath.Join("internal", "policy") || d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no library files found: the walk is broken, not the code clean")
	}
	return files
}

func isStd(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

// inModule reports whether path is module m or one of its packages.
func inModule(path, m string) bool {
	return path == m || strings.HasPrefix(path, m+"/")
}

func TestImports(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	for _, file := range libraryFiles(t, root) {
		rel, _ := filepath.Rel(root, file)
		dir := filepath.ToSlash(filepath.Dir(rel))
		f, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		for _, spec := range f.Imports {
			path, _ := strconv.Unquote(spec.Path.Value)
			if why, ok := denied[path]; ok && (path != "os" || !slices.Contains(commands, dir)) {
				t.Errorf("%s imports %q: %s", rel, path, why)
				continue
			}
			if dirs, ok := restricted[path]; ok && !slices.Contains(dirs, dir) {
				t.Errorf("%s imports %q, which only %v may import", rel, path, dirs)
				continue
			}
			if isStd(path) {
				continue
			}
			restrictedModule := false
			for m, dirs := range restrictedModules {
				if inModule(path, m) && !slices.Contains(dirs, dir) {
					t.Errorf("%s imports %q, which only %v may import", rel, path, dirs)
					restrictedModule = true
				}
			}
			if restrictedModule {
				continue
			}
			if !slices.ContainsFunc(thirdParty, func(m string) bool {
				return inModule(path, m)
			}) {
				t.Errorf("%s imports %q, which is not an approved dependency", rel, path)
			}
		}
	}
}

func TestNoInitNoLinknameNoOutbound(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	for _, file := range libraryFiles(t, root) {
		rel, _ := filepath.Rel(root, file)
		f, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("%s: %v", rel, err)
		}
		for _, cg := range f.Comments {
			for _, c := range cg.List {
				if strings.HasPrefix(c.Text, "//go:linkname") {
					t.Errorf("%s: //go:linkname is not allowed", fset.Position(c.Pos()))
				}
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if n.Recv == nil && n.Name.Name == "init" {
					t.Errorf("%s: func init is not allowed; initialize explicitly", fset.Position(n.Pos()))
				}
			case *ast.SelectorExpr:
				if x, ok := n.X.(*ast.Ident); ok {
					name := x.Name + "." + n.Sel.Name
					if slices.Contains(outbound, name) {
						t.Errorf("%s: %s would make the library reach the network on its own", fset.Position(n.Pos()), name)
					}
				}
			}
			return true
		})
	}
}

// suspicious are runes that change how text is displayed without changing
// what the compiler reads (Trojan Source, CVE-2021-42574), or that hide in
// plain sight.
func suspicious(r rune) bool {
	switch {
	case r >= 0x202A && r <= 0x202E: // LRE, RLE, PDF, LRO, RLO
		return true
	case r >= 0x2066 && r <= 0x2069: // LRI, RLI, FSI, PDI
		return true
	case r >= 0x200B && r <= 0x200F: // zero-width space/joiners, LRM, RLM
		return true
	case r == 0x2028 || r == 0x2029 || r == 0x061C || r == 0xFEFF || r == 0x00AD:
		return true
	}
	return false
}

func TestNoInvisibleUnicode(t *testing.T) {
	root := repoRoot(t)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
			return nil // binary: not text a reviewer reads
		}
		rel, _ := filepath.Rel(root, path)
		line := 1
		for _, r := range string(data) {
			if r == '\n' {
				line++
			}
			if suspicious(r) {
				t.Errorf("%s:%d: invisible or bidirectional character U+%04X", rel, line, r)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
