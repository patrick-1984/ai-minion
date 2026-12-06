-- The log of the access maps of this Worker (epic E4, change map item M10;
-- the plan numbers it 0017, its place in the release order).
--
-- One row for every access map the Worker applied that differs from the one
-- before, and one for every map it refused: when it arrived, its serial (the
-- Hub's policy revision; 0 for a refused map whose serial was not read), the
-- SHA-256 of the map bytes, the Hub's signature over that digest (purpose
-- policy-map), the serial of the Hub certificate the frame names, the verdict
-- and a summary of the change (for a refused map, why). The map itself is
-- never stored. The newest 1000 rows are kept.
CREATE TABLE policy_log (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    received_at INTEGER NOT NULL,
    serial      INTEGER NOT NULL CHECK (serial >= 0),
    map_sha256  BLOB    CHECK (map_sha256 IS NULL OR length(map_sha256) = 32),
    sig         BLOB    CHECK (sig IS NULL OR length(sig) = 64),
    cert_serial INTEGER NOT NULL CHECK (cert_serial >= 0),
    verdict     TEXT    NOT NULL CHECK (verdict IN ('applied', 'refused')),
    summary     TEXT    NOT NULL
);
