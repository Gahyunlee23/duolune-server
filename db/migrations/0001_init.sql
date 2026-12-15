-- +goose Up
-- duolune-server: initial schema (Phase 1-3)
-- Requires PostgreSQL 18+ (uuidv7(), UNIQUE NULLS NOT DISTINCT).
--
-- Conventions:
--   * plural snake_case tables, <entity>_id foreign keys, *_at timestamps (timestamptz, UTC)
--   * indexes: <table>_<column>_idx; constraints are named so later migrations can drop them by name
--   * enum-like columns are text + named CHECK (adding a value = drop/re-add one constraint)
--   * language columns hold BCP-47 tags ('en', 'ko', 'zh-Hans'); validated in the app layer
--   * users are never hard-deleted (anonymized), so FKs to users mostly use the default NO ACTION

-- ============================================================
-- Shared trigger: keep updated_at current on every UPDATE
-- ============================================================

-- +goose StatementBegin
CREATE FUNCTION set_updated_at() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    NEW.updated_at := now();
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- ============================================================
-- Users & auth
-- ============================================================

CREATE TABLE users (
    id                 uuid PRIMARY KEY DEFAULT uuidv7(),
    apple_sub          text,                        -- Sign in with Apple "sub"; NULL after deletion
    email              text,                        -- may be an Apple private relay address
    display_name       text NOT NULL,
    preferred_language text NOT NULL,               -- target language when reading others' entries
    preferred_tone     text NOT NULL DEFAULT 'natural',
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    deleted_at         timestamptz,                 -- account deletion: anonymize + set this
    CONSTRAINT users_apple_sub_key UNIQUE (apple_sub),
    CONSTRAINT users_preferred_tone_check CHECK (preferred_tone IN ('literal', 'natural', 'casual')),
    -- an active user must have an identity; a deleted user must have none (anonymized)
    CONSTRAINT users_deleted_anonymized_check CHECK ((deleted_at IS NULL) = (apple_sub IS NOT NULL)),
    CONSTRAINT users_deleted_email_check CHECK (deleted_at IS NULL OR email IS NULL)
);

CREATE TABLE refresh_tokens (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    family_id   uuid NOT NULL,                      -- rotation chain; reuse of a rotated token revokes the family
    token_hash  bytea NOT NULL,                     -- sha256 only, never the raw token
    expires_at  timestamptz NOT NULL,
    revoked_at  timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT refresh_tokens_token_hash_key UNIQUE (token_hash)
);
CREATE INDEX refresh_tokens_user_id_idx ON refresh_tokens (user_id);
CREATE INDEX refresh_tokens_family_id_idx ON refresh_tokens (family_id);

CREATE TABLE device_tokens (                       -- APNs push targets
    token        text PRIMARY KEY,                  -- a device token belongs to one user at a time
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    platform     text NOT NULL DEFAULT 'ios',
    environment  text NOT NULL,                     -- APNs host differs for sandbox vs production builds
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT device_tokens_platform_check CHECK (platform IN ('ios')),
    CONSTRAINT device_tokens_environment_check CHECK (environment IN ('sandbox', 'production'))
);
CREATE INDEX device_tokens_user_id_idx ON device_tokens (user_id);

-- ============================================================
-- Circles: the shared space. 2 members now, 3+ later with no schema change
-- ============================================================

CREATE TABLE circles (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    name        text,
    created_by  uuid NOT NULL REFERENCES users(id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    deleted_at  timestamptz
);

CREATE TABLE circle_members (
    circle_id   uuid NOT NULL REFERENCES circles(id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role        text NOT NULL DEFAULT 'member',
    joined_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (circle_id, user_id),
    CONSTRAINT circle_members_role_check CHECK (role IN ('owner', 'member'))
);
-- "which circles am I in"; (circle_id, ...) lookups use the PK
CREATE INDEX circle_members_user_id_idx ON circle_members (user_id);

-- Invite-code only (keeps App Store UGC review simple).
-- Single-use by design: a 3+ member circle issues one code per invitee.
CREATE TABLE invites (
    code        text PRIMARY KEY,                   -- random, high-entropy; redeem endpoint is rate limited
    circle_id   uuid NOT NULL REFERENCES circles(id) ON DELETE CASCADE,
    created_by  uuid NOT NULL REFERENCES users(id),
    expires_at  timestamptz NOT NULL,
    used_by     uuid REFERENCES users(id),
    used_at     timestamptz,
    revoked_at  timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT invites_used_check CHECK ((used_by IS NULL) = (used_at IS NULL))
);
CREATE INDEX invites_circle_id_idx ON invites (circle_id);

-- ============================================================
-- Entries & paragraphs (paragraph = unit of translation, comment and reaction)
-- ============================================================

CREATE TABLE entries (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    circle_id        uuid REFERENCES circles(id) ON DELETE CASCADE, -- NULL = private; set once (trigger)
    author_id        uuid NOT NULL REFERENCES users(id),
    title            text,                          -- translated via the translations cache (hash computed in app)
    source_language  text NOT NULL,
    template         text NOT NULL DEFAULT 'free',
    status           text NOT NULL DEFAULT 'draft',
    version          int  NOT NULL DEFAULT 1,       -- optimistic locking for autosave (If-Match style)
    show_edit_notice boolean NOT NULL DEFAULT true, -- reader sees "edited" when changed after publish
    published_at     timestamptz,                   -- finished writing (private or shared)
    shared_at        timestamptz,                   -- became readable by the circle; feed order
    edited_at        timestamptz,                   -- last content edit after publish (after sharing, if shared)
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    deleted_at       timestamptz,
    CONSTRAINT entries_template_check
        CHECK (template IN ('free', 'travel', 'review', 'movie', 'fiction', 'quick')),
    CONSTRAINT entries_status_check CHECK (status IN ('draft', 'published')),
    CONSTRAINT entries_published_at_check
        CHECK ((status = 'published') = (published_at IS NOT NULL)),
    CONSTRAINT entries_shared_at_check
        CHECK ((shared_at IS NOT NULL) = (circle_id IS NOT NULL AND status = 'published')),
    CONSTRAINT entries_edited_at_check
        CHECK (edited_at IS NULL OR published_at IS NOT NULL),
    CONSTRAINT entries_version_check CHECK (version >= 1)
);
-- circle feed: newest published entries
CREATE INDEX entries_circle_id_shared_at_idx ON entries (circle_id, shared_at DESC)
    WHERE shared_at IS NOT NULL AND deleted_at IS NULL;
-- "my private diary"
CREATE INDEX entries_author_id_private_idx ON entries (author_id, published_at DESC)
    WHERE circle_id IS NULL AND status = 'published' AND deleted_at IS NULL;
-- "my drafts" list, most recently autosaved first
CREATE INDEX entries_author_id_updated_at_idx ON entries (author_id, updated_at DESC)
    WHERE status = 'draft' AND deleted_at IS NULL;

CREATE TABLE paragraphs (
    id            uuid PRIMARY KEY DEFAULT uuidv7(), -- stable across edits: comments/reactions point here
    entry_id      uuid NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    position      int,                               -- NULL once soft-deleted, so live positions stay dense
    body          text NOT NULL,
    content_hash  bytea NOT NULL,                    -- sha256(normalized body); translation cache key
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    deleted_at    timestamptz,                       -- soft delete keeps comments on removed paragraphs
    -- deferred so a reorder can swap positions inside one transaction; NULLs (deleted) never collide
    CONSTRAINT paragraphs_entry_id_position_key UNIQUE (entry_id, position) DEFERRABLE INITIALLY DEFERRED,
    -- target for composite FKs: guarantees a comment/reaction's paragraph belongs to its entry
    CONSTRAINT paragraphs_id_entry_id_key UNIQUE (id, entry_id),
    CONSTRAINT paragraphs_position_check
        CHECK ((deleted_at IS NULL) = (position IS NOT NULL) AND (position IS NULL OR position >= 0)),
    CONSTRAINT paragraphs_content_hash_check CHECK (octet_length(content_hash) = 32)
);

-- ============================================================
-- Translations: content-addressed cache, shared by paragraphs, titles and comments.
-- Edit text -> new hash -> cache miss -> new translation. No manual invalidation.
-- ============================================================

CREATE TABLE translations (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    content_hash     bytea NOT NULL,
    source_language  text  NOT NULL,
    target_language  text  NOT NULL,
    tone             text  NOT NULL,
    prompt_version   int   NOT NULL,                 -- bump when prompt or model changes
    body             text  NOT NULL,
    model            text  NOT NULL,                 -- for audit/cost analysis, not part of the key
    input_tokens     int,
    output_tokens    int,
    latency_ms       int,
    created_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT translations_cache_key
        UNIQUE (content_hash, source_language, target_language, tone, prompt_version),
    CONSTRAINT translations_tone_check CHECK (tone IN ('literal', 'natural', 'casual')),
    CONSTRAINT translations_language_check CHECK (source_language <> target_language)
);

-- ============================================================
-- Job queue + outbox (SELECT ... FOR UPDATE SKIP LOCKED)
-- Inserted in the SAME transaction as the state change that requires it.
-- ============================================================

CREATE TABLE jobs (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind          text  NOT NULL,                    -- 'translate_entry', 'translate_comment', 'send_push', ...
    payload       jsonb NOT NULL,
    dedupe_key    text,                              -- e.g. 'translate_entry:<entry_id>:<version>'
    status        text  NOT NULL DEFAULT 'pending',
    attempts      int   NOT NULL DEFAULT 0,
    max_attempts  int   NOT NULL DEFAULT 5,
    run_at        timestamptz NOT NULL DEFAULT now(), -- backoff with jitter: push forward on retry
    locked_at     timestamptz,
    locked_by     text,                              -- worker id (pod name in k8s)
    last_error    text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT jobs_status_check
        CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'dead')),
    CONSTRAINT jobs_attempts_check CHECK (attempts >= 0 AND max_attempts >= 1),
    CONSTRAINT jobs_lock_check CHECK ((status = 'running') = (locked_at IS NOT NULL))
);
-- at most one in-flight job per dedupe key; finished jobs don't block re-enqueue
CREATE UNIQUE INDEX jobs_dedupe_key_idx ON jobs (dedupe_key)
    WHERE dedupe_key IS NOT NULL AND status IN ('pending', 'running');
-- dequeue: oldest ready job first
CREATE INDEX jobs_run_at_idx ON jobs (run_at) WHERE status = 'pending';
-- stuck job recovery: running but lock too old (worker died)
CREATE INDEX jobs_locked_at_idx ON jobs (locked_at) WHERE status = 'running';

-- ============================================================
-- Reading & reacting
-- ============================================================

CREATE TABLE comments (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    entry_id         uuid NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    paragraph_id     uuid,                            -- NULL = whole-entry comment
    author_id        uuid NOT NULL REFERENCES users(id),
    body             text NOT NULL,
    source_language  text NOT NULL,
    content_hash     bytea NOT NULL,                  -- comment translation reuses the translations table
    -- line highlight: offsets in Unicode code points (Go []rune, Swift unicodeScalars), [start, end)
    highlight_start  int,
    highlight_end    int,
    highlight_hash   bytea,                           -- paragraph content_hash the offsets refer to; mismatch = stale
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    edited_at        timestamptz,                     -- user-visible "edited" marker
    deleted_at       timestamptz,
    -- MATCH SIMPLE: not checked when paragraph_id IS NULL
    CONSTRAINT comments_paragraph_fk FOREIGN KEY (paragraph_id, entry_id)
        REFERENCES paragraphs (id, entry_id) ON DELETE CASCADE,
    CONSTRAINT comments_highlight_check CHECK (
        (highlight_start IS NULL AND highlight_end IS NULL AND highlight_hash IS NULL)
        OR (highlight_start IS NOT NULL AND highlight_end IS NOT NULL AND highlight_hash IS NOT NULL
            AND paragraph_id IS NOT NULL AND 0 <= highlight_start AND highlight_start < highlight_end)
    )
);
CREATE INDEX comments_entry_id_created_at_idx ON comments (entry_id, created_at)
    WHERE deleted_at IS NULL;

CREATE TABLE reactions (
    id            uuid PRIMARY KEY DEFAULT uuidv7(),
    entry_id      uuid NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    paragraph_id  uuid,                               -- NULL = whole entry
    user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    emoji         text NOT NULL,                      -- one grapheme can be several code points (ZWJ, skin tone)
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT reactions_paragraph_fk FOREIGN KEY (paragraph_id, entry_id)
        REFERENCES paragraphs (id, entry_id) ON DELETE CASCADE,
    CONSTRAINT reactions_emoji_check CHECK (char_length(emoji) BETWEEN 1 AND 32),
    -- one emoji per user per target; NULL paragraph_id (whole entry) counts as a value
    CONSTRAINT reactions_target_key UNIQUE NULLS NOT DISTINCT (entry_id, paragraph_id, user_id, emoji)
);

CREATE TABLE entry_reads (                          -- read receipts (one row per reader)
    entry_id  uuid NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    user_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    read_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (entry_id, user_id)
);

-- Sharing is one-way: comments and reactions would otherwise be stranded.
-- +goose StatementBegin
CREATE FUNCTION keep_entry_circle() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.circle_id IS NOT NULL AND NEW.circle_id IS DISTINCT FROM OLD.circle_id THEN
        RAISE EXCEPTION 'a shared entry cannot change circle' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION require_shared_entry() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM entries WHERE id = NEW.entry_id AND shared_at IS NOT NULL) THEN
        RAISE EXCEPTION 'entry is not shared' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER entries_keep_circle BEFORE UPDATE OF circle_id ON entries
    FOR EACH ROW EXECUTE FUNCTION keep_entry_circle();
CREATE TRIGGER comments_require_shared BEFORE INSERT ON comments
    FOR EACH ROW EXECUTE FUNCTION require_shared_entry();
CREATE TRIGGER reactions_require_shared BEFORE INSERT ON reactions
    FOR EACH ROW EXECUTE FUNCTION require_shared_entry();

-- ============================================================
-- Safety: block and report (App Store Review Guideline 1.2, UGC)
-- ============================================================

CREATE TABLE user_blocks (
    blocker_id  uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    blocked_id  uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (blocker_id, blocked_id),
    CONSTRAINT user_blocks_self_check CHECK (blocker_id <> blocked_id)
);
-- "who blocked me" (filter content in both directions)
CREATE INDEX user_blocks_blocked_id_idx ON user_blocks (blocked_id);

CREATE TABLE reports (
    id                uuid PRIMARY KEY DEFAULT uuidv7(),
    reporter_id       uuid NOT NULL REFERENCES users(id),
    reported_user_id  uuid NOT NULL REFERENCES users(id), -- always known, even for content reports
    entry_id          uuid REFERENCES entries(id),        -- set for entry reports
    comment_id        uuid REFERENCES comments(id),       -- set for comment reports
    reason            text NOT NULL,
    details           text,
    status            text NOT NULL DEFAULT 'open',
    created_at        timestamptz NOT NULL DEFAULT now(),
    resolved_at       timestamptz,
    CONSTRAINT reports_reason_check
        CHECK (reason IN ('spam', 'harassment', 'hate', 'sexual', 'violence', 'self_harm', 'other')),
    CONSTRAINT reports_status_check CHECK (status IN ('open', 'actioned', 'dismissed')),
    CONSTRAINT reports_target_check CHECK (num_nonnulls(entry_id, comment_id) <= 1),
    CONSTRAINT reports_resolved_check CHECK ((status = 'open') = (resolved_at IS NULL))
);
-- moderation queue (Apple expects timely action on reports)
CREATE INDEX reports_created_at_idx ON reports (created_at) WHERE status = 'open';

-- ============================================================
-- Reliability: idempotency & usage limits
-- ============================================================

CREATE TABLE idempotency_keys (
    user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    key              text NOT NULL,                  -- Idempotency-Key header from iOS
    request_hash     bytea NOT NULL,                 -- sha256(method + path + body); same key, different hash -> 422
    response_status  int,                            -- NULL while in progress -> 409
    response_body    jsonb,
    created_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, key),
    CONSTRAINT idempotency_keys_response_check
        CHECK (response_status IS NOT NULL OR response_body IS NULL)
);
CREATE INDEX idempotency_keys_created_at_idx ON idempotency_keys (created_at); -- TTL cleanup

CREATE TABLE usage_daily (                          -- per-user LLM quota
    user_id            uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    day                date NOT NULL,                -- UTC day
    translation_calls  int    NOT NULL DEFAULT 0,
    input_tokens       bigint NOT NULL DEFAULT 0,
    output_tokens      bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, day),
    CONSTRAINT usage_daily_nonnegative_check
        CHECK (translation_calls >= 0 AND input_tokens >= 0 AND output_tokens >= 0)
);

-- ============================================================
-- updated_at triggers
-- ============================================================

CREATE TRIGGER users_set_updated_at BEFORE UPDATE ON users
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER circles_set_updated_at BEFORE UPDATE ON circles
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER entries_set_updated_at BEFORE UPDATE ON entries
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER paragraphs_set_updated_at BEFORE UPDATE ON paragraphs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER comments_set_updated_at BEFORE UPDATE ON comments
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
CREATE TRIGGER jobs_set_updated_at BEFORE UPDATE ON jobs
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- +goose Down
-- Reverse dependency order; no CASCADE so a missed dependency fails loudly.
DROP TABLE IF EXISTS usage_daily;
DROP TABLE IF EXISTS idempotency_keys;
DROP TABLE IF EXISTS reports;
DROP TABLE IF EXISTS user_blocks;
DROP TABLE IF EXISTS entry_reads;
DROP TABLE IF EXISTS reactions;
DROP TABLE IF EXISTS comments;
DROP TABLE IF EXISTS jobs;
DROP TABLE IF EXISTS translations;
DROP TABLE IF EXISTS paragraphs;
DROP TABLE IF EXISTS entries;
DROP TABLE IF EXISTS invites;
DROP TABLE IF EXISTS circle_members;
DROP TABLE IF EXISTS circles;
DROP TABLE IF EXISTS device_tokens;
DROP TABLE IF EXISTS refresh_tokens;
DROP TABLE IF EXISTS users;
DROP FUNCTION IF EXISTS require_shared_entry();
DROP FUNCTION IF EXISTS keep_entry_circle();
DROP FUNCTION IF EXISTS set_updated_at();
