-- Sign-in, sessions and accounts (internal/auth).

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: CreateUserWithRole :one
INSERT INTO users (email, name, is_admin, is_hr) VALUES (@email, @name, @is_admin, @is_hr)
RETURNING *;

-- name: SetUserAdmin :exec
UPDATE users SET is_admin = @is_admin, updated_at = now() WHERE id = @id AND is_admin <> @is_admin;

-- name: UpdateUserProfile :one
UPDATE users SET email = @email, name = @name, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: SearchUsers :many
SELECT * FROM users
WHERE disabled_at IS NULL
  AND (@q::text = '' OR name ILIKE '%' || @q || '%' OR email ILIKE '%' || @q || '%')
ORDER BY lower(name), lower(email)
LIMIT @max_rows;

-- name: CountAdmins :one
SELECT count(*) FROM users WHERE is_admin AND disabled_at IS NULL;

-- name: SetPasswordHash :exec
UPDATE users SET password_hash = @password_hash, updated_at = now() WHERE id = @id;

-- name: GetUserByIdentity :one
SELECT u.* FROM users u
JOIN user_identities i ON i.user_id = u.id
WHERE i.provider = @provider AND i.subject = @subject;

-- name: HasIdentity :one
SELECT EXISTS (SELECT 1 FROM user_identities WHERE user_id = @user_id);

-- name: LinkIdentity :exec
INSERT INTO user_identities (provider, subject, user_id) VALUES (@provider, @subject, @user_id);

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, expires_at, user_agent, ip)
VALUES (@token_hash, @user_id, @expires_at, @user_agent, @ip);

-- name: TouchSession :one
-- Returns the session's user and extends the session at most once a minute
-- (sliding expiry).
UPDATE sessions SET
    last_seen_at = CASE WHEN last_seen_at < now() - interval '1 minute' THEN now() ELSE last_seen_at END,
    expires_at   = CASE WHEN last_seen_at < now() - interval '1 minute' THEN @new_expires_at ELSE expires_at END
WHERE token_hash = @token_hash AND expires_at > now()
RETURNING user_id;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: DeleteUserSessionsExcept :exec
DELETE FROM sessions WHERE user_id = @user_id AND token_hash <> @keep;

-- name: CreatePasswordToken :exec
INSERT INTO password_tokens (token_hash, user_id, purpose, created_by, expires_at)
VALUES (@token_hash, @user_id, @purpose, @created_by, @expires_at);

-- name: DeleteUserPasswordTokens :exec
DELETE FROM password_tokens WHERE user_id = $1;

-- name: TakePasswordToken :one
-- Uses up a password token: it works once.
DELETE FROM password_tokens WHERE token_hash = $1 AND expires_at > now()
RETURNING user_id, purpose;

-- name: CreateOIDCState :exec
INSERT INTO oidc_states (state, provider, nonce, verifier, redirect_to, expires_at)
VALUES (@state, @provider, @nonce, @verifier, @redirect_to, @expires_at);

-- name: TakeOIDCState :one
DELETE FROM oidc_states WHERE state = @state AND provider = @provider AND expires_at > now()
RETURNING nonce, verifier, redirect_to;

-- name: RecordLoginFailure :exec
INSERT INTO login_failures (key) VALUES ($1);

-- name: CountLoginFailures :one
SELECT count(*) FROM login_failures WHERE key = @key AND at > @since;

-- name: ClearLoginFailures :exec
DELETE FROM login_failures WHERE key = $1;

-- name: DeleteExpiredAuthState :exec
WITH s AS (DELETE FROM sessions WHERE expires_at < now()),
     t AS (DELETE FROM password_tokens WHERE expires_at < now()),
     o AS (DELETE FROM oidc_states WHERE expires_at < now())
DELETE FROM login_failures WHERE at < now() - interval '1 day';

-- name: InsertAudit :exec
INSERT INTO audit_log (actor_id, action, target_type, target_id, details, ip, request_id)
VALUES (@actor_id, @action, @target_type, @target_id, @details, @ip, @request_id);

-- name: DisableUser :exec
UPDATE users SET disabled_at = now(), updated_at = now() WHERE id = $1 AND disabled_at IS NULL;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = $1;

-- name: EnableInvitedUser :one
-- Brings back a removed account for a new invitation. The old password
-- stops working: the person sets a new one with the invitation link.
UPDATE users SET disabled_at = NULL, password_hash = NULL, is_admin = @is_admin, is_hr = @is_hr,
    name = CASE WHEN @name::text = '' THEN name ELSE @name::text END, updated_at = now()
WHERE id = @id
RETURNING *;

-- name: SetUserHR :exec
UPDATE users SET is_hr = @is_hr, updated_at = now() WHERE id = @id AND is_hr <> @is_hr;

-- name: ListAudit :many
-- Newest first, for the audit log page. before is an id to page from.
SELECT a.id, a.at, a.actor_id, coalesce(u.name, '') AS actor_name, coalesce(u.email, '') AS actor_email,
       a.action, a.target_type, a.target_id, a.details, a.ip
FROM audit_log a
LEFT JOIN users u ON u.id = a.actor_id
WHERE (@before::bigint = 0 OR a.id < @before)
  AND (@target_type::text = '' OR a.target_type = @target_type)
  AND (@target_id::text = '' OR a.target_id = @target_id)
ORDER BY a.id DESC
LIMIT @max_rows;
