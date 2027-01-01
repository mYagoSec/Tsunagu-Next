-- Queries for lossless Mihon/Tachiyomi backup import.

-- name: ListExtensionsWithSourceIDForBackup :many
SELECT * FROM extensions
WHERE source_id != 0
ORDER BY id;

-- name: GetImportedUnavailableMediaIDBySyncKey :one
SELECT id FROM media WHERE sync_key = ?;

-- name: CountImportedUnavailableSources :one
SELECT COUNT(*) FROM media_sources
WHERE kind = 'extension'
  AND legacy_source_id = ?
  AND external_id = ?;

-- name: GetImportedUnavailableSource :one
SELECT id, media_id FROM media_sources
WHERE kind = 'extension'
  AND legacy_source_id = ?
  AND external_id = ?
  AND (
      SELECT COUNT(*) FROM media_sources candidate
      WHERE candidate.kind = 'extension'
        AND candidate.legacy_source_id = media_sources.legacy_source_id
        AND candidate.external_id = media_sources.external_id
  ) = 1
ORDER BY id
LIMIT 1;

-- name: CreateImportedUnavailableSource :one
INSERT INTO media_sources (
    media_id, kind, extension_id, extension_name, package_name, external_id, title,
    cover_url, description, status, author, artist, priority, extension_removed_at, legacy_source_id
) VALUES (
    ?, 'extension', NULL, ?, '', ?, ?, ?, ?, ?, ?, ?, 0, CURRENT_TIMESTAMP, ?
)
RETURNING id, media_id;

-- name: UpdateImportedMediaDateAdded :exec
UPDATE media SET added_at = ? WHERE id = ?;

-- name: SetChapterFetchedAt :exec
UPDATE chapters SET date_fetched_at = ? WHERE id = ?;

-- Export source provenance for a faithful Mihon round-trip, including extensions
-- that are currently absent but retain their numeric Mihon Source ID.
-- name: ListMediaSourcesForBackup :many
SELECT id, media_id, kind, extension_id, extension_name, package_name, external_id,
       legacy_source_id, title, cover_url, description, status, author, artist, priority
FROM media_sources
WHERE media_id IN (sqlc.slice('media_ids'))
ORDER BY media_id, priority, id;

-- Mihon stores fetch timestamps separately from upload timestamps.
-- name: ListChapterFetchDatesByIDs :many
SELECT id, date_fetched_at
FROM chapters
WHERE id IN (sqlc.slice('chapter_ids'))
  AND date_fetched_at IS NOT NULL;

-- Export source-specific genres instead of provider-merged media genres.
-- name: ListSourceGenresByIDs :many
SELECT source_id, name
FROM media_source_genres
WHERE source_id IN (sqlc.slice('source_ids'))
ORDER BY source_id, name;
