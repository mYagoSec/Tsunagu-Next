package backup

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"tsunagu/backend/internal/backup/mihonpb"
	"tsunagu/backend/internal/db/sqlcgen"
	"tsunagu/backend/internal/localsource"
)

type ImportPreview struct {
	TotalEntries             int                 `json:"totalEntries"`
	NewEntries               int                 `json:"newEntries"`
	ExistingEntries          int                 `json:"existingEntries"`
	ConflictEntries          int                 `json:"conflictEntries"`
	InvalidEntries           int                 `json:"invalidEntries"`
	UnassociableEntries      int                 `json:"unassociableEntries"`
	SourceResolvedEntries    int                 `json:"sourceResolvedEntries"`
	SourceUnavailableEntries int                 `json:"sourceUnavailableEntries"`
	SourceAmbiguousEntries   int                 `json:"sourceAmbiguousEntries"`
	CategoriesToCreate       int                 `json:"categoriesToCreate"`
	Items                    []ImportPreviewItem `json:"items"`
}

type ImportPreviewItem struct {
	Index        int    `json:"index"`
	Title        string `json:"title"`
	SourceID     int64  `json:"sourceId"`
	SourceName   string `json:"sourceName"`
	ExternalID   string `json:"externalId"`
	Status       string `json:"status"`
	SourceStatus string `json:"sourceStatus,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// PreviewImport performs the same exact-identity lookups as importManga but makes no
// changes. It intentionally never resolves a Source by title, URL similarity or name.
func PreviewImport(ctx context.Context, db *sql.DB, b *mihonpb.Backup) (ImportPreview, error) {
	var preview ImportPreview
	if b == nil {
		return preview, fmt.Errorf("backup is empty")
	}
	q := sqlcgen.New(db)
	extensions, err := q.ListExtensionsWithSourceIDForBackup(ctx)
	if err != nil {
		return preview, fmt.Errorf("list known Sources: %w", err)
	}
	extBySourceID := make(map[int64][]sqlcgen.Extension, len(extensions))
	for _, ext := range extensions {
		extBySourceID[ext.SourceID] = append(extBySourceID[ext.SourceID], ext)
	}
	sourceNames := make(map[int64]string, len(b.Sources))
	for _, source := range b.Sources {
		if source != nil && source.SourceId != 0 && strings.TrimSpace(source.Name) != "" {
			sourceNames[source.SourceId] = strings.TrimSpace(source.Name)
		}
	}
	seenCategories := make(map[string]struct{}, len(b.Categories))
	for _, category := range b.Categories {
		if category == nil {
			continue
		}
		name := strings.TrimSpace(category.Name)
		if _, seen := seenCategories[name]; seen {
			continue
		}
		seenCategories[name] = struct{}{}
		_, err := q.GetCustomFolderByName(ctx, name)
		if err == sql.ErrNoRows {
			preview.CategoriesToCreate++
		} else if err != nil {
			return preview, fmt.Errorf("inspect backup category %q: %w", name, err)
		}
	}

	preview.TotalEntries = len(b.Manga)
	preview.Items = make([]ImportPreviewItem, 0, len(b.Manga))
	seen := make(map[string]int, len(b.Manga))
	for index, manga := range b.Manga {
		item := ImportPreviewItem{Index: index + 1}
		if manga == nil {
			item.Status, item.Reason = "invalid", "empty manga entry"
			preview.InvalidEntries++
			preview.Items = append(preview.Items, item)
			continue
		}
		item.Title = strings.TrimSpace(manga.Title)
		item.SourceID = manga.Source
		item.ExternalID = manga.Url
		item.SourceName = sourceNames[manga.Source]
		if item.SourceName == "" {
			if manga.Source == localSourceID {
				item.SourceName = "Local"
			} else if ext := extBySourceID[manga.Source]; len(ext) == 1 {
				item.SourceName = ext[0].Name
			} else {
				item.SourceName = fmt.Sprintf("Unavailable source #%d", manga.Source)
			}
		}
		if strings.TrimSpace(manga.Url) == "" {
			item.Status, item.SourceStatus, item.Reason = "unassociable", "unassociable", "the backup entry has no external Source URL"
			preview.UnassociableEntries++
			preview.Items = append(preview.Items, item)
			continue
		}

		key := fmt.Sprintf("%d\x1f%s", manga.Source, manga.Url)
		if first, ok := seen[key]; ok {
			item.Status = "conflict"
			item.Reason = fmt.Sprintf("duplicate Source identity also appears at entry %d", first)
			preview.ConflictEntries++
			preview.Items = append(preview.Items, item)
			continue
		}
		seen[key] = index + 1

		switch {
		case manga.Source == localSourceID:
			if _, ok := localsource.ParseLocalExternalID(manga.Url); !ok {
				item.Status, item.SourceStatus = "unassociable", "unassociable"
				item.Reason = "the local-source URL is not recognized"
				preview.UnassociableEntries++
				preview.Items = append(preview.Items, item)
				continue
			}
			item.SourceStatus = "local"
			_, err := q.GetLocalMediaByExternalID(ctx, manga.Url)
			item.Status, err = previewExistingOrNew(err, "local Source identity")
			if err != nil {
				return preview, err
			}
		case len(extBySourceID[manga.Source]) == 1:
			item.SourceStatus = "resolved"
			ext := extBySourceID[manga.Source][0]
			item.SourceName = ext.Name
			if sourceNames[manga.Source] != "" {
				item.SourceName = sourceNames[manga.Source]
			}
			_, err := q.GetMediaBySource(ctx, sqlcgen.GetMediaBySourceParams{
				PackageName: ext.PackageName,
				ExternalID:  manga.Url,
			})
			item.Status, err = previewExistingOrNew(err, "resolved Source identity")
			if err != nil {
				return preview, err
			}
		default:
			if len(extBySourceID[manga.Source]) == 0 {
				item.SourceStatus = "unavailable"
			} else {
				item.SourceStatus = "ambiguous"
			}
			existing, unassociable, err := previewUnavailableIdentity(ctx, q, manga.Source, manga.Url)
			if err != nil {
				return preview, err
			}
			switch {
			case unassociable:
				item.Status = "unassociable"
				item.Reason = "multiple persisted records match this legacy Source ID and URL"
			case existing:
				item.Status = "existing"
			default:
				item.Status = "new"
			}
		}

		switch item.Status {
		case "new":
			preview.NewEntries++
		case "existing":
			preview.ExistingEntries++
		case "unassociable":
			preview.UnassociableEntries++
		}
		switch item.SourceStatus {
		case "local", "resolved":
			preview.SourceResolvedEntries++
		case "unavailable":
			preview.SourceUnavailableEntries++
		case "ambiguous":
			preview.SourceAmbiguousEntries++
		}
		preview.Items = append(preview.Items, item)
	}
	return preview, nil
}

func previewExistingOrNew(err error, contextLabel string) (string, error) {
	switch {
	case err == nil:
		return "existing", nil
	case err == sql.ErrNoRows:
		return "new", nil
	default:
		return "", fmt.Errorf("inspect %s: %w", contextLabel, err)
	}
}

func previewUnavailableIdentity(ctx context.Context, q *sqlcgen.Queries, sourceID int64, externalID string) (bool, bool, error) {
	count, err := q.CountImportedUnavailableSources(ctx, sqlcgen.CountImportedUnavailableSourcesParams{
		LegacySourceID: sourceID, ExternalID: externalID,
	})
	if err != nil {
		return false, false, fmt.Errorf("count unavailable Source identities: %w", err)
	}
	if count > 1 {
		return false, true, nil
	}
	if count == 1 {
		_, err := q.GetImportedUnavailableSource(ctx, sqlcgen.GetImportedUnavailableSourceParams{
			LegacySourceID: sourceID, ExternalID: externalID,
		})
		if err == nil {
			return true, false, nil
		}
		if err != sql.ErrNoRows {
			return false, false, fmt.Errorf("inspect unavailable Source identity: %w", err)
		}
	}
	syncKey := fmt.Sprintf("mihon-source:%d\x1f%s", sourceID, externalID)
	_, err = q.GetImportedUnavailableMediaIDBySyncKey(ctx, syncKey)
	switch {
	case err == nil:
		return true, false, nil
	case err == sql.ErrNoRows:
		return false, false, nil
	default:
		return false, false, fmt.Errorf("inspect unavailable backup title: %w", err)
	}
}
