package backup_test

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tsunagu/backend/internal/backup"
	"tsunagu/backend/internal/backup/mihonpb"
	tdb "tsunagu/backend/internal/db"
	"tsunagu/backend/internal/db/sqlcgen"
	"tsunagu/backend/internal/titles"
)

// Local backup metadata is source-specific and must not erase provider enrichment.
func TestImportLocalEntryPreservesProviderEnrichment(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "local-provider.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	q := sqlcgen.New(conn)

	const externalID = "local:manga/local-work"
	const providerDescription = "Provider-enriched local synopsis"
	backupDescription := "Description from the Mihon local-source backup"
	media, err := q.CreateLocalMedia(ctx, sqlcgen.CreateLocalMediaParams{
		ExternalID: externalID, ContentType: "manga", Title: "Original local title",
	})
	if err != nil {
		t.Fatal(err)
	}
	source, err := titles.EnsureLocalSource(ctx, q, media)
	if err != nil {
		t.Fatal(err)
	}
	if err := titles.SetProviderOrder(ctx, q, []string{"anilist"}); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertMetadataRecord(ctx, sqlcgen.UpsertMetadataRecordParams{
		MediaID: media.ID, Provider: "anilist",
		Description: sql.NullString{String: providerDescription, Valid: true},
		Authors: sql.NullString{String: "Provider Author", Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
	for _, tag := range []sqlcgen.AddMetadataTagParams{
		{Name: "Drama", Role: titles.RoleGenre, Weight: 100},
		{Name: "Food", Role: titles.RoleTag, Weight: 90},
	} {
		tag.MediaID, tag.Provider = media.ID, "anilist"
		if err := q.AddMetadataTag(ctx, tag); err != nil {
			t.Fatal(err)
		}
	}
	if err := titles.Resolve(ctx, q, media.ID); err != nil {
		t.Fatal(err)
	}

	b := &mihonpb.Backup{Manga: []*mihonpb.BackupManga{{
		Source: 0, Url: externalID, Title: "Restored local title",
		Description: &backupDescription, Genre: []string{"Adventure"},
	}}}
	res, err := backup.ImportDB(ctx, conn, b)
	if err != nil {
		t.Fatal(err)
	}
	if res.MangaImported != 1 || res.MangaSkipped != 0 {
		t.Fatalf("local import result = %+v", res)
	}

	var sharedDescription, sourceDescription, providerAuthor string
	if err := conn.QueryRow(`SELECT description, author FROM media WHERE id = ?`, media.ID).
		Scan(&sharedDescription, &providerAuthor); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(`SELECT description FROM media_sources WHERE id = ?`, source.ID).Scan(&sourceDescription); err != nil {
		t.Fatal(err)
	}
	if sharedDescription != providerDescription || sourceDescription != backupDescription ||
		providerAuthor != "Provider Author" {
		t.Fatalf("local provider/source metadata lost: shared=%q source=%q author=%q",
			sharedDescription, sourceDescription, providerAuthor)
	}
	var tags, genres int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media_tags mt JOIN tags t ON t.id = mt.tag_id
		WHERE mt.media_id = ? AND t.name = 'Cooking'`, media.ID).Scan(&tags); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(`SELECT COUNT(DISTINCT g.name) FROM media_genres mg JOIN genres g ON g.id = mg.genre_id
		WHERE mg.media_id = ? AND g.name IN ('Adventure', 'Drama')`, media.ID).Scan(&genres); err != nil {
		t.Fatal(err)
	}
	if tags != 1 || genres != 2 {
		t.Fatalf("local provider and source genres/tags were not merged: genres=%d tags=%d", genres, tags)
	}
}

// A dropped request must not leave titles half imported.
func TestImportDBInBatches(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	q := sqlcgen.New(conn)
	mustCreateExtension(t, q, "com.example.test", 42)

	b := &mihonpb.Backup{Categories: []*mihonpb.BackupCategory{{Name: "Reading"}}}
	const titles = 60 // more than two batches
	for i := 0; i < titles; i++ {
		b.Manga = append(b.Manga, &mihonpb.BackupManga{
			Source:     42,
			Url:        fmt.Sprintf("/manga/%d", i),
			Title:      fmt.Sprintf("Title %d", i),
			Categories: []int64{0},
			Chapters: []*mihonpb.BackupChapter{
				{Url: fmt.Sprintf("/c/%d/1", i), Name: "One", ChapterNumber: 1, Read: true},
				{Url: fmt.Sprintf("/c/%d/2", i), Name: "Two", ChapterNumber: 2},
			},
		})
	}
	b.Manga = append(b.Manga, &mihonpb.BackupManga{Source: 999, Url: "/x", Title: "Elsewhere"})
	b.Sources = []*mihonpb.BackupSource{{Name: "Elsewhere Scans (EN)", SourceId: 999}}

	res, err := backup.ImportDB(ctx, conn, b)
	if err != nil {
		t.Fatal(err)
	}
	if res.MangaImported != titles+1 || res.MangaSkipped != 0 || res.CategoriesImported != 1 || len(res.Warnings) != 1 {
		t.Fatalf("result = %+v", res)
	}
	if !strings.Contains(res.Warnings[0], "Elsewhere Scans (EN)") {
		t.Fatalf("warning %q doesn't name the missing source", res.Warnings[0])
	}
	if !strings.Contains(res.Warnings[0], "preserved") {
		t.Fatalf("warning %q doesn't say the entry was preserved", res.Warnings[0])
	}
	var chapters, read int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM chapters`).Scan(&chapters); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(`SELECT COUNT(*) FROM reading_progress WHERE completed = 1`).Scan(&read); err != nil {
		t.Fatal(err)
	}
	if chapters != 2*titles || read != titles {
		t.Fatalf("chapters = %d, read = %d; want %d, %d", chapters, read, 2*titles, titles)
	}

	again, err := backup.ImportDB(ctx, conn, b)
	if err != nil || again.MangaImported != titles+1 || again.MangaSkipped != 0 || again.CategoriesImported != 0 {
		t.Fatalf("second import = %+v, %v", again, err)
	}
	var mediaCount int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media`).Scan(&mediaCount); err != nil {
		t.Fatal(err)
	}
	if mediaCount != titles+1 {
		t.Fatalf("media count after re-import = %d, want %d", mediaCount, titles+1)
	}
}


// A failed title is rolled back by itself while later entries still import.
func TestImportDBContinuesAfterTitleFailure(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "isolated-import.db"))
	if err != nil { t.Fatal(err) }
	defer conn.Close()
	q := sqlcgen.New(conn)
	mustCreateExtension(t, q, "com.example.isolated", 4242)

	if _, err := conn.Exec(`CREATE TRIGGER fail_one_import_title
		BEFORE INSERT ON media WHEN NEW.title = 'Broken import'
		BEGIN SELECT RAISE(ABORT, 'simulated single-title failure'); END;`); err != nil {
		t.Fatal(err)
	}

	b := &mihonpb.Backup{Manga: []*mihonpb.BackupManga{
		{Source: 4242, Url: "/good-before", Title: "Good before"},
		{Source: 4242, Url: "/broken", Title: "Broken import", Chapters: []*mihonpb.BackupChapter{
			{Url: "/broken/chapter-1", Name: "Chapter 1", ChapterNumber: 1},
		}},
		{Source: 4242, Url: "/good-after", Title: "Good after"},
	}}
	res, err := backup.ImportDB(ctx, conn, b)
	if err != nil { t.Fatal(err) }
	if res.MangaImported != 2 || res.MangaSkipped != 1 || len(res.Warnings) != 1 ||
		!strings.Contains(res.Warnings[0], "Broken import") ||
		!strings.Contains(res.Warnings[0], "simulated single-title failure") {
		t.Fatalf("isolated import result = %+v", res)
	}

	var count int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media WHERE title IN ('Good before', 'Good after')`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 { t.Fatalf("successful neighbouring titles = %d, want 2", count) }
	var bad int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media WHERE title = 'Broken import'`).Scan(&bad); err != nil {
		t.Fatal(err)
	}
	if bad != 0 { t.Fatalf("failed title left %d partial media rows", bad) }
	var chapters int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM chapters WHERE external_id = '/broken/chapter-1'`).Scan(&chapters); err != nil {
		t.Fatal(err)
	}
	if chapters != 0 { t.Fatalf("failed title left %d partial chapters", chapters) }
}


func TestPreviewImportReconcilesEntriesWithoutMutatingDatabase(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "preview.db"))
	if err != nil { t.Fatal(err) }
	defer conn.Close()
	q := sqlcgen.New(conn)
	mustCreateExtension(t, q, "com.example.preview", 4200)
	mustCreateExtension(t, q, "com.example.ambiguous-a", 7770)
	mustCreateExtension(t, q, "com.example.ambiguous-b", 7770)

	seed := &mihonpb.Backup{Manga: []*mihonpb.BackupManga{{
		Source: 4200, Url: "/already-here", Title: "Already here",
	}}}
	if _, err := backup.ImportDB(ctx, conn, seed); err != nil { t.Fatal(err) }

	var beforeMedia, beforeFolders int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media`).Scan(&beforeMedia); err != nil { t.Fatal(err) }
	if err := conn.QueryRow(`SELECT COUNT(*) FROM folders`).Scan(&beforeFolders); err != nil { t.Fatal(err) }

	b := &mihonpb.Backup{
		Sources: []*mihonpb.BackupSource{{Name: "Unavailable scans (PT-BR)", SourceId: 9900}},
		Categories: []*mihonpb.BackupCategory{
			{Name: "Preview-only folder"},
			{Name: "Preview-only folder"},
		},
		Manga: []*mihonpb.BackupManga{
			{Source: 4200, Url: "/already-here", Title: "Already here"},
			{Source: 4200, Url: "/new-title", Title: "New title"},
			{Source: 9900, Url: "/offline-title", Title: "Offline title"},
			{Source: 7770, Url: "/ambiguous-title", Title: "Ambiguous title"},
			{Source: 0, Url: "/not-a-local-source", Title: "Invalid local title"},
			{Source: 4200, Url: "/new-title", Title: "Duplicate new title"},
			nil,
		},
	}
	preview, err := backup.PreviewImport(ctx, conn, b)
	if err != nil { t.Fatal(err) }
	if preview.TotalEntries != 7 || preview.InvalidEntries != 1 || preview.ExistingEntries != 1 || preview.NewEntries != 3 ||
		preview.ConflictEntries != 1 || preview.UnassociableEntries != 1 ||
		preview.SourceResolvedEntries != 2 || preview.SourceUnavailableEntries != 1 ||
		preview.SourceAmbiguousEntries != 1 || preview.CategoriesToCreate != 1 {
		t.Fatalf("preview totals = %+v", preview)
	}
	if preview.Items[2].SourceStatus != "unavailable" || preview.Items[2].SourceName != "Unavailable scans (PT-BR)" {
		t.Fatalf("unavailable Source was not identified: %+v", preview.Items[2])
	}
	if preview.Items[3].SourceStatus != "ambiguous" {
		t.Fatalf("ambiguous Source was not identified: %+v", preview.Items[3])
	}
	if preview.Items[4].Status != "unassociable" {
		t.Fatalf("invalid local entry status = %+v", preview.Items[4])
	}
	if preview.Items[5].Status != "conflict" {
		t.Fatalf("duplicate in-file identity status = %+v", preview.Items[5])
	}
	if preview.Items[6].Status != "invalid" || preview.Items[6].SourceStatus != "" {
		t.Fatalf("empty backup entry status = %+v", preview.Items[6])
	}

	var afterMedia, afterFolders int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media`).Scan(&afterMedia); err != nil { t.Fatal(err) }
	if err := conn.QueryRow(`SELECT COUNT(*) FROM folders`).Scan(&afterFolders); err != nil { t.Fatal(err) }
	if afterMedia != beforeMedia || afterFolders != beforeFolders {
		t.Fatalf("preview mutated the database: media %d->%d, folders %d->%d", beforeMedia, afterMedia, beforeFolders, afterFolders)
	}
}


func TestImportDBFailedFirstEntryDoesNotCacheSourceEnabled(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "failed-first-entry.db"))
	if err != nil { t.Fatal(err) }
	defer conn.Close()
	q := sqlcgen.New(conn)
	mustCreateExtension(t, q, "com.example.first-failure", 5252)

	if _, err := conn.Exec(`CREATE TRIGGER fail_first_import_title
		BEFORE INSERT ON media WHEN NEW.title = 'Broken first'
		BEGIN SELECT RAISE(ABORT, 'simulated first-title failure'); END;`); err != nil {
		t.Fatal(err)
	}
	b := &mihonpb.Backup{Manga: []*mihonpb.BackupManga{
		{Source: 5252, Url: "/broken-first", Title: "Broken first"},
		{Source: 5252, Url: "/good-second", Title: "Good second"},
	}}
	res, err := backup.ImportDB(ctx, conn, b)
	if err != nil { t.Fatal(err) }
	if res.MangaImported != 1 || res.MangaSkipped != 1 {
		t.Fatalf("first-failure import result = %+v", res)
	}
	var enabled bool
	if err := conn.QueryRow(`SELECT enabled FROM extensions WHERE package_name = 'com.example.first-failure'`).Scan(&enabled); err != nil {
		t.Fatal(err)
	}
	if !enabled {
		t.Fatal("the successful title after the rolled-back entry did not enable its installed Source")
	}
}


func TestImportDBSkipsDuplicateAndUnassociableBackupEntries(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "duplicate-preview-import.db"))
	if err != nil { t.Fatal(err) }
	defer conn.Close()
	q := sqlcgen.New(conn)
	mustCreateExtension(t, q, "com.example.duplicate-preview", 6262)

	b := &mihonpb.Backup{Manga: []*mihonpb.BackupManga{
		{Source: 6262, Url: "/same-title", Title: "Original entry"},
		{Source: 6262, Url: "/same-title", Title: "Duplicate entry"},
		{Source: 6262, Url: "", Title: "Missing external ID"},
	}}
	res, err := backup.ImportDB(ctx, conn, b)
	if err != nil { t.Fatal(err) }
	if res.MangaImported != 1 || res.MangaSkipped != 2 || len(res.Warnings) != 2 {
		t.Fatalf("duplicate/unassociable import result = %+v", res)
	}
	if !strings.Contains(res.Warnings[0], "duplicate Source identity") ||
		!strings.Contains(res.Warnings[1], "no external Source URL") {
		t.Fatalf("unexpected skip warnings: %+v", res.Warnings)
	}
	var count int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media`).Scan(&count); err != nil { t.Fatal(err) }
	if count != 1 {
		t.Fatalf("import created %d media rows for one valid Source identity, want 1", count)
	}
}


// Unavailable sources remain usable library records, and only an exact unique Source ID can relink them.
func TestImportPreservesUnavailableMihonEntryAndReattachesWhenSourceReturns(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "unavailable.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	q := sqlcgen.New(conn)

	const sourceID int64 = 999
	const dateAdded int64 = 1700000000000
	const dateFetched int64 = 1700000000123
	const lastRead int64 = 1700000000456
	description := "Description retained from Mihon"
	cover := "https://legacy.example/cover.jpg"
	author := "Legacy Author"
	artist := "Legacy Artist"
	b := &mihonpb.Backup{
		Sources: []*mihonpb.BackupSource{{Name: "XComic PT-BR", SourceId: sourceID}},
		Categories: []*mihonpb.BackupCategory{
			{Name: "Reading", Order: 7},
		},
		Manga: []*mihonpb.BackupManga{{
			Source:       sourceID,
			Url:          "/legacy/work",
			Title:        "Unavailable PT-BR entry",
			ThumbnailUrl: &cover,
			Description:  &description,
			Author:       &author,
			Artist:       &artist,
			Status:       2,
			Genre:        []string{"Action", "Adventure"},
			DateAdded:    dateAdded,
			Categories:   []int64{7},
			Chapters: []*mihonpb.BackupChapter{
				{Url: "/legacy/work/1", Name: "Chapter 1", ChapterNumber: 1, Read: true, Bookmark: true, DateUpload: 1699990000000, DateFetch: dateFetched},
				{Url: "/legacy/work/2", Name: "Chapter 2", ChapterNumber: 2, LastPageRead: 4, DateFetch: dateFetched + 1},
			},
			History: []*mihonpb.BackupHistory{
				{Url: "/legacy/work/1", LastRead: lastRead, ReadDuration: 60000},
			},
		}},
	}

	res, err := backup.ImportDB(ctx, conn, b)
	if err != nil {
		t.Fatal(err)
	}
	if res.MangaImported != 1 || res.MangaSkipped != 0 || len(res.Warnings) != 1 {
		t.Fatalf("import result = %+v", res)
	}

	var mediaID int64
	if err := conn.QueryRow(`SELECT m.id FROM media m
		JOIN media_sources s ON s.media_id = m.id
		WHERE s.legacy_source_id = ? AND s.external_id = ?`, sourceID, "/legacy/work").Scan(&mediaID); err != nil {
		t.Fatal(err)
	}
	var title string
	var coverValue, descriptionValue, authorValue, artistValue sql.NullString
	var addedAt sql.NullTime
	if err := conn.QueryRow(`SELECT title, cover_path, description, author, artist, added_at
		FROM media WHERE id = ?`, mediaID).
		Scan(&title, &coverValue, &descriptionValue, &authorValue, &artistValue, &addedAt); err != nil {
		t.Fatal(err)
	}
	if title != "Unavailable PT-BR entry" || coverValue.String != cover ||
		descriptionValue.Valid || authorValue.String != author ||
		artistValue.String != artist || !addedAt.Valid || addedAt.Time.UnixMilli() != dateAdded {
		t.Fatalf("restored media fields = %q, %+v, %+v, %+v, %+v, %+v", title, coverValue, descriptionValue, authorValue, artistValue, addedAt)
	}
	var legacyID sql.NullInt64
	var packageName, sourceName string
	var extensionID sql.NullInt64
	var sourceDescription sql.NullString
	var removed sql.NullTime
	if err := conn.QueryRow(`SELECT legacy_source_id, package_name, extension_name, extension_id, description, extension_removed_at
		FROM media_sources WHERE media_id = ?`, mediaID).
		Scan(&legacyID, &packageName, &sourceName, &extensionID, &sourceDescription, &removed); err != nil {
		t.Fatal(err)
	}
	if !legacyID.Valid || legacyID.Int64 != sourceID || packageName != "" ||
		sourceName != "XComic PT-BR" || extensionID.Valid || !removed.Valid ||
		sourceDescription.String != description {
		t.Fatalf("unavailable source = legacy:%+v package:%q name:%q ext:%+v description:%+v removed:%+v",
			legacyID, packageName, sourceName, extensionID, sourceDescription, removed)
	}

	var chapters, completed, bookmarks, history, genres, folders int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM chapters WHERE media_id = ?`, mediaID).Scan(&chapters); err != nil { t.Fatal(err) }
	if err := conn.QueryRow(`SELECT COUNT(*) FROM reading_progress WHERE media_id = ? AND completed = 1`, mediaID).Scan(&completed); err != nil { t.Fatal(err) }
	if err := conn.QueryRow(`SELECT COUNT(*) FROM chapters WHERE media_id = ? AND bookmarked = 1`, mediaID).Scan(&bookmarks); err != nil { t.Fatal(err) }
	if err := conn.QueryRow(`SELECT COUNT(*) FROM reading_sessions WHERE media_id = ?`, mediaID).Scan(&history); err != nil { t.Fatal(err) }
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media_genres WHERE media_id = ?`, mediaID).Scan(&genres); err != nil { t.Fatal(err) }
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media_folders WHERE media_id = ?`, mediaID).Scan(&folders); err != nil { t.Fatal(err) }
	if chapters != 2 || completed != 1 || bookmarks != 1 || history != 1 || genres != 2 || folders != 1 {
		t.Fatalf("preserved counts chapters=%d completed=%d bookmarks=%d history=%d genres=%d folders=%d",
			chapters, completed, bookmarks, history, genres, folders)
	}
	var page, fetched int64
	if err := conn.QueryRow(`SELECT page FROM reading_pages WHERE chapter_id = (SELECT id FROM chapters WHERE media_id = ? AND external_id = '/legacy/work/2')`, mediaID).Scan(&page); err != nil { t.Fatal(err) }
	if page != 5 { t.Fatalf("resumed page = %d, want 5 (Mihon page 4 is converted to Moku page 5)", page) }
	if err := conn.QueryRow(`SELECT date_fetched_at FROM chapters WHERE media_id = ? AND external_id = '/legacy/work/1'`, mediaID).Scan(&fetched); err != nil { t.Fatal(err) }
	if fetched != dateFetched { t.Fatalf("date_fetched_at = %d, want %d", fetched, dateFetched) }
	var duration int64
	if err := conn.QueryRow(`SELECT duration_ms FROM reading_sessions WHERE media_id = ?`, mediaID).Scan(&duration); err != nil { t.Fatal(err) }
	if duration != 60000 { t.Fatalf("history duration = %d, want 60000", duration) }

	// A user-adjusted library date remains stable while metadata-provider data
	// is preserved separately from the source-specific backup description.
	if _, err := conn.Exec(`UPDATE media SET added_at = ? WHERE id = ?`,
		time.UnixMilli(dateAdded+86400000), mediaID); err != nil { t.Fatal(err) }
	// Simulate an inherited AniList record and tags. Reimporting a source backup
	// must resolve from provider records first, then keep the backup's source genres.
	if err := titles.SetProviderOrder(ctx, q, []string{"anilist"}); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertMetadataRecord(ctx, sqlcgen.UpsertMetadataRecordParams{
		MediaID: mediaID,
		Provider: "anilist",
		Description: sql.NullString{String: "Provider-enriched synopsis", Valid: true},
		Authors: sql.NullString{String: "Provider Author", Valid: true},
		Artists: sql.NullString{String: "Provider Artist", Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
	for _, tag := range []sqlcgen.AddMetadataTagParams{
		{Name: "Drama", Role: titles.RoleGenre, Weight: 100},
		{Name: "Food", Role: titles.RoleTag, Weight: 90},
	} {
		tag.MediaID, tag.Provider = mediaID, "anilist"
		if err := q.AddMetadataTag(ctx, tag); err != nil {
			t.Fatal(err)
		}
	}


	reimport, err := backup.ImportDB(ctx, conn, b)
	if err != nil || reimport.MangaImported != 1 || reimport.MangaSkipped != 0 {
		t.Fatalf("reimport without extension = %+v, %v", reimport, err)
	}
	var count int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media WHERE sync_key = ?`, "mihon-source:999\x1f/legacy/work").Scan(&count); err != nil { t.Fatal(err) }
	if count != 1 { t.Fatalf("reimport created %d media rows, want 1", count) }
	if err := conn.QueryRow(`SELECT COUNT(*) FROM chapters WHERE media_id = ?`, mediaID).Scan(&count); err != nil { t.Fatal(err) }
	if count != 2 { t.Fatalf("reimport created %d chapters, want 2", count) }
	if err := conn.QueryRow(`SELECT COUNT(*) FROM reading_sessions WHERE media_id = ?`, mediaID).Scan(&count); err != nil { t.Fatal(err) }
	if count != 1 { t.Fatalf("reimport created %d history rows, want 1", count) }
	if err := conn.QueryRow(`SELECT added_at FROM media WHERE id = ?`, mediaID).Scan(&addedAt); err != nil { t.Fatal(err) }
	if !addedAt.Valid || addedAt.Time.UnixMilli() != dateAdded+86400000 {
		t.Fatalf("reimport overwrote the existing added date: %+v", addedAt)
	}
	var providerDescription string
	if err := conn.QueryRow(`SELECT description FROM media WHERE id = ?`, mediaID).Scan(&providerDescription); err != nil { t.Fatal(err) }
	if providerDescription != "Provider-enriched synopsis" {
		t.Fatalf("reimport replaced provider-enriched media description: %q", providerDescription)
	}
	var providerAuthor, providerArtist string
	if err := conn.QueryRow(`SELECT author, artist FROM media WHERE id = ?`, mediaID).
		Scan(&providerAuthor, &providerArtist); err != nil {
		t.Fatal(err)
	}
	if providerAuthor != "Provider Author" || providerArtist != "Provider Artist" {
		t.Fatalf("provider-enriched people were replaced: author=%q artist=%q", providerAuthor, providerArtist)
	}
	var genreCount, tagCount int
	if err := conn.QueryRow(`SELECT COUNT(DISTINCT g.name) FROM media_genres mg
		JOIN genres g ON g.id = mg.genre_id
		WHERE mg.media_id = ? AND g.name IN ('Action', 'Adventure', 'Drama')`, mediaID).Scan(&genreCount); err != nil {
		t.Fatal(err)
	}
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media_tags mt
		JOIN tags t ON t.id = mt.tag_id
		WHERE mt.media_id = ? AND t.name = 'Cooking'`, mediaID).Scan(&tagCount); err != nil {
		t.Fatal(err)
	}
	if genreCount != 3 || tagCount != 1 {
		t.Fatalf("provider and source genres/tags were not merged: genres=%d tags=%d", genreCount, tagCount)
	}
	var preservedSourceDescription string
	if err := conn.QueryRow(`SELECT description FROM media_sources WHERE media_id = ?`, mediaID).Scan(&preservedSourceDescription); err != nil { t.Fatal(err) }
	if preservedSourceDescription != description {
		t.Fatalf("reimport lost source-specific backup description: %q", preservedSourceDescription)
	}

	// Exporting again must retain the unavailable Mihon Source ID, fetched dates,
	// 0-based page, bookmark/read state and history instead of converting to Local.
	exported, err := backup.Export(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(exported.Manga) != 1 || exported.Manga[0].Source != sourceID {
		t.Fatalf("exported source identity = %+v, want Source ID %d", exported.Manga, sourceID)
	}
	exportedEntry := exported.Manga[0]
	if exportedEntry.Title != "Unavailable PT-BR entry" ||
		exportedEntry.Description == nil || *exportedEntry.Description != description ||
		exportedEntry.Author == nil || *exportedEntry.Author != author ||
		exportedEntry.Artist == nil || *exportedEntry.Artist != artist ||
		exportedEntry.ThumbnailUrl == nil || *exportedEntry.ThumbnailUrl != cover {
		t.Fatalf("export did not use the retained source-specific fields: %+v", exportedEntry)
	}
	exportedGenres := make(map[string]bool)
	for _, genre := range exportedEntry.Genre {
		exportedGenres[genre] = true
	}
	if len(exportedGenres) != 2 || !exportedGenres["Action"] || !exportedGenres["Adventure"] || exportedGenres["Drama"] {
		t.Fatalf("export mixed provider genres into the source's Mihon genres: %+v", exportedEntry.Genre)
	}
	foundSource := false
	for _, exportedSource := range exported.Sources {
		if exportedSource.SourceId == sourceID && exportedSource.Name == "XComic PT-BR" {
			foundSource = true
		}
	}
	if !foundSource {
		t.Fatalf("export omitted unavailable source identity: %+v", exported.Sources)
	}
	exportedChapters := make(map[string]*mihonpb.BackupChapter)
	for _, chapter := range exported.Manga[0].Chapters {
		exportedChapters[chapter.Url] = chapter
	}
	exportedRead := exportedChapters["/legacy/work/1"]
	exportedContinue := exportedChapters["/legacy/work/2"]
	if exportedRead == nil || !exportedRead.Read || !exportedRead.Bookmark || exportedRead.DateFetch != dateFetched {
		t.Fatalf("exported read/bookmarked chapter lost state: %+v", exportedRead)
	}
	if exportedContinue == nil || exportedContinue.LastPageRead != 4 || exportedContinue.DateFetch != dateFetched+1 {
		t.Fatalf("exported in-progress chapter lost page/fetch date: %+v", exportedContinue)
	}
	if len(exported.Manga[0].History) != 1 ||
		exported.Manga[0].History[0].LastRead != lastRead ||
		exported.Manga[0].History[0].ReadDuration != 60000 {
		t.Fatalf("exported chapter history was not preserved: %+v", exported.Manga[0].History)
	}

	// Installing the exact legacy Source ID reconnects the preserved source without moving
	// chapters or progress. No title/name-based matching is involved.
	returned := mustCreateExtension(t, q, "com.example.returned", sourceID)
	var relinkedPackage string
	var relinkedExtensionID int64
	var relinkedLegacyID sql.NullInt64
	if err := conn.QueryRow(`SELECT package_name, extension_id, legacy_source_id
		FROM media_sources WHERE media_id = ?`, mediaID).
		Scan(&relinkedPackage, &relinkedExtensionID, &relinkedLegacyID); err != nil { t.Fatal(err) }
	if relinkedPackage != returned.PackageName || relinkedExtensionID != returned.ID || !relinkedLegacyID.Valid || relinkedLegacyID.Int64 != sourceID {
		t.Fatalf("source was not relinked: package=%q extension=%d legacy=%+v", relinkedPackage, relinkedExtensionID, relinkedLegacyID)
	}
	afterReturn, err := backup.ImportDB(ctx, conn, b)
	if err != nil || afterReturn.MangaImported != 1 || afterReturn.MangaSkipped != 0 {
		t.Fatalf("reimport after extension return = %+v, %v", afterReturn, err)
	}
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media`).Scan(&count); err != nil { t.Fatal(err) }
	if count != 1 { t.Fatalf("extension return/reimport created %d media rows, want 1", count) }

	// Removing an extension again must refresh unavailability while retaining its
	// historical Source ID, so the same exact source can return another time.
	if _, err := conn.Exec(`DELETE FROM extensions WHERE id = ?`, returned.ID); err != nil {
		t.Fatal(err)
	}
	var missingExtension sql.NullInt64
	var lastRemoved sql.NullTime
	var retainedSourceID sql.NullInt64
	if err := conn.QueryRow(`SELECT extension_id, extension_removed_at, legacy_source_id
		FROM media_sources WHERE media_id = ?`, mediaID).
		Scan(&missingExtension, &lastRemoved, &retainedSourceID); err != nil {
		t.Fatal(err)
	}
	if missingExtension.Valid || !lastRemoved.Valid || !retainedSourceID.Valid || retainedSourceID.Int64 != sourceID {
		t.Fatalf("second removal lost provenance: extension=%+v removed=%+v legacy=%+v",
			missingExtension, lastRemoved, retainedSourceID)
	}
	returnedAgain := mustCreateExtension(t, q, "com.example.returned.again", sourceID)
	var secondExtensionID sql.NullInt64
	if err := conn.QueryRow(`SELECT extension_id, package_name, legacy_source_id, extension_removed_at
		FROM media_sources WHERE media_id = ?`, mediaID).
		Scan(&secondExtensionID, &relinkedPackage, &relinkedLegacyID, &removed); err != nil {
		t.Fatal(err)
	}
	if !secondExtensionID.Valid || secondExtensionID.Int64 != returnedAgain.ID ||
		relinkedPackage != returnedAgain.PackageName || !relinkedLegacyID.Valid ||
		relinkedLegacyID.Int64 != sourceID || removed.Valid {
		t.Fatalf("second return did not relink: extension=%+v package=%q legacy=%+v removed=%+v",
			secondExtensionID, relinkedPackage, relinkedLegacyID, removed)
	}
}


// An ambiguous numeric Source ID is preserved as an unassigned library source.
func TestImportDoesNotGuessWhenMihonSourceIDIsAmbiguous(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "ambiguous.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	q := sqlcgen.New(conn)

	const sourceID int64 = 777
	first := mustCreateExtension(t, q, "com.example.first", sourceID)
	second := mustCreateExtension(t, q, "com.example.second", sourceID)

	b := &mihonpb.Backup{
		Sources: []*mihonpb.BackupSource{{Name: "Duplicate Source ID", SourceId: sourceID}},
		Manga: []*mihonpb.BackupManga{{
			Source: sourceID, Url: "/same/work", Title: "Ambiguous work",
		}},
	}
	res, err := backup.ImportDB(ctx, conn, b)
	if err != nil {
		t.Fatal(err)
	}
	if res.MangaImported != 1 || res.MangaSkipped != 0 || len(res.Warnings) != 1 ||
		!strings.Contains(res.Warnings[0], "ambiguous") {
		t.Fatalf("ambiguous import result = %+v", res)
	}

	var extensionID sql.NullInt64
	var packageName string
	var legacyID sql.NullInt64
	if err := conn.QueryRow(`SELECT extension_id, package_name, legacy_source_id
		FROM media_sources WHERE external_id = '/same/work'`).
		Scan(&extensionID, &packageName, &legacyID); err != nil {
		t.Fatal(err)
	}
	if extensionID.Valid || packageName != "" || !legacyID.Valid || legacyID.Int64 != sourceID {
		t.Fatalf("ambiguous source was assigned: extension=%+v package=%q legacy=%+v",
			extensionID, packageName, legacyID)
	}

	again, err := backup.ImportDB(ctx, conn, b)
	if err != nil || again.MangaImported != 1 || again.MangaSkipped != 0 {
		t.Fatalf("ambiguous reimport = %+v, %v", again, err)
	}
	var titles int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media`).Scan(&titles); err != nil {
		t.Fatal(err)
	}
	if titles != 1 {
		t.Fatalf("ambiguous reimport changed %d titles, want 1", titles)
	}

	// Keep the source unassigned while two extensions share its ID. Once one
	// conflicting catalog row disappears, the remaining unique ID can relink it.
	if _, err := conn.Exec(`DELETE FROM extensions WHERE id = ?`, first.ID); err != nil {
		t.Fatal(err)
	}
	var resolvedID sql.NullInt64
	var resolvedPackage string
	if err := conn.QueryRow(`SELECT extension_id, package_name FROM media_sources
		WHERE external_id = '/same/work'`).Scan(&resolvedID, &resolvedPackage); err != nil {
		t.Fatal(err)
	}
	if !resolvedID.Valid || resolvedID.Int64 != second.ID || resolvedPackage != second.PackageName {
		t.Fatalf("source did not relink after ambiguity cleared: extension=%+v package=%q",
			resolvedID, resolvedPackage)
	}
}


// A known extension that is present in the catalog but not installed must still preserve
// its library identity; importing it must not install or download its binary.
func TestImportPreservesKnownButUninstalledExtension(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "uninstalled.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	q := sqlcgen.New(conn)

	ext := mustCreateExtension(t, q, "com.example.uninstalled", 444)
	if _, err := q.MarkExtensionUninstalled(ctx, ext.ID); err != nil {
		t.Fatal(err)
	}

	b := &mihonpb.Backup{Manga: []*mihonpb.BackupManga{{
		Source: 444, Url: "/known/uninstalled", Title: "Known but uninstalled",
	}}}
	res, err := backup.ImportDB(ctx, conn, b)
	if err != nil {
		t.Fatal(err)
	}
	if res.MangaImported != 1 || res.MangaSkipped != 0 {
		t.Fatalf("known uninstalled source import = %+v", res)
	}

	var packageName string
	var extensionID sql.NullInt64
	var installed, enabled bool
	if err := conn.QueryRow(`SELECT s.package_name, s.extension_id, e.installed, e.enabled
		FROM media_sources s JOIN extensions e ON e.id = s.extension_id
		WHERE s.external_id = '/known/uninstalled'`).
		Scan(&packageName, &extensionID, &installed, &enabled); err != nil {
		t.Fatal(err)
	}
	if packageName != ext.PackageName || !extensionID.Valid || extensionID.Int64 != ext.ID ||
		installed || enabled != ext.Enabled {
		t.Fatalf("known uninstalled source identity = package:%q ext:%+v installed:%v enabled:%v (before %v)",
			packageName, extensionID, installed, enabled, ext.Enabled)
	}
}

// An extension whose runtime metadata arrives after its row was created can relink
// an exact legacy Source ID just like a newly inserted extension.
func TestImportRelinksWhenExistingExtensionLearnsSourceID(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "late-source-id.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	q := sqlcgen.New(conn)

	const sourceID int64 = 888
	b := &mihonpb.Backup{
		Sources: []*mihonpb.BackupSource{{Name: "Late Source", SourceId: sourceID}},
		Manga: []*mihonpb.BackupManga{{
			Source: sourceID, Url: "/late/source", Title: "Late source entry",
		}},
	}
	res, err := backup.ImportDB(ctx, conn, b)
	if err != nil || res.MangaImported != 1 || res.MangaSkipped != 0 {
		t.Fatalf("initial import = %+v, %v", res, err)
	}

	ext := mustCreateExtension(t, q, "com.example.late-source", 0)
	if _, err := q.UpdateExtensionLoadedMeta(ctx, sqlcgen.UpdateExtensionLoadedMetaParams{
		SupportsLatest: ext.SupportsLatest,
		BaseUrl:        ext.BaseUrl,
		SourceID:       sourceID,
		ID:             ext.ID,
	}); err != nil {
		t.Fatal(err)
	}

	var packageName string
	var extensionID sql.NullInt64
	var legacyID sql.NullInt64
	if err := conn.QueryRow(`SELECT package_name, extension_id, legacy_source_id
		FROM media_sources WHERE external_id = '/late/source'`).
		Scan(&packageName, &extensionID, &legacyID); err != nil {
		t.Fatal(err)
	}
	if packageName != ext.PackageName || !extensionID.Valid || extensionID.Int64 != ext.ID ||
		!legacyID.Valid || legacyID.Int64 != sourceID {
		t.Fatalf("late Source ID update did not relink: package:%q ext:%+v legacy:%+v",
			packageName, extensionID, legacyID)
	}
}

// An ambiguous legacy identity must not pick the first matching MediaSource row.
func TestImportSkipsDuplicateUnavailableProvenanceWithWarning(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "duplicate-provenance.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	q := sqlcgen.New(conn)

	const sourceID int64 = 555
	b := &mihonpb.Backup{
		Sources: []*mihonpb.BackupSource{{Name: "Ambiguous", SourceId: sourceID}},
		Manga: []*mihonpb.BackupManga{{
			Source: sourceID, Url: "/duplicate/provenance", Title: "Ambiguous provenance",
		}},
	}
	if _, err := backup.ImportDB(ctx, conn, b); err != nil {
		t.Fatal(err)
	}
	var mediaID int64
	if err := conn.QueryRow(`SELECT media_id FROM media_sources WHERE legacy_source_id = ?`, sourceID).Scan(&mediaID); err != nil {
		t.Fatal(err)
	}
	// Manufacture a second unassigned record with the same legacy pair. The lookup
	// must return sql.ErrNoRows rather than arbitrarily choosing one.
	if _, err := conn.Exec(`INSERT INTO media_sources
		(media_id, kind, extension_name, package_name, external_id, title, priority,
		 extension_removed_at, legacy_source_id)
		VALUES (?, 'extension', 'Ambiguous copy', '', '/duplicate/provenance',
		        'Ambiguous provenance copy', 1, CURRENT_TIMESTAMP, ?)`, mediaID, sourceID); err != nil {
		t.Fatal(err)
	}
	_, err = q.GetImportedUnavailableSource(ctx, sqlcgen.GetImportedUnavailableSourceParams{
		LegacySourceID: sourceID,
		ExternalID:     "/duplicate/provenance",
	})
	if err != sql.ErrNoRows {
		t.Fatalf("ambiguous lookup error = %v, want sql.ErrNoRows", err)
	}
	result, importErr := backup.ImportDB(ctx, conn, b)
	if importErr != nil {
		t.Fatalf("ambiguous item should be isolated from neighbouring imports: %v", importErr)
	}
	if result.MangaImported != 0 || result.MangaSkipped != 1 || len(result.Warnings) != 1 ||
		!strings.Contains(result.Warnings[0], "provenance is ambiguous") {
		t.Fatalf("ambiguous reimport result = %+v, want one safely skipped entry with an explicit warning", result)
	}
	var titles int
	if err := conn.QueryRow(`SELECT COUNT(*) FROM media`).Scan(&titles); err != nil {
		t.Fatal(err)
	}
	if titles != 1 {
		t.Fatalf("ambiguous reimport changed %d titles, want 1", titles)
	}
}

// Two languages of one extension restore apart even under the same URL.
func TestImportRestoresEveryLanguageOfAnExtension(t *testing.T) {
	ctx := context.Background()
	conn, err := tdb.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	q := sqlcgen.New(conn)
	base := mustCreateExtension(t, q, "com.example.multi", 42)
	if err := q.UpsertExtensionLanguage(ctx, sqlcgen.UpsertExtensionLanguageParams{
		PackageName: "com.example.multi#43", ContentType: "manga", Lang: "ja", SourceID: 43, ExtensionID: base.ID,
	}); err != nil {
		t.Fatal(err)
	}
	b := &mihonpb.Backup{Manga: []*mihonpb.BackupManga{
		{Source: 42, Url: "/manga/1", Title: "One"},
		{Source: 43, Url: "/manga/1", Title: "One (ja)"},
	}}
	res, err := backup.ImportDB(ctx, conn, b)
	if err != nil {
		t.Fatal(err)
	}
	if res.MangaImported != 2 || res.MangaSkipped != 0 {
		t.Fatalf("result = %+v, want both entries restored", res)
	}
	var titles int
	if err := conn.QueryRow(`SELECT COUNT(DISTINCT media_id) FROM media_sources WHERE package_name LIKE 'com.example.multi%'`).Scan(&titles); err != nil {
		t.Fatal(err)
	}
	if titles != 2 {
		t.Errorf("restored into %d titles, want 2", titles)
	}
	if ja, err := q.GetExtensionByPackageName(ctx, "com.example.multi#43"); err != nil || !ja.Enabled {
		t.Errorf("the Japanese source after the import: enabled=%v %v, want on", ja.Enabled, err)
	}
}
