//go:build integration

package integration

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Gahyunlee23/duolune-server/internal/api"
	"github.com/Gahyunlee23/duolune-server/internal/platform"
)

type obj = map[string]any

type env struct {
	t    *testing.T
	url  string
	pool *pgxpool.Pool
	key  *rsa.PrivateKey
}

func setup(t *testing.T) *env {
	pool, err := pgxpool.New(context.Background(), os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	b64 := base64.RawURLEncoding.EncodeToString
	apple := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(obj{"keys": []obj{{"kid": "k1", "n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes())}}})
	}))
	t.Cleanup(apple.Close)
	cfg := platform.Config{Env: "local", JWTSecret: "test-secret-test-secret-test-secret", AppleClientID: "app.test",
		AccessTTL: time.Minute, RefreshTTL: time.Hour, IdempotencyTTL: time.Hour}
	srv := httptest.NewServer(api.NewHandler(pool, cfg, api.NewAuth(pool, cfg, apple.URL)))
	t.Cleanup(srv.Close)
	return &env{t, srv.URL, pool, key}
}

func (e *env) appleToken(sub, nonce, aud string) string {
	sum := sha256.Sum256([]byte(nonce))
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": "https://appleid.apple.com", "aud": aud, "sub": sub,
		"nonce": hex.EncodeToString(sum[:]), "exp": time.Now().Add(time.Minute).Unix(),
	})
	tok.Header["kid"] = "k1"
	s, err := tok.SignedString(e.key)
	if err != nil {
		e.t.Fatal(err)
	}
	return s
}

// call asserts the status and returns the decoded body.
func (e *env) call(want int, method, path, token, idem string, body any) obj {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequest(method, e.url+"/v1"+path, &buf)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if idem != "" {
		req.Header.Set("Idempotency-Key", idem)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	out := obj{}
	_ = json.NewDecoder(res.Body).Decode(&out)
	if res.StatusCode != want {
		e.t.Fatalf("%s %s: got %d want %d: %v", method, path, res.StatusCode, want, out)
	}
	return out
}

func (e *env) signIn(name string) (access, refresh, id string) {
	s := e.call(200, "POST", "/auth/apple", "", "", obj{
		"identity_token": e.appleToken(name+uuid.NewString(), "n", "app.test"), "nonce": "n", "display_name": name})
	return s["access_token"].(string), s["refresh_token"].(string), s["user"].(obj)["id"].(string)
}

func TestAuth(t *testing.T) {
	e := setup(t)
	for _, bad := range []obj{
		{"identity_token": e.appleToken("x", "n", "other.app"), "nonce": "n"},
		{"identity_token": e.appleToken("x", "n", "app.test"), "nonce": "wrong"},
		{"identity_token": "garbage", "nonce": "n"},
	} {
		e.call(401, "POST", "/auth/apple", "", "", bad)
	}
	access, first, _ := e.signIn("a")
	e.call(200, "GET", "/me", access, "", nil)
	e.call(401, "GET", "/me", "nope", "", nil)

	second := e.call(200, "POST", "/auth/refresh", "", "", obj{"refresh_token": first})["refresh_token"].(string)
	e.call(401, "POST", "/auth/refresh", "", "", obj{"refresh_token": first})  // reuse
	e.call(401, "POST", "/auth/refresh", "", "", obj{"refresh_token": second}) // family revoked

	_, third, _ := e.signIn("b")
	e.call(204, "POST", "/auth/logout", "", "", obj{"refresh_token": third})
	e.call(401, "POST", "/auth/refresh", "", "", obj{"refresh_token": third})
}

func TestEntries(t *testing.T) {
	e := setup(t)
	a, _, aID := e.signIn("a")
	b, _, bID := e.signIn("b")
	outsider, _, _ := e.signIn("c")

	var circle string
	ctx := context.Background()
	if err := e.pool.QueryRow(ctx, "INSERT INTO circles (created_by) VALUES ($1) RETURNING id::text", aID).Scan(&circle); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "INSERT INTO circle_members (circle_id, user_id) VALUES ($1,$2),($1,$3)", circle, aID, bID); err != nil {
		t.Fatal(err)
	}

	path, key := "/circles/"+circle+"/entries", uuid.NewString()
	in := obj{"source_language": "ko"}
	e.call(400, "POST", path, a, "", in)
	e.call(404, "POST", path, outsider, uuid.NewString(), in)
	id := e.call(201, "POST", path, a, key, in)["id"].(string)
	if again := e.call(201, "POST", path, a, key, in)["id"]; again != id {
		t.Fatalf("retry created a second entry: %v", again)
	}
	e.call(422, "POST", path, a, key, obj{"source_language": "en"})

	entry := "/entries/" + id
	p1, p2 := obj{"id": uuid.NewString(), "body": "첫째"}, obj{"id": uuid.NewString(), "body": "둘째"}
	save := func(want, version int, ps ...obj) obj {
		t.Helper()
		if ps == nil {
			ps = []obj{}
		}
		return e.call(want, "PUT", entry, a, "", obj{"version": version, "source_language": "ko", "template": "free", "paragraphs": ps})
	}
	order := func(o obj) (s string) {
		for _, p := range o["paragraphs"].([]any) {
			s += p.(obj)["body"].(string) + ";"
		}
		return s
	}
	save(200, 1, p1, p2)
	save(409, 1, p1) // stale
	if got := order(save(200, 2, p2, p1)); got != "둘째;첫째;" {
		t.Fatalf("reorder: %s", got)
	}
	if got := order(save(200, 3, p1)); got != "첫째;" {
		t.Fatalf("delete: %s", got)
	}
	if got := order(save(200, 4, p1, p2)); got != "첫째;둘째;" {
		t.Fatalf("restore: %s", got)
	}
	e.call(404, "GET", entry, b, "", nil) // drafts are private
	e.call(404, "PUT", entry, b, "", obj{"version": 5, "source_language": "ko", "template": "free", "paragraphs": []obj{}})

	e.call(200, "POST", entry+"/publish", a, uuid.NewString(), obj{"version": 5})
	e.call(200, "GET", entry, b, "", nil)
	e.call(404, "GET", entry, outsider, "", nil)
	save(422, 6) // a published entry cannot be emptied
	if save(200, 6, p1)["edited_at"] == nil {
		t.Fatal("edited_at not set")
	}

	// another entry cannot take over an existing paragraph id
	other := e.call(201, "POST", path, a, uuid.NewString(), in)["id"].(string)
	e.call(422, "PUT", "/entries/"+other, a, "", obj{"version": 1, "source_language": "ko", "template": "free", "paragraphs": []obj{p1}})
	e.call(200, "PUT", "/entries/"+other, a, "", obj{"version": 1, "source_language": "ko", "template": "free",
		"paragraphs": []obj{{"id": uuid.NewString(), "body": "x"}}})
	e.call(200, "POST", "/entries/"+other+"/publish", a, uuid.NewString(), obj{"version": 2})

	first := e.call(200, "GET", path+"?limit=1", b, "", nil)
	second := e.call(200, "GET", path+"?limit=1&cursor="+first["next_cursor"].(string), b, "", nil)
	if first["items"].([]any)[0].(obj)["id"] != other || second["items"].([]any)[0].(obj)["id"] != id || second["next_cursor"] != nil {
		t.Fatalf("pagination: %v / %v", first, second)
	}
	if _, err := e.pool.Exec(ctx, "INSERT INTO user_blocks VALUES ($1,$2)", bID, aID); err != nil {
		t.Fatal(err)
	}
	e.call(404, "GET", entry, b, "", nil)
	if n := len(e.call(200, "GET", path, b, "", nil)["items"].([]any)); n != 0 {
		t.Fatalf("blocked author still in feed: %d", n)
	}
	e.call(204, "DELETE", entry, a, "", nil)
	e.call(404, "GET", entry, a, "", nil)
}

func TestPrivateAndShare(t *testing.T) {
	e := setup(t)
	a, _, aID := e.signIn("a")
	b, _, bID := e.signIn("b")
	ctx := context.Background()
	newCircle := func() (id string) {
		if err := e.pool.QueryRow(ctx, "INSERT INTO circles (created_by) VALUES ($1) RETURNING id::text", aID).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, "INSERT INTO circle_members (circle_id, user_id) VALUES ($1,$2),($1,$3)", id, aID, bID); err != nil {
			t.Fatal(err)
		}
		return id
	}
	circle, other := newCircle(), newCircle()

	id := e.call(201, "POST", "/entries", a, uuid.NewString(), obj{"source_language": "ko"})["id"].(string)
	entry, p := "/entries/"+id, obj{"id": uuid.NewString(), "body": "비밀"}
	save := func(version int, body string) obj {
		p["body"] = body
		return e.call(200, "PUT", entry, a, "", obj{"version": version, "source_language": "ko", "template": "free", "paragraphs": []obj{p}})
	}
	save(1, "비밀")
	e.call(200, "POST", entry+"/publish", a, uuid.NewString(), obj{"version": 2})
	if save(3, "고친 비밀")["edited_at"] == nil {
		t.Fatal("private edit after publish should be marked")
	}
	e.call(404, "GET", entry, b, "", nil)
	if n := len(e.call(200, "GET", "/me/entries", a, "", nil)["items"].([]any)); n != 1 {
		t.Fatalf("private list: %d", n)
	}
	react := func() error {
		_, err := e.pool.Exec(ctx, "INSERT INTO reactions (entry_id, user_id, emoji) VALUES ($1,$2,'x')", id, aID)
		return err
	}
	if react() == nil {
		t.Fatal("reaction on a private entry")
	}

	share := func(want int, token, circle string, version int) obj {
		t.Helper()
		return e.call(want, "POST", entry+"/share", token, uuid.NewString(), obj{"circle_id": circle, "version": version})
	}
	share(404, b, circle, 4) // not the author
	share(409, a, circle, 1) // stale
	shared := share(200, a, circle, 4)
	if shared["shared_at"] == nil || shared["edited_at"] != nil {
		t.Fatalf("shared: %v", shared)
	}
	share(200, a, circle, 4) // repeat is a no-op
	share(409, a, other, 5)
	e.call(200, "GET", entry, b, "", nil)
	if err := react(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE entries SET circle_id = NULL, shared_at = NULL WHERE id = $1", id); err == nil {
		t.Fatal("unshare must be rejected by the database")
	}
}

func TestCirclesAndInvites(t *testing.T) {
	e := setup(t)
	a, _, _ := e.signIn("a")
	b, _, _ := e.signIn("b")
	c, _, _ := e.signIn("c")

	circle := e.call(201, "POST", "/circles", a, uuid.NewString(), obj{"name": "우리"})["id"].(string)
	e.call(201, "POST", "/circles", c, uuid.NewString(), nil) // body is optional
	invites := "/circles/" + circle + "/invites"
	e.call(404, "POST", invites, b, uuid.NewString(), nil)
	code := e.call(201, "POST", invites, a, uuid.NewString(), nil)["code"].(string)

	redeem := func(want int, token, code string) obj {
		t.Helper()
		return e.call(want, "POST", "/invites/redeem", token, uuid.NewString(), obj{"code": code})
	}
	redeem(200, a, code) // already a member: not consumed
	if got := redeem(200, b, " "+strings.ToLower(code))["id"]; got != circle {
		t.Fatalf("joined %v", got)
	}
	redeem(200, b, code) // repeat
	redeem(422, c, code) // single use
	redeem(422, c, "NOPE000000")
	if n := len(e.call(200, "GET", "/circles", b, "", nil)["items"].([]any)); n != 1 {
		t.Fatalf("circles of b: %d", n)
	}

	expired := e.call(201, "POST", invites, b, uuid.NewString(), nil)["code"].(string)
	if _, err := e.pool.Exec(context.Background(), "UPDATE invites SET expires_at = now() - interval '1s' WHERE code = $1", expired); err != nil {
		t.Fatal(err)
	}
	redeem(422, c, expired)

	for range 7 { // c has used 3 of 10 attempts
		redeem(422, c, "NOPE000000")
	}
	redeem(429, c, "NOPE000000")
}
