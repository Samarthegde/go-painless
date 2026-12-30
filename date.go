package painless

import (
	"time"

	"github.com/Samarthegde/go-painless/schema"
)

// Date is a calendar date without a time or a time zone, like a Django
// DateField. A Date field is stored in a Postgres date column; a *Date
// field may be NULL. It takes the default=, auto_now and auto_now_add tag
// options, and the comparison lookups:
//
//	type Product struct {
//	    painless.Model
//	    ListedOn painless.Date  `painless:"auto_now_add"`
//	    SaleEnds *painless.Date
//	}
//
//	painless.Objects[Product](db).Filter("listed_on__gte", painless.Date{Year: 2026, Month: time.January, Day: 1})
type Date = schema.Date

// ParseDate reads a date written as YYYY-MM-DD, such as 2026-01-02. It
// refuses any other form and dates that don't exist, such as 2026-02-30.
func ParseDate(s string) (Date, error) { return schema.ParseDate(s) }

// DateOf returns the date of t in t's location.
func DateOf(t time.Time) Date { return schema.DateOf(t) }
