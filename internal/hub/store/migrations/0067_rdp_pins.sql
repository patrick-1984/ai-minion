-- RDP trust is local to the administrator and canonical host:port. Only
-- certificate identity survives a restart. No passwords, desktop pixels,
-- clipboard content, active grants or serialized calls belong in this table.
CREATE TABLE rdp_server_pins (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    address TEXT NOT NULL,
    fingerprint TEXT NOT NULL CHECK(length(fingerprint) = 64),
    security TEXT NOT NULL CHECK(security IN ('nla', 'tls')),
    revision TEXT NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, address)
) WITHOUT ROWID;

-- A live delegation cannot survive a transfer of the Worker to another
-- owner and back. The counter stores no information about any desktop.
ALTER TABLE workers ADD COLUMN rdp_epoch INTEGER NOT NULL DEFAULT 0;
CREATE TRIGGER rdp_worker_changed AFTER UPDATE OF owner_id,worker_pub,approval ON workers
WHEN NEW.owner_id <> OLD.owner_id OR NEW.worker_pub <> OLD.worker_pub OR NEW.approval <> OLD.approval
BEGIN
    UPDATE workers SET rdp_epoch=rdp_epoch+1 WHERE id=NEW.id;
END;
CREATE TRIGGER rdp_worker_owner_disabled AFTER UPDATE OF active,must_change_password,credential_version ON users
WHEN NEW.active=0 OR NEW.must_change_password=1 OR NEW.credential_version<>OLD.credential_version
BEGIN
    UPDATE workers SET rdp_epoch=rdp_epoch+1 WHERE owner_id=NEW.id;
END;
CREATE TRIGGER rdp_worker_owner_role_lost AFTER DELETE ON user_roles
WHEN NOT EXISTS(SELECT 1 FROM user_roles WHERE user_id=OLD.user_id)
BEGIN
    UPDATE workers SET rdp_epoch=rdp_epoch+1 WHERE owner_id=OLD.user_id;
END;
