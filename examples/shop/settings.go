package shop

import "github.com/Samarthegde/go-painless/rest"

// RestFramework is the project's REST_FRAMEWORK setting: lists come 20 to a
// page, and every viewset can filter, search and order by its tags.
var RestFramework = rest.Settings{
	DefaultPaginationClass: rest.PageNumberPagination{PageSize: 20},
	DefaultFilterBackends:  []rest.FilterBackend{rest.DjangoFilterBackend{}, rest.SearchFilter{}, rest.OrderingFilter{}},
}
