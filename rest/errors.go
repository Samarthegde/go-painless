package rest

import (
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	painless "github.com/Samarthegde/go-painless"
)

// NonFieldErrors is the key of messages that belong to no single field, as
// in DRF: {"non_field_errors": ["Sold out."]}.
const NonFieldErrors = "non_field_errors"

// serverErrorDetail is the detail of every 500 response, whatever went wrong.
const serverErrorDetail = "A server error occurred."

// APIError is an error answered with Status and {"detail": Detail}, like
// raising one of DRF's APIException subclasses:
//
//	return rest.APIError{Status: http.StatusForbidden, Detail: "Not yours."}
//
// A Status outside 400–599 is a mistake, answered as a server error.
type APIError struct {
	Status int
	Detail string
}

func (e APIError) Error() string {
	return fmt.Sprintf("painless: %d %s", e.Status, e.Detail)
}

// NotFound returns the error of DRF's NotFound: 404 {"detail": "Not found."}.
func NotFound() error {
	return APIError{Status: http.StatusNotFound, Detail: "Not found."}
}

// ValidationErrors is the error of a failed validation, answered with 400
// and DRF's body: each field's messages under its name, and Messages under
// non_field_errors. Create one with ValidationError or FieldError.
type ValidationErrors struct {
	// Messages belong to no field. Returned from a serializer's
	// Validate<Field> hook, they go under that field instead.
	Messages []string
	// Fields holds the messages of each field, by field name.
	Fields map[string][]string
}

func (e *ValidationErrors) Error() string {
	parts := make([]string, 0, len(e.Fields)+1)
	if len(e.Messages) > 0 {
		parts = append(parts, NonFieldErrors+": "+strings.Join(e.Messages, " "))
	}
	for _, name := range slices.Sorted(maps.Keys(e.Fields)) {
		parts = append(parts, name+": "+strings.Join(e.Fields[name], " "))
	}
	return "painless: invalid data: " + strings.Join(parts, "; ")
}

// body returns the 400 response body.
func (e *ValidationErrors) body() map[string][]string {
	out := make(map[string][]string, len(e.Fields)+1)
	for name, msgs := range e.Fields {
		out[name] = slices.Clone(msgs)
	}
	if len(e.Messages) > 0 {
		out[NonFieldErrors] = append(out[NonFieldErrors], e.Messages...)
	}
	return out
}

// merge adds other's messages to e's.
func (e *ValidationErrors) merge(other *ValidationErrors) {
	e.Messages = append(e.Messages, other.Messages...)
	for name, msgs := range other.Fields {
		if e.Fields == nil {
			e.Fields = map[string][]string{}
		}
		e.Fields[name] = append(e.Fields[name], msgs...)
	}
}

// ValidationError returns the error of DRF's serializers.ValidationError.
// From a serializer's Validate hook, the messages go under
// non_field_errors; from a Validate<Field> hook, under that field.
//
//	return "", rest.ValidationError("No shouting.")
func ValidationError(messages ...string) error {
	return &ValidationErrors{Messages: messages}
}

// FieldError returns a validation error with messages for one field, like
// raising ValidationError({"price": ["Too low."]}) in DRF. Several can be
// returned together with errors.Join.
//
//	return rest.FieldError("price", "Too low.")
func FieldError(field string, messages ...string) error {
	return &ValidationErrors{Fields: map[string][]string{field: messages}}
}

// asValidationErrors returns the validation messages err carries. An error
// that joins several, as errors.Join makes, counts only when every one of
// them is a validation error, and then their messages are merged; any other
// error in it makes the whole a server error.
func asValidationErrors(err error) (*ValidationErrors, bool) {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		out := &ValidationErrors{}
		for _, e := range joined.Unwrap() {
			ve, ok := asValidationErrors(e)
			if !ok {
				return nil, false
			}
			out.merge(ve)
		}
		return out, true
	}
	var ve *ValidationErrors
	if errors.As(err, &ve) {
		out := &ValidationErrors{}
		out.merge(ve)
		return out, true
	}
	return nil, false
}

// protectedDetail answers a delete refused by a protect foreign key.
const protectedDetail = "Cannot delete: other objects still refer to it."

// clientError turns ORM errors that are the client's doing into API errors:
// a delete of a row others still point to is 409, where DRF would crash
// with a 500. Other errors are returned unchanged.
func clientError(err error) error {
	if errors.Is(err, painless.ErrProtected) {
		return APIError{Status: http.StatusConflict, Detail: protectedDetail}
	}
	return err
}

// Response is what an action returns to choose its status code and headers,
// like DRF's Response. Data is rendered as JSON; nil Data sends no body.
//
//	return rest.Response{Status: http.StatusAccepted, Data: map[string]string{"status": "queued"}}, nil
type Response struct {
	Status  int // 200 when 0
	Data    any
	Headers http.Header
}
