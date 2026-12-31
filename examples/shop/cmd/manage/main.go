// Command manage is the example shop's manage.go: run it with
// makemigrations, migrate, showmigrations, sqlmigrate, runserver or
// startapp, as you would run Django's manage.py.
package main

import (
	painless "github.com/Samarthegde/go-painless"
	"github.com/Samarthegde/go-painless/rest"

	"github.com/Samarthegde/go-painless/examples/shop"
	"github.com/Samarthegde/go-painless/examples/shop/catalog"
	_ "github.com/Samarthegde/go-painless/examples/shop/catalog/migrations"
)

func main() {
	painless.Manage(
		painless.App("catalog", catalog.Models()...),
		rest.Commands(shop.URLs, shop.RestFramework), // runserver and startapp
	)
}
