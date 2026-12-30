package migrate_test

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/migrate"
	"github.com/Samarthegde/go-painless/schema"
)

// answers is a questioner with answers scripted per question. It records
// the questions asked, in order.
type answers struct {
	renames  map[string]bool // "shop.Item->Product" or "shop.Item.name->title"
	defaults map[string]any  // "add shop.Item.quantity" or "alter shop.Item.note"
	asked    []string
}

func (a *answers) AskRenameModel(old, new *migrate.ModelState) (bool, error) {
	q := old.Label() + "->" + new.Name
	a.asked = append(a.asked, q)
	return a.renames[q], nil
}

func (a *answers) AskRenameField(m *migrate.ModelState, oldName, newName string) (bool, error) {
	q := m.Label() + "." + oldName + "->" + newName
	a.asked = append(a.asked, q)
	return a.renames[q], nil
}

func (a *answers) AskAddDefault(m *migrate.ModelState, f migrate.Field) (any, error) {
	q := "add " + m.Label() + "." + f.Name
	a.asked = append(a.asked, q)
	v, ok := a.defaults[q]
	if !ok {
		return nil, errors.New("no scripted default for " + q)
	}
	return v, nil
}

func (a *answers) AskAlterDefault(m *migrate.ModelState, f migrate.Field) (any, error) {
	q := "alter " + m.Label() + "." + f.Name
	a.asked = append(a.asked, q)
	return a.defaults[q], nil
}

// step is one migration of a chain: each depends on the one before it,
// whatever its app.
type step struct {
	app, name string
	ops       []migrate.Operation
}

func chain(t *testing.T, steps ...step) *migrate.Graph {
	t.Helper()
	r := migrate.NewRegistry()
	for i, s := range steps {
		m := migrate.Migration{Name: s.name, Operations: s.ops}
		if i > 0 {
			m.Dependencies = []migrate.Dep{{App: steps[i-1].app, Name: steps[i-1].name}}
		}
		r.Register(s.app, m)
	}
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// stateOf returns the models as the steps leave them. Steps without a name
// get one, since only their operations matter here.
func stateOf(t *testing.T, steps ...step) *migrate.State {
	t.Helper()
	steps = slices.Clone(steps)
	for i := range steps {
		if steps[i].name == "" {
			steps[i].name = fmt.Sprintf("t%d", i)
		}
	}
	g := chain(t, steps...)
	s, err := g.State(g.Order())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// detect runs the autodetector from the existing migrations to the models
// the target steps describe.
func detect(t *testing.T, existing, target []step, q migrate.Questioner, only []string, name string) ([]*migrate.Migration, error) {
	t.Helper()
	var apps []string
	for _, s := range append(slices.Clone(existing), target...) {
		if !slices.Contains(apps, s.app) {
			apps = append(apps, s.app)
		}
	}
	a := &migrate.Autodetector{Graph: chain(t, existing...), Models: stateOf(t, target...), Apps: apps, Questioner: q}
	return a.Changes(only, name)
}

func mustDetect(t *testing.T, existing, target []step, q migrate.Questioner) []*migrate.Migration {
	t.Helper()
	ms, err := detect(t, existing, target, q, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

func idField() migrate.Field { return migrate.Field{Name: "id", Type: migrate.Auto} }

func tagModel() migrate.CreateModel {
	return migrate.CreateModel{Name: "Tag", Fields: []migrate.Field{
		idField(), {Name: "name", Type: migrate.Varchar, MaxLength: 50, Unique: true},
	}}
}

// itemModel is shop.Item; edit changes it to describe a target.
func itemModel(edit func(*migrate.CreateModel)) migrate.CreateModel {
	m := migrate.CreateModel{
		Name: "Item",
		Fields: []migrate.Field{
			idField(),
			{Name: "title", Type: migrate.Varchar, MaxLength: 100},
			{Name: "price", Type: migrate.Double, Default: 0.0},
			{Name: "note", Type: migrate.Text, Null: true},
			{Name: "tag", Type: migrate.ForeignKey, To: "shop.Tag", OnDelete: migrate.Protect, Index: true},
		},
		Indexes:        []migrate.Index{{Name: "item_title_idx", Fields: []string{"title"}}},
		UniqueTogether: [][]string{{"tag", "title"}},
	}
	if edit != nil {
		edit(&m)
	}
	return m
}

func shopStep(edit func(*migrate.CreateModel), extra ...migrate.Operation) step {
	return step{app: "shop", ops: append([]migrate.Operation{tagModel(), itemModel(edit)}, extra...)}
}

func shopInitial() step {
	s := shopStep(nil)
	s.name = "0001_initial"
	return s
}

func dropField(m *migrate.CreateModel, name string) {
	m.Fields = slices.DeleteFunc(m.Fields, func(f migrate.Field) bool { return f.Name == name })
}

func field(m *migrate.CreateModel, name string) *migrate.Field {
	for i := range m.Fields {
		if m.Fields[i].Name == name {
			return &m.Fields[i]
		}
	}
	panic("no field " + name)
}

// checkMigration compares one migration's name, dependencies and
// operations with what is expected.
func checkMigration(t *testing.T, got *migrate.Migration, app, name string, deps []migrate.Dep, ops []migrate.Operation) {
	t.Helper()
	if got.App() != app || got.Name != name {
		t.Errorf("migration = %s.%s, want %s.%s", got.App(), got.Name, app, name)
	}
	if !reflect.DeepEqual(got.Dependencies, deps) {
		t.Errorf("%s dependencies = %v, want %v", got.Name, got.Dependencies, deps)
	}
	if !reflect.DeepEqual(got.Operations, ops) {
		t.Errorf("%s operations:\n got %#v\nwant %#v", got.Name, got.Operations, ops)
	}
}

func TestInitialMigration(t *testing.T) {
	// Item sorts before Tag but points to it, so Tag is created first.
	target := step{app: "shop", ops: []migrate.Operation{tagModel(), itemModel(nil)}}
	ms := mustDetect(t, nil, []step{target}, &answers{})
	if len(ms) != 1 {
		t.Fatalf("got %d migrations, want 1", len(ms))
	}
	checkMigration(t, ms[0], "shop", "0001_initial", nil, []migrate.Operation{tagModel(), itemModel(nil)})
}

func TestNoChanges(t *testing.T) {
	ms := mustDetect(t, []step{shopInitial()}, []step{shopStep(nil)}, &answers{})
	if len(ms) != 0 {
		t.Errorf("got %d migrations, want none", len(ms))
	}
}

func TestEachKindOfChange(t *testing.T) {
	tests := []struct {
		name   string
		edit   func(*migrate.CreateModel)
		extra  []migrate.Operation
		target []step // instead of edit and extra
		file   string
		ops    []migrate.Operation
	}{
		{
			name: "add field",
			edit: func(m *migrate.CreateModel) {
				m.Fields = append(m.Fields, migrate.Field{Name: "sku", Type: migrate.Varchar, MaxLength: 20, Null: true})
			},
			file: "0002_item_sku",
			ops: []migrate.Operation{migrate.AddField{Model: "Item",
				Field: migrate.Field{Name: "sku", Type: migrate.Varchar, MaxLength: 20, Null: true}}},
		},
		{
			name: "remove field",
			edit: func(m *migrate.CreateModel) { dropField(m, "note") },
			file: "0002_remove_item_note",
			ops:  []migrate.Operation{migrate.RemoveField{Model: "Item", Name: "note"}},
		},
		{
			name: "alter max_length",
			edit: func(m *migrate.CreateModel) { field(m, "title").MaxLength = 200 },
			file: "0002_alter_item_title",
			ops: []migrate.Operation{migrate.AlterField{Model: "Item",
				Field: migrate.Field{Name: "title", Type: migrate.Varchar, MaxLength: 200}}},
		},
		{
			name: "alter null",
			edit: func(m *migrate.CreateModel) { field(m, "title").Null = true },
			file: "0002_alter_item_title",
			ops: []migrate.Operation{migrate.AlterField{Model: "Item",
				Field: migrate.Field{Name: "title", Type: migrate.Varchar, MaxLength: 100, Null: true}}},
		},
		{
			name: "alter default",
			edit: func(m *migrate.CreateModel) { field(m, "price").Default = 1.5 },
			file: "0002_alter_item_price",
			ops: []migrate.Operation{migrate.AlterField{Model: "Item",
				Field: migrate.Field{Name: "price", Type: migrate.Double, Default: 1.5}}},
		},
		{
			name: "alter unique",
			edit: func(m *migrate.CreateModel) { field(m, "title").Unique = true },
			file: "0002_alter_item_title",
			ops: []migrate.Operation{migrate.AlterField{Model: "Item",
				Field: migrate.Field{Name: "title", Type: migrate.Varchar, MaxLength: 100, Unique: true}}},
		},
		{
			name: "add index",
			edit: func(m *migrate.CreateModel) {
				m.Indexes = append(m.Indexes, migrate.Index{Name: "item_price_idx", Fields: []string{"-price"}})
			},
			file: "0002_item_item_price_idx",
			ops: []migrate.Operation{migrate.AddIndex{Model: "Item",
				Index: migrate.Index{Name: "item_price_idx", Fields: []string{"-price"}}}},
		},
		{
			name: "remove index",
			edit: func(m *migrate.CreateModel) { m.Indexes = nil },
			file: "0002_remove_item_item_title_idx",
			ops:  []migrate.Operation{migrate.RemoveIndex{Model: "Item", Name: "item_title_idx"}},
		},
		{
			name: "change unique_together",
			edit: func(m *migrate.CreateModel) { m.UniqueTogether = [][]string{{"title", "price"}} },
			file: "0002_alter_item_unique_together",
			ops: []migrate.Operation{migrate.AlterUniqueTogether{Model: "Item",
				UniqueTogether: [][]string{{"title", "price"}}}},
		},
		{
			name: "change table",
			edit: func(m *migrate.CreateModel) { m.Table = "items" },
			file: "0002_alter_item_table",
			ops:  []migrate.Operation{migrate.AlterModelTable{Name: "Item", Table: "items"}},
		},
		{
			name: "add many-to-many",
			edit: func(m *migrate.CreateModel) {
				m.Fields = append(m.Fields, migrate.Field{Name: "tags", Type: migrate.ManyToMany, To: "shop.Tag"})
			},
			file: "0002_item_tags",
			ops: []migrate.Operation{migrate.AddField{Model: "Item",
				Field: migrate.Field{Name: "tags", Type: migrate.ManyToMany, To: "shop.Tag"}}},
		},
		{
			name:  "create model",
			extra: []migrate.Operation{migrate.CreateModel{Name: "Box", Table: "boxes", Fields: []migrate.Field{idField()}}},
			file:  "0002_box",
			ops:   []migrate.Operation{migrate.CreateModel{Name: "Box", Table: "boxes", Fields: []migrate.Field{idField()}}},
		},
		{
			name:   "delete model",
			target: []step{{app: "shop", ops: []migrate.Operation{tagModel()}}},
			file:   "0002_delete_item",
			ops:    []migrate.Operation{migrate.DeleteModel{Name: "Item"}},
		},
		{
			name: "several changes",
			edit: func(m *migrate.CreateModel) {
				dropField(m, "note")
				m.Fields = append(m.Fields, migrate.Field{Name: "sku", Type: migrate.Varchar, MaxLength: 20, Null: true})
			},
			file: "0002_remove_item_note_item_sku",
			ops: []migrate.Operation{
				migrate.RemoveField{Model: "Item", Name: "note"},
				migrate.AddField{Model: "Item", Field: migrate.Field{Name: "sku", Type: migrate.Varchar, MaxLength: 20, Null: true}},
			},
		},
		{
			name: "remove a field used by unique_together and an index",
			edit: func(m *migrate.CreateModel) {
				dropField(m, "title")
				m.Indexes, m.UniqueTogether = nil, nil
			},
			file: "0002_remove_item_item_title_idx_and_more",
			ops: []migrate.Operation{
				migrate.RemoveIndex{Model: "Item", Name: "item_title_idx"},
				migrate.AlterUniqueTogether{Model: "Item"},
				migrate.RemoveField{Model: "Item", Name: "title"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target := tt.target
			if target == nil {
				target = []step{shopStep(tt.edit, tt.extra...)}
			}
			q := &answers{}
			ms := mustDetect(t, []step{shopInitial()}, target, q)
			if len(ms) != 1 {
				t.Fatalf("got %d migrations, want 1", len(ms))
			}
			checkMigration(t, ms[0], "shop", tt.file, []migrate.Dep{{App: "shop", Name: "0001_initial"}}, tt.ops)
			if len(q.asked) != 0 {
				t.Errorf("asked %v, want no questions", q.asked)
			}
		})
	}
}

func TestReplacedManyToMany(t *testing.T) {
	base := shopStep(func(m *migrate.CreateModel) {
		m.Fields = append(m.Fields, migrate.Field{Name: "tags", Type: migrate.ManyToMany, To: "shop.Tag"})
	})
	base.name = "0001_initial"
	target := shopStep(func(m *migrate.CreateModel) {
		m.Fields = append(m.Fields, migrate.Field{Name: "tags", Type: migrate.ManyToMany, To: "shop.Item"})
	})
	ms := mustDetect(t, []step{base}, []step{target}, &answers{})
	checkMigration(t, ms[0], "shop", "0002_remove_item_tags_item_tags", []migrate.Dep{{App: "shop", Name: "0001_initial"}},
		[]migrate.Operation{
			migrate.RemoveField{Model: "Item", Name: "tags"},
			migrate.AddField{Model: "Item", Field: migrate.Field{Name: "tags", Type: migrate.ManyToMany, To: "shop.Item"}},
		})
}

func renameTitle(m *migrate.CreateModel) {
	field(m, "title").Name = "name"
	m.Indexes[0].Fields = []string{"name"}
	m.UniqueTogether = [][]string{{"tag", "name"}}
}

func TestFieldRename(t *testing.T) {
	q := &answers{renames: map[string]bool{"shop.Item.title->name": true}}
	ms := mustDetect(t, []step{shopInitial()}, []step{shopStep(renameTitle)}, q)
	checkMigration(t, ms[0], "shop", "0002_rename_title_item_name", []migrate.Dep{{App: "shop", Name: "0001_initial"}},
		[]migrate.Operation{migrate.RenameField{Model: "Item", OldName: "title", NewName: "name"}})
	if want := []string{"shop.Item.title->name"}; !slices.Equal(q.asked, want) {
		t.Errorf("asked %v, want %v", q.asked, want)
	}
}

func TestFieldRenameAnsweredNo(t *testing.T) {
	for _, q := range []migrate.Questioner{&answers{}, migrate.NonInteractiveQuestioner{}} {
		existing := []step{shopInitial()}
		target := shopStep(func(m *migrate.CreateModel) {
			field(m, "note").Name = "remark"
		})
		ms := mustDetect(t, existing, []step{target}, q)
		checkMigration(t, ms[0], "shop", "0002_remove_item_note_item_remark", []migrate.Dep{{App: "shop", Name: "0001_initial"}},
			[]migrate.Operation{
				migrate.RemoveField{Model: "Item", Name: "note"},
				migrate.AddField{Model: "Item", Field: migrate.Field{Name: "remark", Type: migrate.Text, Null: true}},
			})
	}
}

func TestFieldRenameCandidatesAskedOneAtATime(t *testing.T) {
	base := shopStep(func(m *migrate.CreateModel) {
		m.Fields = append(m.Fields,
			migrate.Field{Name: "a", Type: migrate.BigInt, Null: true},
			migrate.Field{Name: "b", Type: migrate.BigInt, Null: true})
	})
	base.name = "0001_initial"
	target := shopStep(func(m *migrate.CreateModel) {
		m.Fields = append(m.Fields, migrate.Field{Name: "c", Type: migrate.BigInt, Null: true})
	})
	q := &answers{renames: map[string]bool{"shop.Item.b->c": true}}
	ms := mustDetect(t, []step{base}, []step{target}, q)
	if want := []string{"shop.Item.a->c", "shop.Item.b->c"}; !slices.Equal(q.asked, want) {
		t.Errorf("asked %v, want %v", q.asked, want)
	}
	checkMigration(t, ms[0], "shop", "0002_rename_b_item_c_remove_item_a", []migrate.Dep{{App: "shop", Name: "0001_initial"}},
		[]migrate.Operation{
			migrate.RenameField{Model: "Item", OldName: "b", NewName: "c"},
			migrate.RemoveField{Model: "Item", Name: "a"},
		})
}

func TestDifferentTypeIsNotARenameCandidate(t *testing.T) {
	target := shopStep(func(m *migrate.CreateModel) {
		field(m, "note").Name = "remark"
		field(m, "remark").Type = migrate.Varchar
		field(m, "remark").MaxLength = 10
	})
	q := &answers{}
	mustDetect(t, []step{shopInitial()}, []step{target}, q)
	if len(q.asked) != 0 {
		t.Errorf("asked %v, want no questions", q.asked)
	}
}

// plainItem is shop.Item under another name, without Meta indexes, whose
// explicit names Postgres keeps unique across tables.
func plainItem(name string) migrate.CreateModel {
	m := itemModel(nil)
	m.Name, m.Indexes, m.UniqueTogether = name, nil, nil
	return m
}

func plainStep(name string) step {
	return step{app: "shop", name: "0001_initial", ops: []migrate.Operation{tagModel(), plainItem(name)}}
}

func TestModelRename(t *testing.T) {
	q := &answers{renames: map[string]bool{"shop.Item->Product": true}}
	ms := mustDetect(t, []step{plainStep("Item")}, []step{plainStep("Product")}, q)
	checkMigration(t, ms[0], "shop", "0002_rename_item_product", []migrate.Dep{{App: "shop", Name: "0001_initial"}},
		[]migrate.Operation{migrate.RenameModel{OldName: "Item", NewName: "Product"}})
	if want := []string{"shop.Item->Product"}; !slices.Equal(q.asked, want) {
		t.Errorf("asked %v, want %v", q.asked, want)
	}
}

func TestModelRenameAnsweredNo(t *testing.T) {
	for _, q := range []migrate.Questioner{&answers{}, migrate.NonInteractiveQuestioner{}} {
		ms := mustDetect(t, []step{plainStep("Item")}, []step{plainStep("Product")}, q)
		checkMigration(t, ms[0], "shop", "0002_product_delete_item", []migrate.Dep{{App: "shop", Name: "0001_initial"}},
			[]migrate.Operation{plainItem("Product"), migrate.DeleteModel{Name: "Item"}})
	}
}

func TestAddRequiredFieldAsksForDefault(t *testing.T) {
	target := shopStep(func(m *migrate.CreateModel) {
		m.Fields = append(m.Fields, migrate.Field{Name: "quantity", Type: migrate.BigInt})
	})
	q := &answers{defaults: map[string]any{"add shop.Item.quantity": int64(0)}}
	ms := mustDetect(t, []step{shopInitial()}, []step{target}, q)
	checkMigration(t, ms[0], "shop", "0002_item_quantity", []migrate.Dep{{App: "shop", Name: "0001_initial"}},
		[]migrate.Operation{migrate.AddField{Model: "Item",
			Field: migrate.Field{Name: "quantity", Type: migrate.BigInt}, OneOffDefault: int64(0)}})

	_, err := detect(t, []step{shopInitial()}, []step{target}, migrate.NonInteractiveQuestioner{}, nil, "")
	if err == nil || !strings.Contains(err.Error(), "'quantity' to shop.Item") || !strings.Contains(err.Error(), "shop.Item.quantity") {
		t.Errorf("--noinput error = %v, want one naming shop.Item.quantity", err)
	}
}

func TestFieldsWithDefaultsOrNewModelsNeedNoQuestion(t *testing.T) {
	target := shopStep(func(m *migrate.CreateModel) {
		m.Fields = append(m.Fields,
			migrate.Field{Name: "stock", Type: migrate.BigInt, Default: 3},
			migrate.Field{Name: "tags", Type: migrate.ManyToMany, To: "shop.Tag"})
	}, migrate.CreateModel{Name: "Box", Fields: []migrate.Field{idField(), {Name: "size", Type: migrate.BigInt}}})
	if _, err := detect(t, []step{shopInitial()}, []step{target}, migrate.NonInteractiveQuestioner{}, nil, ""); err != nil {
		t.Fatal(err)
	}
}

func TestAlterToNonNullAsksForDefault(t *testing.T) {
	target := shopStep(func(m *migrate.CreateModel) { field(m, "note").Null = false })
	q := &answers{defaults: map[string]any{"alter shop.Item.note": ""}}
	ms := mustDetect(t, []step{shopInitial()}, []step{target}, q)
	checkMigration(t, ms[0], "shop", "0002_alter_item_note", []migrate.Dep{{App: "shop", Name: "0001_initial"}},
		[]migrate.Operation{migrate.AlterField{Model: "Item",
			Field: migrate.Field{Name: "note", Type: migrate.Text}, OneOffDefault: ""}})

	var warning strings.Builder
	ms = mustDetect(t, []step{shopInitial()}, []step{target}, migrate.NonInteractiveQuestioner{Out: &warning})
	if op := ms[0].Operations[0].(migrate.AlterField); op.OneOffDefault != nil {
		t.Errorf("--noinput OneOffDefault = %#v, want none", op.OneOffDefault)
	}
	if !strings.Contains(warning.String(), "shop.Item.note becomes non-nullable") {
		t.Errorf("--noinput warning = %q", warning.String())
	}
}

func TestModelsPointingAtEachOther(t *testing.T) {
	a := migrate.CreateModel{Name: "A", Fields: []migrate.Field{idField(),
		{Name: "b", Type: migrate.ForeignKey, To: "shop.B", OnDelete: migrate.Cascade, Index: true}}}
	b := migrate.CreateModel{Name: "B", Fields: []migrate.Field{idField(),
		{Name: "a", Type: migrate.ForeignKey, To: "shop.A", OnDelete: migrate.Cascade, Index: true}},
		Indexes: []migrate.Index{{Name: "b_a_idx", Fields: []string{"a"}}}}
	target := step{app: "shop", ops: []migrate.Operation{
		migrate.CreateModel{Name: "A", Fields: []migrate.Field{idField()}},
		migrate.CreateModel{Name: "B", Fields: b.Fields, Indexes: b.Indexes},
		migrate.AddField{Model: "A", Field: a.Fields[1]},
	}}
	// A points to B, so B is created first, and its relation back to A (with
	// the index using it) waits until A exists. New tables have no rows, so
	// no default is asked for.
	ms := mustDetect(t, nil, []step{target}, migrate.NonInteractiveQuestioner{})
	checkMigration(t, ms[0], "shop", "0001_initial", nil, []migrate.Operation{
		migrate.CreateModel{Name: "B", Fields: []migrate.Field{idField()}},
		a,
		migrate.AddField{Model: "B", Field: b.Fields[1]},
		migrate.AddIndex{Model: "B", Index: b.Indexes[0]},
	})

	// Deleting both removes one side of the cycle first.
	existing := target
	existing.name = "0001_initial"
	ms = mustDetect(t, []step{existing}, []step{{app: "shop", ops: []migrate.Operation{tagModel()}}}, &answers{})
	checkMigration(t, ms[0], "shop", "0002_tag_remove_a_b_delete_b_delete_a", []migrate.Dep{{App: "shop", Name: "0001_initial"}},
		[]migrate.Operation{
			tagModel(),
			migrate.RemoveField{Model: "A", Name: "b"},
			migrate.DeleteModel{Name: "B"},
			migrate.DeleteModel{Name: "A"},
		})
}

func postModel() migrate.CreateModel {
	return migrate.CreateModel{Name: "Post", Fields: []migrate.Field{idField(),
		{Name: "tag", Type: migrate.ForeignKey, To: "shop.Tag", OnDelete: migrate.Cascade, Index: true}}}
}

func TestCrossAppForeignKeyDependsOnLatestMigration(t *testing.T) {
	second := step{app: "shop", name: "0002_item_sku", ops: []migrate.Operation{
		migrate.AddField{Model: "Item", Field: migrate.Field{Name: "sku", Type: migrate.Text, Null: true}}}}
	target := shopStep(func(m *migrate.CreateModel) {
		m.Fields = append(m.Fields, migrate.Field{Name: "sku", Type: migrate.Text, Null: true})
	})
	ms := mustDetect(t, []step{shopInitial(), second},
		[]step{target, {app: "blog", ops: []migrate.Operation{postModel()}}}, &answers{})
	if len(ms) != 1 {
		t.Fatalf("got %d migrations, want 1", len(ms))
	}
	checkMigration(t, ms[0], "blog", "0001_initial", []migrate.Dep{{App: "shop", Name: "0002_item_sku"}},
		[]migrate.Operation{postModel()})
}

func TestCrossAppForeignKeyToNewModel(t *testing.T) {
	target := []step{
		{app: "shop", ops: []migrate.Operation{tagModel()}},
		{app: "blog", ops: []migrate.Operation{postModel()}},
	}
	ms := mustDetect(t, nil, target, &answers{})
	if len(ms) != 2 {
		t.Fatalf("got %d migrations, want 2", len(ms))
	}
	checkMigration(t, ms[0], "shop", "0001_initial", nil, []migrate.Operation{tagModel()})
	checkMigration(t, ms[1], "blog", "0001_initial", []migrate.Dep{{App: "shop", Name: "0001_initial"}},
		[]migrate.Operation{postModel()})

	// Asking for blog alone still brings the shop migration it needs.
	only, err := detect(t, nil, target, &answers{}, []string{"blog"}, "")
	if err != nil || len(only) != 2 {
		t.Errorf("makemigrations blog: %d migrations, err %v; want both", len(only), err)
	}
	only, err = detect(t, nil, target, &answers{}, []string{"shop"}, "")
	if err != nil || len(only) != 1 || only[0].App() != "shop" {
		t.Errorf("makemigrations shop: %v, err %v; want shop's alone", only, err)
	}
}

func TestDeletingATargetWaitsForTheOtherApp(t *testing.T) {
	existing := []step{
		{app: "shop", name: "0001_initial", ops: []migrate.Operation{tagModel()}},
		{app: "blog", name: "0001_initial", ops: []migrate.Operation{postModel()}},
	}
	target := []step{
		{app: "shop", ops: []migrate.Operation{migrate.CreateModel{Name: "Box", Fields: []migrate.Field{idField()}}}},
		{app: "blog", ops: []migrate.Operation{migrate.CreateModel{Name: "Post", Fields: []migrate.Field{idField()}}}},
	}
	ms := mustDetect(t, existing, target, &answers{})
	if len(ms) != 2 {
		t.Fatalf("got %d migrations, want 2", len(ms))
	}
	checkMigration(t, ms[0], "blog", "0002_remove_post_tag", []migrate.Dep{{App: "blog", Name: "0001_initial"}},
		[]migrate.Operation{migrate.RemoveField{Model: "Post", Name: "tag"}})
	checkMigration(t, ms[1], "shop", "0002_box_delete_tag",
		[]migrate.Dep{{App: "shop", Name: "0001_initial"}, {App: "blog", Name: "0002_remove_post_tag"}},
		[]migrate.Operation{migrate.CreateModel{Name: "Box", Fields: []migrate.Field{idField()}}, migrate.DeleteModel{Name: "Tag"}})
}

func TestNumberingAndName(t *testing.T) {
	second := step{app: "shop", name: "0002_custom", ops: []migrate.Operation{
		migrate.RunSQL{SQL: "UPDATE shop_item SET note = 'x'"}}}
	target := shopStep(func(m *migrate.CreateModel) { dropField(m, "note") })
	ms, err := detect(t, []step{shopInitial(), second}, []step{target}, &answers{}, nil, "drop_note")
	if err != nil {
		t.Fatal(err)
	}
	checkMigration(t, ms[0], "shop", "0003_drop_note", []migrate.Dep{{App: "shop", Name: "0002_custom"}},
		[]migrate.Operation{migrate.RemoveField{Model: "Item", Name: "note"}})
}

func TestHandEditedMigrationStillReplays(t *testing.T) {
	second := step{app: "shop", name: "0002_backfill", ops: []migrate.Operation{
		migrate.RunSQL{SQL: "UPDATE shop_item SET note = 'x'", ReverseSQL: "UPDATE shop_item SET note = NULL"}}}
	ms := mustDetect(t, []step{shopInitial(), second}, []step{shopStep(nil)}, &answers{})
	if len(ms) != 0 {
		t.Errorf("got %d migrations after a RunSQL migration, want none", len(ms))
	}
}

func TestLongNameEndsWithAndMore(t *testing.T) {
	target := shopStep(func(m *migrate.CreateModel) {
		m.Fields = append(m.Fields,
			migrate.Field{Name: "first_long_field_name", Type: migrate.Text, Null: true},
			migrate.Field{Name: "second_long_field_name", Type: migrate.Text, Null: true},
			migrate.Field{Name: "third", Type: migrate.Text, Null: true})
	})
	ms := mustDetect(t, []step{shopInitial()}, []step{target}, &answers{})
	// Django's rule: fragments are joined while the result stays within 52
	// characters, so the second field's fragment no longer fits.
	if want := "0002_item_first_long_field_name_and_more"; ms[0].Name != want {
		t.Errorf("name = %s, want %s", ms[0].Name, want)
	}
}

func TestConflictStopsMakemigrations(t *testing.T) {
	r := migrate.NewRegistry()
	r.Register("shop", migrate.Migration{Name: "0001_initial", Operations: shopInitial().ops})
	for _, name := range []string{"0002_a", "0002_b"} {
		r.Register("shop", migrate.Migration{Name: name, Dependencies: []migrate.Dep{{App: "shop", Name: "0001_initial"}},
			Operations: []migrate.Operation{migrate.RunSQL{SQL: "SELECT 1"}}})
	}
	g, err := r.Graph()
	if err != nil {
		t.Fatal(err)
	}
	a := &migrate.Autodetector{Graph: g, Models: stateOf(t, shopStep(nil)), Apps: []string{"shop"}, Questioner: &answers{}}
	var conflict *migrate.ConflictError
	if _, err := a.Changes(nil, ""); !errors.As(err, &conflict) {
		t.Errorf("Changes error = %v, want a ConflictError", err)
	}
}

func TestUnregisteredAppsAreLeftAlone(t *testing.T) {
	existing := []step{shopInitial(), {app: "legacy", name: "0001_initial", ops: []migrate.Operation{
		migrate.CreateModel{Name: "Old", Fields: []migrate.Field{idField()}}}}}
	a := &migrate.Autodetector{
		Graph: chain(t, existing...), Models: stateOf(t, shopStep(nil)), Apps: []string{"shop"}, Questioner: &answers{},
	}
	ms, err := a.Changes(nil, "")
	if err != nil || len(ms) != 0 {
		t.Errorf("Changes = %v, %v; want no migrations", ms, err)
	}
}

// Event has every kind of date field. It is not in testModels, so the
// other tests' expected migrations stay as they are.
type Event struct {
	painless.Model
	On    painless.Date
	Ends  *painless.Date
	Opens painless.Date `painless:"default=2026-01-01"`
	Added painless.Date `painless:"auto_now_add"`
}

func eventState(t *testing.T) *migrate.State {
	t.Helper()
	r, err := schema.Build(schema.AppSpec{Label: "shop", Models: []any{Event{}}})
	if err != nil {
		t.Fatal(err)
	}
	return migrate.FromRegistry(r)
}

func TestDateFields(t *testing.T) {
	empty := chain(t)
	a := &migrate.Autodetector{Graph: empty, Models: eventState(t), Apps: []string{"shop"}, Questioner: &answers{}}
	ms, err := a.Changes(nil, "")
	if err != nil || len(ms) != 1 {
		t.Fatalf("changes %v, err %v", ms, err)
	}
	checkMigration(t, ms[0], "shop", "0001_initial", nil, []migrate.Operation{
		migrate.CreateModel{Name: "Event", Fields: []migrate.Field{
			idField(),
			{Name: "on", Type: migrate.Date},
			{Name: "ends", Type: migrate.Date, Null: true},
			{Name: "opens", Type: migrate.Date, Default: "2026-01-01"},
			{Name: "added", Type: migrate.Date},
		}},
	})
	before, err := empty.State(nil)
	if err != nil {
		t.Fatal(err)
	}
	plans, _, err := ms[0].Forwards(before)
	if err != nil {
		t.Fatal(err)
	}
	sql := plans[0].Steps[0].SQL
	for _, col := range []string{`"on" date NOT NULL`, `"ends" date NULL`, `"opens" date DEFAULT '2026-01-01' NOT NULL`, `"added" date NOT NULL`} {
		if !strings.Contains(sql, col) {
			t.Errorf("CREATE TABLE lacks %s:\n%s", col, sql)
		}
	}

	// A time.Time field that becomes a painless.Date is altered.
	existing := step{app: "shop", name: "0001_initial", ops: []migrate.Operation{
		migrate.CreateModel{Name: "Event", Fields: []migrate.Field{
			idField(),
			{Name: "on", Type: migrate.Timestamp},
			{Name: "ends", Type: migrate.Date, Null: true},
			{Name: "opens", Type: migrate.Date, Default: "2026-01-01"},
			{Name: "added", Type: migrate.Date},
		}},
	}}
	a = &migrate.Autodetector{Graph: chain(t, existing), Models: eventState(t), Apps: []string{"shop"}, Questioner: &answers{}}
	ms, err = a.Changes(nil, "")
	if err != nil || len(ms) != 1 {
		t.Fatalf("changes %v, err %v", ms, err)
	}
	checkMigration(t, ms[0], "shop", "0002_alter_event_on", []migrate.Dep{{App: "shop", Name: "0001_initial"}}, []migrate.Operation{
		migrate.AlterField{Model: "Event", Field: migrate.Field{Name: "on", Type: migrate.Date}},
	})
}
