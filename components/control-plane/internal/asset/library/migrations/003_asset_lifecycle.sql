ALTER TABLE marketplace_assets DROP CONSTRAINT IF EXISTS marketplace_assets_status_check;
ALTER TABLE marketplace_assets ADD CONSTRAINT marketplace_assets_status_check CHECK (status IN ('active','unpublished','deleted'));
