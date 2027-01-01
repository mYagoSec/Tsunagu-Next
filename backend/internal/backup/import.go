package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"tsunagu/backend/internal/backup/mihonpb"
	"tsunagu/backend/internal/chapternum"
	"tsunagu/backend/internal/db/sqlcgen"
	"tsunagu/backend/internal/localsource"
	"tsunagu/backend/internal/titles"
)

// Mihon's reserved source ID for local manga (LocalSource.ID = 0L).
const localSourceID = 0

type ImportResult struct {
	MangaImported      int
	MangaSkipped       int
	CategoriesImported int
	TrackingImported   int
	Warnings           []string
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func nullString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}

func b2i(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

// itemImportFailure marks a failed title transaction. Transaction setup and commit
// failures remain fatal so a damaged database connection is not misreported as bad data.
type itemImportFailure struct { err error }

func (e itemImportFailure) Error() string { return e.err.Error() }
func (e itemImportFailure) Unwrap() error { return e.err }

func Import(ctx context.Context, q *sqlcgen.Queries, b *mihonpb.Backup) (ImportResult, error) {
	return importWith(ctx, b, func(fn func(*sqlcgen.Queries) error) error {
		if err := fn(q); err != nil { return itemImportFailure{err: err} }
		return nil
	})
}

// ImportDB commits setup once and each title independently. One malformed title cannot
// roll back its neighbours or prevent later entries from being attempted.
func ImportDB(ctx context.Context, db *sql.DB, b *mihonpb.Backup) (ImportResult, error) {
	q := sqlcgen.New(db)
	return importWith(ctx, b, func(fn func(*sqlcgen.Queries) error) error {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil { return err }
		if err := fn(q.WithTx(tx)); err != nil {
			_ = tx.Rollback()
			return itemImportFailure{err: err}
		}
		return tx.Commit()
	})
}

type lookups struct {
	extBySourceID map[int64][]sqlcgen.Extension
	accountByType map[string]sqlcgen.TrackerAccount
	catFolderID   map[int64]int64
	sourceName    map[int64]string
}

func importWith(ctx context.Context, b *mihonpb.Backup, inTx func(func(*sqlcgen.Queries) error) error) (ImportResult, error) {
	var res ImportResult
	var lk *lookups
	err := inTx(func(q *sqlcgen.Queries) error {
		var err error
		lk, err = importSetup(ctx, q, b, &res)
		return err
	})
	if err != nil {
		return res, err
	}

	seenSourceURLs := make(map[string]int, len(b.Manga))
	for index, bm := range b.Manga {
		if bm != nil {
			if strings.TrimSpace(bm.Url) == "" {
				res.MangaSkipped++
				res.Warnings = append(res.Warnings, fmt.Sprintf("skipped %q: backup entry has no external Source URL", bm.Title))
				continue
			}
			identity := fmt.Sprintf("%d\x1f%s", bm.Source, bm.Url)
			if first, ok := seenSourceURLs[identity]; ok {
				res.MangaSkipped++
				res.Warnings = append(res.Warnings, fmt.Sprintf("skipped duplicate Source identity %d/%s at entry %d (first seen at entry %d)", bm.Source, bm.Url, index+1, first))
				continue
			}
			seenSourceURLs[identity] = index + 1
		}
		item := ImportResult{}
		err := inTx(func(q *sqlcgen.Queries) error {
			return importManga(ctx, q, bm, lk, &item)
		})
		if err != nil {
			if ctx.Err() != nil { return res, ctx.Err() }
			var itemErr itemImportFailure
			if !errors.As(err, &itemErr) { return res, err }
			title := fmt.Sprintf("entry %d", index+1)
			if bm != nil && strings.TrimSpace(bm.Title) != "" { title = bm.Title }
			res.MangaSkipped++
			res.Warnings = append(res.Warnings, fmt.Sprintf("skipped %q after an isolated import failure: %v", title, itemErr.err))
			continue
		}
		res.MangaImported += item.MangaImported
		res.MangaSkipped += item.MangaSkipped
		res.TrackingImported += item.TrackingImported
		res.Warnings = append(res.Warnings, item.Warnings...)
	}
	return res, nil
}

func importSetup(ctx context.Context, q *sqlcgen.Queries, b *mihonpb.Backup, res *ImportResult) (*lookups, error) {
	// Include known-but-uninstalled extensions so identity is preserved without installing
	// or downloading binaries. The matching source's enabled flag is handled per entry below.
	extensions, err := q.ListExtensionsWithSourceIDForBackup(ctx)
	if err != nil {
		return nil, err
	}
	extBySourceID := make(map[int64][]sqlcgen.Extension, len(extensions))
	for _, e := range extensions {
		extBySourceID[e.SourceID] = append(extBySourceID[e.SourceID], e)
	}

	accounts, err := q.ListTrackerAccounts(ctx)
	if err != nil {
		return nil, err
	}
	accountByType := make(map[string]sqlcgen.TrackerAccount, len(accounts))
	for _, a := range accounts {
		accountByType[a.TrackerType] = a
	}

	// Categories are referenced by BackupCategory.Order, not by their array index.
	catFolderID := make(map[int64]int64, len(b.Categories))
	for _, c := range b.Categories {
		if c == nil {
			continue
		}
		existing, err := q.GetCustomFolderByName(ctx, c.Name)
		if err == nil {
			catFolderID[c.Order] = existing.ID
			continue
		}
		if err != sql.ErrNoRows {
			return nil, err
		}
		created, err := q.CreateFolder(ctx, sqlcgen.CreateFolderParams{Name: c.Name})
		if err != nil {
			return nil, err
		}
		if _, err := q.SetFolderSortOrder(ctx, sqlcgen.SetFolderSortOrderParams{SortOrder: c.Order, ID: created.ID}); err != nil {
			return nil, err
		}
		catFolderID[c.Order] = created.ID
		res.CategoriesImported++
	}

	sourceName := make(map[int64]string, len(b.Sources))
	for _, s := range b.Sources {
		if s != nil && s.SourceId != 0 && strings.TrimSpace(s.Name) != "" {
			sourceName[s.SourceId] = strings.TrimSpace(s.Name)
		}
	}
	return &lookups{extBySourceID, accountByType, catFolderID, sourceName}, nil
}

func importManga(ctx context.Context, q *sqlcgen.Queries, bm *mihonpb.BackupManga, lk *lookups, res *ImportResult) error {
	if bm == nil {
		res.MangaSkipped++
		res.Warnings = append(res.Warnings, "skipped an empty manga entry in the backup")
		return nil
	}

	var (
		media             sqlcgen.Medium
		source            sqlcgen.MediaSource
		restoreAddedDate  bool
		err               error
	)

	if bm.Source == localSourceID {
		ct, ok := localsource.ParseLocalExternalID(bm.Url)
		if !ok {
			res.MangaSkipped++
			res.Warnings = append(res.Warnings, fmt.Sprintf("skipped %q: local-source entry with an unrecognized URL", bm.Title))
			return nil
		}
		existing, lookupErr := q.GetLocalMediaByExternalID(ctx, bm.Url)
		switch {
		case lookupErr == sql.ErrNoRows:
			restoreAddedDate = true
		case lookupErr == nil:
			restoreAddedDate = !existing.AddedAt.Valid
		default:
			return fmt.Errorf("look up local backup entry %q: %w", bm.Title, lookupErr)
		}
		var err error
		media, err = upsertLocalMedia(ctx, q, ct, bm)
		if err != nil {
			return err
		}
		source, err = titles.EnsureLocalSource(ctx, q, media)
		if err != nil {
			return err
		}
		source, err = q.UpdateMediaSourceListing(ctx, sqlcgen.UpdateMediaSourceListingParams{
			ExtensionName: "Local",
			Title:         bm.Title,
			CoverUrl:      nullString(deref(bm.ThumbnailUrl)),
			Description:   nullString(deref(bm.Description)),
			Status:        nullString(mangaStatusFromInt[bm.Status]),
			Author:        nullString(deref(bm.Author)),
			Artist:        nullString(deref(bm.Artist)),
			ID:            source.ID,
		})
		if err != nil {
			return fmt.Errorf("update imported local source %q: %w", bm.Title, err)
		}
		if len(bm.Genre) > 0 {
			if err := titles.SetSourceGenres(ctx, q, source.ID, bm.Genre); err != nil {
				return err
			}
		}
		if err := titles.Resolve(ctx, q, media.ID); err != nil {
			return err
		}
		media, err = q.GetMedia(ctx, media.ID)
		if err != nil {
			return err
		}
	} else {
		matches := lk.extBySourceID[bm.Source]
		if len(matches) == 1 {
			ext := matches[0]
			// Preserve the behavior of the approved importer: reading from a known
			// disabled source enables it, but never installs or downloads its binary.
			// A disabled but installed source may be enabled for the import, matching
			// the approved Mihon restore behavior. Never enable an extension that is
			// present only as catalog metadata and has no installed binary.
			if ext.Installed && !ext.Enabled {
				if err := q.EnableExtension(ctx, ext.ID); err != nil {
					return err
				}
				// Do not mutate the setup lookup cache before this title transaction commits.
				// The next entry will safely repeat this idempotent update if this one rolls back.
			}
			var err error
			media, source, err = titles.ForSource(ctx, q, titles.Listing{
				Extension:   ext,
				ExternalID:  bm.Url,
				Title:       bm.Title,
				CoverURL:    deref(bm.ThumbnailUrl),
				Description: deref(bm.Description),
				Status:      mangaStatusFromInt[bm.Status],
				Author:      deref(bm.Author),
				Artist:      deref(bm.Artist),
				Genres:      bm.Genre,
				WithDetails: true,
			})
			if err != nil {
				return err
			}
			restoreAddedDate = !media.AddedAt.Valid
		} else {
			sourceName := lk.sourceName[bm.Source]
			if sourceName == "" {
				sourceName = fmt.Sprintf("Unavailable source #%d", bm.Source)
			}

			existingSourceCount, countErr := q.CountImportedUnavailableSources(ctx, sqlcgen.CountImportedUnavailableSourcesParams{
				LegacySourceID: bm.Source,
				ExternalID:     bm.Url,
			})
			if countErr != nil {
				return fmt.Errorf("count preserved Mihon sources %d/%s: %w", bm.Source, bm.Url, countErr)
			}
			if existingSourceCount > 1 {
				return fmt.Errorf("cannot import %q: Mihon Source ID %d and external ID %q match %d persisted source records; provenance is ambiguous",
					bm.Title, bm.Source, bm.Url, existingSourceCount)
			}

			unavailable, lookupErr := q.GetImportedUnavailableSource(ctx, sqlcgen.GetImportedUnavailableSourceParams{
				LegacySourceID: bm.Source,
				ExternalID:    bm.Url,
			})
			switch {
			case lookupErr == nil:
				media, err = q.GetMedia(ctx, unavailable.MediaID)
				if err != nil {
					return err
				}
				source = sqlcgen.MediaSource{ID: unavailable.ID, MediaID: unavailable.MediaID}
				restoreAddedDate = !media.AddedAt.Valid
			case lookupErr == sql.ErrNoRows:
				syncKey := fmt.Sprintf("mihon-source:%d\x1f%s", bm.Source, bm.Url)
				mediaID, mediaErr := q.GetImportedUnavailableMediaIDBySyncKey(ctx, syncKey)
				switch {
				case mediaErr == nil:
					media, err = q.GetMedia(ctx, mediaID)
					if err != nil {
						return err
					}
					restoreAddedDate = !media.AddedAt.Valid
				case mediaErr == sql.ErrNoRows:
					media, err = q.InsertSourceMedia(ctx, sqlcgen.InsertSourceMediaParams{
						ExtensionName: sourceName,
						ExternalID:    bm.Url,
						ContentType:   "manga",
						Title:         bm.Title,
						CoverPath:     nullString(deref(bm.ThumbnailUrl)),
						Status:        nullString(mangaStatusFromInt[bm.Status]),
						Author:        nullString(deref(bm.Author)),
						Artist:        nullString(deref(bm.Artist)),
						WithDetails:   true,
						SyncKey:       sql.NullString{String: syncKey, Valid: true},
					})
					if err != nil {
						return fmt.Errorf("preserve unavailable Mihon title %q: %w", bm.Title, err)
					}
					restoreAddedDate = true
				default:
					return fmt.Errorf("look up unavailable Mihon title %q: %w", bm.Title, mediaErr)
				}

				createdSource, err := q.CreateImportedUnavailableSource(ctx, sqlcgen.CreateImportedUnavailableSourceParams{
					MediaID:        media.ID,
					ExtensionName:  sourceName,
					ExternalID:     bm.Url,
					Title:          bm.Title,
					CoverUrl:       nullString(deref(bm.ThumbnailUrl)),
					Description:    nullString(deref(bm.Description)),
					Status:         nullString(mangaStatusFromInt[bm.Status]),
					Author:         nullString(deref(bm.Author)),
					Artist:         nullString(deref(bm.Artist)),
					LegacySourceID: bm.Source,
				})
				if err != nil {
					return fmt.Errorf("preserve source identity for %q: %w", bm.Title, err)
				}
				source = sqlcgen.MediaSource{ID: createdSource.ID, MediaID: createdSource.MediaID}
			default:
				return fmt.Errorf("look up preserved Mihon source %d/%s: %w", bm.Source, bm.Url, lookupErr)
			}

			// Keep the title row's shared fields current, but leave its description untouched:
			// source descriptions are stored per MediaSource and metadata-provider enrichment
			// on media.description must not be overwritten by a Mihon backup.
			media, err = q.UpdateMediaBare(ctx, sqlcgen.UpdateMediaBareParams{
				Title: bm.Title, CoverPath: nullString(deref(bm.ThumbnailUrl)), ID: media.ID,
			})
			if err != nil {
				return err
			}
			source, err = q.UpdateMediaSourceListing(ctx, sqlcgen.UpdateMediaSourceListingParams{
				ExtensionName: sourceName,
				Title:         bm.Title,
				CoverUrl:      nullString(deref(bm.ThumbnailUrl)),
				Description:   nullString(deref(bm.Description)),
				Status:        nullString(mangaStatusFromInt[bm.Status]),
				Author:        nullString(deref(bm.Author)),
				Artist:        nullString(deref(bm.Artist)),
				ID:            source.ID,
			})
			if err != nil {
				return fmt.Errorf("update preserved Mihon source %d/%s: %w", bm.Source, bm.Url, err)
			}
			if len(bm.Genre) > 0 {
				if err := titles.SetSourceGenres(ctx, q, source.ID, bm.Genre); err != nil {
					return err
				}
			}
			if err := titles.Resolve(ctx, q, media.ID); err != nil {
				return err
			}
			media, err = q.GetMedia(ctx, media.ID)
			if err != nil {
				return err
			}
			if len(matches) > 1 {
				res.Warnings = append(res.Warnings, fmt.Sprintf(
					"preserved %q without assigning a source: Mihon Source ID %d is ambiguous across %d known extensions",
					bm.Title, bm.Source, len(matches),
				))
			} else {
				res.Warnings = append(res.Warnings, fmt.Sprintf(
					"preserved %q with unavailable source %q (legacy Source ID %d); it can be linked when that source returns",
					bm.Title, sourceName, bm.Source,
				))
			}
		}
	}

	if _, err := q.AddMediaToLibrary(ctx, media.ID); err != nil {
		return err
	}
	if bm.DateAdded > 0 && restoreAddedDate {
		if err := q.UpdateImportedMediaDateAdded(ctx, sqlcgen.UpdateImportedMediaDateAddedParams{
			DateAdded: time.UnixMilli(bm.DateAdded),
			ID:        media.ID,
		}); err != nil {
			return err
		}
	}

	for _, catIdx := range bm.Categories {
		folderID, ok := lk.catFolderID[catIdx]
		if !ok {
			continue
		}
		if err := q.AddMediaToFolder(ctx, sqlcgen.AddMediaToFolderParams{MediaID: media.ID, FolderID: folderID}); err != nil {
			return err
		}
	}

	chapterByURL := make(map[string]int64, len(bm.Chapters))
	for _, bc := range bm.Chapters {
		if bc == nil {
			continue
		}
		ch, err := q.CreateChapter(ctx, sqlcgen.CreateChapterParams{
			MediaID:     media.ID,
			SourceID:    source.ID,
			ExternalID:  bc.Url,
			Title:       nullString(bc.Name),
			Number:      sql.NullFloat64{Float64: chapternum.Resolve(float64(bc.ChapterNumber), bc.Name), Valid: true},
			UploadedAt:  sql.NullInt64{Int64: bc.DateUpload / 1000, Valid: bc.DateUpload > 0},
			SourceOrder: sql.NullInt64{Int64: bc.SourceOrder, Valid: true},
			Scanlator:   deref(bc.Scanlator),
		})
		if err != nil {
			return err
		}
		chapterByURL[bc.Url] = ch.ID
		if bc.DateFetch > 0 {
			if err := q.SetChapterFetchedAt(ctx, sqlcgen.SetChapterFetchedAtParams{
				DateFetchedAt: bc.DateFetch,
				ID:            ch.ID,
			}); err != nil {
				return err
			}
		}
		if bc.Bookmark {
			if _, err := q.SetChapterBookmarked(ctx, sqlcgen.SetChapterBookmarkedParams{
				Bookmarked: true, ID: ch.ID, MediaID: media.ID,
			}); err != nil {
				return err
			}
		}
		if bc.Read {
			if _, err := q.UpsertReadingProgress(ctx, sqlcgen.UpsertReadingProgressParams{
				MediaID: media.ID, ChapterID: ch.ID, Progress: 1, Completed: true,
			}); err != nil {
				return err
			}
		} else if bc.LastPageRead > 0 {
			if _, err := q.RecordReadingProgress(ctx, sqlcgen.RecordReadingProgressParams{
				MediaID: media.ID, ChapterID: ch.ID, Progress: 0, Completed: false,
			}); err != nil {
				return err
			}
			// Mihon counts pages from 0, while Moku resumes from page 1.
			if err := q.SetReadingPage(ctx, sqlcgen.SetReadingPageParams{
				ChapterID: ch.ID, Page: bc.LastPageRead + 1,
			}); err != nil {
				return err
			}
		}
	}

	for _, bh := range bm.History {
		if bh == nil {
			continue
		}
		chapterID, ok := chapterByURL[bh.Url]
		if !ok || bh.LastRead <= 0 {
			continue
		}
		if err := q.ImportChapterHistory(ctx, sqlcgen.ImportChapterHistoryParams{
			ID:         fmt.Sprintf("mihon-%d-%d", chapterID, bh.LastRead),
			MediaID:    media.ID,
			ChapterID:  sql.NullInt64{Int64: chapterID, Valid: true},
			StartedAt:  bh.LastRead - max(int64(0), bh.ReadDuration),
			EndedAt:    bh.LastRead,
			DurationMs: max(int64(0), bh.ReadDuration),
		}); err != nil {
			return err
		}
		if err := q.SetReadingProgressTime(ctx, sqlcgen.SetReadingProgressTimeParams{
			ReadAtMs: bh.LastRead, ChapterID: chapterID,
		}); err != nil {
			return err
		}
	}

	for _, bt := range bm.Tracking {
		if bt == nil {
			continue
		}
		trackerType, ok := trackerKeyForSyncID(bt.SyncId)
		if !ok {
			continue
		}
		acct, ok := lk.accountByType[trackerType]
		if !ok {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%q: not logged into %s, tracking skipped", bm.Title, trackerType))
			continue
		}
		remoteID := ""
		switch {
		case bt.MediaId != 0:
			remoteID = strconv.FormatInt(bt.MediaId, 10)
		case bt.MediaIdInt != 0:
			remoteID = strconv.FormatInt(int64(bt.MediaIdInt), 10)
		}
		if remoteID == "" {
			continue
		}
		if _, err := q.UpsertTrackerLink(ctx, sqlcgen.UpsertTrackerLinkParams{
			MediaID:           media.ID,
			TrackerAccountID:  acct.ID,
			ExternalTrackerID: remoteID,
			LibraryID:         nullString(strconv.FormatInt(bt.LibraryId, 10)),
			TrackerTitle:      bt.Title,
			RemoteUrl:         bt.TrackingUrl,
			Status:            int64(bt.Status),
			LastChapterRead:   float64(bt.LastChapterRead),
			TotalChapters:     int64(bt.TotalChapters),
			Score:             float64(bt.Score),
			Private:           b2i(bt.Private),
			SyncProgress:      true,
		}); err != nil {
			return err
		}
		res.TrackingImported++
	}

	res.MangaImported++
	return nil
}

// NULL extension_id never conflicts in SQLite, so local rows are deduped by external_id.
func upsertLocalMedia(ctx context.Context, q *sqlcgen.Queries, contentType string, bm *mihonpb.BackupManga) (sqlcgen.Medium, error) {
	existing, err := q.GetLocalMediaByExternalID(ctx, bm.Url)
	if err == sql.ErrNoRows {
		existing, err = q.CreateLocalMedia(ctx, sqlcgen.CreateLocalMediaParams{
			ExternalID: bm.Url, ContentType: contentType, Title: bm.Title,
		})
	}
	if err != nil {
		return sqlcgen.Medium{}, err
	}
	return q.UpdateMediaBare(ctx, sqlcgen.UpdateMediaBareParams{
		Title: bm.Title, CoverPath: nullString(deref(bm.ThumbnailUrl)), ID: existing.ID,
	})
}
