-- Gate B finding 6: whether a routed app install job is a managed install
-- and what its controller proof is. '' is an ordinary job; authorized: the
-- Hub signed a managed authorization for it (the controller's signed result
-- is required before the job is reported installed); verified: the enrolled
-- controller signed a matching result; unverified: the result came without
-- a matching signed controller result.
ALTER TABLE app_install_jobs ADD COLUMN controller TEXT NOT NULL DEFAULT '';
