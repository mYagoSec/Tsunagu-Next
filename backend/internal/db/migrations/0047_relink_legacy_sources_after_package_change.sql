-- Permit repeated reinstall/replacement of a Source-ID-linked extension even when
-- MediaSource.package_name contains the prior package name from its last successful relink.
-- The exact package trigger remains the stronger first choice; numeric fallback still
-- requires a globally unique Mihon Source ID and exact external_id provenance.
DROP TRIGGER IF EXISTS mihon_source_relink_insert;
DROP TRIGGER IF EXISTS mihon_source_relink_source_id;
DROP TRIGGER IF EXISTS mihon_source_relink_after_delete;
DROP TRIGGER IF EXISTS mihon_source_relink_after_source_id_change;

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
      AND legacy_source_id = NEW.source_id
      AND NOT EXISTS (
          SELECT 1 FROM media_sources existing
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
      AND legacy_source_id = NEW.source_id
      AND NOT EXISTS (
          SELECT 1 FROM media_sources existing
          WHERE existing.id != media_sources.id
            AND existing.kind = 'extension'
            AND existing.package_name = NEW.package_name
            AND existing.external_id = media_sources.external_id
      );
END;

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
      AND legacy_source_id = OLD.source_id
      AND NOT EXISTS (
          SELECT 1 FROM media_sources existing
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
      AND legacy_source_id = OLD.source_id
      AND NOT EXISTS (
          SELECT 1 FROM media_sources existing
          WHERE existing.id != media_sources.id
            AND existing.kind = 'extension'
            AND existing.package_name = (
                SELECT package_name FROM extensions WHERE source_id = OLD.source_id LIMIT 1
            )
            AND existing.external_id = media_sources.external_id
      );
END;
