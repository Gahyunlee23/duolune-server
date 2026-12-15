package user

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/Gahyunlee23/duolune-server/gen/db"
	"github.com/Gahyunlee23/duolune-server/internal/httpx"
)

func Me(q *db.Queries) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := q.GetActiveUser(r.Context(), httpx.UserID(r.Context()))
		if errors.Is(err, pgx.ErrNoRows) {
			err = httpx.NewError(http.StatusUnauthorized, "unauthorized", "")
		}
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		httpx.WriteJSON(w, http.StatusOK, From(u))
	})
}
