CREATE TABLE IF NOT EXISTS interaction_item_view_versions (
 workspace_id text PRIMARY KEY,
 version uuid NOT NULL
);

CREATE OR REPLACE FUNCTION interaction_item_view_changed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='UPDATE' AND
    (OLD.workspace_id, OLD.item_id, OLD.source_kind, OLD.resource_id, OLD.state, OLD.payload - 'observedAt')
    IS NOT DISTINCT FROM
    (NEW.workspace_id, NEW.item_id, NEW.source_kind, NEW.resource_id, NEW.state, NEW.payload - 'observedAt') THEN
  RETURN NULL;
 END IF;
 IF TG_OP='DELETE' OR (TG_OP='UPDATE' AND OLD.workspace_id IS DISTINCT FROM NEW.workspace_id) THEN
  INSERT INTO interaction_item_view_versions(workspace_id,version) VALUES(OLD.workspace_id,gen_random_uuid())
  ON CONFLICT(workspace_id) DO UPDATE SET version=EXCLUDED.version;
 END IF;
 IF TG_OP<>'DELETE' THEN
  INSERT INTO interaction_item_view_versions(workspace_id,version) VALUES(NEW.workspace_id,gen_random_uuid())
  ON CONFLICT(workspace_id) DO UPDATE SET version=EXCLUDED.version;
 END IF;
 RETURN NULL;
END $$;
DROP TRIGGER IF EXISTS interaction_item_view_changed ON interaction_items;
CREATE TRIGGER interaction_item_view_changed AFTER INSERT OR UPDATE OR DELETE ON interaction_items
FOR EACH ROW EXECUTE FUNCTION interaction_item_view_changed();
