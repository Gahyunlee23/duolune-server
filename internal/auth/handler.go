package auth

import (
	"net/http"

	"github.com/Gahyunlee23/duolune-server/internal/httpx"
)

type refreshInput struct {
	RefreshToken string `json:"refresh_token"`
}

func (s *Service) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/auth/apple", func(w http.ResponseWriter, r *http.Request) {
		var in SignInInput
		if err := httpx.Decode(w, r, &in); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		session, err := s.SignInWithApple(r.Context(), in)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, session)
	})
	mux.HandleFunc("POST /v1/auth/refresh", func(w http.ResponseWriter, r *http.Request) {
		var in refreshInput
		if err := httpx.Decode(w, r, &in); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		session, err := s.Refresh(r.Context(), in.RefreshToken)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, session)
	})
	mux.HandleFunc("POST /v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		var in refreshInput
		if err := httpx.Decode(w, r, &in); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		if err := s.Logout(r.Context(), in.RefreshToken); err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
