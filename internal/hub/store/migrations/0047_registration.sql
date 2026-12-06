-- v0.28.0: Worker self-registration (epic E2). A registration request is
-- stored only after a sign-in with a verified e-mail address in an allowed
-- domain, or with a local Hub account; before the sign-in it exists only in
-- Hub memory. Only the workers domain package writes the requests. Time
-- columns are unix milliseconds. The migration only adds the tables.
--
-- States: awaiting_device (a request made in the browser first, before a
-- machine used its code; no Worker key yet), awaiting_approval, and the
-- closed states approved, rejected and expired. Approve, reject and expiry
-- are conditional changes of the state, so of two decisions that race
-- exactly one takes effect. A Worker key has at most one request in
-- awaiting_approval. The request nonce is public; with the Hub root and the
-- Worker key it gives the confirmation code that a non-admin types to
-- approve their own request.
CREATE TABLE registration_requests (
    id            TEXT    PRIMARY KEY,                       -- UUIDv7
    worker_pub    BLOB    CHECK (worker_pub IS NULL OR length(worker_pub) = 32), -- NULL only for a request made in the browser first
    name          TEXT    NOT NULL DEFAULT '',
    os            TEXT    NOT NULL DEFAULT '',
    arch          TEXT    NOT NULL DEFAULT '',
    source_addr   TEXT    NOT NULL DEFAULT '',
    root_id       TEXT    NOT NULL,                          -- fingerprint of the Hub root the request was made under
    nonce         BLOB    NOT NULL CHECK (length(nonce) = 32),
    provider_id   TEXT    NOT NULL DEFAULT '',               -- the identity of an OIDC sign-in ...
    issuer        TEXT    NOT NULL DEFAULT '',
    subject       TEXT    NOT NULL DEFAULT '',
    email         TEXT    NOT NULL DEFAULT '',
    local_user_id TEXT    NOT NULL DEFAULT '',               -- ... or the local Hub account that signed in (P20)
    origin        TEXT    NOT NULL CHECK (origin IN ('client', 'browser')), -- client first (4.2) or browser first (4.3)
    signin_method TEXT    NOT NULL CHECK (signin_method IN ('device', 'page')),
    state         TEXT    NOT NULL CHECK (state IN ('awaiting_device', 'awaiting_approval', 'approved', 'rejected', 'expired')),
    wrong_codes   INTEGER NOT NULL DEFAULT 0 CHECK (wrong_codes >= 0),
    created_at    INTEGER NOT NULL,
    expires_at    INTEGER NOT NULL,
    decided_by    TEXT    NOT NULL DEFAULT '',               -- the approving or rejecting user; empty for an expiry
    decided_at    INTEGER,
    CHECK (CASE WHEN local_user_id = '' THEN provider_id <> '' AND issuer <> '' AND subject <> ''
                ELSE provider_id = '' AND issuer = '' AND subject = '' END),
    CHECK (CASE WHEN worker_pub IS NULL THEN origin = 'browser' AND state IN ('awaiting_device', 'expired')
                ELSE state <> 'awaiting_device' END),
    CHECK ((decided_at IS NULL) = (state IN ('awaiting_device', 'awaiting_approval')))
);

-- At most one request of a Worker key waits for approval.
CREATE UNIQUE INDEX registration_requests_open_key ON registration_requests (worker_pub) WHERE state = 'awaiting_approval';
-- The open requests of one identity, for the limit per identity.
CREATE INDEX registration_requests_identity ON registration_requests (issuer, subject, local_user_id)
    WHERE state IN ('awaiting_device', 'awaiting_approval');
CREATE INDEX registration_requests_state ON registration_requests (state, expires_at);
CREATE INDEX registration_requests_key ON registration_requests (worker_pub, created_at);

-- The e-mail domains (lower case) whose verified addresses may register
-- Workers through a provider. No row means no domain: self-registration
-- through that provider is off. The key is the provider id as the sign-in
-- uses it, so it also covers the provider that the settings describe, which
-- has no row in oidc_providers; there is therefore no foreign key, and the
-- trigger below removes the list of a provider deleted in the panel (a
-- provider created later under the same id must not inherit the list).
CREATE TABLE registration_domains (
    provider_id TEXT NOT NULL,
    domain      TEXT NOT NULL CHECK (domain <> ''),
    PRIMARY KEY (provider_id, domain)
);

CREATE TRIGGER registration_domains_provider_deleted AFTER DELETE ON oidc_providers
BEGIN
    DELETE FROM registration_domains WHERE provider_id = OLD.id;
END;
