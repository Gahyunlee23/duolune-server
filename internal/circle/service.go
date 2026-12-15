// Package circle implements circles and invite codes.
package circle

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Gahyunlee23/duolune-server/gen/db"
	"github.com/Gahyunlee23/duolune-server/internal/httpx"
)

const (
	inviteTTL = 7 * 24 * time.Hour
	// Crockford base32: no I, L, O or U, so codes survive being read aloud.
	alphabet   = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	codeLength = 10 // 50 bits
)

// One answer for every bad code, so codes cannot be probed.
var errUnusable = httpx.NewError(http.StatusUnprocessableEntity, "invite_unusable", "")

type Circle struct {
	ID        uuid.UUID `json:"id"`
	Name      *string   `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

type Invite struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Service struct{ Pool *pgxpool.Pool }

func from(c db.Circle) Circle { return Circle{c.ID, c.Name, c.CreatedAt.UTC()} }

// Create makes a circle with the caller as owner.
func (s *Service) Create(ctx context.Context, user uuid.UUID, name string) (out Circle, err error) {
	name = strings.TrimSpace(name)
	if utf8.RuneCountInString(name) > 50 || strings.ContainsRune(name, 0) {
		return Circle{}, httpx.Invalid("name")
	}
	var stored *string
	if name != "" {
		stored = &name
	}
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		c, err := q.CreateCircle(ctx, db.CreateCircleParams{Name: stored, CreatedBy: user})
		if err != nil {
			return err
		}
		out = from(c)
		return q.AddCircleMember(ctx, db.AddCircleMemberParams{CircleID: c.ID, UserID: user, Role: "owner"})
	})
	return out, err
}

func (s *Service) List(ctx context.Context, user uuid.UUID) ([]Circle, error) {
	rows, err := db.New(s.Pool).ListMyCircles(ctx, user)
	if err != nil {
		return nil, err
	}
	out := make([]Circle, len(rows))
	for i, c := range rows {
		out[i] = from(c)
	}
	return out, nil
}

func newCode() (string, error) {
	b := make([]byte, codeLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)] // 256 is a multiple of 32: unbiased
	}
	return string(b), nil
}

// normalizeCode accepts what people type: lower case, spaces, hyphens, look-alikes.
func normalizeCode(s string) string {
	return strings.NewReplacer(" ", "", "-", "", "O", "0", "I", "1", "L", "1").Replace(strings.ToUpper(s))
}

// Invite issues a single-use code. Any member may invite.
func (s *Service) Invite(ctx context.Context, user, circle uuid.UUID) (Invite, error) {
	q := db.New(s.Pool)
	member, err := q.IsCircleMember(ctx, db.IsCircleMemberParams{CircleID: circle, UserID: user})
	if err != nil {
		return Invite{}, err
	}
	if !member {
		return Invite{}, httpx.NotFound()
	}
	code, err := newCode()
	if err != nil {
		return Invite{}, err
	}
	expires := time.Now().Add(inviteTTL).UTC()
	err = q.CreateInvite(ctx, db.CreateInviteParams{Code: code, CircleID: circle, CreatedBy: user, ExpiresAt: expires})
	return Invite{code, expires}, err
}

// Redeem joins the circle of a code. A member redeeming does not consume it.
func (s *Service) Redeem(ctx context.Context, user uuid.UUID, code string) (out Circle, err error) {
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := db.New(tx)
		inv, err := q.GetInviteForUpdate(ctx, normalizeCode(code))
		if errors.Is(err, pgx.ErrNoRows) {
			return errUnusable
		}
		if err != nil {
			return err
		}
		c, err := q.GetCircle(ctx, inv.CircleID)
		if errors.Is(err, pgx.ErrNoRows) {
			return errUnusable
		}
		if err != nil {
			return err
		}
		out = from(c)
		member, err := q.IsCircleMember(ctx, db.IsCircleMemberParams{CircleID: c.ID, UserID: user})
		if err != nil || member {
			return err
		}
		if inv.UsedAt != nil || inv.RevokedAt != nil || time.Now().After(inv.ExpiresAt) {
			return errUnusable
		}
		blocked, err := q.IsBlockedPair(ctx, db.IsBlockedPairParams{A: user, B: inv.CreatedBy})
		if err != nil {
			return err
		}
		if blocked {
			return errUnusable
		}
		if err := q.AddCircleMember(ctx, db.AddCircleMemberParams{CircleID: c.ID, UserID: user, Role: "member"}); err != nil {
			return err
		}
		return q.UseInvite(ctx, db.UseInviteParams{Code: inv.Code, UsedBy: user})
	})
	return out, err
}
