-- +goose Up
-- duolune-server: initial schema (Phase 1-3)
-- Requires PostgreSQL 18+ (uuidv7(), NULLS NOT DISTINCT)

-- ============================================================
-- Users & auth
-- ============================================================

CREATE TABLE users (
    id                 uuid PRIMARY KEY DEFAULT uuidv7(),
    apple_sub          text UNIQUE,                 -- Sign in with Apple "sub"; NULL after deletion
    email              text,
    display_name       text NOT NULL,
    preferred_language text NOT NULL,               -- BCP-47, e.g. 'en', 'zh-Hans', 'ko'. Target language for reading
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    deleted_at         timestamptz                  -- account deletion: anonymize + set this
);

CREATE TABLE refresh_tokens (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash  bytea NOT NULL UNIQUE,              -- store sha256 only, never the raw token
    expires_at  timestamptz NOT NULL,
    revoked_at  timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX refresh_tokens_user_idx ON refresh_tokens (user_id);

CREATE TABLE device_tokens (                       -- APNs push
    token       text PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    platform    text NOT NULL DEFAULT 'ios',
    created_at  timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX device_tokens_user_idx ON device_tokens (user_id);

-- ============================================================
-- Circles: the shared space. 2 people now, 3+ later (groups)
-- ============================================================

CREATE TABLE circles (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    name        text,
    created_by  uuid NOT NULL REFERENCES users(id),
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE circle_members (
    circle_id   uuid NOT NULL REFERENCES circles(id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role        text NOT NULL DEFAULT 'member' CHECK (role IN ('owner', 'member')),
    joined_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (circle_id, user_id)
);
CREATE INDEX circle_members_user_idx ON circle_members (user_id);

CREATE TABLE invites (                             -- invite-code only: keeps App Store UGC review simple
    code        text PRIMARY KEY,
    circle_id   uuid NOT NULL REFERENCES circles(id) ON DELETE CASCADE,
    created_by  uuid NOT NULL REFERENCES users(id),
    expires_at  timestamptz NOT NULL,
    used_by     uuid REFERENCES users(id),
    used_at     timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now()
);

-- ============================================================
-- Entries & paragraphs (paragraph = unit of translation/comment)
-- ============================================================

CREATE TABLE entries (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    circle_id        uuid NOT NULL REFERENCES circles(id) ON DELETE CASCADE,
    author_id        uuid NOT NULL REFERENCES users(id),
    title            text,
    source_language  text NOT NULL,
    template         text NOT NULL DEFAULT 'free'
                     CHECK (template IN ('free', 'travel', 'review', 'movie', 'fiction', 'quick')),
    status           text NOT NULL DEFAULT 'draft'
                     CHECK (status IN ('draft', 'published')),
    version          int  NOT NULL DEFAULT 1,       -- optimistic locking for autosave
    show_edit_notice boolean NOT NULL DEFAULT true, -- reader sees "edited" when changed after publish
    published_at     timestamptz,
    edited_at        timestamptz,                   -- last edit after publish
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    deleted_at       timestamptz
);
-- feed: newest published entries in a circle
CREATE INDEX entries_feed_idx ON entries (circle_id, published_at DESC)
    WHERE status = 'published' AND deleted_at IS NULL;
CREATE INDEX entries_author_drafts_idx ON entries (author_id, updated_at DESC)
    WHERE status = 'draft' AND deleted_at IS NULL;

CREATE TABLE paragraphs (
    id            uuid PRIMARY KEY DEFAULT uuidv7(), -- stable across edits: comments point here
    entry_id      uuid NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    position      int  NOT NULL,
    body          text NOT NULL,
    content_hash  bytea NOT NULL,                     -- sha256(normalized body); translation cache key
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    deleted_at    timestamptz,                        -- soft delete keeps comments on removed paragraphs
    CONSTRAINT paragraphs_position_uniq UNIQUE (entry_id, position) DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX paragraphs_hash_idx ON paragraphs (content_hash);

-- ============================================================
-- Translations: content-addressed cache, shared by paragraphs AND comments
-- Edit a paragraph -> new hash -> cache miss -> new translation. No manual invalidation.
-- ============================================================

CREATE TABLE translations (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    content_hash     bytea NOT NULL,
    source_language  text  NOT NULL,
    target_language  text  NOT NULL,
    tone             text  NOT NULL CHECK (tone IN ('literal', 'natural', 'casual')),
    prompt_version   int   NOT NULL,                 -- bump when prompts change
    body             text  NOT NULL,
    model            text  NOT NULL,
    input_tokens     int,
    output_tokens    int,
    latency_ms       int,
    created_at       timestamptz NOT NULL DEFAULT now(),
    UNIQUE (content_hash, source_language, target_language, tone, prompt_version)
);

-- ============================================================
-- Job queue + outbox (SELECT ... FOR UPDATE SKIP LOCKED)
-- Inserted in the SAME transaction as the entry publish.
-- ============================================================

CREATE TABLE jobs (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind          text  NOT NULL,                    -- 'translate_entry', 'translate_comment', 'send_push'
    payload       jsonb NOT NULL,
    dedupe_key    text,                              -- e.g. 'translate_entry:<entry_id>:<version>'
    status        text  NOT NULL DEFAULT 'pending'
                  CHECK (status IN ('pending', 'running', 'succeeded', 'failed', 'dead')),
    attempts      int   NOT NULL DEFAULT 0,
    max_attempts  int   NOT NULL DEFAULT 5,
    run_at        timestamptz NOT NULL DEFAULT now(), -- backoff: push this forward on retry
    locked_at     timestamptz,
    locked_by     text,                              -- worker id (pod name in k8s)
    last_error    text,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX jobs_dedupe_idx ON jobs (dedupe_key)
    WHERE dedupe_key IS NOT NULL AND status IN ('pending', 'running');
CREATE INDEX jobs_ready_idx ON jobs (run_at)
    WHERE status = 'pending';
-- stuck job recovery: running but lock too old (worker died)
CREATE INDEX jobs_running_idx ON jobs (locked_at)
    WHERE status = 'running';

-- ============================================================
-- Reading & reacting
-- ============================================================

CREATE TABLE comments (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    entry_id         uuid NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    paragraph_id     uuid REFERENCES paragraphs(id) ON DELETE CASCADE, -- NULL = whole-entry comment
    author_id        uuid NOT NULL REFERENCES users(id),
    body             text NOT NULL,
    source_language  text NOT NULL,
    content_hash     bytea NOT NULL,                  -- reuses translations table
    highlight_start  int,                             -- char offsets in paragraph body (line highlight)
    highlight_end    int,
    created_at       timestamptz NOT NULL DEFAULT now(),
    edited_at        timestamptz,
    deleted_at       timestamptz,
    CHECK ((highlight_start IS NULL) = (highlight_end IS NULL)),
    CHECK (highlight_start IS NULL OR paragraph_id IS NOT NULL),
    CHECK (highlight_start IS NULL OR highlight_start < highlight_end)
);
CREATE INDEX comments_entry_idx ON comments (entry_id, created_at)
    WHERE deleted_at IS NULL;

CREATE TABLE reactions (
    id            uuid PRIMARY KEY DEFAULT uuidv7(),
    entry_id      uuid NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    paragraph_id  uuid REFERENCES paragraphs(id) ON DELETE CASCADE,  -- NULL = whole entry
    user_id       uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    emoji         text NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE NULLS NOT DISTINCT (entry_id, paragraph_id, user_id, emoji)
);

CREATE TABLE entry_reads (                          -- read receipts
    entry_id  uuid NOT NULL REFERENCES entries(id) ON DELETE CASCADE,
    user_id   uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    read_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (entry_id, user_id)
);

-- ============================================================
-- Reliability: idempotency & usage limits
-- ============================================================

CREATE TABLE idempotency_keys (
    user_id          uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    key              text NOT NULL,                  -- Idempotency-Key header from iOS
    request_hash     bytea NOT NULL,                 -- same key + different body -> 422
    response_status  int,                            -- NULL while in progress -> 409
    response_body    jsonb,
    created_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, key)
);
CREATE INDEX idempotency_keys_created_idx ON idempotency_keys (created_at); -- TTL cleanup

CREATE TABLE usage_daily (                          -- per-user LLM quota
    user_id            uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    day                date NOT NULL,
    translation_calls  int  NOT NULL DEFAULT 0,
    input_tokens       bigint NOT NULL DEFAULT 0,
    output_tokens      bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, day)
);

-- +goose Down
DROP TABLE IF EXISTS usage_daily, idempotency_keys, entry_reads, reactions, comments,
    jobs, translations, paragraphs, entries, invites, circle_members, circles,
    device_tokens, refresh_tokens, users CASCADE;
