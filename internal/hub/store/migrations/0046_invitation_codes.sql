-- v0.27.0: invitation codes (epic E1). An invitation is a short code
-- MN-XXXX-XXXX made by the pairing code generator: its first four characters
-- are the public pairing id that a Worker names when it enrolls, the whole
-- code is the password of the code exchange. Only the workers domain package
-- writes this table. Time columns are unix milliseconds.
--
-- The code is sealed with the data key (AES-256-GCM, bound to
-- invitation_codes/code_sealed/<id>) while it can be redeemed. code_sealed
-- becomes NULL when the code is revoked or retired, when it expired, and once
-- it was used: when it expires, at the latest 24 hours after its use. A used
-- row stays as the commit record that binds the code to the Worker key that
-- used it. The migration only adds the table; it changes no existing row.
CREATE TABLE invitation_codes (
    id                 TEXT    PRIMARY KEY,                       -- UUIDv7
    pairing_id         TEXT    NOT NULL UNIQUE CHECK (length(pairing_id) = 4),
    code_sealed        BLOB,                                      -- NULL once erased
    creator_id         TEXT    NOT NULL DEFAULT '',               -- owner of the Worker it enrolls; empty for a pre-registration code
    label              TEXT    NOT NULL DEFAULT '',
    worker_name        TEXT    NOT NULL DEFAULT '',               -- empty: the Worker keeps the name it announces
    approve_at_once    INTEGER NOT NULL DEFAULT 0 CHECK (approve_at_once IN (0, 1)),
    root_id            TEXT    NOT NULL,                          -- fingerprint of the Hub root the code was made under
    created_at         INTEGER NOT NULL,
    expires_at         INTEGER,                                   -- NULL: unlimited
    used_at            INTEGER,
    used_by_worker_pub BLOB    CHECK (used_by_worker_pub IS NULL OR length(used_by_worker_pub) = 32),
    retired_at         INTEGER,
    revoked_at         INTEGER,
    request_id         TEXT    NOT NULL DEFAULT '',               -- empty until pre-registration uses it
    bound_worker_pub   BLOB    CHECK (bound_worker_pub IS NULL OR length(bound_worker_pub) = 32), -- the Worker key of a repair code
    CHECK ((used_at IS NULL) = (used_by_worker_pub IS NULL))
);

CREATE INDEX invitation_codes_creator ON invitation_codes (creator_id, created_at);
