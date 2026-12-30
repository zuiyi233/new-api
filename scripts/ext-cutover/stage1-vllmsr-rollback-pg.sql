-- Stage 1 rollback: restore vllm-sr channels from type 61 to legacy type 64 (PostgreSQL 9.6+)
-- Run ONLY after all new-base processes are stopped and before any traffic reaches the old image.
-- This restores every backed-up row to its exact pre-migration type/setting/settings/base_url/models.
BEGIN;

UPDATE channels c
SET type = b.type,
    setting = b.setting,
    settings = b.settings,
    base_url = b.base_url,
    models = b.models
FROM channels_vllmsr_backup_20261230 b
WHERE b.id = c.id;

-- Postcheck: must return 0 rows (any restored row not back at legacy type 64).
SELECT c.id, c.name, c.type, b.type AS backup_type
FROM channels c
JOIN channels_vllmsr_backup_20261230 b ON b.id = c.id
WHERE c.type <> 64 OR c.type <> b.type
ORDER BY c.id;

-- Postcheck: restored rows must match the backup; also compare this count with
-- SELECT COUNT(*) FROM channels_vllmsr_backup_20261230 before restoring traffic.
SELECT c.id, c.name, c.type, c.base_url, c.setting, c.settings, c.models
FROM channels c
JOIN channels_vllmsr_backup_20261230 b ON b.id = c.id
ORDER BY c.id;

COMMIT;
