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
// one of DRF's APIException subclasses:
//
//	rest.Raise(rest.APIError{Status: http.StatusForbidden, Detail: "Not yours."})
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
// and DRF's body: each field's messages under its name. Messages that
// belong to no field are a plain list, ["Sold out."], as DRF answers a
// ValidationError raised in a view or action; raised while a serializer
// validates (its Validate hook, a hand-written ToInternal), they go under
// non_field_errors, as DRF's serializers put them. Create one with
// ValidationError or FieldError, and raise it with Raise.
type ValidationErrors struct {
	// Messages belong to no field. Alone, they are answered as a list;
	// raised from a serializer's Validate or a hand-written ToInternal, they
	// go under non_field_errors, and from a Validate<Field> hook under that
	// field. With no messages at all, DRF's "Invalid input." is used.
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

// body returns the 400 response body: the messages as a list when no field
// has any, as DRF sends a ValidationError's detail, or else an object of
// each field's messages, with Messages under non_field_errors.
func (e *ValidationErrors) body() any {
	if len(e.Fields) == 0 {
		return append([]string{}, e.Messages...)
	}
	out := make(map[string][]string, len(e.Fields)+1)
	for name, msgs := range e.Fields {
		out[name] = append([]string{}, msgs...) // [] rather than null, as DRF sends a field's list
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
// Raised from a serializer's Validate hook, the messages go under
// non_field_errors; from a Validate<Field> hook, under that field; from an
// action or a Perform hook, the body is the list of messages, as in DRF.
//
//	rest.Raise(rest.ValidationError("No shouting."))
func ValidationError(messages ...string) error {
	return &ValidationErrors{Messages: orInvalidInput(messages)}
}

// msgInvalidInput is DRF's ValidationError.default_detail, the message of a
// validation error raised without one.
const msgInvalidInput = "Invalid input."

// orInvalidInput returns messages, or DRF's default message when there are
// none.
func orInvalidInput(messages []string) []string {
	if len(messages) == 0 {
		return []string{msgInvalidInput}
	}
	return messages
}

// FieldError returns a validation error with messages for one field, like
// raising ValidationError({"price": ["Too low."]}) in DRF. Several can be
// raised together with errors.Join.
//
//	rest.Raise(rest.FieldError("price", "Too low."))
func FieldError(field string, messages ...string) error {
	return &ValidationErrors{Fields: map[string][]string{field: orInvalidInput(messages)}}
}

// asSerializerError puts the messages of a validation error that belong to
// no field under non_field_errors, as DRF's as_serializer_error does for
// errors raised while a serializer validates. Other errors are returned
// unchanged.
func asSerializerError(err error) error {
	ve, ok := asValidationErrors(err)
	if !ok || len(ve.Messages) == 0 {
		return err
	}
	if ve.Fields == nil {
		ve.Fields = map[string][]string{}
	}
	ve.Fields[NonFieldErrors] = append(ve.Fields[NonFieldErrors], ve.Messages...)
	ve.Messages = nil
	return ve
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
		if len(out.Messages) == 0 && len(out.Fields) == 0 {
			// An error with no messages is DRF's default detail. Every
			// reader of an error goes through here, so none can miss it.
			out.Messages = []string{msgInvalidInput}
		}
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

// Response is what an extra action returns, like DRF's Response: Data
// rendered as JSON with Status and Headers. Status 0 is 200, and nil Data
// sends no body.
//
//	return rest.Response{Status: http.StatusAccepted, Data: map[string]string{"status": "queued"}}
type Response struct {
	Status  int // 200 when 0
	Data    any
	Headers http.Header
}
