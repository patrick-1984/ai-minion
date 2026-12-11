-- The one access model, release N+1 (v0.34.1): the tables of Minion control
-- are dropped. Every reach between Workers is a session grant since the
-- conversion of v0.34.0 (access_conversion holds its marker). The Hub applies
-- this migration only to a database that carries the marker: a database that
-- skipped v0.34.0 is converted first, with the same code and check, and stays
-- at schema 53 when the check fails (store.ApplyAccessRemoval).
--
-- session_control (v0.8) is no source of reach since v0.9 and stays as it is.
DROP TRIGGER bound_master_enrollment_changed;
DROP TRIGGER bound_master_no_legacy_insert;
DROP TRIGGER bound_master_no_legacy_update;
DROP TABLE bound_master_request;
DROP TABLE bound_master_session;
DROP TABLE control_accept;
DROP TABLE master_session;
ALTER TABLE worker_control DROP COLUMN accept_all;
