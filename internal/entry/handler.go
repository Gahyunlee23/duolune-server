package entry

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/Gahyunlee23/duolune-server/internal/httpx"
)

func respond(w http.ResponseWriter, r *http.Request, status int, v any, err error) {
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	httpx.WriteJSON(w, status, v)
}

// pathID treats a malformed id like a missing resource.
func pathID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return id, httpx.NotFound()
	}
	return id, nil
}

func limit(r *http.Request) (int, error) {
	v := r.URL.Query().Get("limit")
	if v == "" {
		return 20, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 100 {
		return 0, httpx.NewError(http.StatusBadRequest, "invalid_request", "limit")
	}
	return n, nil
}

// Register mounts the routes. authed wraps a handler with auth; once adds idempotency on top.
func (s *Service) Register(mux *http.ServeMux, authed, once func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /v1/circles/{circle_id}/entries", authed(func(w http.ResponseWriter, r *http.Request) {
		circle, err := pathID(r, "circle_id")
		n, lerr := limit(r)
		if err == nil {
			err = lerr
		}
		var out Page
		if err == nil {
			out, err = s.Feed(r.Context(), httpx.UserID(r.Context()), circle, r.URL.Query().Get("cursor"), n)
		}
		respond(w, r, http.StatusOK, out, err)
	}))
	create := func(w http.ResponseWriter, r *http.Request, circle *uuid.UUID) {
		var in struct {
			SourceLanguage string `json:"source_language"`
			Template       string `json:"template"`
		}
		var out Entry
		err := httpx.Decode(w, r, &in)
		if err == nil {
			out, err = s.Create(r.Context(), httpx.UserID(r.Context()), circle, in.SourceLanguage, in.Template)
		}
		respond(w, r, http.StatusCreated, out, err)
	}
	mux.Handle("POST /v1/entries", once(func(w http.ResponseWriter, r *http.Request) {
		create(w, r, nil)
	}))
	mux.Handle("POST /v1/circles/{circle_id}/entries", once(func(w http.ResponseWriter, r *http.Request) {
		circle, err := pathID(r, "circle_id")
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		create(w, r, &circle)
	}))
	mux.Handle("GET /v1/me/entries", authed(func(w http.ResponseWriter, r *http.Request) {
		n, err := limit(r)
		var out Page
		if err == nil {
			out, err = s.Private(r.Context(), httpx.UserID(r.Context()), r.URL.Query().Get("cursor"), n)
		}
		respond(w, r, http.StatusOK, out, err)
	}))
	mux.Handle("POST /v1/entries/{entry_id}/share", once(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			CircleID uuid.UUID `json:"circle_id"`
			Version  int32     `json:"version"`
		}
		id, err := pathID(r, "entry_id")
		if err == nil {
			err = httpx.Decode(w, r, &in)
		}
		var out Entry
		if err == nil {
			out, err = s.Share(r.Context(), httpx.UserID(r.Context()), id, in.CircleID, in.Version)
		}
		respond(w, r, http.StatusOK, out, err)
	}))
	mux.Handle("GET /v1/me/drafts", authed(func(w http.ResponseWriter, r *http.Request) {
		n, err := limit(r)
		var out Page
		if err == nil {
			out, err = s.Drafts(r.Context(), httpx.UserID(r.Context()), r.URL.Query().Get("cursor"), n)
		}
		respond(w, r, http.StatusOK, out, err)
	}))
	mux.Handle("GET /v1/entries/{entry_id}", authed(func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "entry_id")
		var out Entry
		if err == nil {
			out, err = s.Get(r.Context(), httpx.UserID(r.Context()), id)
		}
		respond(w, r, http.StatusOK, out, err)
	}))
	mux.Handle("PUT /v1/entries/{entry_id}", authed(func(w http.ResponseWriter, r *http.Request) {
		var in SaveInput
		id, err := pathID(r, "entry_id")
		if err == nil {
			err = httpx.Decode(w, r, &in)
		}
		var out Entry
		if err == nil {
			out, err = s.Save(r.Context(), httpx.UserID(r.Context()), id, in)
		}
		respond(w, r, http.StatusOK, out, err)
	}))
	mux.Handle("DELETE /v1/entries/{entry_id}", authed(func(w http.ResponseWriter, r *http.Request) {
		id, err := pathID(r, "entry_id")
		if err == nil {
			err = s.Delete(r.Context(), httpx.UserID(r.Context()), id)
		}
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.Handle("POST /v1/entries/{entry_id}/publish", once(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Version int32 `json:"version"`
		}
		id, err := pathID(r, "entry_id")
		if err == nil {
			err = httpx.Decode(w, r, &in)
		}
		var out Entry
		if err == nil {
			out, err = s.Publish(r.Context(), httpx.UserID(r.Context()), id, in.Version)
		}
		respond(w, r, http.StatusOK, out, err)
	}))
}
