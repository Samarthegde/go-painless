// Package shop is the example project: its URL configuration and REST
// settings, like a Django project's urls.py and settings.py.
package shop

import (
	"github.com/Samarthegde/go-painless/rest"

	"github.com/Samarthegde/go-painless/examples/shop/catalog"
)

// URLs is the project's ROOT_URLCONF: the catalog's API under /api/.
var URLs = rest.URLPatterns(
	rest.Include("api/", catalog.URLs),
)
