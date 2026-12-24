package scan

import "testing"

// Go and templ sources are the application's, but the scanner must not
// panic or loop on anything, including half-written files.
func FuzzCalls(f *testing.F) {
	f.Add(goSource)
	f.Add(`i18n.T(ctx, "a" + `)
	f.Add(`i18n.N(ctx, "a", "b"`)
	f.Add("i18n.T(ctx, `unterminated")
	f.Fuzz(func(t *testing.T, src string) {
		found, _ := calls("i18n", "f.go", 0, []byte(src))
		for _, m := range found {
			if m.Source == "" {
				t.Fatalf("empty text extracted from %q", src)
			}
		}
	})
}

func FuzzLintFile(f *testing.F) {
	f.Add(templSource)
	f.Add("package a\ntempl X() {\n<p title=\"x\">y</p>\n}\n")
	f.Fuzz(func(t *testing.T, src string) {
		u, err := LintFile(src)
		if err != nil {
			return
		}
		for _, x := range u {
			if x.Text == "" || x.Line < 1 {
				t.Fatalf("bad unmarked %+v in %q", x, src)
			}
		}
		_, _, _ = templCalls("i18n", "f.templ", src)
	})
}

func FuzzParseBaseline(f *testing.F) {
	f.Add([]byte(`{"a.templ": 3}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		b, err := ParseBaseline(data)
		if err != nil {
			return
		}
		if _, err := ParseBaseline(b.Format()); err != nil {
			t.Fatalf("Format output does not parse: %v", err)
		}
	})
}
