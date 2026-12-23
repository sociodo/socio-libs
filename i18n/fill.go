package i18n

import (
	"fmt"
	"strconv"
	"strings"
)

// fill replaces the variables {name} in s with their values: n goes in {n}
// when it is not empty, and args are name, value pairs. A variable without a
// value stays as written.
func fill(s, n string, args []any) string {
	if n == "" && len(args) == 0 {
		return s
	}
	if strings.IndexByte(s, '{') < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 16)
	for {
		open := strings.IndexByte(s, '{')
		if open < 0 {
			break
		}
		end := varEnd(s, open)
		if end < 0 {
			b.WriteString(s[:open+1])
			s = s[open+1:]
			continue
		}
		name := s[open+1 : end]
		b.WriteString(s[:open])
		if !value(&b, name, n, args) {
			b.WriteString(s[open : end+1])
		}
		s = s[end+1:]
	}
	b.WriteString(s)
	return b.String()
}

// varEnd returns the index of the brace that closes a variable starting at
// s[open], or -1 if what follows is not a name and a closing brace.
func varEnd(s string, open int) int {
	i := open + 1
	for i < len(s) && isNameByte(s[i], i == open+1) {
		i++
	}
	if i == open+1 || i >= len(s) || s[i] != '}' {
		return -1
	}
	return i
}

func isNameByte(c byte, first bool) bool {
	switch {
	case c == '_', 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		return true
	case '0' <= c && c <= '9':
		return !first
	}
	return false
}

// value writes the value of the variable name and reports whether it has one.
func value(b *strings.Builder, name, n string, args []any) bool {
	if name == "n" && n != "" {
		b.WriteString(n)
		return true
	}
	for i := 0; i+1 < len(args); i += 2 {
		if k, ok := args[i].(string); ok && k == name {
			write(b, args[i+1])
			return true
		}
	}
	return false
}

func write(b *strings.Builder, v any) {
	switch v := v.(type) {
	case string:
		b.WriteString(v)
	case int:
		b.WriteString(strconv.Itoa(v))
	case int64:
		b.WriteString(strconv.FormatInt(v, 10))
	case fmt.Stringer:
		b.WriteString(v.String())
	default:
		fmt.Fprint(b, v)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// variables returns the names of the variables in s, in order, repeated as
// often as they appear.
func variables(s string) []string {
	var names []string
	for {
		open := strings.IndexByte(s, '{')
		if open < 0 {
			return names
		}
		if end := varEnd(s, open); end >= 0 {
			names = append(names, s[open+1:end])
			s = s[end+1:]
			continue
		}
		s = s[open+1:]
	}
}
