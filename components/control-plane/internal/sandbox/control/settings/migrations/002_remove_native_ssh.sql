UPDATE sandbox_runtime_catalog
SET configuration = jsonb_set(configuration, '{development,managedServices}', (
        SELECT COALESCE(jsonb_agg(service ORDER BY position), '[]'::jsonb)
        FROM jsonb_array_elements(configuration #> '{development,managedServices}')
             WITH ORDINALITY AS services(service, position)
        WHERE COALESCE(service->>'id', '') <> 'ssh'
          AND COALESCE(service->>'protocol', '') <> 'ssh'
    )),
    revision = revision + 1,
    updated_by = 'migration:remove-native-ssh',
    updated_at = now()
WHERE configuration @> '{"development":{"managedServices":[{"id":"ssh"}]}}'::jsonb
   OR configuration @> '{"development":{"managedServices":[{"protocol":"ssh"}]}}'::jsonb;
