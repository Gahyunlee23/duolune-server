// Package httpx holds HTTP concerns shared by all features.
package httpx

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
)

// Error is a client-facing failure. Code is part of the API contract.
type Error struct {
	Status int
	Code   string
	Detail string
}

func (e *Error) Error() string { return e.Code + ": " + e.Detail }

func NewError(status int, code, detail string) *Error { return &Error{status, code, detail} }

func NotFound() *Error { return NewError(http.StatusNotFound, "not_found", "") }
func Invalid(detail string) *Error {
	return NewError(http.StatusUnprocessableEntity, "validation_failed", detail)
}

const maxBody = 1 << 20

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var e *Error
	if !errors.As(err, &e) {
		slog.ErrorContext(r.Context(), "request failed", "method", r.Method, "path", r.URL.Path, "err", err)
		e = NewError(http.StatusInternalServerError, "internal", "")
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(e.Status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"title": http.StatusText(e.Status), "status": e.Status, "code": e.Code, "detail": e.Detail,
	})
}

// Decode reads exactly one JSON object and rejects unknown fields.
func Decode(w http.ResponseWriter, r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return NewError(http.StatusBadRequest, "invalid_request", "malformed JSON body")
	}
	if _, err := d.Token(); err != io.EOF {
		return NewError(http.StatusBadRequest, "invalid_request", "unexpected data after JSON body")
	}
	return nil
}
