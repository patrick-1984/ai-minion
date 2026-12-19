-- Why a Worker left the restart of an installed harness update to the
-- owner's next start: a closed code from the Worker's maintenance result
-- (an option name at most), shown only with update_status
-- 'installed_manual'. Never a value, a path, a command or an id.
ALTER TABLE usage_monitors ADD COLUMN update_reason TEXT NOT NULL DEFAULT '';
