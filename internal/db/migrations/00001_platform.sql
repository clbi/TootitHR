-- +goose Up

-- TootitHR runs one organization per installation, so there is no tenant
-- table. This migration holds the platform: accounts, sign-in, audit log,
-- backups and settings. HR data lives in later migrations.

CREATE TABLE users (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    email         text NOT NULL CHECK (email <> ''),
    name          text NOT NULL DEFAULT '',
    avatar_url    text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    -- A disabled user keeps their history but cannot sign in.
    disabled_at   timestamptz,
    -- Admins manage users and settings of the installation.
    is_admin      boolean NOT NULL DEFAULT false,
    -- HR staff see and change all HR data (docs/permissions.md).
    is_hr         boolean NOT NULL DEFAULT false,
    -- A user without a password signs in through an identity provider only.
    password_hash text
);
CREATE UNIQUE INDEX users_email_key ON users (lower(email));

-- Identities at OIDC providers, linked to users. A user can have at most
-- one identity per provider.
CREATE TABLE user_identities (
    provider   text NOT NULL,
    subject    text NOT NULL,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (provider, subject),
    UNIQUE (user_id, provider)
);

-- Browser sessions. Only a hash of the cookie value is stored.
CREATE TABLE sessions (
    token_hash   bytea PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    user_agent   text NOT NULL DEFAULT '',
    ip           text NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user_id_idx ON sessions (user_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);

-- One-time links to set a password (invitations, bootstrap admin, resets).
CREATE TABLE password_tokens (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose    text NOT NULL CHECK (purpose IN ('invite', 'reset')),
    created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX password_tokens_user_id_idx ON password_tokens (user_id);

-- State of OIDC sign-ins in progress (authorization code flow with PKCE).
CREATE TABLE oidc_states (
    state       text PRIMARY KEY,
    provider    text NOT NULL,
    nonce       text NOT NULL,
    verifier    text NOT NULL,
    redirect_to text NOT NULL DEFAULT '/',
    expires_at  timestamptz NOT NULL
);

-- Failed password sign-ins, for rate limiting by email and by address.
CREATE TABLE login_failures (
    key text NOT NULL,
    at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX login_failures_key_at_idx ON login_failures (key, at);

-- Who did what: sign-ins, account changes and every change to HR data.
CREATE TABLE audit_log (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at          timestamptz NOT NULL DEFAULT now(),
    actor_id    uuid REFERENCES users (id) ON DELETE SET NULL,
    action      text NOT NULL,
    target_type text NOT NULL DEFAULT '',
    target_id   text NOT NULL DEFAULT '',
    details     jsonb NOT NULL DEFAULT '{}',
    ip          text NOT NULL DEFAULT '',
    request_id  text NOT NULL DEFAULT ''
);
CREATE INDEX audit_log_at_idx ON audit_log (at DESC);
CREATE INDEX audit_log_target_idx ON audit_log (target_type, target_id, at DESC);

-- Backups made by the server (ADR 0002). One runs at a time; a running
-- backup touches updated_at while it makes progress, so one that stopped
-- (the server died) can be failed later.
CREATE TABLE backup_runs (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name        text NOT NULL UNIQUE,
    trigger     text NOT NULL CHECK (trigger IN ('scheduled', 'manual')),
    state       text NOT NULL CHECK (state IN ('running', 'succeeded', 'failed')),
    target      text NOT NULL,
    started_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    started_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz,
    parts       integer NOT NULL DEFAULT 0,
    size        bigint NOT NULL DEFAULT 0,
    tables      integer NOT NULL DEFAULT 0,
    rows        bigint NOT NULL DEFAULT 0,
    files       integer NOT NULL DEFAULT 0,
    missing     integer NOT NULL DEFAULT 0,
    error       text,
    -- deleted_at is when retention removed the backup's files.
    deleted_at  timestamptz
);
CREATE INDEX backup_runs_started_idx ON backup_runs (started_at DESC);

-- Installation settings that admins change in the app. Each row is one
-- setting, named by its environment variable (TOOTITHR_SMTP_HOST). A secret
-- is kept only in sealed, encrypted with TOOTITHR_SECRET_KEY
-- (internal/secretbox); value is then empty. An environment variable that
-- is set wins over the row.
CREATE TABLE app_settings (
    key        text PRIMARY KEY CHECK (key ~ '^TOOTITHR_[A-Z0-9_]+$'),
    value      text NOT NULL DEFAULT '',
    sealed     bytea,
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE app_settings;
DROP TABLE backup_runs;
DROP TABLE audit_log;
DROP TABLE login_failures;
DROP TABLE oidc_states;
DROP TABLE password_tokens;
DROP TABLE sessions;
DROP TABLE user_identities;
DROP TABLE users;
