-- AND-08 (gate re-check 22): the ends of the connections before the last
-- one, as a JSON array (newest last, at most four), so that a Worker that
-- replays the journal tail of an older connection after a newer one ended
-- still attaches it to that older connection's own end.
ALTER TABLE worker_diag ADD COLUMN earlier_disconnects TEXT;
