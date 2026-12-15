package circle

import (
	"net/http"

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

// Register mounts the routes. redeem wraps the code endpoint with its rate limit.
func (s *Service) Register(mux *http.ServeMux, authed, once, redeem func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /v1/circles", authed(func(w http.ResponseWriter, r *http.Request) {
		items, err := s.List(r.Context(), httpx.UserID(r.Context()))
		respond(w, r, http.StatusOK, map[string]any{"items": items, "next_cursor": nil}, err)
	}))
	mux.Handle("POST /v1/circles", once(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name string `json:"name"`
		}
		var err error
		if r.ContentLength != 0 { // the body is optional
			err = httpx.Decode(w, r, &in)
		}
		var out Circle
		if err == nil {
			out, err = s.Create(r.Context(), httpx.UserID(r.Context()), in.Name)
		}
		respond(w, r, http.StatusCreated, out, err)
	}))
	mux.Handle("POST /v1/circles/{circle_id}/invites", once(func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(r.PathValue("circle_id"))
		if err != nil {
			httpx.WriteError(w, r, httpx.NotFound())
			return
		}
		out, err := s.Invite(r.Context(), httpx.UserID(r.Context()), id)
		respond(w, r, http.StatusCreated, out, err)
	}))
	mux.Handle("POST /v1/invites/redeem", redeem(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Code string `json:"code"`
		}
		var out Circle
		err := httpx.Decode(w, r, &in)
		if err == nil {
			out, err = s.Redeem(r.Context(), httpx.UserID(r.Context()), in.Code)
		}
		respond(w, r, http.StatusOK, out, err)
	}))
}
