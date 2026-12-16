-- Bind the proof of a managed Worker update to the operation, copied APK
-- version code and hand-off generation the Hub authorized for this job.
ALTER TABLE app_install_jobs ADD COLUMN controller_op TEXT NOT NULL DEFAULT '';
ALTER TABLE app_install_jobs ADD COLUMN controller_generation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE app_install_jobs ADD COLUMN controller_version_code INTEGER NOT NULL DEFAULT 0;
