package schema

import (
	"fmt"
	"strings"
)

// TagName is the struct tag go-painless reads, such as
// `painless:"max_length=200,unique"`.
const TagName = "painless"

// Option is one entry of a painless tag: a flag such as unique, or a key with
// a value such as max_length=200.
type Option struct {
	Key      string
	Value    string
	HasValue bool
}

// valueOptions take a value (max_length=200); flagOptions take none (unique).
var (
	valueOptions = map[string]bool{
		"max_length": true, "default": true, "db_column": true, "verbose_name": true,
		"on_delete": true, "db_table": true,
	}
	flagOptions = map[string]bool{
		"text": true, "unique": true, "db_index": true, "auto_now_add": true, "auto_now": true,
		"blank": true, "null": true,
	}
)

// ParseTag splits a painless tag into options. Options are separated by
// commas. A value containing a comma can be written in single quotes:
// verbose_name='title, short'. Spaces around keys and values are ignored.
func ParseTag(tag string) ([]Option, error) {
	var opts []Option
	rest := strings.TrimSpace(tag)
	for rest != "" {
		var raw string
		var err error
		raw, rest, err = nextOption(rest)
		if err != nil {
			return nil, err
		}
		key, value, hasValue := strings.Cut(raw, "=")
		key = strings.TrimSpace(key)
		if key == "" {
			return nil, fmt.Errorf("empty option in tag %q", tag)
		}
		value = unquote(strings.TrimSpace(value))
		opts = append(opts, Option{Key: key, Value: value, HasValue: hasValue})
	}
	return opts, nil
}

// nextOption returns the first comma-separated option of s and what follows
// it, treating commas inside single quotes as part of the value.
func nextOption(s string) (option, rest string, err error) {
	inQuote := false
	for i, r := range s {
		switch {
		case r == '\'':
			inQuote = !inQuote
		case r == ',' && !inQuote:
			option, rest = s[:i], strings.TrimSpace(s[i+1:])
			if rest == "" {
				return "", "", fmt.Errorf("tag ends with a comma")
			}
			return option, rest, nil
		}
	}
	if inQuote {
		return "", "", fmt.Errorf("unterminated quote in %q", s)
	}
	return s, "", nil
}

func unquote(v string) string {
	if len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'' {
		return v[1 : len(v)-1]
	}
	return v
}

// checkOptionShape reports an unknown option, a flag given a value, or a
// value option without one.
func checkOptionShape(o Option) string {
	switch {
	case valueOptions[o.Key]:
		// An empty default is a valid string default: default='' or default=.
		if !o.HasValue || (o.Value == "" && o.Key != "default") {
			return fmt.Sprintf("option %s needs a value, such as %s=...", o.Key, o.Key)
		}
	case flagOptions[o.Key]:
		if o.HasValue {
			return fmt.Sprintf("option %s takes no value; write just %s", o.Key, o.Key)
		}
	default:
		return fmt.Sprintf("unknown tag option %q", o.Key)
	}
	return ""
}
