-- AND-29 (gate finding 8): a staged usage intent belongs to the one
-- registration it was bound to. When that registration ends without an
-- enrollment (rejected, expired, ended by the Hub, reset), its intent goes
-- with it: the next join discloses and stages a fresh one, which binds to the
-- next request. The registration that the approval commits deletes its
-- record in the transaction that inserts the enrollment first, so its intent
-- stays for the first welcome to consume.
CREATE TRIGGER usage_intent_registration_ended AFTER DELETE ON register_resume
WHEN NOT EXISTS (SELECT 1 FROM hub_enrollment WHERE id = 1)
BEGIN
    DELETE FROM usage_registration_intent WHERE id = 1 AND registration_id = OLD.request_id;
END;
-- A fresh disclosure is unbound (PrepareUsageIntent clears the binding): any
-- later write of the waiting registration's record binds it, also one that
-- changes only the state (the sign-in moves it to awaiting_approval). Only a
-- change of the request drops an intent bound to the previous request.
DROP TRIGGER usage_intent_bind_update;
CREATE TRIGGER usage_intent_bind_update AFTER UPDATE ON register_resume
BEGIN
    DELETE FROM usage_registration_intent
     WHERE id = 1 AND OLD.request_id <> NEW.request_id AND registration_id = OLD.request_id;
    UPDATE usage_registration_intent SET registration_id = NEW.request_id
     WHERE id = 1 AND server = NEW.hub_url AND registration_id = ''
       AND expires_at > CAST((julianday('now') - 2440587.5) * 86400000 AS INTEGER);
END;
