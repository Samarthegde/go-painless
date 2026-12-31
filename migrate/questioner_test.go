package migrate_test

import (
	"strings"
	"testing"

	"github.com/Samarthegde/go-painless/migrate"
)

func product() *migrate.ModelState {
	return &migrate.ModelState{App: "catalog", Name: "Product", Table: "catalog_product"}
}

func TestAskRenameField(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"y\n", true},
		{"YES\n", true},
		{"n\n", false},
		{"\n", false},
		{"maybe\ny\n", true},
		{"y", true}, // the last line may lack a newline
	}
	for _, tt := range tests {
		var out strings.Builder
		q := migrate.NewInteractiveQuestioner(strings.NewReader(tt.input), &out)
		got, err := q.AskRenameField(product(), "name", "title")
		if err != nil || got != tt.want {
			t.Errorf("input %q: got %v, %v; want %v", tt.input, got, err, tt.want)
		}
		prompt := "Was product.name renamed to product.title? [y/N] "
		if !strings.HasPrefix(out.String(), prompt) {
			t.Errorf("input %q: output %q, want it to start with %q", tt.input, out.String(), prompt)
		}
	}

	var out strings.Builder
	q := migrate.NewInteractiveQuestioner(strings.NewReader("maybe\nn\n"), &out)
	if _, err := q.AskRenameField(product(), "name", "title"); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "[y/N]") != 2 || !strings.Contains(out.String(), "Please answer y or n.") {
		t.Errorf("an unclear answer should be asked again; output %q", out.String())
	}
}

func TestAskRenameModel(t *testing.T) {
	var out strings.Builder
	q := migrate.NewInteractiveQuestioner(strings.NewReader("y\n"), &out)
	item := &migrate.ModelState{App: "catalog", Name: "Item"}
	got, err := q.AskRenameModel(item, product())
	if err != nil || !got {
		t.Errorf("got %v, %v; want true", got, err)
	}
	if want := "Was the model catalog.Item renamed to Product? [y/N] "; out.String() != want {
		t.Errorf("output %q, want %q", out.String(), want)
	}
}

func TestQuestionWithoutInputFails(t *testing.T) {
	var out strings.Builder
	q := migrate.NewInteractiveQuestioner(strings.NewReader(""), &out)
	if _, err := q.AskRenameField(product(), "name", "title"); err == nil || !strings.Contains(err.Error(), "--noinput") {
		t.Errorf("error = %v, want one pointing to --noinput", err)
	}
	if _, err := q.AskAddDefault(product(), migrate.Field{Name: "stock", Type: migrate.BigInt}); err == nil {
		t.Error("AskAddDefault without input: want an error")
	}
}

func TestAskAddDefault(t *testing.T) {
	var out strings.Builder
	q := migrate.NewInteractiveQuestioner(strings.NewReader("abc\n0\n"), &out)
	v, err := q.AskAddDefault(product(), migrate.Field{Name: "quantity", Type: migrate.BigInt})
	if err != nil || v != int64(0) {
		t.Errorf("got %#v, %v; want int64(0)", v, err)
	}
	for _, want := range []string{
		"It is impossible to add a non-nullable field 'quantity' to product without specifying a default.",
		"(a whole number)",
		"abc is not a whole number that fits a bigint column. Please try again.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q lacks %q", out.String(), want)
		}
	}
	if strings.Count(out.String(), ">>> ") != 2 {
		t.Errorf("output %q: want the prompt twice", out.String())
	}

	q = migrate.NewInteractiveQuestioner(strings.NewReader("\n"), &out)
	_, err = q.AskAddDefault(product(), migrate.Field{Name: "quantity", Type: migrate.BigInt})
	if err == nil || !strings.Contains(err.Error(), "catalog.Product.quantity") {
		t.Errorf("empty answer: error = %v, want one naming catalog.Product.quantity", err)
	}
}

func TestAskAlterDefault(t *testing.T) {
	f := migrate.Field{Name: "note", Type: migrate.Text}
	var out strings.Builder
	q := migrate.NewInteractiveQuestioner(strings.NewReader("\n"), &out)
	if v, err := q.AskAlterDefault(product(), f); err != nil || v != nil {
		t.Errorf("empty answer: got %#v, %v; want nil", v, err)
	}
	if !strings.Contains(out.String(), "change a nullable field 'note' on product to non-nullable") {
		t.Errorf("output %q", out.String())
	}
	q = migrate.NewInteractiveQuestioner(strings.NewReader(`"none"`+"\n"), &out)
	if v, err := q.AskAlterDefault(product(), f); err != nil || v != "none" {
		t.Errorf("got %#v, %v; want \"none\"", v, err)
	}
}

func TestParseOneOffDefault(t *testing.T) {
	tests := []struct {
		field   migrate.Field
		input   string
		want    any
		wantErr string
	}{
		{migrate.Field{Type: migrate.Varchar, MaxLength: 5}, `"draft"`, "draft", ""},
		{migrate.Field{Type: migrate.Varchar, MaxLength: 5}, `""`, "", ""},
		{migrate.Field{Type: migrate.Varchar, MaxLength: 4}, `"draft"`, nil, "longer than max_length 4"},
		{migrate.Field{Type: migrate.Text}, "draft", nil, "not a quoted string"},
		{migrate.Field{Type: migrate.Text}, "'d'", nil, "not a quoted string"},
		{migrate.Field{Type: migrate.Text}, "`a\\b`", `a\b`, ""},
		{migrate.Field{Type: migrate.BigInt}, "-7", int64(-7), ""},
		{migrate.Field{Type: migrate.SmallInt}, "40000", nil, "fits a smallint column"},
		{migrate.Field{Type: migrate.Integer}, "40000", int64(40000), ""},
		{migrate.Field{Type: migrate.ForeignKey, To: "catalog.Category"}, "3", int64(3), ""},
		{migrate.Field{Type: migrate.Double}, "1.5", 1.5, ""},
		{migrate.Field{Type: migrate.Real}, "x", nil, "not a number"},
		{migrate.Field{Type: migrate.Boolean}, "True", true, ""},
		{migrate.Field{Type: migrate.Boolean}, "1", nil, "not true or false"},
		{migrate.Field{Type: migrate.Timestamp}, "now", migrate.TimestampNow, ""},
		{migrate.Field{Type: migrate.Timestamp}, "2026-01-02T15:04:05Z", "2026-01-02T15:04:05Z", ""},
		{migrate.Field{Type: migrate.Timestamp}, "tomorrow", nil, "not now or a time"},
		{migrate.Field{Type: migrate.Date}, "now", migrate.TimestampNow, ""},
		{migrate.Field{Type: migrate.Date}, "2026-01-02", "2026-01-02", ""},
		{migrate.Field{Type: migrate.Date}, "2026-02-30", nil, "not now or a date such as 2026-01-02"},
		{migrate.Field{Type: migrate.Date}, `"2026-01-02"`, nil, "not now or a date"},
	}
	for _, tt := range tests {
		got, err := migrate.ParseOneOffDefault(tt.field, tt.input)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("%s %q: error = %v, want %q", tt.field.Type, tt.input, err, tt.wantErr)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("%s %q: got %#v, %v; want %#v", tt.field.Type, tt.input, got, err, tt.want)
		}
	}
}

func TestNonInteractiveQuestioner(t *testing.T) {
	var out strings.Builder
	q := migrate.NonInteractiveQuestioner{Out: &out}
	if yes, err := q.AskRenameField(product(), "name", "title"); yes || err != nil {
		t.Errorf("AskRenameField = %v, %v; want no", yes, err)
	}
	if yes, err := q.AskRenameModel(product(), product()); yes || err != nil {
		t.Errorf("AskRenameModel = %v, %v; want no", yes, err)
	}
	_, err := q.AskAddDefault(product(), migrate.Field{Name: "quantity", Type: migrate.BigInt})
	if err == nil || !strings.Contains(err.Error(), "catalog.Product.quantity") {
		t.Errorf("AskAddDefault error = %v, want one naming catalog.Product.quantity", err)
	}
	if v, err := q.AskAlterDefault(product(), migrate.Field{Name: "note", Type: migrate.Text}); v != nil || err != nil {
		t.Errorf("AskAlterDefault = %#v, %v; want nil", v, err)
	}
	if !strings.Contains(out.String(), "Warning: catalog.Product.note becomes non-nullable") {
		t.Errorf("warning = %q", out.String())
	}
	if out.Len() == 0 || strings.Contains(out.String(), "?") {
		t.Errorf("--noinput must not ask anything; output %q", out.String())
	}
}
