-- A restart that was sent and not confirmed in time ("uncertain") is
-- followed up with the selection it was sent for. Until this time a
-- replaced process in the same session does not retire the selection: the
-- Worker's verified answer moves it to the new process. Zero: no hold. One:
-- a hold was used up and is not granted again by itself.
ALTER TABLE usage_monitors ADD COLUMN update_hold_until INTEGER NOT NULL DEFAULT 0;
