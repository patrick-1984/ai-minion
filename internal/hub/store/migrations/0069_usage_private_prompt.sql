-- Existing selections authorized ordinary session access only. Private prompt
-- permission is granted by a new, explicit selection and expires with it.
ALTER TABLE usage_monitors ADD COLUMN private_prompt INTEGER NOT NULL DEFAULT 0 CHECK(private_prompt IN (0,1));

CREATE TRIGGER usage_private_prompt_retire AFTER UPDATE OF next_check ON usage_monitors
WHEN NEW.next_check=0 AND NEW.private_prompt=1
BEGIN
    UPDATE usage_monitors SET private_prompt=0 WHERE session_id=NEW.session_id;
END;
