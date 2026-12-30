// Package rest is a Django REST framework–style API layer over go-painless
// models, built on net/http.
//
// A model gets a JSON API from a serializer, a viewset and one Register call
// on a router, as in DRF. Requests and responses follow DRF 3.18's status
// codes, shapes and messages, so a frontend written against a DRF backend
// works unchanged:
//
//	{"title": ["This field is required."]}           // 400, a validation error
//	{"detail": "No Product matches the given query."} // 404
//
// Hooks and actions take a *Request and stop a request by raising an
// error, as DRF code raises an exception: Raise with ValidationError,
// FieldError, NotFound or an APIError. Check and Must raise the errors of
// ORM calls, and GetObject raises its own 404. Any other error, and any
// other panic, is answered with a generic 500, so internals never reach the
// client.
package rest
