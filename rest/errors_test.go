package rest

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	painless "github.com/Samarthegde/go-painless"
)

// testLogger returns a logger that writes to the returned buffer.
func testLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, nil)), &buf
}

func TestWriteError(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		body   string
	}{
		// As DRF answers a ValidationError raised outside a serializer.
		{"validation messages", ValidationError("Sold out.", "Closed."), 400,
			`["Sold out.", "Closed."]`},
		{"serializer messages", asSerializerError(ValidationError("Sold out.")), 400,
			`{"non_field_errors": ["Sold out."]}`},
		{"no message", ValidationError(), 400, `["Invalid input."]`},
		{"field with an empty list", &ValidationErrors{Fields: map[string][]string{"price": nil}}, 400, `{"price": []}`},
		{"field without a message", FieldError("price"), 400, `{"price": ["Invalid input."]}`},
		{"serializer without a message", asSerializerError(&ValidationErrors{}), 400,
			`{"non_field_errors": ["Invalid input."]}`},
		{"field error", FieldError("price", "Too low."), 400,
			`{"price": ["Too low."]}`},
		{"joined validation errors", errors.Join(
			FieldError("price", "Too low."), FieldError("title", "No shouting."), FieldError("price", "Odd."),
			ValidationError("Sold out.")), 400,
			`{"price": ["Too low.", "Odd."], "title": ["No shouting."], "non_field_errors": ["Sold out."]}`},
		{"wrapped validation error", fmt.Errorf("checking: %w", FieldError("price", "Too low.")), 400,
			`{"price": ["Too low."]}`},
		{"not found", NotFound(), 404, `{"detail": "Not found."}`},
		{"api error", APIError{Status: http.StatusForbidden, Detail: "Not yours."}, 403,
			`{"detail": "Not yours."}`},
		{"wrapped api error", fmt.Errorf("deleting: %w", APIError{Status: 409, Detail: "Busy."}), 409,
			`{"detail": "Busy."}`},
		{"plain error", errors.New("pq: relation \"shop_secret\" does not exist"), 500,
			`{"detail": "A server error occurred."}`},
		{"api error without a status", APIError{Detail: "Oops."}, 500,
			`{"detail": "A server error occurred."}`},
		{"api error with a success status", APIError{Status: 200, Detail: "Fine."}, 500,
			`{"detail": "A server error occurred."}`},
		{"validation joined with a plain error", errors.Join(FieldError("price", "Too low."), errors.New("connection reset")), 500,
			`{"detail": "A server error occurred."}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log, logged := testLogger()
			rec := httptest.NewRecorder()
			writeError(rec, log, tt.err)
			if rec.Code != tt.status {
				t.Errorf("status %d; want %d", rec.Code, tt.status)
			}
			if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
				t.Errorf("Content-Type %q; want application/json", ct)
			}
			assertJSON(t, rec.Body.Bytes(), tt.body)
			if tt.status == 500 && !strings.Contains(logged.String(), "request failed") {
				t.Errorf("a server error was not logged; log %q", logged)
			}
			if tt.status != 500 && logged.Len() > 0 {
				t.Errorf("a client error was logged: %q", logged)
			}
		})
	}
}

func TestServerErrorHidesInternals(t *testing.T) {
	log, logged := testLogger()
	rec := httptest.NewRecorder()
	writeError(rec, log, errors.New(`ERROR: relation "shop_secret" does not exist (SQLSTATE 42P01)`))
	if got := rec.Body.String(); got != `{"detail":"A server error occurred."}` {
		t.Errorf("body %q; want only the generic detail", got)
	}
	if !strings.Contains(logged.String(), "shop_secret") {
		t.Errorf("log %q; want the error's text, for the developer", logged)
	}
}

func TestRenderJSON(t *testing.T) {
	got, err := renderJSON(map[string]any{"title": "Fish & <Chips> — café", "price": 10.0, "half": 2.5})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"half":2.5,"price":10,"title":"Fish & <Chips> — café"}`
	if string(got) != want {
		t.Errorf("renderJSON = %s; want %s (compact, UTF-8, HTML characters unescaped, no newline)", got, want)
	}
}

func TestWriteJSONUnencodable(t *testing.T) {
	log, logged := testLogger()
	rec := httptest.NewRecorder()
	writeJSON(rec, log, http.StatusOK, map[string]float64{"price": math.NaN()})
	if rec.Code != 500 {
		t.Errorf("status %d; want 500", rec.Code)
	}
	assertJSON(t, rec.Body.Bytes(), `{"detail": "A server error occurred."}`)
	if !strings.Contains(logged.String(), "rendering the response failed") {
		t.Errorf("log %q; want the rendering failure", logged)
	}
}

func TestErrorMessages(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{APIError{Status: 403, Detail: "Not yours."}, "painless: 403 Not yours."},
		{NotFound(), "painless: 404 Not found."},
		{ValidationError("Sold out.", "Closed."), "painless: invalid data: non_field_errors: Sold out. Closed."},
		{&ValidationErrors{Messages: []string{"Sold out."}, Fields: map[string][]string{
			"title": {"No shouting."}, "price": {"Too low."}}},
			"painless: invalid data: non_field_errors: Sold out.; price: Too low.; title: No shouting."},
	}
	for _, tt := range tests {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("Error() = %q; want %q", got, tt.want)
		}
	}
	var apiErr APIError
	if !errors.As(fmt.Errorf("wrapped: %w", NotFound()), &apiErr) || apiErr.Status != 404 {
		t.Errorf("errors.As on a wrapped NotFound: %+v; want the APIError with status 404", apiErr)
	}
}

func TestClientError(t *testing.T) {
	protected := fmt.Errorf("deleting: %w", painless.ErrProtected)
	status, body := errorBody(t, clientError(protected))
	if status != 409 {
		t.Errorf("status %d; want 409", status)
	}
	assertJSON(t, body, `{"detail": "Cannot delete: other objects still refer to it."}`)
	plain := errors.New("boom")
	if got := clientError(plain); got != plain {
		t.Errorf("clientError(plain) = %v; want it unchanged", got)
	}
}
