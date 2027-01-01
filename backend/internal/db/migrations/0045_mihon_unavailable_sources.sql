-- Keep Mihon source identity when a backup entry is imported before its extension exists.
ALTER TABLE media_sources ADD COLUMN legacy_source_id INTEGER;

CREATE INDEX idx_media_sources_legacy_source
    ON media_sources(legacy_source_id)
    WHERE legacy_source_id IS NOT NULL;

-- Preserve source IDs before an extension row is removed (the FK sets extension_id to NULL).
CREATE TRIGGER mihon_source_remember_before_delete
BEFORE DELETE ON extensions
WHEN OLD.source_id != 0
BEGIN
    UPDATE media_sources
    SET legacy_source_id = COALESCE(legacy_source_id, OLD.source_id),
        extension_removed_at = CURRENT_TIMESTAMP
    WHERE kind = 'extension'
      AND extension_id = OLD.id;
END;

-- Existing rows already attached to a known extension can recover their exact legacy source ID.
UPDATE media_sources
SET legacy_source_id = (
    SELECT e.source_id FROM extensions e WHERE e.id = media_sources.extension_id
)
WHERE kind = 'extension'
  AND legacy_source_id IS NULL
  AND extension_id IS NOT NULL
  AND EXISTS (
      SELECT 1 FROM extensions e
      WHERE e.id = media_sources.extension_id AND e.source_id != 0
  );

-- Package identity is stronger than a legacy Mihon ID. Keep package-based relinking,
-- while retaining legacy_source_id as historical provenance after the link is restored.
DROP TRIGGER IF EXISTS title_sources_relink;
CREATE TRIGGER title_sources_relink AFTER INSERT ON extensions
BEGIN
    UPDATE media_sources
    SET extension_id = NEW.id,
        extension_name = NEW.name,
        extension_removed_at = NULL
    WHERE kind = 'extension'
      AND package_name = NEW.package_name
      AND extension_id IS NULL;
END;

-- A backup with no package provenance may be reattached by Source ID only while that ID
-- has exactly one known extension row. Ambiguous IDs remain unassigned for explicit review.
CREATE TRIGGER mihon_source_relink_insert
AFTER INSERT ON extensions
WHEN NEW.source_id != 0
 AND (SELECT COUNT(*) FROM extensions WHERE source_id = NEW.source_id) = 1
BEGIN
    UPDATE media_sources
    SET extension_id = NEW.id,
        extension_name = NEW.name,
        package_name = NEW.package_name,
        extension_removed_at = NULL
    WHERE kind = 'extension'
      AND extension_id IS NULL
      AND package_name = ''
      AND legacy_source_id = NEW.source_id
      AND NOT EXISTS (
          SELECT 1
          FROM media_sources existing
          WHERE existing.id != media_sources.id
            AND existing.kind = 'extension'
            AND existing.package_name = NEW.package_name
            AND existing.external_id = media_sources.external_id
      );
END;

CREATE TRIGGER mihon_source_relink_source_id
AFTER UPDATE OF source_id ON extensions
WHEN NEW.source_id != 0
 AND OLD.source_id IS NOT NEW.source_id
 AND (SELECT COUNT(*) FROM extensions WHERE source_id = NEW.source_id) = 1
BEGIN
    UPDATE media_sources
    SET extension_id = NEW.id,
        extension_name = NEW.name,
        package_name = NEW.package_name,
        extension_removed_at = NULL
    WHERE kind = 'extension'
      AND extension_id IS NULL
      AND package_name = ''
      AND legacy_source_id = NEW.source_id
      AND NOT EXISTS (
          SELECT 1
          FROM media_sources existing
          WHERE existing.id != media_sources.id
            AND existing.kind = 'extension'
            AND existing.package_name = NEW.package_name
            AND existing.external_id = media_sources.external_id
      );
END;

-- If an ID was ambiguous and later becomes unique, safely attach only unassigned
-- Mihon rows when one extension remains. Package-linked rows retain their stronger identity.
CREATE TRIGGER mihon_source_relink_after_delete
AFTER DELETE ON extensions
WHEN OLD.source_id != 0
 AND (SELECT COUNT(*) FROM extensions WHERE source_id = OLD.source_id) = 1
BEGIN
    UPDATE media_sources
    SET extension_id = (
            SELECT id FROM extensions WHERE source_id = OLD.source_id LIMIT 1
        ),
        extension_name = (
            SELECT name FROM extensions WHERE source_id = OLD.source_id LIMIT 1
        ),
        package_name = (
            SELECT package_name FROM extensions WHERE source_id = OLD.source_id LIMIT 1
        ),
        extension_removed_at = NULL
    WHERE kind = 'extension'
      AND extension_id IS NULL
      AND package_name = ''
      AND legacy_source_id = OLD.source_id
      AND NOT EXISTS (
          SELECT 1
          FROM media_sources existing
          WHERE existing.id != media_sources.id
            AND existing.kind = 'extension'
            AND existing.package_name = (
                SELECT package_name FROM extensions WHERE source_id = OLD.source_id LIMIT 1
            )
            AND existing.external_id = media_sources.external_id
      );
END;

CREATE TRIGGER mihon_source_relink_after_source_id_change
AFTER UPDATE OF source_id ON extensions
WHEN OLD.source_id != 0
 AND OLD.source_id IS NOT NEW.source_id
 AND (SELECT COUNT(*) FROM extensions WHERE source_id = OLD.source_id) = 1
BEGIN
    UPDATE media_sources
    SET extension_id = (
            SELECT id FROM extensions WHERE source_id = OLD.source_id LIMIT 1
        ),
        extension_name = (
            SELECT name FROM extensions WHERE source_id = OLD.source_id LIMIT 1
        ),
        package_name = (
            SELECT package_name FROM extensions WHERE source_id = OLD.source_id LIMIT 1
        ),
        extension_removed_at = NULL
    WHERE kind = 'extension'
      AND extension_id IS NULL
      AND package_name = ''
      AND legacy_source_id = OLD.source_id
      AND NOT EXISTS (
          SELECT 1
          FROM media_sources existing
          WHERE existing.id != media_sources.id
            AND existing.kind = 'extension'
            AND existing.package_name = (
                SELECT package_name FROM extensions WHERE source_id = OLD.source_id LIMIT 1
            )
            AND existing.external_id = media_sources.external_id
      );
END;
