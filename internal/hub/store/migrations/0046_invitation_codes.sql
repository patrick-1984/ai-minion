-- v0.27.0: invitation codes (epic E1). An invitation is a short code
-- MN-XXXX-XXXX made by the pairing code generator, or, for several machines,
-- one in the long form MN-XXXX-XXXX-XXXX: its first four characters are the
-- public pairing id that a Worker names when it enrolls, the whole code is the
-- password of the code exchange. A code has the kind of the Workers it
-- enrolls and a number of uses. Only the workers domain package writes this
-- table. Time columns are unix milliseconds.
--
-- The code is sealed with the data key (AES-256-GCM, bound to
-- invitation_codes/code_sealed/<id>) while it can be redeemed. code_sealed
-- becomes NULL when the code is revoked or retired, when it expired, and once
-- it was used up: when it expires, at the latest 24 hours after its last use.
-- A used row of a code with one use stays as the commit record that binds the
-- code to the Worker key that used it. The migration adds the table and the
-- column workers.invitation_code_id; it changes no existing row.
CREATE TABLE invitation_codes (
    id                 TEXT    PRIMARY KEY,                       -- UUIDv7
    pairing_id         TEXT    NOT NULL UNIQUE CHECK (length(pairing_id) = 4),
    code_sealed        BLOB,                                      -- NULL once erased
    creator_id         TEXT    NOT NULL DEFAULT '',               -- owner of the Worker it enrolls; empty for a pre-registration code
    label              TEXT    NOT NULL DEFAULT '',
    worker_name        TEXT    NOT NULL DEFAULT '',               -- empty: the Worker keeps the name it announces
    kind               TEXT    NOT NULL DEFAULT 'private' CHECK (kind IN ('private', 'infrastructure')), -- of the Workers it enrolls
    max_uses           INTEGER NOT NULL DEFAULT 1 CHECK (max_uses >= 1),
    uses               INTEGER NOT NULL DEFAULT 0 CHECK (uses >= 0),
    wrong_guesses      INTEGER NOT NULL DEFAULT 0 CHECK (wrong_guesses >= 0), -- counted for a code with several uses
    approve_at_once    INTEGER NOT NULL DEFAULT 0 CHECK (approve_at_once IN (0, 1)),
    root_id            TEXT    NOT NULL,                          -- fingerprint of the Hub root the code was made under
    created_at         INTEGER NOT NULL,
    expires_at         INTEGER,                                   -- NULL: unlimited
    used_at            INTEGER,                                   -- time of the last use
    used_by_worker_pub BLOB    CHECK (used_by_worker_pub IS NULL OR length(used_by_worker_pub) = 32), -- only for a code with one use
    retired_at         INTEGER,
    revoked_at         INTEGER,
    request_id         TEXT    NOT NULL DEFAULT '',               -- empty until pre-registration uses it
    bound_worker_pub   BLOB    CHECK (bound_worker_pub IS NULL OR length(bound_worker_pub) = 32), -- the Worker key of a repair code
    CHECK (CASE WHEN max_uses = 1 THEN (used_at IS NULL) = (used_by_worker_pub IS NULL) ELSE used_by_worker_pub IS NULL END)
);

CREATE INDEX invitation_codes_creator ON invitation_codes (creator_id, created_at);

-- The invitation code a Worker enrolled with (empty for every other way), so
-- that a Worker of a code with several uses, which binds no Worker key, can
-- get a repair code (worker_enrollment_reissue) as one of a code with one use.
ALTER TABLE workers ADD COLUMN invitation_code_id TEXT NOT NULL DEFAULT '';
