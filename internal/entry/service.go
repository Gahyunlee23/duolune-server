// Package entry implements journal entries and their paragraphs.
package entry

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/text/language"

	"github.com/Gahyunlee23/duolune-server/gen/db"
	"github.com/Gahyunlee23/duolune-server/internal/httpx"
	"github.com/Gahyunlee23/duolune-server/internal/paragraph"
)

const (
	maxParagraphs = 200
	maxBodyRunes  = 5000
	maxTitleRunes = 200
)

var templates = map[string]bool{"free": true, "travel": true, "review": true, "movie": true, "fiction": true, "quick": true}

type Summary struct {
	ID             uuid.UUID  `json:"id"`
	CircleID       *uuid.UUID `json:"circle_id"` // null = private
	AuthorID       uuid.UUID  `json:"author_id"`
	Title          *string    `json:"title"`
	SourceLanguage string     `json:"source_language"`
	Template       string     `json:"template"`
	Status         string     `json:"status"`
	Version        int32      `json:"version"`
	PublishedAt    *time.Time `json:"published_at"`
	SharedAt       *time.Time `json:"shared_at"`
	EditedAt       *time.Time `json:"edited_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type Paragraph struct {
	ID   uuid.UUID `json:"id"`
	Body string    `json:"body"`
}

type Entry struct {
	Summary
	Paragraphs []Paragraph `json:"paragraphs"`
}

type Page struct {
	Items      []Summary `json:"items"`
	NextCursor *string   `json:"next_cursor"`
}

type SaveInput struct {
	Version        int32       `json:"version"`
	Title          *string     `json:"title"`
	SourceLanguage string      `json:"source_language"`
	Template       string      `json:"template"`
	Paragraphs     []Paragraph `json:"paragraphs"`
}

type Service struct{ Pool *pgxpool.Pool }

func summary(e db.Entry) Summary {
	utc := func(t *time.Time) *time.Time {
		if t == nil {
			return nil
		}
		u := t.UTC()
		return &u
	}
	return Summary{e.ID, e.CircleID, e.AuthorID, e.Title, e.SourceLanguage, e.Template, e.Status,
		e.Version, utc(e.PublishedAt), utc(e.SharedAt), utc(e.EditedAt), e.UpdatedAt.UTC()}
}

func canonicalLanguage(s string) (string, error) {
	tag, err := language.Parse(s)
	if err != nil {
		return "", httpx.Invalid("source_language")
	}
	return tag.String(), nil
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.NotFound()
	}
	return err
}

func (s *Service) tx(ctx context.Context, opts pgx.TxOptions, fn func(*db.Queries) error) error {
	return pgx.BeginTxFunc(ctx, s.Pool, opts, func(tx pgx.Tx) error { return fn(db.New(tx)) })
}

func load(ctx context.Context, q *db.Queries, e db.Entry) (Entry, error) {
	rows, err := q.ListLiveParagraphs(ctx, e.ID)
	if err != nil {
		return Entry{}, err
	}
	out := Entry{Summary: summary(e), Paragraphs: make([]Paragraph, len(rows))}
	for i, p := range rows {
		out.Paragraphs[i] = Paragraph{p.ID, p.Body}
	}
	return out, nil
}

func requireMember(ctx context.Context, q *db.Queries, circle, user uuid.UUID) error {
	ok, err := q.IsCircleMember(ctx, db.IsCircleMemberParams{CircleID: circle, UserID: user})
	if err == nil && !ok {
		return httpx.NotFound()
	}
	return err
}

// Create makes a draft; a nil circle means private.
func (s *Service) Create(ctx context.Context, user uuid.UUID, circle *uuid.UUID, lang, template string) (Entry, error) {
	lang, err := canonicalLanguage(lang)
	if err != nil {
		return Entry{}, err
	}
	if template == "" {
		template = "free"
	}
	if !templates[template] {
		return Entry{}, httpx.Invalid("template")
	}
	q := db.New(s.Pool)
	if circle != nil {
		if err := requireMember(ctx, q, *circle, user); err != nil {
			return Entry{}, err
		}
	}
	e, err := q.CreateEntry(ctx, db.CreateEntryParams{CircleID: circle, AuthorID: user, SourceLanguage: lang, Template: template})
	if err != nil {
		return Entry{}, err
	}
	return Entry{Summary: summary(e), Paragraphs: []Paragraph{}}, nil
}

func (s *Service) Get(ctx context.Context, user, id uuid.UUID) (out Entry, err error) {
	// One snapshot, so the version always matches the paragraphs.
	err = s.tx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(q *db.Queries) error {
		e, err := q.GetVisibleEntry(ctx, db.GetVisibleEntryParams{ID: id, ViewerID: user})
		if err != nil {
			return notFound(err)
		}
		out, err = load(ctx, q, e)
		return err
	})
	return out, err
}

func validate(in *SaveInput) error {
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if utf8.RuneCountInString(t) > maxTitleRunes || strings.ContainsRune(t, 0) {
			return httpx.Invalid("title")
		}
		if in.Title = &t; t == "" {
			in.Title = nil
		}
	}
	lang, err := canonicalLanguage(in.SourceLanguage)
	if err != nil {
		return err
	}
	in.SourceLanguage = lang
	if !templates[in.Template] {
		return httpx.Invalid("template")
	}
	if in.Paragraphs == nil || len(in.Paragraphs) > maxParagraphs {
		return httpx.Invalid("paragraphs")
	}
	seen := map[uuid.UUID]bool{}
	for i := range in.Paragraphs {
		p := &in.Paragraphs[i]
		p.Body = paragraph.Normalize(p.Body)
		if p.ID == uuid.Nil || seen[p.ID] {
			return httpx.Invalid("paragraph ids must be present and unique")
		}
		seen[p.ID] = true
		if utf8.RuneCountInString(p.Body) > maxBodyRunes || strings.ContainsRune(p.Body, 0) {
			return httpx.Invalid("paragraph body")
		}
	}
	return nil
}

// publishable rejects what readers must never see.
func publishable(ps []Paragraph) error {
	if len(ps) == 0 {
		return httpx.Invalid("a published entry needs at least one paragraph")
	}
	for _, p := range ps {
		if p.Body == "" {
			return httpx.Invalid("a published entry cannot have empty paragraphs")
		}
	}
	return nil
}

func lockOwn(ctx context.Context, q *db.Queries, user, id uuid.UUID) (db.Entry, error) {
	e, err := q.GetOwnEntryForUpdate(ctx, db.GetOwnEntryForUpdateParams{ID: id, AuthorID: user})
	return e, notFound(err)
}

var errVersion = httpx.NewError(http.StatusConflict, "version_conflict", "the entry changed; fetch it again")

// Save replaces the whole document. Missing paragraphs are soft-deleted.
func (s *Service) Save(ctx context.Context, user, id uuid.UUID, in SaveInput) (out Entry, err error) {
	if err := validate(&in); err != nil {
		return Entry{}, err
	}
	err = s.tx(ctx, pgx.TxOptions{}, func(q *db.Queries) error {
		e, err := lockOwn(ctx, q, user, id)
		if err != nil {
			return err
		}
		if e.Version != in.Version {
			return errVersion
		}
		if e.Status == "published" {
			if err := publishable(in.Paragraphs); err != nil {
				return err
			}
		}
		rows, err := q.ListAllParagraphs(ctx, id)
		if err != nil {
			return err
		}
		old := make(map[uuid.UUID]db.Paragraph, len(rows))
		live := 0
		for _, p := range rows {
			old[p.ID] = p
			if p.DeletedAt == nil {
				live++
			}
		}
		changed := live != len(in.Paragraphs) || e.SourceLanguage != in.SourceLanguage ||
			e.Template != in.Template || deref(e.Title) != deref(in.Title)

		for i, p := range in.Paragraphs {
			prev, exists := old[p.ID]
			delete(old, p.ID)
			pos := int32(i)
			if exists && prev.Position != nil && *prev.Position == pos && prev.Body == p.Body {
				continue
			}
			changed = true
			if exists {
				err = q.UpdateParagraph(ctx, db.UpdateParagraphParams{
					ID: p.ID, EntryID: id, Position: pos, Body: p.Body, ContentHash: paragraph.Hash(p.Body),
				})
			} else {
				var n int64
				n, err = q.InsertParagraph(ctx, db.InsertParagraphParams{
					ID: p.ID, EntryID: id, Position: pos, Body: p.Body, ContentHash: paragraph.Hash(p.Body),
				})
				if err == nil && n == 0 {
					return httpx.Invalid("paragraph id is already in use")
				}
			}
			if err != nil {
				return err
			}
		}
		for pid := range old {
			if err := q.SoftDeleteParagraph(ctx, pid); err != nil {
				return err
			}
		}
		e, err = q.SaveEntry(ctx, db.SaveEntryParams{
			ID: id, Title: in.Title, SourceLanguage: in.SourceLanguage, Template: in.Template, Changed: changed,
		})
		if err != nil {
			return err
		}
		out, err = load(ctx, q, e)
		return err
	})
	return out, err
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Publish is a no-op on an already published entry.
func (s *Service) Publish(ctx context.Context, user, id uuid.UUID, version int32) (out Entry, err error) {
	err = s.tx(ctx, pgx.TxOptions{}, func(q *db.Queries) error {
		e, err := lockOwn(ctx, q, user, id)
		if err != nil {
			return err
		}
		if e.Status != "published" {
			if e.Version != version {
				return errVersion
			}
			current, err := load(ctx, q, e)
			if err != nil {
				return err
			}
			if err := publishable(current.Paragraphs); err != nil {
				return err
			}
			// Phase 2: if e.CircleID != nil, enqueue the translation job here, in this transaction.
			if e, err = q.PublishEntry(ctx, id); err != nil {
				return err
			}
		}
		out, err = load(ctx, q, e)
		return err
	})
	return out, err
}

// Share gives a private entry to a circle. One-way; repeating it is a no-op.
func (s *Service) Share(ctx context.Context, user, id, circle uuid.UUID, version int32) (out Entry, err error) {
	err = s.tx(ctx, pgx.TxOptions{}, func(q *db.Queries) error {
		e, err := lockOwn(ctx, q, user, id)
		if err != nil {
			return err
		}
		switch {
		case e.CircleID != nil && *e.CircleID != circle:
			return httpx.NewError(http.StatusConflict, "already_shared", "a shared entry cannot change circle")
		case e.CircleID == nil:
			if e.Version != version {
				return errVersion
			}
			if err := requireMember(ctx, q, circle, user); err != nil {
				return err
			}
			// Phase 2: if the entry is published, enqueue the translation job here.
			if e, err = q.ShareEntry(ctx, db.ShareEntryParams{ID: id, CircleID: circle}); err != nil {
				return err
			}
		}
		out, err = load(ctx, q, e)
		return err
	})
	return out, err
}

func (s *Service) Delete(ctx context.Context, user, id uuid.UUID) error {
	return s.tx(ctx, pgx.TxOptions{}, func(q *db.Queries) error {
		if _, err := lockOwn(ctx, q, user, id); err != nil {
			return err
		}
		return q.SoftDeleteEntry(ctx, id)
	})
}

func encodeCursor(at time.Time, id uuid.UUID) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(at.UnixMicro(), 10) + "|" + id.String()))
}

func decodeCursor(c string) (*time.Time, *uuid.UUID, error) {
	if c == "" {
		return nil, nil, nil
	}
	bad := httpx.NewError(http.StatusBadRequest, "invalid_request", "cursor")
	raw, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return nil, nil, bad
	}
	micros, rawID, _ := strings.Cut(string(raw), "|")
	n, errN := strconv.ParseInt(micros, 10, 64)
	id, errID := uuid.Parse(rawID)
	if errN != nil || errID != nil {
		return nil, nil, bad
	}
	at := time.UnixMicro(n)
	return &at, &id, nil
}

// page expects limit+1 rows; the extra row only signals that there is more.
func page(rows []db.Entry, limit int, sortKey func(db.Entry) time.Time) Page {
	var next *string
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		c := encodeCursor(sortKey(last), last.ID)
		next = &c
	}
	items := make([]Summary, len(rows))
	for i, e := range rows {
		items[i] = summary(e)
	}
	return Page{items, next}
}

func (s *Service) Feed(ctx context.Context, user, circle uuid.UUID, cursor string, limit int) (Page, error) {
	at, id, err := decodeCursor(cursor)
	if err != nil {
		return Page{}, err
	}
	q := db.New(s.Pool)
	if err := requireMember(ctx, q, circle, user); err != nil {
		return Page{}, err
	}
	rows, err := q.ListFeed(ctx, db.ListFeedParams{CircleID: circle, ViewerID: user, BeforeAt: at, BeforeID: id, PageSize: int32(limit + 1)})
	if err != nil {
		return Page{}, err
	}
	return page(rows, limit, func(e db.Entry) time.Time { return *e.SharedAt }), nil
}

func (s *Service) Drafts(ctx context.Context, user uuid.UUID, cursor string, limit int) (Page, error) {
	at, id, err := decodeCursor(cursor)
	if err != nil {
		return Page{}, err
	}
	rows, err := db.New(s.Pool).ListDrafts(ctx, db.ListDraftsParams{AuthorID: user, BeforeAt: at, BeforeID: id, PageSize: int32(limit + 1)})
	if err != nil {
		return Page{}, err
	}
	return page(rows, limit, func(e db.Entry) time.Time { return e.UpdatedAt }), nil
}

// Private lists the caller's finished entries that only they can read.
func (s *Service) Private(ctx context.Context, user uuid.UUID, cursor string, limit int) (Page, error) {
	at, id, err := decodeCursor(cursor)
	if err != nil {
		return Page{}, err
	}
	rows, err := db.New(s.Pool).ListPrivate(ctx, db.ListPrivateParams{AuthorID: user, BeforeAt: at, BeforeID: id, PageSize: int32(limit + 1)})
	if err != nil {
		return Page{}, err
	}
	return page(rows, limit, func(e db.Entry) time.Time { return *e.PublishedAt }), nil
}
