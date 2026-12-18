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
