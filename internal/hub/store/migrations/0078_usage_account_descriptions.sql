-- One shared name per individual provider account. owner_id is the Hub user
-- whose approved Worker reported the account to this Hub first; only that
-- person changes the name (the store decides who follows when they have no
-- Worker with the account any more). updated_at 0: never saved. The private
-- labels of usage_account_prefs are not copied: they were promised to be
-- private, so only the account owner still sees their own until they save.
--
-- The aggregate rows of sessions that use an API key or a custom endpoint
-- (auth_mode 'api', source 'session-host') share one id between unrelated
-- people. They get no row here and keep the private label of each viewer.
CREATE TABLE usage_account_descriptions (
    account_id TEXT    PRIMARY KEY,
    owner_id   TEXT    REFERENCES users(id) ON DELETE SET NULL,
    label      TEXT    NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
CREATE INDEX usage_account_descriptions_owner ON usage_account_descriptions(owner_id);

-- Accounts known before this migration: the earliest retained observation of
-- the account decides, then the earliest registered Worker. A session is an
-- observation as well when it has no counters and so no hour.
INSERT INTO usage_account_descriptions(account_id,owner_id)
SELECT account_id,user_id FROM (
    SELECT a.account_id,u.id AS user_id,
           row_number() OVER (PARTITION BY a.account_id ORDER BY
               w.approval='approved' DESC,u.id IS NULL,e.at IS NULL,e.at,w.created_at,w.id) AS rn
      FROM usage_accounts a
      JOIN workers w ON w.id=a.worker_id
      LEFT JOIN users u ON u.id=w.owner_id
      LEFT JOIN (SELECT account_id,worker_id,min(at) AS at FROM (
                     SELECT json_extract(body,'$.account_id') AS account_id,worker_id,observed_at AS at FROM usage_events
                     UNION ALL
                     SELECT h.account_id,s.worker_id,h.observed_at FROM usage_hours h JOIN usage_sessions s ON s.id=h.session_id)
                  GROUP BY account_id,worker_id) e
        ON e.account_id=a.account_id AND e.worker_id=a.worker_id
     WHERE NOT (coalesce(json_extract(a.body,'$.auth_mode'),'')='api'
            AND coalesce(json_extract(a.body,'$.source'),'')='session-host')
) WHERE rn=1;

-- WHERE NOT EXISTS, not OR IGNORE: the conflict policy of the statement that
-- fires a trigger replaces the one written in it.
CREATE TRIGGER usage_account_description_first AFTER INSERT ON usage_accounts
WHEN NOT (coalesce(json_extract(NEW.body,'$.auth_mode'),'')='api'
      AND coalesce(json_extract(NEW.body,'$.source'),'')='session-host')
BEGIN
    INSERT INTO usage_account_descriptions(account_id,owner_id)
    SELECT NEW.account_id,(SELECT u.id FROM workers w JOIN users u ON u.id=w.owner_id WHERE w.id=NEW.worker_id)
     WHERE NOT EXISTS (SELECT 1 FROM usage_account_descriptions WHERE account_id=NEW.account_id);
END;

CREATE TRIGGER usage_account_description_orphan AFTER DELETE ON usage_accounts
WHEN NOT EXISTS (SELECT 1 FROM usage_accounts WHERE account_id=OLD.account_id)
BEGIN
    DELETE FROM usage_account_descriptions WHERE account_id=OLD.account_id;
END;
