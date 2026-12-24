// Written by go-painless makemigrations. Review it before running migrate; you may edit it.

package migrations

import "github.com/Samarthegde/go-painless/migrate"

func init() {
	migrate.Register("catalog", migrate.Migration{
		Name: "0001_initial",
		Operations: []migrate.Operation{
			migrate.CreateModel{
				Name: "Category",
				Fields: []migrate.Field{
					{Name: "id", Type: migrate.Auto},
					{Name: "name", Type: migrate.Varchar, MaxLength: 100, Unique: true},
					{Name: "parent", Type: migrate.ForeignKey, Null: true, Index: true, To: "catalog.Category", OnDelete: migrate.SetNull},
				},
			},
			migrate.CreateModel{
				Name: "Tag",
				Fields: []migrate.Field{
					{Name: "id", Type: migrate.Auto},
					{Name: "name", Type: migrate.Varchar, MaxLength: 50, Unique: true},
				},
			},
			migrate.CreateModel{
				Name: "Product",
				Fields: []migrate.Field{
					{Name: "id", Type: migrate.Auto},
					{Name: "title", Type: migrate.Varchar, MaxLength: 200, Unique: true},
					{Name: "body", Type: migrate.Text},
					{Name: "price", Type: migrate.Double, Default: 0},
					{Name: "in_stock", Type: migrate.Boolean, Index: true, Default: true},
					{Name: "note", Type: migrate.Varchar, MaxLength: 500, Null: true},
					{Name: "created_at", Type: migrate.Timestamp},
					{Name: "updated_at", Type: migrate.Timestamp},
					{Name: "category", Type: migrate.ForeignKey, Index: true, To: "catalog.Category", OnDelete: migrate.Protect},
					{Name: "tags", Type: migrate.ManyToMany, To: "catalog.Tag"},
				},
				Indexes: []migrate.Index{
					{Name: "catalog_pro_categor_17efd9_idx", Fields: []string{"category", "-created_at"}},
				},
				UniqueTogether: [][]string{{"category", "title"}},
			},
		},
	})
}
