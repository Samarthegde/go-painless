package schema_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/schema"
)

// problems builds the registry and returns every reported problem as
// "object: message" lines.
func problems(t *testing.T, apps ...schema.AppSpec) []string {
	t.Helper()
	r, err := schema.Build(apps...)
	if err == nil {
		t.Fatalf("Build succeeded with %d models, want problems", len(r.Models()))
	}
	var ce *schema.CheckError
	if !errors.As(err, &ce) {
		t.Fatalf("Build error is %T (%v), want *schema.CheckError", err, err)
	}
	lines := make([]string, len(ce.Problems))
	for i, p := range ce.Problems {
		lines[i] = p.String()
	}
	return lines
}

func app(label string, models ...any) schema.AppSpec {
	return schema.AppSpec{Label: label, Models: models}
}

// expectExactly fails unless got holds exactly the wanted lines, in order.
func expectExactly(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("problems:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

func TestValidModelsHaveNoProblems(t *testing.T) {
	if _, err := schema.Build(app("catalog", Category{}, Tag{}, Product{}, OrderItem{}, Shelf{}, Node{})); err != nil {
		t.Errorf("Build: %v", err)
	}
}

type NoLength struct {
	painless.Model
	Title string
}

func TestStringWithoutMaxLength(t *testing.T) {
	expectExactly(t, problems(t, app("catalog", NoLength{})),
		"catalog.NoLength.title: string fields need max_length or text")
}

type UnknownOption struct {
	painless.Model
	Title string `painless:"max_lenght=20"`
	Count int    `painless:"unique=true"`
}

func TestUnknownTagOption(t *testing.T) {
	expectExactly(t, problems(t, app("catalog", UnknownOption{})),
		`catalog.UnknownOption.title: unknown tag option "max_lenght"`,
		"catalog.UnknownOption.title: string fields need max_length or text",
		"catalog.UnknownOption.count: option unique takes no value; write just unique")
}

type NullScalar struct {
	painless.Model
	Count int `painless:"null"`
}

func TestNullOnANonForeignKey(t *testing.T) {
	expectExactly(t, problems(t, app("catalog", NullScalar{})),
		"catalog.NullScalar.count: null is only for ForeignKey; use a pointer type such as *string for a nullable field")
}

type BadKeys struct {
	painless.Model
	Category painless.ForeignKey[Category]
	Parent   painless.ForeignKey[Category] `painless:"on_delete=set_null"`
	Owner    painless.ForeignKey[Category] `painless:"on_delete=explode"`
}

func TestForeignKeyOnDelete(t *testing.T) {
	expectExactly(t, problems(t, app("catalog", Category{}, BadKeys{})),
		"catalog.BadKeys.category: ForeignKey needs on_delete",
		"catalog.BadKeys.parent: on_delete=set_null needs null",
		"catalog.BadKeys.owner: on_delete=explode must be one of cascade, protect, set_null, restrict, do_nothing")
}

type Unregistered struct {
	painless.Model
	Name string `painless:"max_length=10"`
}

type PointsAway struct {
	painless.Model
	Thing  painless.ForeignKey[Unregistered] `painless:"on_delete=cascade"`
	Things painless.ManyToMany[Unregistered]
}

func TestRelationToAnUnregisteredModel(t *testing.T) {
	expectExactly(t, problems(t, app("catalog", PointsAway{})),
		"catalog.PointsAway.thing: ForeignKey points to schema_test.Unregistered, which is not registered in any painless.App",
		"catalog.PointsAway.things: ManyToMany points to schema_test.Unregistered, which is not registered in any painless.App")
}

type BadMeta struct {
	painless.Model
	Title string                   `painless:"max_length=10"`
	Tags  painless.ManyToMany[Tag] ``
}

func (BadMeta) Meta() painless.Meta {
	return painless.Meta{
		Ordering:       []string{"-titel"},
		Indexes:        []painless.Index{{Fields: []string{"title", "tags"}}, {}},
		UniqueTogether: [][]string{{"title", "-title"}},
	}
}

func TestUnknownFieldsInMeta(t *testing.T) {
	choices := "Choices are: id, title"
	expectExactly(t, problems(t, app("catalog", Tag{}, BadMeta{})),
		`catalog.BadMeta.Meta: Ordering refers to unknown field "-titel". `+choices,
		`catalog.BadMeta.Meta: Indexes[0] refers to unknown field "tags". `+choices,
		"catalog.BadMeta.Meta: Indexes[1] needs at least one field",
		`catalog.BadMeta.Meta: UniqueTogether[0] refers to unknown field "-title". `+choices)
}

type Clash struct {
	painless.Model
	Name string `painless:"max_length=10"`
}

func (Clash) Meta() painless.Meta { return painless.Meta{Table: "catalog_tag"} }

func TestTwoModelsWithTheSameTable(t *testing.T) {
	expectExactly(t, problems(t, app("catalog", Tag{}), app("shop", Clash{})),
		`shop.Clash: table "catalog_tag" is already used by catalog.Tag`)
}

func TestTheSameModelInTwoAppsIsADuplicateTable(t *testing.T) {
	expectExactly(t, problems(t, app("catalog", Tag{}), app("shop", Tag{})),
		`shop.Tag: duplicate table: this Go type is already registered as catalog.Tag (table "catalog_tag"), and a type maps to one table`)
}

type Unsupported struct {
	painless.Model
	Count   uint8
	Data    []byte
	Created *time.Time
	Owner   *painless.ForeignKey[Tag] `painless:"on_delete=cascade"`
}

func TestUnsupportedGoType(t *testing.T) {
	expectExactly(t, problems(t, app("catalog", Tag{}, Unsupported{})),
		"catalog.Unsupported.count: unsupported type uint8",
		"catalog.Unsupported.data: unsupported type []uint8",
		"catalog.Unsupported.owner: unsupported type *painless.ForeignKey[github.com/Samarthegde/go-painless/schema_test.Tag]")
}

type BrokenA struct {
	painless.Model
	Title string
	Size  int `painless:"max_length=3"`
}

type BrokenB struct {
	painless.Model
	Owner painless.ForeignKey[BrokenA]
	Score uint
	When  time.Time `painless:"null"`
}

func TestEveryProblemAcrossModelsIsReportedAtOnce(t *testing.T) {
	got := problems(t, app("catalog", BrokenA{}, BrokenB{}))
	expectExactly(t, got,
		"catalog.BrokenA.title: string fields need max_length or text",
		"catalog.BrokenA.size: max_length is only for string fields",
		"catalog.BrokenB.owner: ForeignKey needs on_delete",
		"catalog.BrokenB.score: unsupported type uint",
		"catalog.BrokenB.when: null is only for ForeignKey; use a pointer type such as *string for a nullable field")

	_, err := schema.Build(app("catalog", BrokenA{}, BrokenB{}))
	if msg := err.Error(); !strings.HasPrefix(msg, "system check found 5 problems:\n  catalog.BrokenA.title: ") {
		t.Errorf("Error() = %q, want a header counting 5 problems, then one per line", msg)
	}
}

type Combos struct {
	painless.Model
	Code    string                   `painless:"max_length=5,text"`
	Stamp   time.Time                `painless:"auto_now,auto_now_add"`
	Seen    time.Time                `painless:"auto_now,default=now"`
	Count   int                      `painless:"default=lots,auto_now"`
	Ratio   float64                  `painless:"default=half"`
	Active  bool                     `painless:"default=yes-ish"`
	Small   int16                    `painless:"default=70000"`
	Name    string                   `painless:"max_length=0,unique,unique"`
	Link    painless.ManyToMany[Tag] `painless:"unique,db_table=x"`
	Dup     string                   `painless:"max_length=5,db_column=code"`
	Quote   string                   `painless:"verbose_name='open"`
	private string                   `painless:"max_length=5"`
}

func TestOtherFieldMistakes(t *testing.T) {
	expectExactly(t, problems(t, app("catalog", Tag{}, Combos{})),
		"catalog.Combos.code: max_length and text can't be used together",
		"catalog.Combos.stamp: auto_now and auto_now_add can't be used together",
		"catalog.Combos.seen: default can't be used with auto_now or auto_now_add",
		"catalog.Combos.seen: default is not supported on timestamptz fields",
		"catalog.Combos.count: auto_now is only for time.Time and painless.Date fields",
		"catalog.Combos.count: default=lots is not a valid bigint",
		"catalog.Combos.ratio: default=half is not a valid number",
		"catalog.Combos.active: default=yes-ish is not true or false",
		"catalog.Combos.small: default=70000 is not a valid smallint",
		"catalog.Combos.name: max_length=0 must be a positive whole number",
		"catalog.Combos.name: option unique is given twice",
		"catalog.Combos.link: unique is not valid on ManyToMany, which has no column",
		`catalog.Combos.quote: unterminated quote in "verbose_name='open"`,
		`catalog.Combos.private: unexported fields can't be model fields; export it or tag it painless:"-"`,
		`catalog.Combos.dup: column "code" is already used by catalog.Combos.code`)
}

type NotAModel struct {
	Name string `painless:"max_length=5"`
}

type Mixin struct{ Note string }

type Embeds struct {
	painless.Model
	Mixin
}

func TestModelShapeMistakes(t *testing.T) {
	expectExactly(t, problems(t, app("catalog", NotAModel{}, Embeds{}, 42, nil)),
		"catalog.NotAModel: models must embed painless.Model",
		"catalog.Embeds.mixin: embedded structs other than painless.Model are not supported",
		"catalog.int: a model must be a named struct type",
		"catalog: nil is not a model; pass a struct value such as Product{}")
}

func TestAppLabelMistakes(t *testing.T) {
	expectExactly(t, problems(t, app("Catalog"), app("shop"), app("shop")),
		`Catalog: app label "Catalog" must be lowercase letters, digits and _, starting with a letter`,
		"shop: app is registered twice")
}
