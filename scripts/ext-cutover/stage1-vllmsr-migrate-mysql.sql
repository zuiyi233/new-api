-- Stage 1: migrate vllm-sr channels from legacy type 64 to provider plugin type 61 (MySQL 8.0+)
-- Run ONLY in an approved maintenance window after all five nodes are stopped and a full DB backup exists.
-- Ordering (25c section 3.5):
--   1) stop public traffic and all five nodes; take a DB backup and the UTF-8 options baseline;
--   2) run this script (it snapshots the legacy rows into channels_vllmsr_backup_20261230);
--   3) start ONLY the 161 master on the new image while public traffic stays blocked;
--   4) upload/activate the vllm-sr plugin and create its request-processing instance;
--   5) rebuild abilities/channel cache (POST /api/channel/fix), verify type 61 + setting.task_plugin_key;
--   6) pass local vllm-sr smoke and type1 small-amount billing reconciliation before starting the other four slaves.
-- The plugin is intentionally uploaded AFTER this SQL because the new host must be running to persist it.
-- Rollback: scripts/ext-cutover/stage1-vllmsr-rollback-mysql.sql
START TRANSACTION;

CREATE TABLE IF NOT EXISTS channels_vllmsr_backup_20261230 (
  id BIGINT NOT NULL PRIMARY KEY,
  type BIGINT DEFAULT NULL,
  setting TEXT,
  settings LONGTEXT,
  base_url VARCHAR(191) DEFAULT NULL,
  models LONGTEXT,
  backed_up_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT IGNORE INTO channels_vllmsr_backup_20261230 (id, type, setting, settings, base_url, models)
SELECT id, type, setting, settings, base_url, models
FROM channels
WHERE type = 64;

-- Precheck: production is expected to have exactly 2 rows here (ids 271 and 272).
SELECT id, name, type, base_url, setting, settings, models
FROM channels
WHERE type = 64
ORDER BY id;

UPDATE channels
SET type = 61,
    base_url = CASE
      WHEN base_url IS NULL OR TRIM(base_url) = '' THEN 'https://decision.vllm-sr.ai'
      WHEN TRIM(TRAILING '/' FROM TRIM(base_url)) = '' THEN 'https://decision.vllm-sr.ai'
      WHEN RIGHT(TRIM(TRAILING '/' FROM TRIM(base_url)), 3) = '/v1'
        THEN LEFT(TRIM(TRAILING '/' FROM TRIM(base_url)), CHAR_LENGTH(TRIM(TRAILING '/' FROM TRIM(base_url))) - 3)
      ELSE TRIM(TRAILING '/' FROM TRIM(base_url))
    END,
    setting = JSON_SET(
      CASE
        WHEN setting IS NULL OR TRIM(setting) = '' THEN JSON_OBJECT()
        WHEN JSON_VALID(setting) THEN setting
        ELSE JSON_OBJECT('legacy_setting', setting)
      END,
      '$.task_plugin_key', 'vllm-sr',
      '$.pass_through_body_enabled', CAST('true' AS JSON)
    )
WHERE type = 64;

-- Postcheck: must return 0 rows.
SELECT id, name, type
FROM channels
WHERE type = 64
ORDER BY id;

-- Postcheck: migrated rows must be type 61, have a normalized base_url, and both keys in setting.
SELECT id, name, type, base_url, setting,
       JSON_UNQUOTE(JSON_EXTRACT(setting, '$.task_plugin_key')) AS task_plugin_key,
       JSON_EXTRACT(setting, '$.pass_through_body_enabled') AS pass_through_body_enabled
FROM channels
WHERE id IN (SELECT id FROM channels_vllmsr_backup_20261230)
ORDER BY id;

COMMIT;

-- After migration: start only the 161 master on the new image, then follow 25c section 3.5.
