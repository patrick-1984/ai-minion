-- v0.33.3: who may read a token bucket's aggregate statistics. 'private' (the
-- default, every existing bucket) is the owner only, as before; 'hub' lets every
-- signed-in Hub user read the bucket's label and aggregate meters on the Usage
-- page. A shared bucket is a publication: it includes other people's
-- observations only under their publication consent (usage_publication_consent).
ALTER TABLE usage_buckets ADD COLUMN visibility TEXT NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'hub'));
