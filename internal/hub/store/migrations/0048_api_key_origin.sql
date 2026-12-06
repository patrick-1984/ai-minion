-- v0.29.0: login keys of `minion login` (epic E8, H36). A login key is an API
-- key that the Hub makes when a person signs a command line in: it holds the
-- rights of that person and does not expire. origin says where a key comes
-- from: '' for a key a person made (the API keys page, apikey_create), 'login'
-- for a login key. device_label is the label of the device of the command line
-- that a login key belongs to, and '' for every other key. The migration only
-- adds the two columns; every existing key reads as one a person made.
ALTER TABLE api_keys ADD COLUMN origin TEXT NOT NULL DEFAULT '' CHECK (origin IN ('', 'login'));
ALTER TABLE api_keys ADD COLUMN device_label TEXT NOT NULL DEFAULT ''
    CHECK (CASE WHEN origin = 'login' THEN device_label <> '' ELSE device_label = '' END);
