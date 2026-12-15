package httpx

import (
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
)

// RateLimit allows max requests per user in each window. Must run behind RequireUser.
// Counts are per process; move to the database before running several replicas.
func RateLimit(max int, window time.Duration, next http.Handler) http.Handler {
	var (
		mu    sync.Mutex
		reset time.Time
		count map[uuid.UUID]int
	)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if now := time.Now(); now.After(reset) {
			reset, count = now.Add(window), map[uuid.UUID]int{}
		}
		id := UserID(r.Context())
		count[id]++
		over := count[id] > max
		mu.Unlock()
		if over {
			WriteError(w, r, NewError(http.StatusTooManyRequests, "rate_limited", ""))
			return
		}
		next.ServeHTTP(w, r)
	})
}
