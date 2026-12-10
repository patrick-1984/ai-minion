-- v0.34.0: one access model. A master session becomes ordinary session
-- grants (the conversion of the stored settings runs once, after this
-- migration, in the Hub; see store/access_convert.go). This migration only
-- adds:
--
-- 1. pipe: the source may use the pipe of the target (pipe_send, pipe_read,
--    pipe_wait). It is as narrow as a master session: level Control, one
--    named source session, not tied to a terminal (source_incarnation empty).
--    Every existing row keeps 0.
-- 2. converted_from: '' for a grant a person decided, 'master' for a grant the
--    conversion wrote. It is part of the unique index of one-session grants,
--    so that a converted grant and an ordinary grant for the same pair can
--    both exist (they add up, as the two rules did before).
-- 3. A grant tied to one terminal (source_incarnation not empty) ends when the
--    enrollment key of its source Worker changes, as a bound master
--    nomination does (bound_master_enrollment_changed). A change of owner
--    already ends every grant of the Worker.
ALTER TABLE session_grant ADD COLUMN pipe INTEGER NOT NULL DEFAULT 0
    CHECK (pipe = 0 OR (pipe = 1 AND level = 3 AND source_scope = 'session' AND source_incarnation = ''));
ALTER TABLE session_grant ADD COLUMN converted_from TEXT NOT NULL DEFAULT ''
    CHECK (converted_from IN ('', 'master'));

DROP INDEX session_grant_unique_session;
CREATE UNIQUE INDEX session_grant_unique_session ON session_grant
    (source_worker_id, source_session, source_incarnation, target_worker_id, target_session, converted_from)
    WHERE source_scope = 'session';

CREATE TRIGGER session_grant_enrollment_changed AFTER UPDATE OF worker_pub ON workers
WHEN NEW.worker_pub <> OLD.worker_pub AND NEW.owner_id = OLD.owner_id
BEGIN
    INSERT INTO audit_events (id, ts, actor, action, target, outcome, source, grant_id, detail)
    SELECT lower(printf('%s-%s-7%s-%s%s-%s', substr(printf('%012x', n.ms), 1, 8), substr(printf('%012x', n.ms), 9, 4),
               substr(hex(randomblob(2)), 1, 3), substr('89ab', 1 + (random() & 3), 1),
               substr(hex(randomblob(2)), 1, 3), hex(randomblob(6)))),
           n.ms, 'system', 'grant.end',
           g.target_worker_id || ':' || CASE WHEN g.target_session = '' THEN '*' ELSE g.target_session END,
           'success', g.source_worker_id || ':' || g.source_session,
           g.id, 'cause=enrollment_changed'
    FROM session_grant g, grant_audit_now n
    WHERE g.source_worker_id = NEW.id AND g.source_incarnation <> '';
    DELETE FROM session_grant WHERE source_worker_id = NEW.id AND source_incarnation <> '';
END;

-- 4. The conversion marker: one row once the stored master sessions,
--    acceptances and bound nominations were converted into grants. A Hub that
--    finds it decides by the grants alone; the old tables stay, unread, until
--    the removal release drops them. summary is the JSON count of what was
--    converted and dropped.
CREATE TABLE access_conversion (
    id           INTEGER PRIMARY KEY CHECK (id = 1),
    converted_at INTEGER NOT NULL,
    summary      TEXT    NOT NULL DEFAULT '{}'
);
