package rest

import (
	"math"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
)

// Paginator is a pagination class, like DRF's BasePagination:
// PageNumberPagination, LimitOffsetPagination, or one of your own. Set one
// for every list in Settings.DefaultPaginationClass, or for one viewset in
// its PaginationClass field, with the class's attributes as tags:
//
//	PaginationClass rest.PageNumberPagination `page_size:"50"`
//
// One value serves every request, so it keeps no per-request state; that
// goes in the Page it returns.
type Paginator interface {
	// PaginateQueryset picks the page a list request asks for, like DRF's
	// paginate_queryset, or returns nil to list every row. count returns
	// how many rows the list has, with one query. It raises NotFound, or an
	// APIError, for a page that doesn't exist.
	PaginateQueryset(r *Request, count func() int) *Page
}

// Page is one page of a list: the rows to show, and how to answer with
// them.
type Page struct {
	// Offset and Limit pick the page's rows from the ordered list.
	Offset, Limit int
	// Response returns the response data for the page's serialized
	// results, like DRF's get_paginated_response.
	Response func(results []any) any
}

// PageNumberPagination is DRF's PageNumberPagination: ?page=2, or
// ?page=last. A page that doesn't exist gives 404 {"detail": "Invalid
// page."}. Its response is
//
//	{"count": 45, "next": "http://host/api/products/?page=3", "previous": "http://host/api/products/", "results": [...]}
//
// with links that keep the request's other query parameters; the link to
// page 1 leaves out page. Its tags are page_size, page_query_param,
// page_size_query_param and max_page_size.
type PageNumberPagination struct {
	// PageSize is how many rows a page holds, DRF's PAGE_SIZE. Without one,
	// lists are not paginated.
	PageSize int
	// PageQueryParam is the page number's query parameter, page by default.
	PageQueryParam string
	// PageSizeQueryParam, when set, names a query parameter that lets the
	// client choose the page size; a bad or zero size gives PageSize.
	PageSizeQueryParam string
	// MaxPageSize caps the size a client asks for.
	MaxPageSize int
}

// PaginateQueryset reads the page number and size from the request.
func (p PageNumberPagination) PaginateQueryset(r *Request, count func() int) *Page {
	size := p.PageSize
	if p.PageSizeQueryParam != "" {
		if n, ok := positiveInt(queryParam(r, p.PageSizeQueryParam), true, p.MaxPageSize); ok {
			size = n
		}
	}
	if size <= 0 {
		return nil
	}
	param := p.PageQueryParam
	if param == "" {
		param = "page"
	}
	total := count()
	// Like Django's Paginator, an empty list still has one, empty, page.
	pages := (max(total, 1) + size - 1) / size
	number := pages
	if raw := queryParam(r, param); raw != "last" {
		number = 1
		if raw != "" {
			n, ok := pythonInt(raw)
			if !ok || !n.IsInt64() || n.Int64() < 1 || n.Int64() > int64(pages) {
				Raise(APIError{Status: http.StatusNotFound, Detail: "Invalid page."})
			}
			number = int(n.Int64())
		}
	}
	return &Page{
		Offset: (number - 1) * size,
		Limit:  size,
		Response: func(results []any) any {
			var next, previous any
			if number < pages {
				next = queryLink(r, param, strconv.Itoa(number+1))
			}
			switch {
			case number == 2:
				previous = queryLink(r, param, "")
			case number > 2:
				previous = queryLink(r, param, strconv.Itoa(number-1))
			}
			return envelope(total, next, previous, results)
		},
	}
}

// LimitOffsetPagination is DRF's LimitOffsetPagination: ?limit=10&offset=20.
// A bad, zero or negative limit gives DefaultLimit, a limit above MaxLimit
// is capped, and a bad or negative offset is 0. Its response is that of
// PageNumberPagination, with links that set limit and offset. Its tags are
// default_limit, limit_query_param, offset_query_param and max_limit.
type LimitOffsetPagination struct {
	// DefaultLimit is how many rows a page holds when the client doesn't
	// say, DRF's PAGE_SIZE. Without one, only requests with a limit are
	// paginated.
	DefaultLimit int
	// LimitQueryParam and OffsetQueryParam name the query parameters,
	// limit and offset by default.
	LimitQueryParam, OffsetQueryParam string
	// MaxLimit caps the limit a client asks for.
	MaxLimit int
}

// PaginateQueryset reads the limit and offset from the request.
func (p LimitOffsetPagination) PaginateQueryset(r *Request, count func() int) *Page {
	limitParam, offsetParam := p.LimitQueryParam, p.OffsetQueryParam
	if limitParam == "" {
		limitParam = "limit"
	}
	if offsetParam == "" {
		offsetParam = "offset"
	}
	limit, ok := positiveInt(queryParam(r, limitParam), true, p.MaxLimit)
	if !ok {
		limit = p.DefaultLimit
	}
	if limit <= 0 {
		return nil
	}
	offset, ok := positiveInt(queryParam(r, offsetParam), false, 0)
	if !ok {
		offset = 0
	}
	total := count()
	return &Page{
		Offset: offset,
		Limit:  limit,
		Response: func(results []any) any {
			var next, previous any
			if offset+limit < total {
				next = queryLink(r, limitParam, strconv.Itoa(limit), offsetParam, strconv.Itoa(offset+limit))
			}
			switch {
			case offset <= 0:
			case offset-limit <= 0:
				previous = queryLink(r, limitParam, strconv.Itoa(limit), offsetParam, "")
			default:
				previous = queryLink(r, limitParam, strconv.Itoa(limit), offsetParam, strconv.Itoa(offset-limit))
			}
			return envelope(total, next, previous, results)
		},
	}
}

// envelope is DRF's paginated response, with its keys in DRF's order.
func envelope(count int, next, previous any, results []any) object {
	return object{{"count", count}, {"next", next}, {"previous", previous}, {"results", results}}
}

// positiveInt reads a query parameter as DRF's _positive_int does: Python's
// int(), refusing negative numbers, and zero when strict, capped at cutoff
// when cutoff is not 0.
func positiveInt(s string, strict bool, cutoff int) (int, bool) {
	n, ok := pythonInt(s)
	if !ok || n.Sign() < 0 || n.Sign() == 0 && strict {
		return 0, false
	}
	if cutoff > 0 && n.Cmp(big.NewInt(int64(cutoff))) > 0 {
		return cutoff, true
	}
	if !n.IsInt64() || n.Int64() > math.MaxInt32 {
		// Python's int has no limit, but a page size, limit or offset that
		// large already reaches past any table; capping it keeps offset+limit
		// and the SQL's LIMIT and OFFSET from overflowing.
		return math.MaxInt32, true
	}
	return int(n.Int64()), true
}

// queryLink returns the request's absolute URL with query parameters set,
// as DRF's replace_query_param does, or removed when the value is "", as
// remove_query_param does: the query is written again with its keys
// sorted. pairs holds keys and values in turn.
func queryLink(r *Request, pairs ...string) string {
	q := r.URL.Query()
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			q.Del(pairs[i])
		} else {
			q.Set(pairs[i], pairs[i+1])
		}
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	u := url.URL{Scheme: scheme, Host: r.Host, Path: r.URL.Path, RawPath: r.URL.RawPath, RawQuery: q.Encode()}
	return u.String()
}
