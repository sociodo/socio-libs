package pg_test

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/sociodo/socio-libs/pg"
)

// Whatever the password holds, no error ParseConfig returns repeats it, and a
// printed Config never shows the URL. The password is wrapped in two markers
// that appear nowhere else, so a leak of either end is caught.
func FuzzErrorsNeverCarryThePassword(f *testing.F) {
	for _, s := range []string{"", "p@ss", "with space", "q'uote", `back\slash`, "per%cent", "a=b c=d", "x&y=z"} {
		f.Add(s, uint8(0))
	}
	f.Fuzz(func(t *testing.T, middle string, shape uint8) {
		const head, tail = "S3cr3tH", "T41lS3c"
		password := head + middle + tail
		var dsn string
		switch shape % 5 {
		case 0: // in the userinfo, escaped
			dsn = "postgres://user:" + url.QueryEscape(password) + "@host/db?pool_max_conns=many"
		case 1: // in the userinfo, raw
			dsn = "postgres://user:" + password + "@host/db?pool_max_conns=many"
		case 2: // in the query
			dsn = "postgres://user@host/db?password=" + url.QueryEscape(password) + "&pool_max_conns=many"
		case 3: // keyword/value, quoted
			dsn = "host=h password='" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(password) + "' pool_max_conns=many"
		case 4: // keyword/value with spaces around =
			dsn = "host=h password = " + password + " pool_max_conns=many"
		}
		c := pg.Config{URL: dsn}
		for _, out := range []string{fmt.Sprint(c), fmt.Sprintf("%+v", c), fmt.Sprintf("%#v", c)} {
			if strings.Contains(out, head) || strings.Contains(out, tail) {
				t.Fatalf("printing a Config shows the password: %s", out)
			}
		}
		if _, err := pg.ParseConfig(c); err != nil {
			if msg := err.Error(); strings.Contains(msg, head) || strings.Contains(msg, tail) {
				t.Fatalf("shape %d: the error repeats the password: %s", shape%5, msg)
			}
		}
	})
}
