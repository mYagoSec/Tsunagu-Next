package backup

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"tsunagu/backend/internal/backup/mihonpb"
	"tsunagu/backend/internal/db/sqlcgen"
	"tsunagu/backend/internal/titles"
	"tsunagu/backend/internal/tracker"
)

// Keyed by titles.Status spellings; Mihon's "publishing finished" is stored as completed.
var mangaStatusToInt = map[string]int32{
	"ongoing":   1,
	"completed": 2,
	"licensed":  3,
	"cancelled": 5,
	"hiatus":    6,
}

var mangaStatusFromInt = map[int32]string{
	1: "Ongoing",
	2: "Completed",
	3: "Licensed",
	4: "Completed",
	5: "Cancelled",
	6: "Hiatus",
}

// Mihon's own tracker IDs; a tracker missing here is left out of backups.
var trackerKeyToSyncID = map[string]int32{
	tracker.MALKey:     1,
	tracker.AniListKey: 2,
}

func trackerKeyForSyncID(id int32) (string, bool) {
	for key, v := range trackerKeyToSyncID {
		if v == id {
			return key, true
		}
	}
	return "", false
}

func statusToInt(status string) int32 {
	return mangaStatusToInt[strings.ToLower(titles.Status(status))]
}

func Export(ctx context.Context, q *sqlcgen.Queries) (*mihonpb.Backup, error) {
	mediaList, err := q.ListLibraryMediaForExport(ctx)
	if err != nil {
		return nil, err
	}

	accounts, err := q.ListTrackerAccounts(ctx)
	if err != nil {
		return nil, err
	}
	accountTypeByID := make(map[int64]string, len(accounts))
	for _, a := range accounts {
		accountTypeByID[a.ID] = a.TrackerType
	}

	mediaIDs := make([]int64, len(mediaList))
	for i, m := range mediaList {
		mediaIDs[i] = m.ID
	}
	// Use the active MediaSource, not media.extension_id: imported unavailable
	// sources intentionally have no installed extension row but retain legacy_source_id.
	sourceRows, err := q.ListMediaSourcesForBackup(ctx, mediaIDs)
	if err != nil {
		return nil, err
	}
	sourcesByMedia := make(map[int64][]sqlcgen.ListMediaSourcesForBackupRow, len(mediaList))
	extIDSet := make(map[int64]struct{})
	for _, source := range sourceRows {
		sourcesByMedia[source.MediaID] = append(sourcesByMedia[source.MediaID], source)
		if source.ExtensionID.Valid {
			extIDSet[source.ExtensionID.Int64] = struct{}{}
		}
	}
	extIDs := make([]int64, 0, len(extIDSet))
	for id := range extIDSet {
		extIDs = append(extIDs, id)
	}
	extensions, err := q.GetExtensionsByIDs(ctx, extIDs)
	if err != nil {
		return nil, err
	}
	extByID := make(map[int64]sqlcgen.Extension, len(extensions))
	sourceIDSeen := make(map[int64]string)
	for _, e := range extensions {
		extByID[e.ID] = e
	}

	folders, err := q.ListFolders(ctx)
	if err != nil {
		return nil, err
	}
	categoryIndexByFolderID := make(map[int64]int64)
	var categories []*mihonpb.BackupCategory
	for _, f := range folders {
		if f.Kind != "custom" {
			continue
		}
		idx := int64(len(categories))
		categoryIndexByFolderID[f.ID] = idx
		categories = append(categories, &mihonpb.BackupCategory{Name: f.Name, Order: idx, Id: idx})
	}
	folderRows, err := q.ListFoldersByMediaIDs(ctx, mediaIDs)
	if err != nil {
		return nil, err
	}
	foldersByMedia := make(map[int64][]int64)
	for _, row := range folderRows {
		if idx, ok := categoryIndexByFolderID[row.ID]; ok {
			foldersByMedia[row.MediaID] = append(foldersByMedia[row.MediaID], idx)
		}
	}

	sourceIDs := make([]int64, 0, len(sourceRows))
	for _, source := range sourceRows {
		sourceIDs = append(sourceIDs, source.ID)
	}
	sourceGenreRows, err := q.ListSourceGenresByIDs(ctx, sourceIDs)
	if err != nil {
		return nil, err
	}
	genresBySource := make(map[int64][]string)
	for _, row := range sourceGenreRows {
		genresBySource[row.SourceID] = append(genresBySource[row.SourceID], row.Name)
	}

	trackerLinks, err := q.ListTrackerLinksByMediaIDs(ctx, mediaIDs)
	if err != nil {
		return nil, err
	}
	trackingByMedia := make(map[int64][]sqlcgen.TrackerLink)
	for _, l := range trackerLinks {
		trackingByMedia[l.MediaID] = append(trackingByMedia[l.MediaID], l)
	}

	backupManga := make([]*mihonpb.BackupManga, 0, len(mediaList))
	for _, m := range mediaList {
		mediaSources := sourcesByMedia[m.ID]
		if len(mediaSources) == 0 {
			return nil, fmt.Errorf("cannot export %q (media %d): no MediaSource identity exists", m.Title, m.ID)
		}
		activeSource := mediaSources[0]
		var sourceID int64
		sourceName := activeSource.ExtensionName
		switch activeSource.Kind {
		case "local":
			sourceID = 0
		case "extension":
			if activeSource.ExtensionID.Valid {
				if ext, ok := extByID[activeSource.ExtensionID.Int64]; ok && ext.SourceID != 0 {
					sourceID = ext.SourceID
					if ext.Name != "" {
						sourceName = ext.Name
					}
				}
			}
			// An unavailable extension has no extension_id. Reuse the exact numeric
			// Mihon Source ID retained at import; never silently convert it to Local (0).
			if sourceID == 0 && activeSource.LegacySourceID.Valid && activeSource.LegacySourceID.Int64 != 0 {
				sourceID = activeSource.LegacySourceID.Int64
			}
			if sourceID == 0 {
				return nil, fmt.Errorf("cannot export %q (media %d, source %d): extension has no current or retained Mihon Source ID",
					m.Title, m.ID, activeSource.ID)
			}
			if sourceName == "" {
				sourceName = fmt.Sprintf("Unavailable source #%d", sourceID)
			}
			sourceIDSeen[sourceID] = sourceName
		default:
			return nil, fmt.Errorf("cannot export %q (media %d): unsupported MediaSource kind %q",
				m.Title, m.ID, activeSource.Kind)
		}

		// A Mihon entry has one source; other sources' read state is mirrored onto it.
		chapters, err := q.ListChaptersBySource(ctx, activeSource.ID)
		if err != nil {
			return nil, err
		}
		chapterIDs := make([]int64, len(chapters))
		for i, c := range chapters {
			chapterIDs[i] = c.ID
		}
		var progress []sqlcgen.ReadingProgress
		if len(chapterIDs) > 0 {
			if progress, err = q.ListReadingProgressByChapterIDs(ctx, chapterIDs); err != nil {
				return nil, err
			}
		}
		progressByChapter := make(map[int64]sqlcgen.ReadingProgress, len(progress))
		for _, p := range progress {
			progressByChapter[p.ChapterID] = p
		}
		var fetchRows []sqlcgen.ListChapterFetchDatesByIDsRow
		if len(chapterIDs) > 0 {
			if fetchRows, err = q.ListChapterFetchDatesByIDs(ctx, chapterIDs); err != nil {
				return nil, err
			}
		}
		fetchByChapter := make(map[int64]int64, len(fetchRows))
		for _, fetched := range fetchRows {
			if fetched.DateFetchedAt.Valid {
				fetchByChapter[fetched.ID] = fetched.DateFetchedAt.Int64
			}
		}
		var pages []sqlcgen.ReadingPage
		if len(chapterIDs) > 0 {
			if pages, err = q.ListReadingPagesByChapterIDs(ctx, chapterIDs); err != nil {
				return nil, err
			}
		}
		pageByChapter := make(map[int64]int64, len(pages))
		for _, p := range pages {
			pageByChapter[p.ChapterID] = p.Page
		}
		urlByChapter := make(map[int64]string, len(chapters))

		bkChapters := make([]*mihonpb.BackupChapter, 0, len(chapters))
		for _, c := range chapters {
			bc := &mihonpb.BackupChapter{
				Url:           c.ExternalID,
				Name:          c.Title.String,
				ChapterNumber: float32(c.Number.Float64),
				SourceOrder:   c.SourceOrder.Int64,
				DateUpload:    c.UploadedAt.Int64 * 1000,
				DateFetch:     fetchByChapter[c.ID],
			}
			if c.Scanlator != "" {
				bc.Scanlator = &c.Scanlator
			}
			if p, ok := progressByChapter[c.ID]; ok {
				bc.Read = p.Completed
			}
			if page := pageByChapter[c.ID]; page > 0 && !bc.Read {
				bc.LastPageRead = page - 1
			}
			urlByChapter[c.ID] = c.ExternalID
			bc.Bookmark = c.Bookmarked
			bkChapters = append(bkChapters, bc)
		}

		historyRows, err := q.ListChapterHistoryByMedia(ctx, m.ID)
		if err != nil {
			return nil, err
		}
		var history []*mihonpb.BackupHistory
		for _, h := range historyRows {
			if url, ok := urlByChapter[h.ChapterID.Int64]; ok {
				history = append(history, &mihonpb.BackupHistory{Url: url, LastRead: h.LastRead, ReadDuration: h.ReadDuration})
			}
		}

		var tracking []*mihonpb.BackupTracking
		for _, l := range trackingByMedia[m.ID] {
			trackerType := accountTypeByID[l.TrackerAccountID]
			syncID, ok := trackerKeyToSyncID[trackerType]
			if !ok {
				continue
			}
			remoteID, _ := strconv.ParseInt(l.ExternalTrackerID, 10, 64)
			libID, _ := strconv.ParseInt(l.LibraryID.String, 10, 64)
			tracking = append(tracking, &mihonpb.BackupTracking{
				SyncId:          syncID,
				MediaId:         remoteID,
				LibraryId:       libID,
				TrackingUrl:     l.RemoteUrl,
				Title:           l.TrackerTitle,
				LastChapterRead: float32(l.LastChapterRead),
				TotalChapters:   int32(l.TotalChapters),
				Score:           float32(l.Score),
				Status:          int32(l.Status),
				Private:         l.Private != 0,
			})
		}

		exportTitle := activeSource.Title
		if exportTitle == "" {
			exportTitle = m.Title
		}
		bm := &mihonpb.BackupManga{
			Source:      sourceID,
			Url:         activeSource.ExternalID,
			Title:       exportTitle,
			Genre:       genresBySource[activeSource.ID],
			Status:      statusToInt(activeSource.Status.String),
			Chapters:    bkChapters,
			Categories:  foldersByMedia[m.ID],
			Tracking:    tracking,
			History:     history,
			Favorite:    true,
			Initialized: m.DetailsFetchedAt.Valid,
		}
		if activeSource.Artist.Valid && activeSource.Artist.String != "" {
			bm.Artist = &activeSource.Artist.String
		}
		if activeSource.Author.Valid && activeSource.Author.String != "" {
			bm.Author = &activeSource.Author.String
		}
		if activeSource.Description.Valid && activeSource.Description.String != "" {
			bm.Description = &activeSource.Description.String
		}
		if activeSource.CoverUrl.Valid && activeSource.CoverUrl.String != "" {
			cover := activeSource.CoverUrl.String
			bm.ThumbnailUrl = &cover
		}
		if m.AddedAt.Valid {
			bm.DateAdded = m.AddedAt.Time.UnixMilli()
		}
		backupManga = append(backupManga, bm)
	}

	sources := make([]*mihonpb.BackupSource, 0, len(sourceIDSeen))
	for id, name := range sourceIDSeen {
		if id == 0 {
			continue
		}
		sources = append(sources, &mihonpb.BackupSource{Name: name, SourceId: id})
	}

	return &mihonpb.Backup{
		Manga:      backupManga,
		Categories: categories,
		Sources:    sources,
	}, nil
}

