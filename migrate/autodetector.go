package migrate

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Samarthegde/go-painless/schema"
)

// Autodetector works out the migrations makemigrations writes: it compares
// the models as registered with the state rebuilt from existing migrations,
// asks its Questioner about renames and missing defaults, and groups the
// operations into one new migration per app that changed.
type Autodetector struct {
	Graph      *Graph     // the existing migrations
	Models     *State     // the models as registered, from FromRegistry
	Apps       []string   // registered app labels; other apps' migrated models are left alone
	Questioner Questioner // asked about renames and one-off defaults
}

// Changes returns the new migrations, each after the ones it depends on.
// With only, it returns those apps' migrations and any other new migration
// they depend on. name, when not empty, replaces the automatic part of each
// migration's name, as in 0003_name. It returns no migrations when nothing
// changed.
func (a *Autodetector) Changes(only []string, name string) ([]*Migration, error) {
	if err := a.Graph.CheckConflicts(); err != nil {
		return nil, err
	}
	from, err := a.Graph.State(a.Graph.Order())
	if err != nil {
		return nil, err
	}
	to := a.Models.Clone()
	for _, m := range from.Models() {
		if !slices.Contains(a.Apps, m.App) {
			to.models[m.Label()] = m.clone()
		}
	}
	d := &detector{cur: from.Clone(), to: to, q: a.Questioner, existed: map[string]bool{}}
	for label := range from.models {
		d.existed[label] = true
	}
	if err := d.run(); err != nil {
		return nil, err
	}
	migrations, err := a.split(d.ops, name)
	if err != nil {
		return nil, err
	}
	if len(only) > 0 {
		migrations = keepApps(migrations, only)
	}
	if err := verify(from, to, migrations, len(only) > 0); err != nil {
		return nil, err
	}
	return migrations, nil
}

// appOp is one generated operation and the app whose migration it goes in.
type appOp struct {
	app  string
	op   Operation
	refs []string // labels of models in other apps that the operation refers to
}

// detector generates operations, applying each to cur so that later steps
// see the models as the earlier operations leave them.
type detector struct {
	cur, to *State
	q       Questioner
	existed map[string]bool // models that had a table before this run: their rows need defaults
	ops     []appOp
}

func (d *detector) emit(app string, op Operation) error {
	op = d.compact(app, op)
	refs := d.refsBefore(app, op)
	if err := op.apply(app, d.cur); err != nil {
		return fmt.Errorf("makemigrations generated an operation it can't apply (%s): %w", op.Describe(), err)
	}
	refs = append(refs, refsAfter(op)...)
	var other []string
	for _, r := range refs {
		if appOf(r) != app && !slices.Contains(other, r) {
			other = append(other, r)
		}
	}
	d.ops = append(d.ops, appOp{app: app, op: op, refs: other})
	return nil
}

// compact leaves out the column and join table names that only repeat their
// defaults, so migration files spell out just the names a model chose.
func (d *detector) compact(app string, op Operation) Operation {
	switch o := op.(type) {
	case CreateModel:
		table := o.Table
		if table == "" {
			table = schema.TableName(app, o.Name)
		}
		fields := make([]Field, len(o.Fields))
		for i, f := range o.Fields {
			fields[i] = compactField(table, f)
		}
		o.Fields = fields
		return o
	case AddField:
		o.Field = compactField(d.cur.Model(app, o.Model).Table, o.Field)
		return o
	case AlterField:
		o.Field = compactField(d.cur.Model(app, o.Model).Table, o.Field)
		return o
	}
	return op
}

func compactField(table string, f Field) Field {
	if f.Column == defaultColumn(f) {
		f.Column = ""
	}
	if f.Type == ManyToMany && f.JoinTable == schema.JoinTableName(table, f.Name) {
		f.JoinTable = ""
	}
	return f
}

func appOf(label string) string {
	app, _, _ := strings.Cut(label, ".")
	return app
}

// refsBefore lists the models that what op removes refers to.
func (d *detector) refsBefore(app string, op Operation) []string {
	switch o := op.(type) {
	case DeleteModel:
		return relationTargets(d.cur.Model(app, o.Name).Fields)
	case RemoveField:
		return relationTargets([]Field{*d.cur.Model(app, o.Model).Field(o.Name)})
	case AlterField:
		return relationTargets([]Field{*d.cur.Model(app, o.Model).Field(o.Field.Name)})
	}
	return nil
}

// refsAfter lists the models that what op adds refers to.
func refsAfter(op Operation) []string {
	switch o := op.(type) {
	case CreateModel:
		return relationTargets(o.Fields)
	case AddField:
		return relationTargets([]Field{o.Field})
	case AlterField:
		return relationTargets([]Field{o.Field})
	}
	return nil
}

func relationTargets(fields []Field) []string {
	var labels []string
	for _, f := range fields {
		if f.To != "" {
			labels = append(labels, f.To)
		}
	}
	return labels
}

// run generates the operations in an order every step can be applied in:
// renames first, so the rest compares like with like; removals of indexes,
// unique_together sets and fields before what they used goes away; additions
// before what uses them.
func (d *detector) run() error {
	steps := []func() error{
		d.renameModels,
		d.createModels,
		d.alterTables,
		d.renameFields,
		d.removeIndexes,
		d.reduceUniqueTogether,
		d.removeFields,
		d.addFields,
		d.alterFields,
		d.deleteModels,
		d.addIndexes,
		d.setUniqueTogether,
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return err
		}
	}
	return nil
}

// added returns the target's models missing from cur, sorted by label.
func (d *detector) added() []*ModelState {
	var models []*ModelState
	for _, m := range d.to.Models() {
		if d.cur.models[m.Label()] == nil {
			models = append(models, m)
		}
	}
	return models
}

// removed returns cur's models missing from the target, sorted by label.
func (d *detector) removed() []*ModelState {
	var models []*ModelState
	for _, m := range d.cur.Models() {
		if d.to.models[m.Label()] == nil {
			models = append(models, m)
		}
	}
	return models
}

// kept returns the models in both cur and the target, as pairs, sorted by
// label.
func (d *detector) kept() [][2]*ModelState {
	var pairs [][2]*ModelState
	for _, m := range d.cur.Models() {
		if t := d.to.models[m.Label()]; t != nil {
			pairs = append(pairs, [2]*ModelState{m, t})
		}
	}
	return pairs
}

func (d *detector) renameModels() error {
	removed := d.removed()
	used := map[*ModelState]bool{} // by pointer, since RenameModel changes the label
	for _, add := range d.added() {
		for _, rem := range removed {
			if used[rem] || rem.App != add.App || !sameFields(rem, add) {
				continue
			}
			yes, err := d.q.AskRenameModel(rem, add)
			if err != nil {
				return err
			}
			if !yes {
				continue
			}
			used[rem] = true
			if err := d.emit(add.App, RenameModel{OldName: rem.Name, NewName: add.Name}); err != nil {
				return err
			}
			d.existed[add.Label()] = true
			break
		}
	}
	return nil
}

// sameFields reports whether models a and b have the same fields, allowing
// for names that follow the model's name or table.
func sameFields(a, b *ModelState) bool {
	if len(a.Fields) != len(b.Fields) {
		return false
	}
	for _, fa := range a.Fields {
		fb := b.Field(fa.Name)
		if fb == nil || !fieldsMatch(a, fa, b, *fb) {
			return false
		}
	}
	return true
}

// fieldsMatch reports whether field fa of model a and field fb of model b are
// the same apart from their names and what follows from them: a default
// column, a default join table, and a relation to the model itself.
func fieldsMatch(a *ModelState, fa Field, b *ModelState, fb Field) bool {
	x, y := fa, fb
	x.Name = y.Name
	if fa.Column == defaultColumn(fa) && fb.Column == defaultColumn(fb) {
		x.Column = y.Column
	}
	if fa.Type == ManyToMany && fa.JoinTable == schema.JoinTableName(a.Table, fa.Name) &&
		fb.JoinTable == schema.JoinTableName(b.Table, fb.Name) {
		x.JoinTable = y.JoinTable
	}
	if fa.To == a.Label() && fb.To == b.Label() {
		x.To = y.To
	}
	return fieldEqual(x, y)
}

// fieldEqual compares two fields, treating NaN defaults as equal.
func fieldEqual(a, b Field) bool {
	fa, aFloat := a.Default.(float64)
	fb, bFloat := b.Default.(float64)
	if aFloat && bFloat && math.IsNaN(fa) && math.IsNaN(fb) {
		a.Default, b.Default = nil, nil
	}
	return a == b
}

// createModels creates the new models, each after the models it points to
// where it can. A relation to a model not created yet, as in a cycle, is
// left for addFields, and so are the indexes and unique_together sets that
// use it.
func (d *detector) createModels() error {
	for _, m := range creationOrder(d.added()) {
		op := CreateModel{Name: m.Name}
		if m.Table != schema.TableName(m.App, m.Name) {
			op.Table = m.Table
		}
		deferred := map[string]bool{}
		for _, f := range m.Fields {
			if f.To != "" && f.To != m.Label() && d.cur.target(f.To) == nil {
				deferred[f.Name] = true
				continue
			}
			op.Fields = append(op.Fields, f)
		}
		uses := func(names []string) bool {
			return slices.ContainsFunc(names, func(n string) bool { return deferred[strings.TrimPrefix(n, "-")] })
		}
		for _, idx := range m.Indexes {
			if !uses(idx.Fields) {
				op.Indexes = append(op.Indexes, Index{Name: idx.Name, Fields: slices.Clone(idx.Fields)})
			}
		}
		for _, g := range m.UniqueTogether {
			if !uses(g) {
				op.UniqueTogether = append(op.UniqueTogether, slices.Clone(g))
			}
		}
		if err := d.emit(m.App, op); err != nil {
			return err
		}
	}
	return nil
}

// creationOrder sorts models so each comes after the models it points to,
// except where they point to each other.
func creationOrder(models []*ModelState) []*ModelState {
	byLabel := map[string]*ModelState{}
	for _, m := range models {
		byLabel[m.Label()] = m
	}
	var order []*ModelState
	state := map[string]int{} // 1 visiting, 2 done
	var visit func(m *ModelState)
	visit = func(m *ModelState) {
		if state[m.Label()] != 0 {
			return
		}
		state[m.Label()] = 1
		for _, f := range m.Fields {
			if t := byLabel[f.To]; t != nil && t != m {
				visit(t)
			}
		}
		state[m.Label()] = 2
		order = append(order, m)
	}
	for _, m := range models {
		visit(m)
	}
	return order
}

func (d *detector) alterTables() error {
	for _, p := range d.kept() {
		cur, want := p[0], p[1]
		if cur.Table == want.Table {
			continue
		}
		op := AlterModelTable{Name: want.Name}
		if want.Table != schema.TableName(want.App, want.Name) {
			op.Table = want.Table
		}
		if err := d.emit(want.App, op); err != nil {
			return err
		}
	}
	return nil
}

// replaced reports whether a field kept under its name must be removed and
// added again, because AlterField can't change it into the new definition.
func replaced(old, new Field) bool {
	return (old.Type == ManyToMany) != (new.Type == ManyToMany) ||
		old.Type == ManyToMany && old.To != new.To
}

func (d *detector) renameFields() error {
	for _, p := range d.kept() {
		cur, want := p[0], p[1]
		var removed []Field
		for _, f := range cur.Fields {
			if want.Field(f.Name) == nil {
				removed = append(removed, f)
			}
		}
		used := map[string]bool{}
		for _, add := range want.Fields {
			if cur.Field(add.Name) != nil {
				continue
			}
			for _, rem := range removed {
				if used[rem.Name] || !fieldsMatch(cur, rem, want, add) {
					continue
				}
				yes, err := d.q.AskRenameField(want, rem.Name, add.Name)
				if err != nil {
					return err
				}
				if !yes {
					continue
				}
				used[rem.Name] = true
				if err := d.emit(want.App, RenameField{Model: want.Name, OldName: rem.Name, NewName: add.Name}); err != nil {
					return err
				}
				break
			}
		}
	}
	return nil
}

func hasIndex(m *ModelState, idx Index) bool {
	return slices.ContainsFunc(m.Indexes, func(i Index) bool {
		return i.Name == idx.Name && slices.Equal(i.Fields, idx.Fields)
	})
}

func hasGroup(groups [][]string, g []string) bool {
	return slices.ContainsFunc(groups, func(h []string) bool { return slices.Equal(g, h) })
}

func (d *detector) removeIndexes() error {
	for _, p := range d.kept() {
		cur, want := p[0], p[1]
		for _, idx := range slices.Clone(cur.Indexes) {
			if !hasIndex(want, idx) {
				if err := d.emit(want.App, RemoveIndex{Model: want.Name, Name: idx.Name}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// reduceUniqueTogether drops the unique_together sets the target no longer
// has when they use a field about to be removed, since RemoveField refuses a
// field still in use. setUniqueTogether sets the rest at the end, in one
// operation where nothing is removed.
func (d *detector) reduceUniqueTogether() error {
	for _, p := range d.kept() {
		cur, want := p[0], p[1]
		var keep [][]string
		needed := false
		for _, g := range cur.UniqueTogether {
			if hasGroup(want.UniqueTogether, g) {
				keep = append(keep, slices.Clone(g))
				continue
			}
			needed = needed || slices.ContainsFunc(g, func(name string) bool {
				nf := want.Field(name)
				return nf == nil || replaced(*cur.Field(name), *nf)
			})
		}
		if needed {
			if err := d.emit(want.App, AlterUniqueTogether{Model: want.Name, UniqueTogether: keep}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *detector) removeFields() error {
	for _, p := range d.kept() {
		cur, want := p[0], p[1]
		for _, f := range slices.Clone(cur.Fields) {
			if nf := want.Field(f.Name); nf == nil || replaced(f, *nf) {
				if err := d.emit(want.App, RemoveField{Model: want.Name, Name: f.Name}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (d *detector) addFields() error {
	for _, p := range d.kept() {
		cur, want := p[0], p[1]
		for _, f := range want.Fields {
			if cur.Field(f.Name) != nil {
				continue
			}
			op := AddField{Model: want.Name, Field: f}
			if d.existed[want.Label()] && f.hasColumn() && !f.Null && f.Default == nil {
				v, err := d.q.AskAddDefault(want, f)
				if err != nil {
					return err
				}
				op.OneOffDefault = v
			}
			if err := d.emit(want.App, op); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *detector) alterFields() error {
	for _, p := range d.kept() {
		cur, want := p[0], p[1]
		for _, f := range want.Fields {
			old := cur.Field(f.Name)
			if old == nil || fieldEqual(*old, f) {
				continue
			}
			op := AlterField{Model: want.Name, Field: f}
			if d.existed[want.Label()] && old.Null && !f.Null {
				v, err := d.q.AskAlterDefault(want, f)
				if err != nil {
					return err
				}
				op.OneOffDefault = v
			}
			if err := d.emit(want.App, op); err != nil {
				return err
			}
		}
	}
	return nil
}

// deleteModels deletes the removed models, each before the models it points
// to. Where removed models point to each other in a cycle, those relation
// fields are removed first.
func (d *detector) deleteModels() error {
	pending := map[string]*ModelState{}
	for _, m := range d.removed() {
		pending[m.Label()] = m
	}
	pointedTo := func(label string) bool {
		for other, m := range pending {
			if other != label && slices.ContainsFunc(m.Fields, func(f Field) bool { return f.To == label }) {
				return true
			}
		}
		return false
	}
	for len(pending) > 0 {
		labels := slices.Sorted(maps.Keys(pending))
		progressed := false
		for _, label := range labels {
			if pointedTo(label) {
				continue
			}
			m := pending[label]
			if err := d.emit(m.App, DeleteModel{Name: m.Name}); err != nil {
				return err
			}
			delete(pending, label)
			progressed = true
		}
		if !progressed {
			// Every pending model is pointed to by another: break the cycle
			// at the first one by removing its relations to the others.
			if err := d.removeRelations(pending[labels[0]], pending); err != nil {
				return err
			}
		}
	}
	return nil
}

// removeRelations removes the fields of m that point to the other models in
// targets, after the indexes and unique_together sets that use them.
func (d *detector) removeRelations(m *ModelState, targets map[string]*ModelState) error {
	names := map[string]bool{}
	for _, f := range m.Fields {
		if f.To != m.Label() && targets[f.To] != nil {
			names[f.Name] = true
		}
	}
	uses := func(fields []string) bool {
		return slices.ContainsFunc(fields, func(n string) bool { return names[strings.TrimPrefix(n, "-")] })
	}
	for _, idx := range slices.Clone(m.Indexes) {
		if uses(idx.Fields) {
			if err := d.emit(m.App, RemoveIndex{Model: m.Name, Name: idx.Name}); err != nil {
				return err
			}
		}
	}
	var keep [][]string
	for _, g := range m.UniqueTogether {
		if !uses(g) {
			keep = append(keep, slices.Clone(g))
		}
	}
	if len(keep) != len(m.UniqueTogether) {
		if err := d.emit(m.App, AlterUniqueTogether{Model: m.Name, UniqueTogether: keep}); err != nil {
			return err
		}
	}
	for _, f := range slices.Clone(m.Fields) {
		if names[f.Name] {
			if err := d.emit(m.App, RemoveField{Model: m.Name, Name: f.Name}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *detector) addIndexes() error {
	for _, p := range d.kept() {
		cur, want := p[0], p[1]
		for _, idx := range want.Indexes {
			if !hasIndex(cur, idx) {
				op := AddIndex{Model: want.Name, Index: Index{Name: idx.Name, Fields: slices.Clone(idx.Fields)}}
				if err := d.emit(want.App, op); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (d *detector) setUniqueTogether() error {
	for _, p := range d.kept() {
		cur, want := p[0], p[1]
		same := len(cur.UniqueTogether) == len(want.UniqueTogether)
		for _, g := range want.UniqueTogether {
			same = same && hasGroup(cur.UniqueTogether, g)
		}
		if !same {
			op := AlterUniqueTogether{Model: want.Name, UniqueTogether: cloneGroups(want.UniqueTogether)}
			if err := d.emit(want.App, op); err != nil {
				return err
			}
		}
	}
	return nil
}

// split groups the operations into one new migration per app, keeping their
// order, and works out each migration's dependencies.
func (a *Autodetector) split(ops []appOp, name string) ([]*Migration, error) {
	byApp := map[string]*Migration{}
	var apps []string
	for _, o := range ops {
		m := byApp[o.app]
		if m == nil {
			m = &Migration{app: o.app}
			byApp[o.app] = m
			apps = append(apps, o.app)
		}
		m.Operations = append(m.Operations, o.op)
	}
	slices.Sort(apps)
	for _, app := range apps {
		m := byApp[app]
		nodes := a.Graph.Nodes(app)
		suffix := name
		if suffix == "" {
			suffix = suggestName(m.Operations, len(nodes) == 0)
		}
		m.Name = fmt.Sprintf("%04d_%s", nextNumber(nodes), suffix)
		if leaves := a.Graph.Leaves(app); len(leaves) == 1 {
			m.Dependencies = []Dep{leaves[0]}
		}
	}
	addDep := func(m *Migration, d Dep) {
		if !slices.Contains(m.Dependencies, d) {
			m.Dependencies = append(m.Dependencies, d)
		}
	}
	for _, o := range ops {
		m := byApp[o.app]
		for _, label := range o.refs {
			other := appOf(label)
			om := byApp[other]
			switch {
			case om != nil && creates(om, label):
				addDep(m, om.Key())
			case om != nil && destroys(om, label):
				addDep(om, m.Key())
			default:
				if leaves := a.Graph.Leaves(other); len(leaves) == 1 {
					addDep(m, leaves[0])
				}
			}
		}
	}
	migrations := make([]*Migration, 0, len(apps))
	for _, app := range apps {
		migrations = append(migrations, byApp[app])
	}
	return dependencyOrder(migrations)
}

// creates reports whether migration m creates the model with this label,
// under that name.
func creates(m *Migration, label string) bool {
	for _, op := range m.Operations {
		switch o := op.(type) {
		case CreateModel:
			if m.app+"."+o.Name == label {
				return true
			}
		case RenameModel:
			if m.app+"."+o.NewName == label {
				return true
			}
		}
	}
	return false
}

// destroys reports whether migration m deletes the model with this label.
func destroys(m *Migration, label string) bool {
	return slices.ContainsFunc(m.Operations, func(op Operation) bool {
		o, ok := op.(DeleteModel)
		return ok && m.app+"."+o.Name == label
	})
}

// dependencyOrder sorts new migrations so each comes after the new
// migrations it depends on, and reports a cycle between them.
func dependencyOrder(migrations []*Migration) ([]*Migration, error) {
	byKey := map[Dep]*Migration{}
	for _, m := range migrations {
		byKey[m.Key()] = m
	}
	var order []*Migration
	state := map[Dep]int{} // 1 visiting, 2 done
	var visit func(m *Migration, path []string) error
	visit = func(m *Migration, path []string) error {
		path = append(path, m.Key().String())
		switch state[m.Key()] {
		case 1:
			return fmt.Errorf("the new migrations depend on each other in a cycle (%s): "+
				"make the foreign keys between these apps in separate makemigrations runs, "+
				"adding one side first and the other in a later migration", strings.Join(path, " -> "))
		case 2:
			return nil
		}
		state[m.Key()] = 1
		for _, d := range m.Dependencies {
			if dm := byKey[d]; dm != nil {
				if err := visit(dm, path); err != nil {
					return err
				}
			}
		}
		state[m.Key()] = 2
		order = append(order, m)
		return nil
	}
	for _, m := range migrations {
		if err := visit(m, nil); err != nil {
			return nil, err
		}
	}
	return order, nil
}

// keepApps returns the migrations of the apps in only, and the new
// migrations of other apps that those depend on, directly or not.
func keepApps(migrations []*Migration, only []string) []*Migration {
	byKey := map[Dep]*Migration{}
	for _, m := range migrations {
		byKey[m.Key()] = m
	}
	keep := map[Dep]bool{}
	var mark func(m *Migration)
	mark = func(m *Migration) {
		if keep[m.Key()] {
			return
		}
		keep[m.Key()] = true
		for _, d := range m.Dependencies {
			if dm := byKey[d]; dm != nil {
				mark(dm)
			}
		}
	}
	for _, m := range migrations {
		if slices.Contains(only, m.app) {
			mark(m)
		}
	}
	return slices.DeleteFunc(slices.Clone(migrations), func(m *Migration) bool { return !keep[m.Key()] })
}

// verify replays the new migrations on from and checks that they leave the
// models as registered. With partial set, only the apps given migrations are
// compared, since others were left out on purpose.
func verify(from, to *State, migrations []*Migration, partial bool) error {
	s := from.Clone()
	for _, m := range migrations {
		if err := m.apply(s); err != nil {
			return fmt.Errorf("makemigrations generated migrations that don't replay: %w", err)
		}
	}
	apps := map[string]bool{}
	for _, m := range migrations {
		apps[m.app] = true
	}
	for _, label := range slices.Sorted(maps.Keys(unionKeys(s.models, to.models))) {
		if partial && !apps[appOf(label)] {
			continue
		}
		got, want := s.models[label], to.models[label]
		if got == nil || want == nil || !sameModel(got, want) {
			return fmt.Errorf("makemigrations generated migrations that leave %s different from its model; "+
				"please report this, with the models and migrations involved", label)
		}
	}
	return nil
}

func unionKeys(a, b map[string]*ModelState) map[string]bool {
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	return keys
}

// sameModel compares two states of a model. Field order doesn't matter, since
// fields added later come last in the replayed state, and neither do the
// order of indexes and unique_together sets.
func sameModel(a, b *ModelState) bool {
	if a.Table != b.Table || len(a.Fields) != len(b.Fields) ||
		len(a.Indexes) != len(b.Indexes) || len(a.UniqueTogether) != len(b.UniqueTogether) {
		return false
	}
	for _, f := range a.Fields {
		g := b.Field(f.Name)
		if g == nil || !fieldEqual(f, *g) {
			return false
		}
	}
	for _, idx := range a.Indexes {
		if !hasIndex(b, idx) {
			return false
		}
	}
	for _, g := range a.UniqueTogether {
		if !hasGroup(b.UniqueTogether, g) {
			return false
		}
	}
	return true
}

// nextNumber returns the number after the highest numbered migration name.
func nextNumber(nodes []Dep) int {
	highest := 0
	for _, d := range nodes {
		digits := strings.IndexFunc(d.Name, func(r rune) bool { return !unicode.IsDigit(r) })
		if digits < 0 {
			digits = len(d.Name)
		}
		if n, err := strconv.Atoi(d.Name[:digits]); err == nil && n > highest {
			highest = n
		}
	}
	return highest + 1
}

// maxNameLength is where Django stops adding operations to a migration's
// automatic name and ends it with _and_more.
const maxNameLength = 52

// suggestName is Django's automatic migration name: "initial" for an app's
// first migration, otherwise the operations' name fragments joined by "_",
// ending with "_and_more" once that grows too long. Where Django would use a
// timestamp, for operations without a fragment such as RunSQL, it is "auto".
func suggestName(ops []Operation, initial bool) string {
	if initial {
		return "initial"
	}
	var fragments []string
	for _, op := range ops {
		f := nameFragment(op)
		if f == "" {
			return "auto"
		}
		fragments = append(fragments, f)
	}
	if len(fragments) == 0 {
		return "auto"
	}
	name := fragments[0]
	for _, f := range fragments[1:] {
		next := name + "_" + f
		if len(next) > maxNameLength {
			return name + "_and_more"
		}
		name = next
	}
	return name
}

// nameFragment is the part of an automatic migration name an operation
// contributes, as Django's migration_name_fragment, or "" for none.
func nameFragment(op Operation) string {
	low := strings.ToLower
	switch o := op.(type) {
	case CreateModel:
		return low(o.Name)
	case DeleteModel:
		return "delete_" + low(o.Name)
	case RenameModel:
		return "rename_" + low(o.OldName) + "_" + low(o.NewName)
	case AlterModelTable:
		return "alter_" + low(o.Name) + "_table"
	case AddField:
		return low(o.Model) + "_" + o.Field.Name
	case RemoveField:
		return "remove_" + low(o.Model) + "_" + o.Name
	case AlterField:
		return "alter_" + low(o.Model) + "_" + o.Field.Name
	case RenameField:
		return "rename_" + o.OldName + "_" + low(o.Model) + "_" + o.NewName
	case AddIndex:
		return low(o.Model) + "_" + low(o.Index.Name)
	case RemoveIndex:
		return "remove_" + low(o.Model) + "_" + low(o.Name)
	case AlterUniqueTogether:
		return "alter_" + low(o.Model) + "_unique_together"
	}
	return ""
}
