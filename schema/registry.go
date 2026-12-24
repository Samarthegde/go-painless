package schema

import (
	"fmt"
	"reflect"
	"regexp"
)

// AppSpec is one app and its models, as given to painless.App.
type AppSpec struct {
	Label  string
	Models []any
}

// Registry holds every registered model once the startup checks pass.
type Registry struct {
	apps   []string
	models []*ModelInfo
	byType map[reflect.Type]*ModelInfo
}

var appLabelPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Build reads every app's models and runs the startup checks. It returns a
// *CheckError listing every problem found, so they can all be fixed at once.
func Build(apps ...AppSpec) (*Registry, error) {
	r := &Registry{byType: map[reflect.Type]*ModelInfo{}}
	var problems []Problem
	seenApps := map[string]bool{}
	for _, app := range apps {
		if !appLabelPattern.MatchString(app.Label) {
			problems = append(problems, Problem{app.Label, fmt.Sprintf(
				"app label %q must be lowercase letters, digits and _, starting with a letter", app.Label)})
		}
		if seenApps[app.Label] {
			problems = append(problems, Problem{app.Label, "app is registered twice"})
			continue
		}
		seenApps[app.Label] = true
		r.apps = append(r.apps, app.Label)
		for _, v := range app.Models {
			m, ps := parseModel(app.Label, v)
			problems = append(problems, ps...)
			if m == nil {
				continue
			}
			if first, dup := r.byType[m.Type]; dup {
				problems = append(problems, Problem{m.Label(), fmt.Sprintf(
					"duplicate table: this Go type is already registered as %s (table %q), and a type maps to one table",
					first.Label(), first.Table)})
				continue
			}
			r.byType[m.Type] = m
			r.models = append(r.models, m)
		}
	}
	problems = append(problems, r.check()...)
	if len(problems) > 0 {
		return nil, &CheckError{Problems: problems}
	}
	return r, nil
}

// Apps returns the app labels in registration order.
func (r *Registry) Apps() []string { return r.apps }

// Models returns every model in registration order.
func (r *Registry) Models() []*ModelInfo { return r.models }

// Model returns the model registered for a struct type (or a pointer to one).
func (r *Registry) Model(t reflect.Type) (*ModelInfo, bool) {
	if t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	m, ok := r.byType[t]
	return m, ok
}
