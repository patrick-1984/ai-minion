-- Self-registration (epic E2, v0.28.0).
--
-- The resume record of a registration that waits: the Hub address the
-- registration uses, the Hub root key it authenticated at first contact with
-- the certificate memory of that root (the serial and the SHA-256 of the
-- certificate), how that root was authenticated (basis), and the request the
-- Hub filed for this Worker key: its id, its public nonce (an input of the
-- confirmation code) and its state. The record holds no secret.
--
--   basis  tls          verified TLS straight to the configured host
--          fingerprint  the Hub fingerprint the person supplied
--          code         an invitation code exchange of a pre-registration
--   state  awaiting_login     nobody has signed in for the request yet
--          awaiting_approval  the request waits for an approver
--
-- It is written when the Hub first tells the Worker its request and rewritten
-- when the request changes. A restart or a dropped connection continues the
-- same registration in the handshake mode register, and that reconnect
-- accepts only this root. It is deleted in the transaction that commits the
-- enrollment, by "minion worker reset" (also through "worker up --replace"),
-- and when the Hub, inside the channel authenticated under this root, ends
-- the registration. At most one row. The connect mode ignores it.
CREATE TABLE register_resume (
    id          INTEGER PRIMARY KEY CHECK (id = 1),
    hub_url     TEXT    NOT NULL CHECK (length(hub_url) > 0),
    root_pub    BLOB    NOT NULL CHECK (length(root_pub) = 32),
    serial      INTEGER NOT NULL CHECK (serial >= 1),
    cert_sha256 BLOB    NOT NULL CHECK (length(cert_sha256) = 32),
    basis       TEXT    NOT NULL CHECK (basis IN ('tls', 'fingerprint', 'code')),
    request_id  TEXT    NOT NULL CHECK (length(request_id) > 0),
    nonce       BLOB    NOT NULL CHECK (length(nonce) = 32),
    state       TEXT    NOT NULL CHECK (state IN ('awaiting_login', 'awaiting_approval'))
);
