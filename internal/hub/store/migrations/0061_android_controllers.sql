-- The Android controller (ACTION-PLAN "One-time setup and authority" items
-- 2-4). controller_bindings are the enrollment bindings of the dedicated-device
-- provisioning QR codes an administrator made: only the SHA-256 of the
-- single-use secret is stored (secret_hash), with the owner the enrolled
-- Worker must belong to (the owner of the QR code's invitation code), who made
-- it and when it expires. used_at and worker_id record the one Worker whose
-- controller presented the secret.
--
-- android_controllers is the controller key bound to a Worker at enrollment:
-- its X.509 SubjectPublicKeyInfo (ECDSA P-256 from the Android Keystore) and
-- its id (SHA-256 hex), the binding it came with, the controller package
-- version and the Hub root key the controller pinned. The Hub signs managed
-- operations only for this key and verifies the controller's results with
-- it. The row goes with the Worker (removal, a new enrollment is a new
-- Worker). Times are unix milliseconds.
CREATE TABLE controller_bindings (
    id          TEXT    PRIMARY KEY,
    secret_hash TEXT    NOT NULL UNIQUE,
    owner_id    TEXT    NOT NULL,
    created_by  TEXT    NOT NULL,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL,
    used_at     INTEGER,
    worker_id   TEXT
) WITHOUT ROWID;
CREATE INDEX controller_bindings_expires ON controller_bindings (expires_at);

CREATE TABLE android_controllers (
    worker_id    TEXT    PRIMARY KEY REFERENCES workers(id) ON DELETE CASCADE,
    binding_id   TEXT    NOT NULL,
    key_spki     BLOB    NOT NULL,
    key_id       TEXT    NOT NULL,
    version_code INTEGER NOT NULL,
    hub_root     BLOB    NOT NULL,
    enrolled_at  INTEGER NOT NULL
) WITHOUT ROWID;

-- The effective install intent of a routed job (install, update_only,
-- reinstall): the Hub binds it into a managed install's authorization, so the
-- controller applies what the caller asked for, never what a file on the
-- device says. Jobs routed before have none ('') and are installed as
-- update_only by the controller.
ALTER TABLE app_install_jobs ADD COLUMN intent TEXT NOT NULL DEFAULT '';
