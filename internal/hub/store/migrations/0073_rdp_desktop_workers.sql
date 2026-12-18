-- A saved RDP desktop is a Hub-hosted desktop Worker. It is listed beside the
-- enrolled Workers but is never a row of the workers table: it has no key, no
-- enrollment, no transport link and no terminal sessions, so handshake
-- admission, policy maps, API-key bindings, session grants, usage, retention
-- and updates never see it. This table holds no password, no credential
-- digest, no pixels and no clipboard text: the owner signs in from the
-- browser each time and the Hub forgets the password after that one use.
CREATE TABLE rdp_desktops (
    id         TEXT    NOT NULL PRIMARY KEY,          -- UUIDv7, the desktop Worker id
    owner_id   TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name       TEXT    NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
    address    TEXT    NOT NULL CHECK (length(address) BETWEEN 1 AND 262), -- canonical host:port
    username   TEXT    NOT NULL CHECK (length(username) BETWEEN 1 AND 256),
    domain     TEXT    NOT NULL DEFAULT '' CHECK (length(domain) <= 255),
    width      INTEGER NOT NULL CHECK (width BETWEEN 320 AND 2560),
    height     INTEGER NOT NULL CHECK (height BETWEEN 240 AND 1600),
    -- revision changes on every pause and edit: a sign-in or a lease that
    -- started under an older revision is withdrawn.
    revision   TEXT    NOT NULL,
    -- authority is the owner's unattended authority generation. It grows when
    -- the owner stops being a current administrator (role removed, account
    -- disabled, password reset or must change it); a lease captured under an
    -- older generation never comes back, also after a re-promotion.
    authority  INTEGER NOT NULL DEFAULT 0,
    -- save_key is the opaque idempotency key of the save request (a UUIDv7
    -- chosen by the browser): a repeated save returns the same desktop.
    save_key   TEXT    NOT NULL,
    created_at INTEGER NOT NULL,                     -- unix milliseconds
    UNIQUE (owner_id, name),
    UNIQUE (owner_id, save_key)
);

CREATE INDEX rdp_desktops_address ON rdp_desktops (owner_id, address);

-- A desktop keeps its owner: no reassignment, no change of identity.
CREATE TRIGGER rdp_desktop_owner_fixed BEFORE UPDATE OF id, owner_id ON rdp_desktops
WHEN NEW.id <> OLD.id OR NEW.owner_id <> OLD.owner_id
BEGIN
    SELECT RAISE(ABORT, 'rdp_desktop_owner_fixed');
END;

CREATE TRIGGER rdp_desktop_owner_disabled AFTER UPDATE OF active, must_change_password, credential_version ON users
WHEN NEW.active <> OLD.active OR NEW.must_change_password <> OLD.must_change_password OR NEW.credential_version <> OLD.credential_version
BEGIN
    UPDATE rdp_desktops SET authority = authority + 1 WHERE owner_id = NEW.id;
END;

CREATE TRIGGER rdp_desktop_owner_demoted AFTER DELETE ON user_roles
WHEN OLD.role = 'admin' AND NOT EXISTS (SELECT 1 FROM user_roles WHERE user_id = OLD.user_id AND role = 'admin')
BEGIN
    UPDATE rdp_desktops SET authority = authority + 1 WHERE owner_id = OLD.user_id;
END;

CREATE TRIGGER rdp_desktop_owner_role_changed AFTER UPDATE OF role, user_id ON user_roles
WHEN OLD.role = 'admin'
BEGIN
    UPDATE rdp_desktops SET authority = authority + 1 WHERE owner_id = OLD.user_id;
END;

-- Durable desktop access: one approved enrolled Worker (the source) may view
-- or control one saved desktop; clipboard read and write are separate choices
-- and off by default. There is no session scope, no Everyone source and a
-- desktop can never be a source (sources are rows of workers). The grant is
-- bound to the source enrollment generation (workers.rdp_epoch): a
-- reassignment, key change, approval change or owner disablement ends it.
CREATE TABLE rdp_desktop_grants (
    id               TEXT    NOT NULL PRIMARY KEY,   -- UUIDv7
    desktop_id       TEXT    NOT NULL REFERENCES rdp_desktops (id) ON DELETE CASCADE,
    source_worker_id TEXT    NOT NULL REFERENCES workers (id) ON DELETE CASCADE,
    source_epoch     INTEGER NOT NULL,
    access           TEXT    NOT NULL CHECK (access IN ('view', 'control')),
    clipboard_read   INTEGER NOT NULL DEFAULT 0 CHECK (clipboard_read IN (0, 1)),
    clipboard_write  INTEGER NOT NULL DEFAULT 0 CHECK (clipboard_write IN (0, 1)),
    revision         TEXT    NOT NULL,
    created_by       TEXT    NOT NULL,
    created_at       INTEGER NOT NULL,
    CHECK (clipboard_write = 0 OR access = 'control'),
    UNIQUE (desktop_id, source_worker_id)
);

CREATE INDEX rdp_desktop_grants_source ON rdp_desktop_grants (source_worker_id);

-- A change of the source's enrollment generation (reassignment, new key,
-- approval change, owner disabled; migration 0067) ends its desktop grants
-- for good: each leaves an audit row (actor 'system', action
-- 'rdp.grant.end', its grant ID) and is deleted. The withdrawal list
-- records the end (the reassignment itself, and the Hub's start from the
-- audit rows), so a restored older copy cannot bring the grant back.
CREATE TRIGGER rdp_desktop_grant_source_changed AFTER UPDATE OF rdp_epoch ON workers
WHEN NEW.rdp_epoch <> OLD.rdp_epoch
BEGIN
    INSERT INTO audit_events (id, ts, actor, action, target, outcome, source, grant_id, detail)
    SELECT lower(printf('%s-%s-7%s-%s%s-%s', substr(printf('%012x', n.ms), 1, 8), substr(printf('%012x', n.ms), 9, 4),
               substr(hex(randomblob(2)), 1, 3), substr('89ab', 1 + (random() & 3), 1),
               substr(hex(randomblob(2)), 1, 3), hex(randomblob(6)))),
           n.ms, 'system', 'rdp.grant.end', g.desktop_id, 'success', '', g.id, 'cause=source_changed'
    FROM rdp_desktop_grants g, grant_audit_now n
    WHERE g.source_worker_id = NEW.id;
    INSERT OR IGNORE INTO rdp_grant_ends (grant_id, ended_at)
    SELECT g.id, n.ms FROM rdp_desktop_grants g, grant_audit_now n WHERE g.source_worker_id = NEW.id;
    DELETE FROM rdp_desktop_grants WHERE source_worker_id = NEW.id;
END;

-- Grant ends that a trigger wrote and the withdrawal list does not hold yet.
-- Every store transaction writes their lines to the list before it commits
-- (Store.Tx) and removes them here, so the end is on disk before the change
-- that caused it is acknowledged.
CREATE TABLE rdp_grant_ends (
    grant_id TEXT    NOT NULL PRIMARY KEY,
    ended_at INTEGER NOT NULL
) WITHOUT ROWID;

-- The receipt of every save key: the desktop it saved and, for a live save,
-- the live desktop (lease) it was taken from. It outlives the desktop, so a
-- key whose desktop was deleted cannot save again.
CREATE TABLE rdp_desktop_keys (
    owner_id   TEXT NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    save_key   TEXT NOT NULL,
    desktop_id TEXT NOT NULL,
    save_lease TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (owner_id, save_key)
) WITHOUT ROWID;

-- A desktop Worker's name is reserved for its owner: an enrolled Worker
-- cannot take it (enrollment then tries the next name) or be renamed or
-- reassigned to it, and a desktop cannot take an enrolled Worker's name.
-- The message is the unique-name violation the Worker code already handles.
CREATE TRIGGER rdp_desktop_name_reserved_insert BEFORE INSERT ON workers
WHEN EXISTS (SELECT 1 FROM rdp_desktops WHERE owner_id = NEW.owner_id AND name = NEW.name)
BEGIN
    SELECT RAISE(ABORT, 'UNIQUE constraint failed: workers.owner_id, workers.name');
END;
CREATE TRIGGER rdp_desktop_name_reserved_update BEFORE UPDATE OF name, owner_id ON workers
WHEN (NEW.name <> OLD.name OR NEW.owner_id <> OLD.owner_id)
 AND EXISTS (SELECT 1 FROM rdp_desktops WHERE owner_id = NEW.owner_id AND name = NEW.name)
BEGIN
    SELECT RAISE(ABORT, 'UNIQUE constraint failed: workers.owner_id, workers.name');
END;
CREATE TRIGGER rdp_desktop_name_free BEFORE INSERT ON rdp_desktops
WHEN EXISTS (SELECT 1 FROM workers WHERE owner_id = NEW.owner_id AND name = NEW.name)
BEGIN
    SELECT RAISE(ABORT, 'UNIQUE constraint failed: rdp_desktops.owner_id, rdp_desktops.name');
END;
