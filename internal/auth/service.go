// Package auth implements Sign in with Apple and session tokens.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/text/language"

	"github.com/Gahyunlee23/duolune-server/gen/db"
	"github.com/Gahyunlee23/duolune-server/internal/httpx"
	"github.com/Gahyunlee23/duolune-server/internal/user"
)

var errRefresh = httpx.NewError(http.StatusUnauthorized, "invalid_refresh_token", "")

type Service struct {
	Pool       *pgxpool.Pool
	Apple      *AppleVerifier
	Tokens     httpx.Tokens
	RefreshTTL time.Duration
}

type Session struct {
	AccessToken     string    `json:"access_token"`
	AccessExpiresAt time.Time `json:"access_expires_at"`
	RefreshToken    string    `json:"refresh_token"`
	User            user.User `json:"user"`
}

type SignInInput struct {
	IdentityToken     string `json:"identity_token"`
	Nonce             string `json:"nonce"`
	DisplayName       string `json:"display_name"`
	PreferredLanguage string `json:"preferred_language"`
}

func (s *Service) SignInWithApple(ctx context.Context, in SignInInput) (Session, error) {
	id, err := s.Apple.Verify(ctx, in.IdentityToken, in.Nonce)
	if errors.Is(err, errKeysUnavailable) {
		return Session{}, err // our fault, not the caller's: 500
	}
	if err != nil {
		return Session{}, httpx.NewError(http.StatusUnauthorized, "invalid_apple_token", "")
	}
	name := strings.TrimSpace(in.DisplayName)
	if name == "" {
		name = "Friend" // Apple sends the name only once; the user can change it later
	}
	if utf8.RuneCountInString(name) > 50 || strings.ContainsRune(name, 0) {
		return Session{}, httpx.Invalid("display_name")
	}
	lang := "en"
	if in.PreferredLanguage != "" {
		tag, err := language.Parse(in.PreferredLanguage)
		if err != nil {
			return Session{}, httpx.Invalid("preferred_language")
		}
		lang = tag.String()
	}
	var email *string
	if id.Email != "" {
		email = &id.Email
	}
	u, err := db.New(s.Pool).UpsertAppleUser(ctx, db.UpsertAppleUserParams{
		AppleSub: id.Sub, Email: email, DisplayName: name, PreferredLanguage: lang,
	})
	if err != nil {
		return Session{}, err
	}
	return s.IssueSession(ctx, u)
}

// IssueSession starts a new refresh token family.
func (s *Service) IssueSession(ctx context.Context, u db.User) (Session, error) {
	return s.issue(ctx, db.New(s.Pool), u, uuid.New())
}

func (s *Service) issue(ctx context.Context, q *db.Queries, u db.User, family uuid.UUID) (Session, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return Session{}, err
	}
	refresh := base64.RawURLEncoding.EncodeToString(b)
	if err := q.InsertRefreshToken(ctx, db.InsertRefreshTokenParams{
		UserID: u.ID, FamilyID: family, TokenHash: hashToken(refresh), ExpiresAt: time.Now().Add(s.RefreshTTL),
	}); err != nil {
		return Session{}, err
	}
	access, exp, err := s.Tokens.Issue(u.ID)
	if err != nil {
		return Session{}, err
	}
	return Session{AccessToken: access, AccessExpiresAt: exp.UTC(), RefreshToken: refresh, User: user.From(u)}, nil
}

// Refresh rotates a token. Presenting a rotated token revokes the whole family.
func (s *Service) Refresh(ctx context.Context, token string) (Session, error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback(ctx)
	q := db.New(tx)

	row, err := q.GetRefreshTokenForUpdate(ctx, hashToken(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, errRefresh
	}
	if err != nil {
		return Session{}, err
	}
	if row.RevokedAt != nil {
		if err := q.RevokeRefreshFamily(ctx, row.FamilyID); err != nil {
			return Session{}, err
		}
		if err := tx.Commit(ctx); err != nil { // the revocation must survive the 401
			return Session{}, err
		}
		return Session{}, errRefresh
	}
	if time.Now().After(row.ExpiresAt) {
		return Session{}, errRefresh
	}
	u, err := q.GetActiveUser(ctx, row.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, errRefresh
	}
	if err != nil {
		return Session{}, err
	}
	if err := q.RevokeRefreshToken(ctx, row.ID); err != nil {
		return Session{}, err
	}
	session, err := s.issue(ctx, q, u, row.FamilyID)
	if err != nil {
		return Session{}, err
	}
	return session, tx.Commit(ctx)
}

// Logout revokes the session the token belongs to. Unknown tokens are ignored.
func (s *Service) Logout(ctx context.Context, token string) error {
	q := db.New(s.Pool)
	row, err := q.GetRefreshTokenForUpdate(ctx, hashToken(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return q.RevokeRefreshFamily(ctx, row.FamilyID)
}

func hashToken(t string) []byte {
	sum := sha256.Sum256([]byte(t))
	return sum[:]
}
