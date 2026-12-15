package httpx

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/Gahyunlee23/duolune-server/gen/db"
)

type recorder struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (r *recorder) Header() http.Header         { return r.header }
func (r *recorder) WriteHeader(s int)           { r.status = s }
func (r *recorder) Write(b []byte) (int, error) { return r.body.Write(b) }

// Idempotent enforces the Idempotency-Key rules. Must run behind RequireUser.
func Idempotent(q *db.Queries, ttl time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key, err := uuid.Parse(r.Header.Get("Idempotency-Key"))
		if err != nil {
			WriteError(w, r, NewError(http.StatusBadRequest, "idempotency_key_required", "Idempotency-Key must be a UUID"))
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if err != nil {
			WriteError(w, r, NewError(http.StatusBadRequest, "invalid_request", "unreadable body"))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		h := sha256.New()
		io.WriteString(h, r.Method+"\n"+r.URL.Path+"\n")
		h.Write(body)
		hash := h.Sum(nil)

		ctx, user, k := r.Context(), UserID(r.Context()), key.String()
		if err := q.DeleteExpiredIdempotencyKey(ctx, db.DeleteExpiredIdempotencyKeyParams{
			UserID: user, Key: k, Cutoff: time.Now().Add(-ttl),
		}); err != nil {
			WriteError(w, r, err)
			return
		}
		claimed, err := q.ClaimIdempotencyKey(ctx, db.ClaimIdempotencyKeyParams{UserID: user, Key: k, RequestHash: hash})
		if err != nil {
			WriteError(w, r, err)
			return
		}
		if claimed == 0 {
			replay(w, r, q, user, k, hash)
			return
		}

		// Finish bookkeeping even if the client disconnects.
		done := context.WithoutCancel(ctx)
		stored := false
		defer func() {
			if !stored {
				_ = q.ReleaseIdempotencyKey(done, db.ReleaseIdempotencyKeyParams{UserID: user, Key: k})
			}
		}()
		rec := &recorder{header: http.Header{}, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if rec.status < 500 {
			var saved []byte
			if rec.body.Len() > 0 {
				saved = rec.body.Bytes()
			}
			err := q.CompleteIdempotencyKey(done, db.CompleteIdempotencyKeyParams{
				UserID: user, Key: k, ResponseStatus: int32(rec.status), ResponseBody: saved,
			})
			stored = err == nil
		}
		for name, v := range rec.header {
			w.Header()[name] = v
		}
		w.WriteHeader(rec.status)
		_, _ = w.Write(rec.body.Bytes())
	})
}

func replay(w http.ResponseWriter, r *http.Request, q *db.Queries, user uuid.UUID, key string, hash []byte) {
	row, err := q.GetIdempotencyKey(r.Context(), db.GetIdempotencyKeyParams{UserID: user, Key: key})
	switch {
	case err != nil:
		WriteError(w, r, err)
	case !bytes.Equal(row.RequestHash, hash):
		WriteError(w, r, NewError(http.StatusUnprocessableEntity, "idempotency_key_reused", ""))
	case row.ResponseStatus == nil:
		WriteError(w, r, NewError(http.StatusConflict, "idempotency_in_progress", ""))
	default:
		contentType := "application/json"
		if *row.ResponseStatus >= 400 {
			contentType = "application/problem+json"
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Idempotency-Replayed", "true")
		w.WriteHeader(int(*row.ResponseStatus))
		_, _ = w.Write(row.ResponseBody)
	}
}
