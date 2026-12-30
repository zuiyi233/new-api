-- Stage 1 rollback: restore vllm-sr channels from type 61 to legacy type 64 (MySQL 8.0+)
-- Run ONLY after all new-base processes are stopped and before any traffic reaches the old image.
-- This restores every backed-up row to its exact pre-migration type/setting/settings/base_url/models.
START TRANSACTION;

UPDATE channels c
JOIN channels_vllmsr_backup_20261230 b ON b.id = c.id
SET c.type = b.type,
    c.setting = b.setting,
    c.settings = b.settings,
    c.base_url = b.base_url,
    c.models = b.models;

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

-- Keep the backup table until observation completes; drop manually when safe:
-- DROP TABLE channels_vllmsr_backup_20261230;
