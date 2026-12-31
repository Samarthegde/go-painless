package rest

import (
	"errors"

	painless "github.com/Samarthegde/go-painless"
)

// Hooks and actions stop a request by raising an error, as DRF code raises
// an exception: Raise panics with the error, and the router recovers it and
// answers as the error says. A raise works only on the request's own
// goroutine: one in a goroutine a hook starts is not recovered, and crashes
// the program like any panic.

// raised is the panic value of Raise.
type raised struct{ err error }

// Error makes a raise that nothing recovered print its error.
func (r raised) Error() string { return "painless: raised outside a request: " + r.err.Error() }

// Raise stops the request and answers with err, like raise in DRF:
// ValidationError and FieldError with 400 and DRF's body, an APIError with
// its status and detail, and any other error with 500
// {"detail": "A server error occurred."}, its text logged, never sent.
//
//	rest.Raise(rest.ValidationError("No shouting."))
//	rest.Raise(rest.APIError{Status: http.StatusForbidden, Detail: "Not yours."})
//
// Raise(nil) is a mistake, answered with a 500.
func Raise(err error) {
	if err == nil {
		err = errors.New("painless: rest.Raise was called with a nil error")
	}
	panic(raised{err})
}

// Check raises err unless it is nil, for the errors of ORM calls and other
// Go code inside a hook:
//
//	rest.Check(product.Tags.Set(r.Context(), r.DB, ids...))
func Check(err error) {
	if err != nil {
		Raise(err)
	}
}

// Must returns value, or raises err unless it is nil:
//
//	n := rest.Must(v.GetQueryset(r).Count(r.Context()))
func Must[V any](value V, err error) V {
	Check(err)
	return value
}

// Save saves obj on the request's database, as painless.Save does, and
// raises its error. During a write it runs in the request's transaction.
func Save[T any](r *Request, obj *T) {
	Check(painless.Save(r.Context(), r.DB, obj))
}

// Delete deletes obj on the request's database, as painless.Delete does,
// and raises its error. A row that a protect foreign key still points to is
// answered with 409.
func Delete[T any](r *Request, obj *T) {
	Check(painless.Delete(r.Context(), r.DB, obj))
}

// catch runs fn and returns the error it raised, or nil. Panics that are not
// raises go on.
func catch(fn func()) (err error) {
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		r, ok := p.(raised)
		if !ok {
			panic(p)
		}
		err = r.err
	}()
	fn()
	return nil
}
