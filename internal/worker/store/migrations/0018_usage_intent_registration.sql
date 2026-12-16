-- AND-29: the usage choice disclosed at join belongs to the registration it
-- was made for, for as long as that registration waits for its approval.
--
-- registration_id is the request id of the pending registration (the
-- register_resume record) the staged usage intent is bound to. It is set when
-- the record of a registration to the same Hub is written while the intent is
-- still fresh, and kept while that same request waits; the intent then no
-- longer expires after 30 minutes but is consumed once, by the first welcome
-- of the enrollment that the approval commits. A different request (the
-- registration was ended and a new one filed) drops the bound intent: its
-- consent never moves to another request.
ALTER TABLE usage_registration_intent ADD COLUMN registration_id TEXT NOT NULL DEFAULT '';
CREATE TRIGGER usage_intent_bind_insert AFTER INSERT ON register_resume
BEGIN
    DELETE FROM usage_registration_intent
     WHERE id = 1 AND registration_id <> '' AND registration_id <> NEW.request_id;
    UPDATE usage_registration_intent SET registration_id = NEW.request_id
     WHERE id = 1 AND server = NEW.hub_url AND registration_id = ''
       AND expires_at > CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER);
END;
CREATE TRIGGER usage_intent_bind_update AFTER UPDATE OF request_id, hub_url ON register_resume
BEGIN
    DELETE FROM usage_registration_intent
     WHERE id = 1 AND registration_id <> '' AND registration_id <> NEW.request_id;
    UPDATE usage_registration_intent SET registration_id = NEW.request_id
     WHERE id = 1 AND server = NEW.hub_url AND registration_id = ''
       AND expires_at > CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER);
END;
