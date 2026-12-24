package painless

import (
	"sync/atomic"

	"github.com/Samarthegde/go-painless/schema"
)

// AppConfig is an app label and its models, made by App.
type AppConfig struct {
	spec schema.AppSpec
}

// App groups models under an app label, like a Django app. The label prefixes
// table names: App("catalog", Product{}) stores Product in catalog_product.
func App(label string, models ...any) AppConfig {
	return AppConfig{spec: schema.AppSpec{Label: label, Models: models}}
}

// registry holds the models of the last successful Setup.
var registry atomic.Pointer[schema.Registry]

// Setup registers the apps' models for use by the program and runs the
// startup checks. Call it once at start-up, before any query. If any model has
// a mistake, it returns an error listing every problem, each as
// app.Model.field: message, and registers nothing.
func Setup(apps ...AppConfig) error {
	specs := make([]schema.AppSpec, len(apps))
	for i, a := range apps {
		specs[i] = a.spec
	}
	r, err := schema.Build(specs...)
	if err != nil {
		return err
	}
	registry.Store(r)
	return nil
}
