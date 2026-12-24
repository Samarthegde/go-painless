# go-painless

A Django-style ORM and migrations for Go, on Postgres.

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

If you are working from a local checkout of go-painless rather than the published module, point
the module at it:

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

**8. Change a model and repeat.** Add a field, say `Note *string \`painless:"max_length=500"\``
(a pointer means nullable), then run `makemigrations` and `migrate` again. `makemigrations`
writes `0002_product_note.go`.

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
| `null=True` | a pointer: `*string`, `*int64`, `*time.Time`, ... |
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
- **Not there yet:** lookups across relations (`category__name`), `Q` objects, `F`
  expressions, aggregates, `values()`, `distinct`, reverse relations (`product_set`),
  one-to-one fields, signals, other databases, and field types beyond those above.

## Development

```sh
go test ./...
go vet ./... && test -z "$(gofmt -l .)"
```

Database tests use the Postgres at `PAINLESS_TEST_POSTGRES` if it is set (a URL of a role that
may create databases), or else start a throwaway `postgres:18` container with the `docker`
command. Without either, they skip with a message.
