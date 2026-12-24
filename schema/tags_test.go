package schema

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseTag(t *testing.T) {
	tests := []struct {
		tag  string
		want []Option
	}{
		{"", nil},
		{"unique", []Option{{Key: "unique"}}},
		{"max_length=200,unique,verbose_name=title", []Option{
			{Key: "max_length", Value: "200", HasValue: true},
			{Key: "unique"},
			{Key: "verbose_name", Value: "title", HasValue: true},
		}},
		{" max_length = 100 , db_index ", []Option{
			{Key: "max_length", Value: "100", HasValue: true},
			{Key: "db_index"},
		}},
		{"verbose_name='title, short',blank", []Option{
			{Key: "verbose_name", Value: "title, short", HasValue: true},
			{Key: "blank"},
		}},
		{"default=''", []Option{{Key: "default", Value: "", HasValue: true}}},
		{"default=", []Option{{Key: "default", Value: "", HasValue: true}}},
	}
	for _, tt := range tests {
		got, err := ParseTag(tt.tag)
		if err != nil {
			t.Errorf("ParseTag(%q) error: %v", tt.tag, err)
			continue
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("ParseTag(%q) = %+v, want %+v", tt.tag, got, tt.want)
		}
	}
}

func TestParseTagErrors(t *testing.T) {
	tests := map[string]string{
		"unique,":               "ends with a comma",
		"unique,,db_index":      "empty option",
		"=5":                    "empty option",
		"verbose_name='unended": "unterminated quote",
	}
	for tag, want := range tests {
		_, err := ParseTag(tag)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseTag(%q) error = %v, want one containing %q", tag, err, want)
		}
	}
}

func TestCheckOptionShape(t *testing.T) {
	tests := []struct {
		opt  Option
		want string
	}{
		{Option{Key: "unique"}, ""},
		{Option{Key: "max_length", Value: "5", HasValue: true}, ""},
		{Option{Key: "default", Value: "", HasValue: true}, ""},
		{Option{Key: "max_lenght", Value: "5", HasValue: true}, `unknown tag option "max_lenght"`},
		{Option{Key: "unique", Value: "true", HasValue: true}, "unique takes no value"},
		{Option{Key: "max_length"}, "max_length needs a value"},
		{Option{Key: "on_delete", Value: "", HasValue: true}, "on_delete needs a value"},
	}
	for _, tt := range tests {
		got := checkOptionShape(tt.opt)
		if (tt.want == "") != (got == "") || !strings.Contains(got, tt.want) {
			t.Errorf("checkOptionShape(%+v) = %q, want %q", tt.opt, got, tt.want)
		}
	}
}
