-- name: PasskeyLoginAvailable :one
SELECT EXISTS (SELECT 1 FROM passkeys JOIN users ON users.id = passkeys.user_id WHERE passkeys.rp_id = @rp_id);

-- name: ListPasskeys :many
SELECT * FROM passkeys WHERE user_id = @user_id AND rp_id = @rp_id ORDER BY created_at;

-- name: CreatePasskey :exec
INSERT INTO passkeys (id, user_id, rp_id, credential_id, public_key, attestation_type, attestation_format, transports, aaguid, sign_count, backup_eligible, backup_state, clone_warning, authenticator_attachment, attestation_client_data_json, attestation_client_data_hash, attestation_authenticator_data, attestation_public_key_algorithm, attestation_object, name, last_used_at, created_at, updated_at)
VALUES (@id, @user_id, @rp_id, @credential_id, @public_key, @attestation_type, @attestation_format, @transports, @aaguid, @sign_count, @backup_eligible, @backup_state, @clone_warning, @authenticator_attachment, @attestation_client_data_json, @attestation_client_data_hash, @attestation_authenticator_data, @attestation_public_key_algorithm, @attestation_object, @name, @last_used_at, @created_at, @updated_at);

-- name: RenamePasskey :one
UPDATE passkeys SET name = @name, updated_at = @updated_at WHERE id = @id AND user_id = @user_id AND rp_id = @rp_id
RETURNING *;

-- name: SetPasskeyUsed :execrows
UPDATE passkeys SET sign_count = @sign_count, backup_eligible = @backup_eligible, backup_state = @backup_state, last_used_at = @now, updated_at = @now
WHERE id = @id AND clone_warning = FALSE AND (sign_count = 0 OR sign_count < @sign_count);

-- name: SetPasskeyCloned :exec
UPDATE passkeys SET clone_warning = TRUE, updated_at = @updated_at WHERE id = @id;

-- name: DeletePasskey :execrows
DELETE FROM passkeys WHERE id = @id AND user_id = @user_id AND rp_id = @rp_id;

-- name: GetMFAFactors :one
SELECT passkey_mfa_enabled, password_hash, oidc_subject_id,
  (SELECT COUNT(*) FROM passkeys WHERE passkeys.user_id = users.id AND passkeys.rp_id = @rp_id) AS passkeys,
  (SELECT COUNT(*) FROM passkey_recovery_codes WHERE passkey_recovery_codes.user_id = users.id AND passkey_recovery_codes.used_at IS NULL) AS recovery_codes,
  EXISTS (SELECT 1 FROM totp_credentials WHERE totp_credentials.user_id = users.id) AS totp_enrolled
FROM users WHERE users.id = @user_id;

-- name: SetUserMFA :exec
UPDATE users SET passkey_mfa_enabled = @passkey_mfa_enabled, updated_at = @updated_at WHERE id = @id;

-- name: CreatePasskeyCeremony :exec
INSERT INTO passkey_ceremonies (id, purpose, user_id, session_id, auth_transaction_id, rp_id, session_data, expires_at, consumed_at, created_at, updated_at)
VALUES (@id, @purpose, @user_id, @session_id, @auth_transaction_id, @rp_id, @session_data, @expires_at, @consumed_at, @created_at, @updated_at);

-- name: GetEnrollment :one
SELECT * FROM passkey_ceremonies
WHERE id = @id AND purpose = @purpose AND user_id = @user_id AND session_id = @session_id;

-- name: ConsumePasskeyCeremony :one
UPDATE passkey_ceremonies SET consumed_at = @now, updated_at = @now WHERE id = @id AND purpose = @purpose AND consumed_at IS NULL
RETURNING *;

-- name: ConsumeTransactionCeremony :one
UPDATE passkey_ceremonies SET consumed_at = @now, updated_at = @now
WHERE consumed_at IS NULL AND id = (
  SELECT latest.id FROM passkey_ceremonies AS latest
  WHERE latest.auth_transaction_id = @auth_transaction_id AND latest.consumed_at IS NULL
  ORDER BY latest.created_at DESC LIMIT 1
)
RETURNING *;

-- name: DeleteEnrollments :many
DELETE FROM passkey_ceremonies WHERE user_id = @user_id AND purpose IN (@registration, @totp)
RETURNING id;

-- name: DeleteTransactionCeremonies :exec
DELETE FROM passkey_ceremonies WHERE auth_transaction_id = @auth_transaction_id AND consumed_at IS NULL;

-- name: DeleteUserCeremonies :exec
DELETE FROM passkey_ceremonies WHERE user_id = @user_id;

-- name: DeleteExpiredCeremonies :exec
DELETE FROM passkey_ceremonies WHERE expires_at <= @now;

-- name: CreateAuthTransaction :exec
INSERT INTO auth_transactions (id, kind, user_id, session_id, source, user_agent, ip_address, secret_hash, status, expires_at, completed_at, created_at, updated_at)
VALUES (@id, @kind, @user_id, @session_id, @source, @user_agent, @ip_address, @secret_hash, @status, @expires_at, @completed_at, @created_at, @updated_at);

-- name: GetAuthTransaction :one
SELECT * FROM auth_transactions WHERE id = @id AND kind = @kind AND status = @status;

-- name: CompleteAuthTransaction :execrows
UPDATE auth_transactions SET status = @completed, secret_hash = @secret_hash, completed_at = @now, updated_at = @now
WHERE id = @id AND status = @pending;

-- name: GetStepUpGrant :one
SELECT auth_transactions.expires_at, sqlc.embed(user_sessions)
FROM auth_transactions JOIN user_sessions ON user_sessions.id = auth_transactions.session_id AND user_sessions.user_id = auth_transactions.user_id
WHERE auth_transactions.user_id = @user_id AND auth_transactions.session_id = @session_id AND auth_transactions.kind = @kind AND auth_transactions.status = @status AND auth_transactions.secret_hash = @secret_hash;

-- name: DeleteUserAuthTransactions :exec
DELETE FROM auth_transactions WHERE user_id = @user_id;

-- name: DeleteExpiredAuthTransactions :exec
DELETE FROM auth_transactions WHERE expires_at <= @expired_before;

-- name: CreateRecoveryCode :exec
INSERT INTO passkey_recovery_codes (id, user_id, code_hash, used_at, created_at, updated_at)
VALUES (@id, @user_id, @code_hash, @used_at, @created_at, @updated_at);

-- name: ConsumeRecoveryCode :execrows
UPDATE passkey_recovery_codes SET used_at = @now, updated_at = @now
WHERE user_id = @user_id AND code_hash = @code_hash AND used_at IS NULL;

-- name: DeleteRecoveryCodes :exec
DELETE FROM passkey_recovery_codes WHERE user_id = @user_id;

-- name: HasTOTP :one
SELECT EXISTS (SELECT 1 FROM totp_credentials WHERE user_id = @user_id);

-- name: CreateTOTP :execrows
INSERT INTO totp_credentials (user_id, secret, last_used_step, failed_attempts, created_at, updated_at)
VALUES (@user_id, @secret, @last_used_step, @failed_attempts, @created_at, @updated_at)
ON CONFLICT DO NOTHING;

-- name: CountTOTPAttempt :one
UPDATE totp_credentials SET failed_attempts = failed_attempts + 1, updated_at = @now
WHERE user_id = @user_id AND (failed_attempts < @max_attempts OR updated_at < @throttled_before)
RETURNING secret;

-- name: AcceptTOTPCode :execrows
UPDATE totp_credentials SET last_used_step = @step, failed_attempts = 0, updated_at = @now
WHERE user_id = @user_id AND secret = @secret AND last_used_step < @step;

-- name: DeleteTOTP :execrows
DELETE FROM totp_credentials WHERE user_id = @user_id;
