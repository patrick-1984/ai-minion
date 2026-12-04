-- Enrollment with an invitation code (epic E1, v0.27.0).
--
-- 1. The enrolment resume record of an invitation code exchange: the Hub
--    address the enrolling command used, the root key that the code exchange
--    authenticated, its certificate memory (the serial and the SHA-256 of the
--    certificate) and the public pairing id of the code. There is no column
--    for the code: the Worker keeps the code in memory only. The record is
--    written durably before sig_worker is sent and is the only root a retry
--    accepts, also after a restart. It is deleted in the transaction that
--    commits the enrollment and by "minion worker reset" (also through
--    "worker up --replace"), never by an answer that is not authenticated
--    under its root. At most one row. The connect mode ignores it.
CREATE TABLE enroll_resume (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    hub_url     TEXT    NOT NULL CHECK (length(hub_url) > 0),
    pairing_id  TEXT    NOT NULL CHECK (length(pairing_id) = 4),
    root_pub    BLOB    NOT NULL CHECK (length(root_pub) = 32),
    serial      INTEGER NOT NULL CHECK (serial >= 1),
    cert_sha256 BLOB    NOT NULL CHECK (length(cert_sha256) = 32)
);

-- 2. Two new hub_check values. The constraint of 0010 names the values it
--    knows, so hub_enrollment is rebuilt with a wider one:
--      code  the pinned root was authenticated by an invitation code (CPace)
--      tls   the pinned root was reached over TLS that this computer verified
--            for the Hub address (self-registration, epic E2)
--    Every row is copied with all its columns, in the column order of the
--    migrations before. The triggers of 0012, 0013 and 0014 belong to the
--    table and go with it; they are created again unchanged. DROP TABLE runs
--    no trigger, so the rows of usage_native, usage_native_events,
--    usage_registration_intent, harness_events and harness_titles stay.
CREATE TABLE hub_enrollment_v2 (
    id                INTEGER PRIMARY KEY CHECK (id = 1),
    hub_pub           BLOB    NOT NULL CHECK (length(hub_pub) = 32),
    pin_seq           INTEGER NOT NULL CHECK (pin_seq >= 0),
    worker_id         TEXT    NOT NULL DEFAULT '',
    worker_name       TEXT    NOT NULL DEFAULT '',
    owner             TEXT    NOT NULL DEFAULT '',
    kind              TEXT    NOT NULL DEFAULT '',
    preview_only      INTEGER NOT NULL DEFAULT 0 CHECK (preview_only IN (0, 1)),
    enrolled_at       INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL,
    max_serial        INTEGER NOT NULL DEFAULT 0 CHECK (max_serial >= 0),
    cert_sha256       BLOB    CHECK (cert_sha256 IS NULL OR length(cert_sha256) = 32),
    hub_check         TEXT    NOT NULL DEFAULT 'none'
        CHECK (hub_check IN ('none', 'fingerprint', 'invite', 'mismatch', 'code', 'tls')),
    hub_check_at      INTEGER,
    hub_check_anchor  TEXT    NOT NULL DEFAULT '',
    hub_check_lineage TEXT    NOT NULL DEFAULT '',
    usage_policy      INTEGER NOT NULL DEFAULT 0,
    usage_hub_policy  INTEGER NOT NULL DEFAULT 0,
    usage_required    INTEGER NOT NULL DEFAULT 1,
    owner_id          TEXT    NOT NULL DEFAULT ''
);

INSERT INTO hub_enrollment_v2 (id, hub_pub, pin_seq, worker_id, worker_name, owner, kind, preview_only, enrolled_at,
    updated_at, max_serial, cert_sha256, hub_check, hub_check_at, hub_check_anchor, hub_check_lineage, usage_policy,
    usage_hub_policy, usage_required, owner_id)
SELECT id, hub_pub, pin_seq, worker_id, worker_name, owner, kind, preview_only, enrolled_at,
    updated_at, max_serial, cert_sha256, hub_check, hub_check_at, hub_check_anchor, hub_check_lineage, usage_policy,
    usage_hub_policy, usage_required, owner_id
FROM hub_enrollment;

DROP TABLE hub_enrollment;
ALTER TABLE hub_enrollment_v2 RENAME TO hub_enrollment;

-- The triggers of 0012.
CREATE TRIGGER usage_registration_changed AFTER UPDATE OF hub_pub,worker_id,owner ON hub_enrollment
WHEN OLD.hub_pub<>NEW.hub_pub OR OLD.worker_id<>NEW.worker_id OR OLD.owner<>NEW.owner
BEGIN
    UPDATE hub_enrollment SET usage_policy=0,usage_required=1 WHERE id=NEW.id;
END;
CREATE TRIGGER usage_native_reset AFTER DELETE ON hub_enrollment
BEGIN
    DELETE FROM usage_native;
    DELETE FROM usage_native_events;
END;
CREATE TRIGGER usage_native_new_owner AFTER UPDATE OF hub_pub,worker_id,owner ON hub_enrollment
WHEN OLD.hub_pub<>NEW.hub_pub OR OLD.worker_id<>NEW.worker_id OR OLD.owner<>NEW.owner
BEGIN
    DELETE FROM usage_native;
    DELETE FROM usage_native_events;
END;
CREATE TRIGGER usage_intent_reset AFTER DELETE ON hub_enrollment
BEGIN
    DELETE FROM usage_registration_intent;
END;

-- The triggers of 0013.
CREATE TRIGGER harness_reset AFTER DELETE ON hub_enrollment BEGIN DELETE FROM harness_events; END;
CREATE TRIGGER harness_revoke AFTER UPDATE OF hub_pub,worker_id,owner,usage_policy ON hub_enrollment
WHEN OLD.hub_pub<>NEW.hub_pub OR OLD.worker_id<>NEW.worker_id OR OLD.owner<>NEW.owner OR NEW.usage_policy<>1
BEGIN DELETE FROM harness_events; END;

-- The triggers of 0014.
CREATE TRIGGER harness_titles_reset AFTER DELETE ON hub_enrollment BEGIN DELETE FROM harness_titles; END;
CREATE TRIGGER harness_titles_revoke AFTER UPDATE OF hub_pub,worker_id,owner,owner_id,usage_policy ON hub_enrollment
WHEN OLD.hub_pub<>NEW.hub_pub OR OLD.worker_id<>NEW.worker_id OR OLD.owner_id<>NEW.owner_id OR OLD.owner<>NEW.owner OR NEW.usage_policy<>1
BEGIN DELETE FROM harness_titles; END;
