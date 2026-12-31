# go-painless

A Django-style ORM and migrations for Go, on Postgres, and a Django REST framework–style API
layer over them.

If you know Django's models, `makemigrations` and QuerySets, you already know most of go-painless:

```go
type Product struct {
    painless.Model
    Title    string                        `painless:"max_length=200,unique"`
    Price    float64                       `painless:"default=0"`
    Category painless.ForeignKey[Category] `painless:"on_delete=protect"`
}

products, err := painless.Objects[catalog.Product](db).
    Filter("price__gte", 10).
    OrderBy("-price").
    SelectRelated("category").
    All(ctx)
```

Tables and columns follow Django's naming (`catalog_product`, `category_id`,
`catalog_product_tags`), migrations are reviewable files written by `makemigrations`, and
`migrate` applies or rolls them back.

And if you know Django REST framework, the `rest` package serves those models as a JSON API with
DRF's serializers, viewsets and routers, and DRF's URLs, status codes and messages:

```go
type ProductViewSet struct {
    rest.ModelViewSet[catalog.Product] `search_fields:"title" ordering_fields:"price"`
    SerializerClass ProductSerializer
}

func URLs(router *rest.Router) {
    router.Register("products", &ProductViewSet{})
}
```

With the app included under `api/` in the project's `urls.go`, `go run ./cmd/manage runserver`
serves `GET /api/products/?search=lamp&ordering=-price`.

**Status: v0.x.** The API and the migration file format may change before v1. It supports
Postgres only.

## Quick start

You need Go 1.27.3 or newer and a Postgres server. This walks through a new project from an
empty folder.

**1. Start Postgres** (any Postgres works; this one runs in Docker):

```sh
docker run -d --name shop-db -e POSTGRES_PASSWORD=secret -p 5432:5432 postgres:18
export DATABASE_URL='postgres://postgres:secret@localhost:5432/postgres?sslmode=disable'
```

**2. Create a module:**

```sh
mkdir shop && cd shop
go mod init shop
```

`go mod tidy` in step 4 fetches go-painless from GitHub. To work against a local checkout of
go-painless instead, such as when changing go-painless itself, point the module at it:

```sh
go mod edit -replace github.com/Samarthegde/go-painless=/path/to/go-painless
```

**3. Write your models** in `catalog/models.go`, like an app's `models.py`:

```go
package catalog

import (
    "time"

    painless "github.com/Samarthegde/go-painless"
)

type Category struct {
    painless.Model
    Name string `painless:"max_length=100,unique"`
}

type Product struct {
    painless.Model
    Title     string                        `painless:"max_length=200,unique"`
    Price     float64                       `painless:"default=0"`
    InStock   bool                          `painless:"default=true"`
    CreatedAt time.Time                     `painless:"auto_now_add"`
    Category  painless.ForeignKey[Category] `painless:"on_delete=protect"`
}

func (Product) Meta() painless.Meta {
    return painless.Meta{Ordering: []string{"-created_at"}}
}
```

**4. Write `cmd/manage/main.go`**, your `manage.py`:

```go
package main

import (
    painless "github.com/Samarthegde/go-painless"

    "shop/catalog"
)

func main() {
    painless.Manage(
        painless.App("catalog", catalog.Category{}, catalog.Product{}),
    )
}
```

Then fetch go-painless:

```sh
go mod tidy
```

**5. Make the first migration:**

```sh
go run ./cmd/manage makemigrations
```

```
Migrations for 'catalog':
  catalog/migrations/0001_initial.go
    - Create model Category
    - Create model Product
Created the migrations package catalog/migrations. Add this import to manage.go, so migrate can find its migrations:

	_ "shop/catalog/migrations"
```

Read `catalog/migrations/0001_initial.go`: it is plain Go you can review and edit. Then add the
import line it printed to `cmd/manage/main.go`:

```go
import (
    painless "github.com/Samarthegde/go-painless"

    "shop/catalog"
    _ "shop/catalog/migrations"
)
```

Migrations are compiled into the manage binary, so a deploy needs only that binary. Each new app
needs this import once.

**6. Apply it:**

```sh
go run ./cmd/manage migrate
```

```
Operations to perform:
  Apply all migrations: catalog
Running migrations:
  Applying catalog.0001_initial... OK
```

**7. Use QuerySets** in a program, such as `main.go`:

```go
package main

import (
    "context"
    "fmt"
    "log"
    "os"

    painless "github.com/Samarthegde/go-painless"

    "shop/catalog"
)

func main() {
    ctx := context.Background()
    if err := painless.Setup(painless.App("catalog", catalog.Category{}, catalog.Product{})); err != nil {
        log.Fatal(err)
    }
    db, err := painless.Connect(ctx, os.Getenv("DATABASE_URL"))
    if err != nil {
        log.Fatal(err)
    }
    defer db.Close()

    books := catalog.Category{Name: "Books"}
    if err := painless.Save(ctx, db, &books); err != nil {
        log.Fatal(err)
    }
    p := painless.New[catalog.Product]() // tag defaults filled in, like Django's Product()
    p.Title, p.Price, p.Category.ID = "Dune", 9.99, books.ID
    if err := painless.Save(ctx, db, &p); err != nil {
        log.Fatal(err)
    }

    cheap, err := painless.Objects[catalog.Product](db).
        Filter("price__lt", 20).
        SelectRelated("category").
        All(ctx)
    if err != nil {
        log.Fatal(err)
    }
    for _, p := range cheap {
        category, _ := p.Category.Get()
        fmt.Printf("%s (%s): %.2f\n", p.Title, category.Name, p.Price)
    }
}
```

```sh
go run .
```

```
Dune (Books): 9.99
```

Run it a second time and `Save` returns an `*painless.IntegrityError` naming the `name` field,
because category names are unique: the same error Django raises.

**8. Change a model and repeat.** Add a field to `Product`, say
``Note *string `painless:"max_length=500"` `` (a pointer means nullable), then run
`makemigrations` and `migrate` again:

```
Migrations for 'catalog':
  catalog/migrations/0002_product_note.go
    - Add field note to product
```

## API quick start

`rest` is Django REST framework for go-painless models: serializers, viewsets, routers, pagination
and filters, with DRF's URLs, status codes and messages. This continues the shop above, from its
folder, and gives it a JSON API with a second app made by `startapp`.

**9. Add the project's settings and URLs, and the `runserver` and `startapp` commands.** Like
Django's `mysite/mysite/`, the project gets a package of its own, `shop/shop`.

`shop/settings.go`, the project's `REST_FRAMEWORK`:

```go
package shop

import "github.com/Samarthegde/go-painless/rest"

// RestFramework is the project's REST_FRAMEWORK setting.
var RestFramework = rest.Settings{
    DefaultPaginationClass: rest.PageNumberPagination{PageSize: 20},
    DefaultFilterBackends:  []rest.FilterBackend{rest.DjangoFilterBackend{}, rest.SearchFilter{}, rest.OrderingFilter{}},
}
```

`shop/urls.go`, the project's `ROOT_URLCONF`, empty for now:

```go
package shop

import "github.com/Samarthegde/go-painless/rest"

// URLs is the project's ROOT_URLCONF. Apps are added in step 12.
var URLs = rest.URLPatterns()
```

`cmd/manage/main.go` gains `rest.Commands`:

```go
package main

import (
    painless "github.com/Samarthegde/go-painless"
    "github.com/Samarthegde/go-painless/rest"

    "shop/catalog"
    _ "shop/catalog/migrations"
    "shop/shop"
)

func main() {
    painless.Manage(
        painless.App("catalog", catalog.Category{}, catalog.Product{}),
        rest.Commands(shop.URLs, shop.RestFramework), // runserver and startapp
    )
}
```

**10. Make an app:**

```sh
go run ./cmd/manage startapp reviews
```

```
Created the app reviews in reviews. Import "shop/reviews", then add it to Manage in cmd/manage/main.go:

	painless.App("reviews", reviews.Models()...),

and to URLPatterns in urls.go:

	rest.Include("api/", reviews.URLs),
```

It writes `reviews/models.go`, `serializers.go`, `views.go` and `urls.go`, starters that compile.

**11. Write the app**, as you would `models.py`, `serializers.py`, `views.py` and `urls.py`.

`reviews/models.go`:

```go
// Package reviews is an app: its models, serializers, views and URLs, as
// in a Django app.
package reviews

import (
    painless "github.com/Samarthegde/go-painless"

    "shop/catalog"
)

type Review struct {
    painless.Model
    Rating  int16                                `painless:"default=5"`
    Text    string                               `painless:"text,blank"`
    Product painless.ForeignKey[catalog.Product] `painless:"on_delete=cascade"`
}

// Models lists the app's models, for painless.App("reviews", reviews.Models()...)
// in cmd/manage/main.go.
func Models() []any {
    return []any{Review{}}
}
```

`reviews/serializers.go`, with a field read through the foreign key and a field validator:

```go
package reviews

import "github.com/Samarthegde/go-painless/rest"

// ReviewSerializer is serializers.ModelSerializer with
// product_title = CharField(source="product.title", read_only=True).
type ReviewSerializer struct {
    rest.ModelSerializer[Review] `fields:"__all__"`
    ProductTitle                 rest.CharField `source:"product.title" read_only:"true"`
}

// ValidateRating is validate_rating.
func (*ReviewSerializer) ValidateRating(r *rest.Request, rating int16) int16 {
    if rating < 1 || rating > 5 {
        rest.Raise(rest.ValidationError("Rate from 1 to 5."))
    }
    return rating
}
```

`reviews/views.go`. DRF's class attributes are the tag on the embedded `ModelViewSet`, and the
ones that hold classes are fields:

```go
package reviews

import "github.com/Samarthegde/go-painless/rest"

// ReviewViewSet is viewsets.ModelViewSet with serializer_class,
// filterset_fields and ordering_fields.
type ReviewViewSet struct {
    rest.ModelViewSet[Review] `filterset_fields:"product,rating" ordering_fields:"rating"`
    SerializerClass           ReviewSerializer
}
```

`reviews/urls.go`:

```go
package reviews

import "github.com/Samarthegde/go-painless/rest"

// URLs registers the app's viewsets, like the app's urls.py with a router.
func URLs(router *rest.Router) {
    router.Register("reviews", &ReviewViewSet{})
}
```

The catalog app predates `startapp`, so give it a `catalog/urls.go` by hand. `rest.Resource`
serves a model without a class of its own:

```go
package catalog

import "github.com/Samarthegde/go-painless/rest"

// URLs serves the catalog's models without classes of their own.
func URLs(router *rest.Router) {
    router.Register("categories", rest.Resource[Category]())
    router.Register("products", rest.Resource[Product]())
}
```

**12. Add the app** with the two lines `startapp` printed. `cmd/manage/main.go`:

```go
package main

import (
    painless "github.com/Samarthegde/go-painless"
    "github.com/Samarthegde/go-painless/rest"

    "shop/catalog"
    _ "shop/catalog/migrations"
    "shop/reviews"
    "shop/shop"
)

func main() {
    painless.Manage(
        painless.App("catalog", catalog.Category{}, catalog.Product{}),
        painless.App("reviews", reviews.Models()...),
        rest.Commands(shop.URLs, shop.RestFramework), // runserver and startapp
    )
}
```

`shop/urls.go`, with both apps under `/api/`, so the API root lists both:

```go
package shop

import (
    "github.com/Samarthegde/go-painless/rest"

    "shop/catalog"
    "shop/reviews"
)

// URLs is the project's ROOT_URLCONF: both apps' APIs under /api/.
var URLs = rest.URLPatterns(
    rest.Include("api/", catalog.URLs),
    rest.Include("api/", reviews.URLs),
)
```

**13. Migrate**, adding the import `makemigrations` prints, as in step 5:

```sh
go run ./cmd/manage makemigrations
```

```
Migrations for 'reviews':
  reviews/migrations/0001_initial.go
    - Create model Review
Created the migrations package reviews/migrations. Add this import to manage.go, so migrate can find its migrations:

	_ "shop/reviews/migrations"
```

```sh
go run ./cmd/manage migrate
```

```
Operations to perform:
  Apply all migrations: catalog, reviews
Running migrations:
  Applying reviews.0001_initial... OK
```

**14. Serve it:**

```sh
go run ./cmd/manage runserver
```

```
Performing system checks...

System check identified no issues (0 silenced).
Starting development server at http://127.0.0.1:8000/
Quit the server with CONTROL-C.
```

In another terminal (Dune, product 1, is from step 7):

```sh
curl -s localhost:8000/api/
```

```
{"categories":"http://localhost:8000/api/categories/","products":"http://localhost:8000/api/products/","reviews":"http://localhost:8000/api/reviews/"}
```

```sh
curl -s -H 'Content-Type: application/json' -d '{"product": 1, "rating": 5, "text": "A classic."}' localhost:8000/api/reviews/
curl -s -H 'Content-Type: application/json' -d '{"product": 1, "rating": 9}' localhost:8000/api/reviews/
curl -s -H 'Content-Type: application/json' -d '{"product": 99}' localhost:8000/api/reviews/
curl -s 'localhost:8000/api/reviews/?product=1'
```

```
{"id":1,"product_title":"Dune","rating":5,"text":"A classic.","product":1}
{"rating":["Rate from 1 to 5."]}
{"product":["Invalid pk \"99\" - object does not exist."]}
{"count":1,"next":null,"previous":null,"results":[{"id":1,"product_title":"Dune","rating":5,"text":"A classic.","product":1}]}
```

`runserver` checks the whole API before it serves, as Django's system checks do: a misspelt hook
such as `PerfromCreate`, an unknown name in a tag, or a `source` that names no field stops it
with `SystemCheckError` and the list of problems. It warns about unapplied migrations, as
Django's does, and it doesn't reload when files change: stop it and run it again.

To serve the API from gin, chi or plain `net/http` instead, `shop.URLs.Handler(db,
shop.RestFramework)` returns an `http.Handler` and every configuration problem at once
(with gin: `engine.Any("/api/*path", gin.WrapH(handler))`).

## The example shop

[`examples/shop`](examples/shop) is a complete app: categories that nest, products, tags,
`Meta` ordering, indexes and `unique_together`, its manage.go, its generated migration, and a
demo program that runs the QuerySet API. From the root of this repository, with
`DATABASE_URL` set as above:

```sh
go run ./examples/shop/cmd/manage migrate
go run ./examples/shop/cmd/demo
```

The demo prints, among other things:

```
In stock under 20, cheapest first: Filter("price__lt", 20).Filter("in_stock", true).OrderBy("price")
  Dune  9.99
  The Hobbit  12.50
...
Fiction with its parent category, in one query: SelectRelated("category__parent")
  Dune: Fiction, in Books
  The Hobbit: Fiction, in Books
```

The demo deletes the shop's rows when it starts, so you can run it again.

It serves its catalog as an API too, from [`catalog/serializers.go`](examples/shop/catalog/serializers.go),
[`views.go`](examples/shop/catalog/views.go) and [`urls.go`](examples/shop/catalog/urls.go), with
the project's [`urls.go`](examples/shop/urls.go) and [`settings.go`](examples/shop/settings.go):

```sh
go run ./examples/shop/cmd/manage runserver
curl -s 'localhost:8000/api/products/?search=dune&ordering=price'
```

Products come 20 to a page, filter by `category` and `in_stock`, search by title and body, and
order by `price`, `title` or `created_at`. `POST /api/products/{id}/sold_out/` is an extra
action that marks one out of stock.

## Django → go-painless

### Models and fields

| Django | go-painless |
|---|---|
| `class Product(models.Model)` | `type Product struct { painless.Model; ... }` |
| automatic `id = BigAutoField(primary_key=True)` | `painless.Model` gives `ID int64` (`id bigserial`) |
| `INSTALLED_APPS` and the app label | `painless.App("catalog", Product{}, ...)` |
| `models.CharField(max_length=200)` | `string` with `painless:"max_length=200"` |
| `models.TextField()` | `string` with `painless:"text"` |
| `models.BigIntegerField()` / `IntegerField()` / `SmallIntegerField()` | `int` or `int64` / `int32` / `int16` |
| `models.FloatField()` | `float64` (`float32` for `real`) |
| `models.BooleanField()` | `bool` |
| `models.DateTimeField()` | `time.Time` (`timestamptz`, returned in UTC) |
| `models.DateField()` | `painless.Date` (`date`), such as `painless.Date{Year: 2026, Month: time.January, Day: 2}` or `painless.ParseDate("2026-01-02")` |
| `null=True` | a pointer: `*string`, `*int64`, `*time.Time`, `*painless.Date`, ... |
| `models.ForeignKey(Category, on_delete=models.PROTECT)` | `painless.ForeignKey[Category]` with `painless:"on_delete=protect"` |
| `ForeignKey(..., null=True, on_delete=models.SET_NULL)` | `painless:"null,on_delete=set_null"` |
| `on_delete=CASCADE / PROTECT / SET_NULL / RESTRICT / DO_NOTHING` | `cascade` / `protect` / `set_null` / `restrict` / `do_nothing` |
| `models.ManyToManyField(Tag)` | `painless.ManyToMany[Tag]` (join table `catalog_product_tags`) |
| `ManyToManyField(Tag, db_table="x")` | `painless:"db_table=x"` |
| `unique=True`, `db_index=True`, `default=0` | `painless:"unique,db_index,default=0"` |
| `auto_now_add=True`, `auto_now=True` | `painless:"auto_now_add"`, `painless:"auto_now"` |
| `db_column="x"`, `blank=True`, `verbose_name="x"` | `painless:"db_column=x,blank,verbose_name=x"` |
| `python manage.py check` | runs by itself in `Manage` and `painless.Setup`, listing every mistake as `app.Model.field: message` |

### Meta

| Django `class Meta:` | go-painless `func (Product) Meta() painless.Meta` |
|---|---|
| `db_table = "products"` | `Table: "products"` (default `catalog_product`, Django's rule) |
| `ordering = ["-created_at"]` | `Ordering: []string{"-created_at"}` |
| `indexes = [models.Index(fields=["category", "-created_at"])]` | `Indexes: []painless.Index{{Fields: []string{"category", "-created_at"}}}` |
| `unique_together = [["category", "title"]]` | `UniqueTogether: [][]string{{"category", "title"}}` |

### Migrations

| Django | go-painless |
|---|---|
| `python manage.py makemigrations [app]` | `go run ./cmd/manage makemigrations [app]` |
| `makemigrations --name x / --dry-run / --check / --noinput` | the same flags |
| `python manage.py migrate [app] [target]` | `go run ./cmd/manage migrate [app] [target]` |
| `migrate catalog zero` | `go run ./cmd/manage migrate catalog zero` |
| `migrate --plan` | `migrate --plan` |
| `python manage.py showmigrations` | `go run ./cmd/manage showmigrations` |
| `python manage.py sqlmigrate catalog 0002 [--backwards]` | `go run ./cmd/manage sqlmigrate catalog 0002 [--backwards]` |
| `migrations/0002_auto.py` | `migrations/0002_auto.go`, registered with `migrate.Register` |
| `migrations.CreateModel`, `AddField`, `RenameField`, ... | `migrate.CreateModel`, `migrate.AddField`, `migrate.RenameField`, ... |
| `migrations.RunSQL(sql, reverse_sql)` | `migrate.RunSQL{SQL: ..., ReverseSQL: ...}` |
| `migrations.RunPython(forwards, backwards)` | `migrate.RunGo{...}`, run inside the migration's transaction |
| `django_migrations` table | `painless_migrations` table |

### QuerySets

| Django | go-painless |
|---|---|
| `Product.objects.all()` | `painless.Objects[Product](db).All(ctx)` |
| `.filter(price__gte=10)` | `.Filter("price__gte", 10)` |
| `.exclude(title__icontains="old")` | `.Exclude("title__icontains", "old")` |
| `.filter(Q(price__lt=10) \| Q(in_stock=False))` | `.Where(painless.Q("price__lt", 10).Or(painless.Q("in_stock", false)))` |
| `Q(a) & Q(b)`, `~Q(a)` | `painless.And(a, b)` or `a.And(b)`, `painless.Not(a)` |
| `.order_by("-price", "title")` | `.OrderBy("-price", "title")` |
| `qs[40:60]` | `.Offset(40).Limit(20)` |
| `.get(pk=5)` | `.Get(ctx, "id", 5)` (`"pk"` works too) |
| `Product.DoesNotExist`, `MultipleObjectsReturned` | `painless.ErrDoesNotExist`, `painless.ErrMultipleObjectsReturned` (use `errors.Is`) |
| `.first()` | `.First(ctx)` (`ErrDoesNotExist` when empty) |
| `.count()`, `.exists()` | `.Count(ctx)`, `.Exists(ctx)` |
| `.update(in_stock=False)` | `.Update(ctx, painless.Set{"in_stock": false})` |
| `.delete()` | `.Delete(ctx)` |
| `.select_related("category__parent")` | `.SelectRelated("category__parent")`, then `p.Category.Get()` |
| `.prefetch_related("tags")` | `.PrefetchRelated("tags")`, then `p.Tags.Objects()` |
| `Product()` | `painless.New[Product]()` (fills tag defaults) |
| `p.save()` | `painless.Save(ctx, db, &p)` |
| `p.delete()` | `painless.Delete(ctx, db, &p)` |
| `p.category` | `p.Category.Get()` if loaded, or `p.Category.Fetch(ctx, db)` |
| `p.category_id` | `p.Category.ID` |
| `p.tags.all()`, `.set()`, `.add()`, `.remove()` | `p.Tags.All(ctx, db)`, `.Set(ctx, db, ids...)`, `.Add(...)`, `.Remove(...)` |
| `ProtectedError` | `painless.ErrProtected` |
| `IntegrityError` | `*painless.IntegrityError`, with `Fields` such as `["title"]` |
| `Product.objects.raw("SELECT ...", [x])` | `painless.Raw[Product](ctx, db, "SELECT ...", x)` |

### Lookups

All of these work in `Filter`, `Exclude` and `Get`: `exact` (the default), `iexact`,
`contains`, `icontains`, `startswith`, `istartswith`, `endswith`, `iendswith`, `gt`, `gte`,
`lt`, `lte`, `in`, `isnull`, `range`. Values are always sent as SQL parameters, and `%` and `_`
in the `contains` family match literally. A misspelt field gives Django's message:
`Cannot resolve keyword 'pricee' into field. Choices are: ...`.

### Transactions

| Django | go-painless |
|---|---|
| `with transaction.atomic():` | `painless.Atomic(ctx, db, func(tx painless.DB) error { ... })` |
| nested `atomic()` (a savepoint) | nested `Atomic` on `tx` (a savepoint) |
| an exception rolls back | returning an error (or a panic) rolls back |

Pass `tx` to the QuerySets and saves inside the function: the pool and the transaction are both
a `painless.DB`.

## Django REST framework → go-painless

### Serializers

| DRF | go-painless `rest` |
|---|---|
| `class ProductSerializer(serializers.ModelSerializer)` with `class Meta: model = Product; fields = "__all__"` | ``type ProductSerializer struct { rest.ModelSerializer[Product] `fields:"__all__"` }`` |
| `Meta.exclude`, `read_only_fields`, write-only `extra_kwargs` | tags `exclude:"..."`, `read_only_fields:"..."`, `write_only_fields:"..."` |
| `category_name = serializers.CharField(source="category.name", read_only=True)` | ``CategoryName rest.CharField `source:"category.name" read_only:"true"` ``; also `IntegerField`, `FloatField`, `BooleanField`, `DateTimeField`, `DateField`, `PrimaryKeyRelatedField` |
| `def validate_title(self, value)` | `func (*ProductSerializer) ValidateTitle(r *rest.Request, title string) string` |
| `def validate(self, attrs)` | `func (*ProductSerializer) Validate(r *rest.Request, p *Product)` |
| `raise serializers.ValidationError("No shouting.")` | `rest.Raise(rest.ValidationError("No shouting."))`, or `rest.FieldError("title", "...")` |
| a plain `serializers.Serializer` | a type implementing `rest.Serializer[T]`: `ToRepresentation(r, obj) any` and `ToInternal(r, obj)` |

### Views, routers and URLs

| DRF | go-painless `rest` |
|---|---|
| `class ProductViewSet(viewsets.ModelViewSet)` | `type ProductViewSet struct { rest.ModelViewSet[Product] }` (`rest.ReadOnlyModelViewSet[T]` for read-only) |
| `serializer_class = ProductSerializer` | a field: `SerializerClass ProductSerializer` |
| `lookup_field = "slug"`, `http_method_names = ["get", "post"]` | tags `lookup_field:"slug" http_method_names:"get,post"` |
| `get_queryset`, `get_serializer`, `get_object`, `perform_create`, `perform_update`, `perform_destroy` | methods `GetQueryset`, `GetSerializer`, `GetObject`, `PerformCreate`, `PerformUpdate`, `PerformDestroy` |
| `super().get_queryset()` | `v.ModelViewSet.GetQueryset(r)` |
| `@action(detail=True, methods=["post"])` on `publish` | ``_ rest.Action `action:"Publish" detail:"true" methods:"post"` `` and a method `Publish(r *rest.Request) rest.Response` |
| `self.request.data`, `request.query_params`, `self.action`, `self.kwargs` | `r.Data`, `r.QueryParams`, `r.Action`, `r.Kwargs` |
| `Response(data, status=201)` | `rest.Response{Data: data, Status: 201}` |
| `raise NotFound()`, `raise APIException(...)` | `rest.Raise(rest.NotFound())`, `rest.Raise(rest.APIError{Status: 409, Detail: "..."})` |
| `router = DefaultRouter(); router.register("products", ProductViewSet)` | `router.Register("products", &ProductViewSet{})` in the app's `func URLs(router *rest.Router)` |
| `path("api/", include("catalog.urls"))` in `urls.py` | `rest.Include("api/", catalog.URLs)` in `rest.URLPatterns(...)` |
| `REST_FRAMEWORK = {...}` | `rest.Settings{DefaultPaginationClass: ..., DefaultFilterBackends: ...}` |
| `python manage.py runserver [addr]`, `startapp blog` | `go run ./cmd/manage runserver [addr]`, `startapp blog` |

### Pagination and filters

| DRF | go-painless `rest` |
|---|---|
| `PageNumberPagination` with `PAGE_SIZE = 20` | `rest.PageNumberPagination{PageSize: 20}` (`PageSizeQueryParam`, `MaxPageSize`) |
| `LimitOffsetPagination` | `rest.LimitOffsetPagination{DefaultLimit: 20, MaxLimit: 100}` |
| `pagination_class = PageNumberPagination` with `page_size = 50` | ``PaginationClass rest.PageNumberPagination `page_size:"50"` `` |
| `filter_backends = [DjangoFilterBackend, SearchFilter, OrderingFilter]` | `FilterBackends struct{ rest.DjangoFilterBackend; rest.SearchFilter; rest.OrderingFilter }` |
| `filterset_fields`, `search_fields`, `ordering_fields`, `ordering` | tags on the embedded `ModelViewSet`: `filterset_fields:"category,in_stock" search_fields:"title,body"` ... |
| `?page=2`, `?limit=10&offset=20`, `?in_stock=true`, `?search=red shoe`, `?ordering=-price` | the same query parameters, the same `{"count", "next", "previous", "results"}` |

### Responses

Status codes and bodies are DRF 3.18's: `400 {"title": ["This field is required."]}`,
`404 {"detail": "No Product matches the given query."}`, `405 {"detail": "Method \"PATCH\" not
allowed."}`, `415` and a trailing-slash redirect. Server errors and refused protected deletes
are answered differently from DRF; see below.

## Things that work differently

- **Related objects load explicitly.** Go has no hidden attribute access, so `p.Category.Get()`
  returns the category only after `SelectRelated` or `Fetch`. It reports whether it was loaded.
- **Defaults come from `New`.** A struct literal such as `Product{Title: "x"}` gets no tag
  defaults, since Go can't tell an unset field from one set to its zero value. `Save` stores
  every field as it is.
- **Field names are checked when the query runs**, not at compile time. Typos come back as
  errors from `All`, `Get`, `Count` and the other terminal methods.
- **Review every migration before `migrate`.** When a field disappears and another appears,
  `makemigrations` asks whether it was renamed; answering no drops the column and its data.
  `--dry-run` and `sqlmigrate` show what will happen.
- **Data migrations use today's structs.** Django gives `RunPython` historical models;
  go-painless can't, so a `RunGo` that uses your model structs can break when they change. Use
  `RunSQL`, or raw SQL inside `RunGo`, in data migrations.
- **Not there yet:** lookups across relations (`category__name`), `Q` inside `Exclude`, `F`
  expressions, aggregates, `values()`, `distinct`, reverse relations (`product_set`),
  one-to-one fields, signals, other databases, and field types beyond those above.

And in `rest`, compared with DRF:

- **Class attributes are struct tags and fields.** `class Meta` is the tag on the embedded
  `ModelSerializer`, a viewset's options are the tag on its `ModelViewSet`, and attributes that
  hold classes (`SerializerClass`, `PaginationClass`, `FilterBackends`) are fields.
  `FilterBackends` is a struct of embedded backends, standing in for DRF's list.
- **Overrides work because `Register` takes a pointer.** Go's embedding doesn't call the outer
  type's methods by itself, so `Register` ties the embedded `ModelViewSet` back to your viewset.
  Defaults then call your overrides, and `v.ModelViewSet.X(r)` is `super()`. One viewset value
  serves every request, so keep per-request state in the `Request`.
- **Errors are raised.** `rest.Raise`, `rest.Check`, `rest.Must`, `rest.Save` and `rest.Delete`
  panic with a value the router recovers and answers, as DRF answers exceptions. A raise in a
  goroutine your hook starts is not recovered and crashes the program.
- **Mistakes are found at startup.** `runserver` and `Handler` check every serializer, viewset,
  tag and hook signature, and report all the problems at once.
- **Declared fields are read-only** for now, and their JSON key is the Go name in snake_case,
  or a `name:"..."` tag.
- **Numbers print as Go prints them:** a float field holding 25 is `25`, where Python prints
  `25.0`.
- **Writes run in a transaction.** Each create, update, partial update and destroy, with its
  many-to-many links and `Perform*` hook, runs in one `painless.Atomic`, as DRF does only with
  `ATOMIC_REQUESTS`. Extra actions run outside one: wrap their writes in `painless.Atomic`.
- **Lists are always ordered.** A list with no ordering of its own (no `OrderBy`, `ordering`
  tag or `Meta` ordering) is ordered by primary key, so pages don't shift. DRF returns
  whatever order Postgres gives, and Django's paginator warns about it.
- **Parse errors say what Go's decoder says.** A malformed body gives DRF's
  `{"detail": "JSON parse error - ..."}`, with Go's message after the dash, not Python's.
- **Unknown paths get a JSON 404**, `{"detail": "Not found."}`, where Django shows its HTML page.
- **Server errors are JSON.** Any error that isn't an API error, and any other panic, gives
  `500 {"detail": "A server error occurred."}`, with the details only in the log, where Django
  shows its HTML 500 page.
- **A field hook's error that names other fields goes under them.** A `ValidateStock` raising
  `rest.FieldError("in_stock", "Check this too.")` gives `{"in_stock": ["Check this too."]}`,
  where DRF nests it under the hook's field, `{"stock": {"in_stock": [...]}}`.
- **Request bodies are limited to 2.5 MiB**, Django's `DATA_UPLOAD_MAX_MEMORY_SIZE`. A larger
  one gets `413 {"detail": "Request body exceeded 2621440 bytes."}`, where DRF reads the whole
  stream.
- **Protected deletes are 409.** A delete that a `protect` foreign key refuses gives
  `409 {"detail": "Cannot delete: other objects still refer to it."}`, where DRF fails with a
  500.
- **The `Host` header isn't checked.** The API root and pagination links are built from the
  request's `Host`, as DRF's are, but there is no `ALLOWED_HOSTS`: run the API behind a proxy
  or load balancer that sets `Host` to your own domain, or links can name a forged one. Links
  say `https://` only when TLS ends in the Go server itself: behind a proxy that ends TLS, they
  say `http://`, where Django would read `SECURE_PROXY_SSL_HEADER`.
- **Not there yet:** authentication, permissions and throttling (wrap the handler in your own
  middleware, and read what it puts in `r.Context()`), the browsable API, nested serializers,
  writable declared fields, `SerializerMethodField`, `CursorPagination`, SearchFilter's `^`,
  `=`, `@` and `$` prefixes, and lookups across relations in filters.

## Documentation

- **This README** is the guide: both quick starts, the example shop, the Django and DRF
  mapping tables, and what works differently.
- **The API reference** is the Go doc comments: run `go doc ./rest` or `go doc .` in a checkout,
  or read them on [pkg.go.dev](https://pkg.go.dev/github.com/Samarthegde/go-painless), which
  also shows the runnable examples, such as the one for `rest.Serializer`.
- **[`examples/shop`](examples/shop)** is a complete project to read and run.
- **[`docs/adr/`](docs/adr)** records why each lasting decision was made, such as building the
  API on `net/http` or raising errors from hooks.
- **[`specs/`](specs)** holds each feature's spec: its requirements, test plan and tasks.

## Development

```sh
go test ./...                                    # every test; database tests start Docker
go vet ./... && test -z "$(gofmt -l .)"          # the quality check
go test ./examples/...                           # the example shop's smoke tests
go run ./examples/shop/cmd/manage makemigrations --check   # fails if the example's migrations are stale
```

Database tests use the Postgres at `PAINLESS_TEST_POSTGRES` if it is set (a URL of a role that
may create databases), or else start a throwaway `postgres:18` container with the `docker`
command. Without either, they skip with a message.

[`AGENTS.md`](AGENTS.md) describes the layout and the conventions: Django and DRF parity, SQL
safety, and how tests are written. A new feature starts as a spec in `specs/`, and a lasting
decision gets a record in `docs/adr/`.
