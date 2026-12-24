// Command i18n keeps an application's translations in step with its code.
//
//	i18n extract [-dir .] [-pkg i18n] [-check] locales/en.json …
//	i18n lint [-dir .] [-baseline i18n-lint.json] [-update] [-v]
//
// extract finds the texts marked with i18n.T, i18n.N, i18n.C and i18n.Mark in
// the .go and .templ files under -dir, and updates each catalog: it keeps the
// translations of the texts still in use, adds the new ones untranslated and
// drops the ones nothing uses. A catalog that does not exist yet is created,
// with the language of its file name (en.json is "en"). With -check it
// changes nothing and fails if a catalog is out of date: that is the CI step.
//
// lint counts, per .templ file, the texts a user sees that are not marked
// (text between tags, alt, title, placeholder, aria-label…), and fails if a
// file has more than the baseline allows, or fewer: a fixed text lowers the
// baseline in the same change (-update writes it). The count can only go
// down. -v lists the texts.
//
// Exit status: 0 when everything is in order, 1 when a check fails, 2 on a
// usage or read error.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sociodo/socio-libs/i18n"
	"github.com/sociodo/socio-libs/i18n/internal/scan"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func usage(stderr io.Writer) int {
	sayln(stderr, "usage: i18n extract [-dir .] [-pkg i18n] [-check] catalog.json ...")
	sayln(stderr, "       i18n lint [-dir .] [-baseline i18n-lint.json] [-update] [-v]")
	return 2
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return usage(stderr)
	}
	var err error
	var failed bool
	switch args[0] {
	case "extract":
		failed, err = extract(args[1:], stdout, stderr)
	case "lint":
		failed, err = lint(args[1:], stdout, stderr)
	default:
		return usage(stderr)
	}
	switch {
	case errors.Is(err, flag.ErrHelp):
		return 2
	case err != nil:
		sayln(stderr, "i18n:", err)
		return 2
	case failed:
		return 1
	}
	return 0
}

func extract(args []string, stdout, stderr io.Writer) (bool, error) {
	fl := flag.NewFlagSet("i18n extract", flag.ContinueOnError)
	fl.SetOutput(stderr)
	dir := fl.String("dir", ".", "directory with the application's sources")
	pkg := fl.String("pkg", "i18n", "name the i18n package is imported as")
	check := fl.Bool("check", false, "change nothing; fail if a catalog is out of date")
	verbose := fl.Bool("v", false, "list the calls whose text is not a literal")
	if err := fl.Parse(args); err != nil {
		return false, err
	}
	found, dynamic, err := scan.Extract(os.DirFS(*dir), *pkg)
	if err != nil {
		return false, err
	}
	messages, err := scan.Messages(found)
	if err != nil {
		return false, err
	}
	say(stdout, "%d texts marked for translation\n", len(messages))
	if len(dynamic) > 0 {
		say(stdout, "%d calls with a text that is not a literal: mark it with %s.Mark where it is written\n", len(dynamic), *pkg)
		if *verbose {
			for _, d := range dynamic {
				say(stdout, "  %s: %s\n", d.Pos, d.Func)
			}
		}
	}
	if fl.NArg() == 0 {
		for _, m := range messages {
			say(stdout, "  %q\n", m.Source)
		}
		return false, nil
	}
	failed := false
	for _, file := range fl.Args() {
		cat, err := readCatalog(file)
		if err != nil {
			return false, err
		}
		updated, ch, err := scan.Update(cat, messages)
		if err != nil {
			return false, fmt.Errorf("%s: %w", file, err)
		}
		say(stdout, "%s: %d new, %d removed, %d changed, %d untranslated\n",
			file, len(ch.Added), len(ch.Removed), len(ch.Changed), ch.Untranslated)
		if *check {
			if ch.Count() > 0 {
				failed = true
				for _, s := range ch.Added {
					say(stdout, "  new: %q\n", s)
				}
				for _, s := range ch.Removed {
					say(stdout, "  removed: %q\n", s)
				}
				for _, s := range ch.Changed {
					say(stdout, "  changed: %q\n", s)
				}
			}
			continue
		}
		data, err := scan.Format(updated)
		if err != nil {
			return false, err
		}
		if err := os.WriteFile(file, data, 0o644); err != nil { //nolint:gosec // G306: a catalog is source code, read by everyone
			return false, err
		}
	}
	if failed {
		say(stdout, "catalogs out of date: run i18n extract %s\n", strings.Join(fl.Args(), " "))
	}
	return failed, nil
}

// readCatalog reads a catalog, or starts an empty one named after the file.
func readCatalog(file string) (i18n.Catalog, error) {
	data, err := os.ReadFile(file) //nolint:gosec // G304: the path is the user's argument
	if errors.Is(err, fs.ErrNotExist) {
		lang := strings.TrimSuffix(filepath.Base(file), filepath.Ext(file))
		if _, err := i18n.PluralForms(lang); err != nil {
			return i18n.Catalog{}, fmt.Errorf("%s does not exist, and its name is not a language", file)
		}
		return i18n.Catalog{Language: lang}, nil
	}
	if err != nil {
		return i18n.Catalog{}, err
	}
	c, err := i18n.ParseCatalog(data)
	if err != nil {
		return i18n.Catalog{}, fmt.Errorf("%s: %w", file, err)
	}
	return c, nil
}

func lint(args []string, stdout, stderr io.Writer) (bool, error) {
	fl := flag.NewFlagSet("i18n lint", flag.ContinueOnError)
	fl.SetOutput(stderr)
	dir := fl.String("dir", ".", "directory with the application's templ files")
	baselineFile := fl.String("baseline", "i18n-lint.json", "the allowed count per file")
	update := fl.Bool("update", false, "write the baseline with the current counts")
	verbose := fl.Bool("v", false, "list the unmarked texts")
	if err := fl.Parse(args); err != nil {
		return false, err
	}
	if fl.NArg() > 0 {
		return false, fmt.Errorf("lint takes no arguments, got %q", fl.Args())
	}
	found, err := scan.Lint(os.DirFS(*dir))
	if err != nil {
		return false, err
	}
	now := scan.Counts(found)
	total := 0
	for _, n := range now {
		total += n
	}
	if *verbose {
		for _, f := range slices.Sorted(maps.Keys(found)) {
			for _, u := range found[f] {
				say(stdout, "%s:%d: %s\n", filepath.Join(*dir, f), u.Line, u.Text)
			}
		}
	}
	if total == 0 {
		say(stdout, "no unmarked texts in templ files\n")
	} else {
		say(stdout, "%d unmarked texts, in %d templ files\n", total, len(now))
	}
	if *update {
		if err := os.WriteFile(*baselineFile, now.Format(), 0o644); err != nil { //nolint:gosec // G306: committed with the code
			return false, err
		}
		say(stdout, "wrote %s\n", *baselineFile)
		return false, nil
	}
	baseline := scan.Baseline{}
	data, err := os.ReadFile(*baselineFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// No baseline: no unmarked text is allowed.
	case err != nil:
		return false, err
	default:
		if baseline, err = scan.ParseBaseline(data); err != nil {
			return false, err
		}
	}
	grown, stale := scan.Compare(now, baseline)
	for _, g := range grown {
		sayln(stdout, "more:", g)
	}
	for _, s := range stale {
		sayln(stdout, "fewer:", s)
	}
	if len(grown) > 0 {
		sayln(stdout, "mark the new texts with i18n.T (-v lists them), or add translate=\"no\" to what is not text")
	}
	if len(stale) > 0 {
		say(stdout, "good: lower the baseline in this change with i18n lint -update -baseline %s\n", *baselineFile)
	}
	return len(grown)+len(stale) > 0, nil
}

// say and sayln write the command's report. A failed write to the terminal
// is nothing the command can act on.
func say(w io.Writer, format string, a ...any) { _, _ = fmt.Fprintf(w, format, a...) }

func sayln(w io.Writer, a ...any) { _, _ = fmt.Fprintln(w, a...) }
