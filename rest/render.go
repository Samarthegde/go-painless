package rest

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
)

// detailBody is the body of an error that is not about fields:
// {"detail": "Not found."}.
type detailBody struct {
	Detail string `json:"detail"`
}

// serverErrorJSON is the body of every 500 response.
const serverErrorJSON = `{"detail":"` + serverErrorDetail + `"}`

// renderJSON encodes data as DRF's JSONRenderer does: compact UTF-8 with no
// trailing newline, leaving <, > and & unescaped.
func renderJSON(data any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(data); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// writeJSON sends data as a JSON response with status. Data that can't be
// encoded, such as a NaN float, is logged and answered with a 500 instead.
func writeJSON(w http.ResponseWriter, log *slog.Logger, status int, data any) {
	body, err := renderJSON(data)
	if err != nil {
		log.Error("painless: rendering the response failed", "error", err)
		status, body = http.StatusInternalServerError, []byte(serverErrorJSON)
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		log.Debug("painless: writing the response failed", "error", err)
	}
}

// clientResponse returns DRF's status and body for an error that is the
// client's: 400 with the messages of a validation error, or an APIError's
// status and detail. It reports false for any other error, a server error.
func clientResponse(err error) (int, any, bool) {
	if ve, ok := asValidationErrors(err); ok {
		return http.StatusBadRequest, ve.body(), true
	}
	var apiErr APIError
	if errors.As(err, &apiErr) && apiErr.Status >= 400 && apiErr.Status <= 599 {
		return apiErr.Status, detailBody{Detail: apiErr.Detail}, true
	}
	return 0, nil, false
}

// writeError answers err with DRF's status and body for it, as
// clientResponse gives them, and with 500 and a generic detail for anything
// else. The details of a 500 are logged, never sent.
func writeError(w http.ResponseWriter, log *slog.Logger, err error) {
	if status, body, ok := clientResponse(err); ok {
		writeJSON(w, log, status, body)
		return
	}
	log.Error("painless: request failed", "error", err)
	writeJSON(w, log, http.StatusInternalServerError, detailBody{Detail: serverErrorDetail})
}
