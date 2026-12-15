package auth

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const (
	appleIssuer  = "https://appleid.apple.com"
	AppleKeysURL = "https://appleid.apple.com/auth/keys"
)

type AppleIdentity struct{ Sub, Email string }

var errKeysUnavailable = errors.New("apple keys unavailable")

// AppleVerifier validates Sign in with Apple identity tokens.
type AppleVerifier struct {
	ClientID string // iOS bundle ID
	KeysURL  string

	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	fetched time.Time
}

func (v *AppleVerifier) Verify(ctx context.Context, token, rawNonce string) (AppleIdentity, error) {
	if v.ClientID == "" {
		return AppleIdentity{}, fmt.Errorf("%w: APPLE_CLIENT_ID is not set", errKeysUnavailable)
	}
	var c struct {
		jwt.RegisteredClaims
		Nonce string `json:"nonce"`
		Email string `json:"email"`
	}
	_, err := jwt.ParseWithClaims(token, &c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return v.key(ctx, kid)
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(appleIssuer),
		jwt.WithAudience(v.ClientID), jwt.WithExpirationRequired())
	if err != nil {
		return AppleIdentity{}, err
	}
	sum := sha256.Sum256([]byte(rawNonce))
	if rawNonce == "" || subtle.ConstantTimeCompare([]byte(c.Nonce), []byte(hex.EncodeToString(sum[:]))) != 1 {
		return AppleIdentity{}, errors.New("nonce mismatch")
	}
	if c.Subject == "" {
		return AppleIdentity{}, errors.New("missing sub")
	}
	return AppleIdentity{Sub: c.Subject, Email: c.Email}, nil
}

// key refetches on an unknown kid, at most once a minute.
func (v *AppleVerifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	if time.Since(v.fetched) > time.Minute {
		keys, err := fetchKeys(ctx, v.KeysURL)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errKeysUnavailable, err)
		}
		v.keys, v.fetched = keys, time.Now()
	}
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	return nil, errors.New("unknown key id")
}

func fetchKeys(ctx context.Context, url string) (map[string]*rsa.PublicKey, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", res.StatusCode)
	}
	var set struct {
		Keys []struct{ Kid, N, E string }
	}
	if err := json.NewDecoder(res.Body).Decode(&set); err != nil {
		return nil, err
	}
	out := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		n, errN := base64.RawURLEncoding.DecodeString(k.N)
		e, errE := base64.RawURLEncoding.DecodeString(k.E)
		if errN != nil || errE != nil {
			return nil, errors.New("bad key encoding")
		}
		out[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	return out, nil
}
