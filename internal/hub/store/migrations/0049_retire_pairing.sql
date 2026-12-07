-- Epic E6 (P17, P25): the retirement of the legacy admission paths.
--
-- Reusable invitation keys: every key a person created is revoked. The row of
-- the infrastructure key file (source 'infra_file') stays as it is, and so do
-- the one-time keys, which end by use or expiry. The revocations reach the
-- withdrawal list at the next start of the Hub, like every withdrawal the
-- database holds and the list lacks.
UPDATE invitation_keys
   SET revoked = 1,
       revoked_at = CAST(strftime('%s', 'now') AS INTEGER) * 1000
 WHERE mode = 'reusable' AND source <> 'infra_file' AND revoked = 0;

-- The pairing code (a Worker showed a code, a person typed it into the Hub)
-- is retired: the tables of 0006 and 0023 go. The column workers.repair_until
-- of its re-issue (0023) is left in place and unused. Workers that were paired
-- with a code keep their rows and reconnect as before.
DROP TABLE pending_pairings;
DROP TABLE used_pairing_codes;
