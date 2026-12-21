package service

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type importerTestEnv struct {
	svc       *BackupService
	titleRepo *repository.TitleRepository
	taskRepo  *repository.TaskRepository
	db        *sql.DB
}

func setupImporterTestEnv(t *testing.T) importerTestEnv {
	t.Helper()
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { _ = db.Close() })

	titleRepo := repository.NewTitleRepository(db)
	seasonRepo := repository.NewSeasonRepository(db)
	episodeRepo := repository.NewEpisodeRepository(db)
	eventRepo := repository.NewWatchEventRepository(db)
	taskRepo := repository.NewTaskRepository(db)
	svc := NewBackupService(db, titleRepo, seasonRepo, episodeRepo, eventRepo, taskRepo)
	return importerTestEnv{svc: svc, titleRepo: titleRepo, taskRepo: taskRepo, db: db}
}

func buildZipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		require.NoError(t, err)
		if content != "" {
			_, err = w.Write([]byte(content))
			require.NoError(t, err)
		}
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func seedMovie(t *testing.T, db *sql.DB, name string, year int, status model.TitleStatus, rating *int, notes *string) int64 {
	t.Helper()
	ctx := context.Background()
	var id int64
	err := database.WithTxContext(ctx, db, func(tx *sql.Tx) error {
		tw := repository.NewTitleWriter(tx)
		var createErr error
		id, createErr = tw.Create(ctx, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        year,
			Status:      status,
			MatchStatus: model.MatchStatusConfirmed,
			MyRating:    rating,
		}, []model.TitleName{{Name: name, Language: "en", IsPrimary: true}})
		if createErr != nil {
			return createErr
		}
		if notes != nil {
			return tw.Update(ctx, id, repository.TitleUpdate{PersonalNotes: notes})
		}
		return nil
	})
	require.NoError(t, err)
	return id
}

func findTitleByName(t *testing.T, titles []model.Title, name string) *model.Title {
	t.Helper()
	for i := range titles {
		if titles[i].PrimaryName() == name {
			return &titles[i]
		}
	}
	return nil
}

func TestBackupService_FormatLabels_ExistingFormats(t *testing.T) {
	env := setupImporterTestEnv(t)
	ctx := context.Background()

	// Seed source DB to produce a real Trackarr JSON v2 backup
	src := setupImporterTestEnv(t)
	seedMovie(t, src.db, "Arrival", 2016, model.TitleStatusCompleted, nil, nil)
	v2Bytes, err := src.svc.ExportJSON(ctx)
	require.NoError(t, err)

	resV2Dry, err := env.svc.Import(bytes.NewReader(v2Bytes), "trackarr.json", true)
	require.NoError(t, err)
	assert.Equal(t, "Trackarr JSON v2", resV2Dry.Format)

	resV2Live, err := env.svc.Import(bytes.NewReader(v2Bytes), "trackarr.json", false)
	require.NoError(t, err)
	assert.Equal(t, "Trackarr JSON v2", resV2Live.Format)

	emptyV2 := `{"version":"2.0","exported_at":"2026-12-20T00:00:00Z","total_count":0,"titles":[]}`
	resV2Empty, err := env.svc.Import(strings.NewReader(emptyV2), "empty-v2.json", true)
	require.NoError(t, err)
	assert.Equal(t, "Trackarr JSON v2", resV2Empty.Format)
	assert.Equal(t, 0, resV2Empty.Total)

	// Simkl JSON (standalone and inside ZIP)
	simklJSON := `{"movies":[{"status":"completed","movie":{"title":"Inception","year":2010,"ids":{"tmdb":27205}}}]}`
	resSimkl, err := env.svc.Import(strings.NewReader(simklJSON), "simkl.json", true)
	require.NoError(t, err)
	assert.Equal(t, "Simkl", resSimkl.Format)

	simklZip := buildZipBytes(t, map[string]string{
		"SimklBackup.json": simklJSON,
		"watched.csv":      "Date,Name,Year,Letterboxd URI\n2026-01-01,Ignore Me,2020,https://boxd.it/abc\n",
	})
	resSimklZip, err := env.svc.Import(bytes.NewReader(simklZip), "simkl.zip", true)
	require.NoError(t, err)
	assert.Equal(t, "Simkl", resSimklZip.Format)

	// Trackarr CSV
	trackarrCSV := "Title,Type,Year,Status,MyRating,TMDBID\nOppenheimer,movie,2023,completed,10,872585\n"
	resCSV, err := env.svc.Import(strings.NewReader(trackarrCSV), "library.csv", true)
	require.NoError(t, err)
	assert.Equal(t, "Trackarr CSV", resCSV.Format)

	// Trackarr CSV with only blank rows (total == 0) still preserves Format
	emptyTrackarrCSV := "Title,Type,Year,Status\n,,,\n"
	resCSVEmpty, err := env.svc.Import(strings.NewReader(emptyTrackarrCSV), "empty.csv", true)
	require.NoError(t, err)
	assert.Equal(t, "Trackarr CSV", resCSVEmpty.Format)
	assert.Equal(t, 0, resCSVEmpty.Total)

	// Raw array of titles JSON reports Trackarr JSON v2
	rawTitles := `[{"type":"movie","year":1999,"status":"completed","match_status":"confirmed","names":[{"name":"The Matrix","language":"en","is_primary":true}]}]`
	resRaw, err := env.svc.Import(strings.NewReader(rawTitles), "raw.json", true)
	require.NoError(t, err)
	assert.Equal(t, "Trackarr JSON v2", resRaw.Format)
}

func TestBackupService_Import_IMDbCSV(t *testing.T) {
	env := setupImporterTestEnv(t)

	// UTF-8 BOM prefix + mixed types + valid/invalid Const + malformed/empty rows + duplicates
	imdbCSV := "\xEF\xBB\xBF" + strings.Join([]string{
		"Const,Your Rating,Date Rated,Title,Original Title,URL,Title Type,IMDb Rating,Runtime (mins),Year,Genres,Num Votes,Release Date,Directors",
		"tt15239678,9,2024-03-01,Dune: Part Two,Dune: Part Two,https://www.imdb.com/title/tt15239678/,movie,8.6,166,2024,Sci-Fi,1000,2024-03-01,Denis Villeneuve",
		"tt0903747,10,2023-05-10T18:30:00Z,Breaking Bad,,https://www.imdb.com/title/tt0903747/,TV Series,9.5,49,2008,Drama,2000,2008-01-20,",
		"tt7366338,,2024-01-15,,Chernobyl,https://www.imdb.com/title/tt7366338/,tvMiniSeries,9.3,60,2019,Drama,500,2019-05-06,",
		"tt0111161,,,The Shawshank Redemption,,https://www.imdb.com/title/tt0111161/,tv movie,9.3,142,1994,Drama,2500,1994-10-14,",
		"bad-id,11,not-a-date,Unmatched Film,,https://example.com/,movie,7.0,90,2025,Drama,10,2025-01-01,",
		",0,,No Const Film,,,short,7.0,20,2500,Drama,10,2020-01-01,",
		"tt9999999,8,2024-01-01,,,,movie,7.0,90,2024,Drama,10,2024-01-01,",           // empty title & original title -> error
		"tt8888888,8,2024-01-01,Weird Format,,,podcast series,7.0,90,2024,Drama,10,", // unknown title type -> error
		"malformed-only-two-cols,oops", // malformed row -> error
		"tt15239678,9,2024-03-01,Dune: Part Two,,,movie,8.6,166,2024,Sci-Fi,1000,,", // duplicate in same CSV -> skipped
		"tt15239678,9,2024-03-01,TV Mini Duplicate,,,tv mini-series,8.6,60,2024,,,", // skipped duplicate by imdb_id
		"tt11280740,8,2022-04-01,Severance,,,tv-series,8.7,50,2022,Drama,500,,",
	}, "\n")

	// 1. Dry-run leaves DB and task queue empty
	dryRes, err := env.svc.Import(strings.NewReader(imdbCSV), "ratings.csv", true)
	require.NoError(t, err)
	assert.True(t, dryRes.DryRun)
	assert.Equal(t, "IMDb CSV", dryRes.Format)
	assert.Equal(t, 7, dryRes.Created)
	assert.Equal(t, 2, dryRes.Skipped)
	assert.Equal(t, 3, dryRes.Errors)
	assert.Equal(t, 12, dryRes.Total)

	titlesAfterDry, err := env.titleRepo.ListAll()
	require.NoError(t, err)
	assert.Empty(t, titlesAfterDry)
	pendingAfterDry, err := env.taskRepo.ListPending()
	require.NoError(t, err)
	assert.Empty(t, pendingAfterDry)

	// 2. Live import
	liveRes, err := env.svc.Import(strings.NewReader(imdbCSV), "ratings.csv", false)
	require.NoError(t, err)
	assert.False(t, liveRes.DryRun)
	assert.Equal(t, "IMDb CSV", liveRes.Format)
	assert.Equal(t, 7, liveRes.Created)
	assert.Equal(t, 2, liveRes.Skipped)
	assert.Equal(t, 3, liveRes.Errors)
	assert.Equal(t, 12, liveRes.Total)

	titles, err := env.titleRepo.ListAll()
	require.NoError(t, err)
	require.Len(t, titles, 7)

	dune := findTitleByName(t, titles, "Dune: Part Two")
	require.NotNil(t, dune)
	assert.Equal(t, model.TitleTypeMovie, dune.Type)
	assert.Equal(t, model.TitleStatusCompleted, dune.Status)
	assert.Equal(t, model.MatchStatusConfirmed, dune.MatchStatus)
	require.NotNil(t, dune.MatchSource)
	assert.Equal(t, "imdb_csv", *dune.MatchSource)
	assert.True(t, dune.ArrIgnored)
	require.NotNil(t, dune.IMDBID)
	assert.Equal(t, "tt15239678", *dune.IMDBID)
	require.NotNil(t, dune.MyRating)
	assert.Equal(t, 9, *dune.MyRating)
	require.NotNil(t, dune.LastWatchedAt)
	assert.Equal(t, "2024-03-01", dune.LastWatchedAt.Format("2006-01-02"))

	breakingBad := findTitleByName(t, titles, "Breaking Bad")
	require.NotNil(t, breakingBad)
	assert.Equal(t, model.TitleTypeSeries, breakingBad.Type)
	assert.Equal(t, model.TitleStatusCompleted, breakingBad.Status)
	require.NotNil(t, breakingBad.LastWatchedAt)
	assert.Equal(t, "2023-05-10", breakingBad.LastWatchedAt.Format("2006-01-02"))

	// Original Title fallback when Title is blank + tvMiniSeries mapping + Date Rated alone marks completed
	chernobyl := findTitleByName(t, titles, "Chernobyl")
	require.NotNil(t, chernobyl)
	assert.Equal(t, model.TitleTypeSeries, chernobyl.Type)
	assert.Equal(t, model.TitleStatusCompleted, chernobyl.Status)
	assert.Nil(t, chernobyl.MyRating)
	require.NotNil(t, chernobyl.LastWatchedAt)

	// Unrated and undated -> plan_to_watch
	shawshank := findTitleByName(t, titles, "The Shawshank Redemption")
	require.NotNil(t, shawshank)
	assert.Equal(t, model.TitleTypeMovie, shawshank.Type)
	assert.Equal(t, model.TitleStatusPlanToWatch, shawshank.Status)
	assert.Equal(t, model.MatchStatusConfirmed, shawshank.MatchStatus)

	// Invalid Const -> nil IMDBID, pending_review, invalid rating/date ignored -> plan_to_watch
	unmatched := findTitleByName(t, titles, "Unmatched Film")
	require.NotNil(t, unmatched)
	assert.Nil(t, unmatched.IMDBID)
	assert.Nil(t, unmatched.MyRating)
	assert.Nil(t, unmatched.LastWatchedAt)
	assert.Equal(t, model.TitleStatusPlanToWatch, unmatched.Status)
	assert.Equal(t, model.MatchStatusPendingReview, unmatched.MatchStatus)
	assert.True(t, unmatched.ArrIgnored)

	// Empty Const + out-of-range year clamped to 0 + rating 0 ignored
	noConst := findTitleByName(t, titles, "No Const Film")
	require.NotNil(t, noConst)
	assert.Nil(t, noConst.IMDBID)
	assert.Nil(t, noConst.MyRating)
	assert.Equal(t, 0, noConst.Year)
	assert.Equal(t, model.MatchStatusPendingReview, noConst.MatchStatus)

	// Verify enrichment tasks enqueued ONLY for the 5 titles with valid IMDb IDs
	pendingTasks, err := env.taskRepo.ListPending()
	require.NoError(t, err)
	require.Len(t, pendingTasks, 5)
	for _, task := range pendingTasks {
		assert.Equal(t, model.TaskTypeEnrichment, task.TaskType)
		require.NotNil(t, task.DedupKey)
		assert.True(t, strings.HasPrefix(*task.DedupKey, "enrichment:"))
		var payload EnrichmentPayload
		require.NoError(t, json.Unmarshal([]byte(task.Payload), &payload))
		assert.True(t, payload.PreserveMatch)
		assert.Regexp(t, `^tt\d+$`, payload.IMDBID)
	}

	// 3. Re-import skips all existing items without creating duplicates
	reimportRes, err := env.svc.Import(strings.NewReader(imdbCSV), "ratings.csv", false)
	require.NoError(t, err)
	assert.Equal(t, "IMDb CSV", reimportRes.Format)
	assert.Equal(t, 0, reimportRes.Created)
	assert.Equal(t, 9, reimportRes.Skipped)
	assert.Equal(t, 3, reimportRes.Errors)
	assert.Equal(t, 12, reimportRes.Total)

	// 4. Header-only IMDb CSV returns Total: 0 with Format populated
	emptyIMDb := "Const,Your Rating,Date Rated,Title,Title Type\n"
	emptyRes, err := env.svc.Import(strings.NewReader(emptyIMDb), "empty-imdb.csv", true)
	require.NoError(t, err)
	assert.Equal(t, "IMDb CSV", emptyRes.Format)
	assert.Equal(t, 0, emptyRes.Total)
}

func TestBackupService_Import_IMDbCSV_HeaderNormalizationAndTypes(t *testing.T) {
	assert.Equal(t, model.TitleTypeMovie, mustParseType(t, "movie"))
	assert.Equal(t, model.TitleTypeMovie, mustParseType(t, "TV-Movie"))
	assert.Equal(t, model.TitleTypeMovie, mustParseType(t, "short"))
	assert.Equal(t, model.TitleTypeMovie, mustParseType(t, "Video"))
	assert.Equal(t, model.TitleTypeSeries, mustParseType(t, "TV Series"))
	assert.Equal(t, model.TitleTypeSeries, mustParseType(t, "tv_mini_series"))
	assert.Equal(t, model.TitleTypeSeries, mustParseType(t, "tvMiniSeries"))
	assert.Equal(t, model.TitleTypeSeries, mustParseType(t, "TV Special"))
	assert.Equal(t, model.TitleTypeSeries, mustParseType(t, "tv  episode"))
	_, ok := parseIMDbTitleType("video game")
	assert.False(t, ok)
	_, ok = parseIMDbTitleType("")
	assert.False(t, ok)
}

func mustParseType(t *testing.T, raw string) model.TitleType {
	t.Helper()
	got, ok := parseIMDbTitleType(raw)
	require.True(t, ok, "expected %q to be valid IMDb title type", raw)
	return got
}

func TestBackupService_Import_LetterboxdRatingConversion(t *testing.T) {
	cases := []struct {
		raw  string
		want *int
	}{
		{"0.5", intPtr(1)},
		{"3.5", intPtr(7)},
		{"4.25", intPtr(9)},
		{"5.0", intPtr(10)},
		{"6.0", intPtr(10)},
		{"0.1", intPtr(1)},
		{"0", nil},
		{"-2", nil},
		{"", nil},
		{"invalid", nil},
		{"NaN", nil},
		{"Inf", nil},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("rating_%s", tc.raw), func(t *testing.T) {
			got := parseLetterboxdRating(tc.raw)
			if tc.want == nil {
				assert.Nil(t, got)
			} else {
				require.NotNil(t, got)
				assert.Equal(t, *tc.want, *got)
			}
		})
	}
}

func intPtr(v int) *int { return &v }

func TestBackupService_Import_LetterboxdSingleCSV(t *testing.T) {
	env := setupImporterTestEnv(t)

	watchedCSV := "\xEF\xBB\xBFDate,Name,Year,Letterboxd URI\n2024-02-14,Past Lives,2023,https://boxd.it/p84Q\n"
	resWatched, err := env.svc.Import(strings.NewReader(watchedCSV), "watched.csv", false)
	require.NoError(t, err)
	assert.Equal(t, "Letterboxd CSV", resWatched.Format)
	assert.Equal(t, 1, resWatched.Created)
	assert.Equal(t, 1, resWatched.Total)

	watchlistCSV := "Date,Name,Year,Letterboxd URI\n2024-03-01,Anora,2024,https://boxd.it/anora\n"
	resWatchlist, err := env.svc.Import(strings.NewReader(watchlistCSV), "watchlist.csv", false)
	require.NoError(t, err)
	assert.Equal(t, "Letterboxd CSV", resWatchlist.Format)
	assert.Equal(t, 1, resWatchlist.Created)

	// Generic filename uses row content to decide completed vs plan_to_watch
	genericCSV := strings.Join([]string{
		"Date,Name,Year,Letterboxd URI,Rating,Review,Watched Date",
		"2024-01-01,Rated Film,2022,https://boxd.it/r1,4.5,,",
		"2024-01-02,Queued Film,2025,https://boxd.it/q1,,,",
	}, "\n")
	resGeneric, err := env.svc.Import(strings.NewReader(genericCSV), "export.csv", false)
	require.NoError(t, err)
	assert.Equal(t, "Letterboxd CSV", resGeneric.Format)
	assert.Equal(t, 2, resGeneric.Created)

	titles, err := env.titleRepo.ListAll()
	require.NoError(t, err)
	require.Len(t, titles, 4)

	pastLives := findTitleByName(t, titles, "Past Lives")
	require.NotNil(t, pastLives)
	assert.Equal(t, model.TitleStatusCompleted, pastLives.Status)
	assert.Equal(t, model.MatchStatusPendingReview, pastLives.MatchStatus)
	require.NotNil(t, pastLives.MatchSource)
	assert.Equal(t, "letterboxd", *pastLives.MatchSource)
	assert.True(t, pastLives.ArrIgnored)

	anora := findTitleByName(t, titles, "Anora")
	require.NotNil(t, anora)
	assert.Equal(t, model.TitleStatusPlanToWatch, anora.Status)

	ratedFilm := findTitleByName(t, titles, "Rated Film")
	require.NotNil(t, ratedFilm)
	assert.Equal(t, model.TitleStatusCompleted, ratedFilm.Status)
	require.NotNil(t, ratedFilm.MyRating)
	assert.Equal(t, 9, *ratedFilm.MyRating)

	queuedFilm := findTitleByName(t, titles, "Queued Film")
	require.NotNil(t, queuedFilm)
	assert.Equal(t, model.TitleStatusPlanToWatch, queuedFilm.Status)

	// No enrichment tasks enqueued for Letterboxd entries
	tasks, err := env.taskRepo.ListPending()
	require.NoError(t, err)
	assert.Empty(t, tasks)

	// Header-only Letterboxd CSV returns Total: 0 with Format populated
	emptyLB := "Date,Name,Year,Letterboxd URI\n"
	resEmpty, err := env.svc.Import(strings.NewReader(emptyLB), "watched.csv", true)
	require.NoError(t, err)
	assert.Equal(t, "Letterboxd CSV", resEmpty.Format)
	assert.Equal(t, 0, resEmpty.Total)
}

func TestBackupService_Import_LetterboxdZIP_MergeNotesAndPrecedence(t *testing.T) {
	env := setupImporterTestEnv(t)

	// Existing title with EMPTY whitespace-only note -> should be filled from reviews.csv (still Skipped)
	wsNote := "   "
	emptyNoteRating := 6
	existingEmptyID := seedMovie(t, env.db, "Existing Empty Note", 2020, model.TitleStatusPlanToWatch, &emptyNoteRating, &wsNote)

	// Existing title with NON-EMPTY local note -> must NEVER be overwritten
	keepNote := "Keep my local review!"
	existingKeepID := seedMovie(t, env.db, "Existing With Note", 2021, model.TitleStatusWatching, nil, &keepNote)

	// Existing title with NULL note -> should be filled from reviews.csv
	existingNullID := seedMovie(t, env.db, "Existing Null Note", 2022, model.TitleStatusCompleted, nil, nil)

	// Long review (> 10000 runes) with multi-byte rune to verify safe rune truncation
	longReview := strings.Repeat("é", 10050)

	zipData := buildZipBytes(t, map[string]string{
		"letterboxd-user-2026-12-20/":                       "",
		"__MACOSX/letterboxd-user-2026-12-20/._watched.csv": "mac metadata",
		".DS_Store": "finder",
		"letterboxd-user-2026-12-20/diary.csv": strings.Join([]string{
			"Date,Name,Year,Letterboxd URI,Rating,Rewatch,Tags,Watched Date",
			"2024-01-01,Diary Only Ignored,2024,https://boxd.it/diary,5,,,2024-01-01",
		}, "\n"),
		"letterboxd-user-2026-12-20/watchlist.csv": strings.Join([]string{
			"Date,Name,Year,Letterboxd URI",
			"2024-01-05,Precedence Movie,2023,https://boxd.it/prec",
			"2024-01-06,Watchlist Only,2026,https://boxd.it/wl",
		}, "\n"),
		"letterboxd-user-2026-12-20/watched.csv": strings.Join([]string{
			"Date,Name,Year,Letterboxd URI",
			"2024-02-01,Precedence Movie,2023,https://boxd.it/prec",
			"2024-02-02,,,https://boxd.it/err",
			"2024-02-03,Bad Year Film,2500,https://boxd.it/yr",
		}, "\n"),
		"letterboxd-user-2026-12-20/ratings.csv": strings.Join([]string{
			"Date,Name,Year,Letterboxd URI,Rating",
			"2024-03-01,Precedence Movie,2023,https://boxd.it/prec,3.5",
			"2024-03-02,Half Star Film,2019,https://boxd.it/half,0.5",
			"2024-03-03,Existing Empty Note,2020,https://boxd.it/eempty,5.0",
		}, "\n"),
		"letterboxd-user-2026-12-20/reviews.csv": strings.Join([]string{
			"Date,Name,Year,Letterboxd URI,Rating,Rewatch,Review,Tags,Watched Date",
			"2024-04-01,Precedence Movie,2023,https://boxd.it/prec,,No,First review text,,2024-04-10",
			"2024-04-02,Precedence Movie,2023,https://boxd.it/prec,,Yes,Second review ignored,,2024-02-15",
			"2024-04-03,Existing Empty Note,2020,https://boxd.it/eempty,4.5,No,Filled from Letterboxd,,2024-04-03",
			"2024-04-04,Existing With Note,2021,https://boxd.it/ekeep,4.0,No,Should not overwrite,,2024-04-04",
			"2024-04-05,Existing Null Note,2022,https://boxd.it/enull,,No," + longReview + ",,2024-04-05",
		}, "\n"),
	})

	// 1. Dry-run leaves DB and empty notes untouched
	dryRes, err := env.svc.Import(bytes.NewReader(zipData), "letterboxd-export.zip", true)
	require.NoError(t, err)
	assert.Equal(t, "Letterboxd ZIP", dryRes.Format)
	assert.Equal(t, 4, dryRes.Created)
	assert.Equal(t, 3, dryRes.Skipped)
	assert.Equal(t, 1, dryRes.Errors)
	assert.Equal(t, 8, dryRes.Total)

	beforeEmpty, err := env.titleRepo.GetByID(existingEmptyID)
	require.NoError(t, err)
	require.NotNil(t, beforeEmpty.PersonalNotes)
	assert.Equal(t, wsNote, *beforeEmpty.PersonalNotes, "dry-run must not fill existing empty notes")

	// 2. Live import
	liveRes, err := env.svc.Import(bytes.NewReader(zipData), "letterboxd-export.zip", false)
	require.NoError(t, err)
	assert.Equal(t, "Letterboxd ZIP", liveRes.Format)
	assert.Equal(t, 4, liveRes.Created)
	assert.Equal(t, 3, liveRes.Skipped)
	assert.Equal(t, 1, liveRes.Errors)
	assert.Equal(t, 8, liveRes.Total)

	titles, err := env.titleRepo.ListAll()
	require.NoError(t, err)
	require.Len(t, titles, 7) // 3 existing + 4 created; diary.csv ignored

	assert.Nil(t, findTitleByName(t, titles, "Diary Only Ignored"))

	prec := findTitleByName(t, titles, "Precedence Movie")
	require.NotNil(t, prec)
	assert.Equal(t, model.TitleStatusCompleted, prec.Status, "watched/ratings/reviews must beat watchlist")
	require.NotNil(t, prec.MyRating)
	assert.Equal(t, 7, *prec.MyRating, "3.5 -> 7 and nil review rating must not overwrite")
	require.NotNil(t, prec.LastWatchedAt)
	assert.Equal(t, "2024-04-10", prec.LastWatchedAt.Format("2006-01-02"), "latest valid date retained")
	require.NotNil(t, prec.PersonalNotes)
	assert.Equal(t, "First review text", *prec.PersonalNotes)
	assert.Equal(t, model.MatchStatusPendingReview, prec.MatchStatus)
	assert.True(t, prec.ArrIgnored)

	wl := findTitleByName(t, titles, "Watchlist Only")
	require.NotNil(t, wl)
	assert.Equal(t, model.TitleStatusPlanToWatch, wl.Status)

	half := findTitleByName(t, titles, "Half Star Film")
	require.NotNil(t, half)
	require.NotNil(t, half.MyRating)
	assert.Equal(t, 1, *half.MyRating)

	badYear := findTitleByName(t, titles, "Bad Year Film")
	require.NotNil(t, badYear)
	assert.Equal(t, 0, badYear.Year)

	// Existing title with whitespace-only note got filled without modifying status or rating
	afterEmpty, err := env.titleRepo.GetByID(existingEmptyID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusPlanToWatch, afterEmpty.Status)
	require.NotNil(t, afterEmpty.MyRating)
	assert.Equal(t, 6, *afterEmpty.MyRating)
	require.NotNil(t, afterEmpty.PersonalNotes)
	assert.Equal(t, "Filled from Letterboxd", *afterEmpty.PersonalNotes)

	// Existing title with non-empty note was NOT overwritten
	afterKeep, err := env.titleRepo.GetByID(existingKeepID)
	require.NoError(t, err)
	assert.Equal(t, model.TitleStatusWatching, afterKeep.Status)
	require.NotNil(t, afterKeep.PersonalNotes)
	assert.Equal(t, keepNote, *afterKeep.PersonalNotes)

	// Existing title with NULL note got filled and capped safely at 10000 runes
	afterNull, err := env.titleRepo.GetByID(existingNullID)
	require.NoError(t, err)
	require.NotNil(t, afterNull.PersonalNotes)
	assert.Equal(t, maxImportedNoteRunes, utf8.RuneCountInString(*afterNull.PersonalNotes))
	assert.True(t, utf8.ValidString(*afterNull.PersonalNotes))

	// 3. Re-import deduplicates via FindByNameAndType
	reimportRes, err := env.svc.Import(bytes.NewReader(zipData), "letterboxd-export.zip", false)
	require.NoError(t, err)
	assert.Equal(t, 0, reimportRes.Created)
	assert.Equal(t, 7, reimportRes.Skipped)
	assert.Equal(t, 1, reimportRes.Errors)
	assert.Equal(t, 8, reimportRes.Total)

	// 4. Zero enrichment tasks enqueued
	tasks, err := env.taskRepo.ListPending()
	require.NoError(t, err)
	assert.Empty(t, tasks)
}

func TestBackupService_ZIP_SecurityGuards(t *testing.T) {
	t.Run("aggregate extracted size limit", func(t *testing.T) {
		zipData := buildZipBytes(t, map[string]string{
			"letterboxd-user/watched.csv": "Date,Name,Year,Letterboxd URI\n" + strings.Repeat("a", 80),
			"letterboxd-user/ratings.csv": "Date,Name,Year,Letterboxd URI\n" + strings.Repeat("b", 80),
		})
		_, err := extractZipWithLimits(zipData, 150, 140, 10)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exceeds maximum allowed extracted size")
	})

	t.Run("per-entry size limit", func(t *testing.T) {
		zipData := buildZipBytes(t, map[string]string{
			"backup.json": strings.Repeat("x", 200),
		})
		_, err := extractZipWithLimits(zipData, 100, 500, 10)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exceeds maximum allowed size")
	})

	t.Run("entry count limit", func(t *testing.T) {
		files := make(map[string]string, 5)
		for i := 0; i < 5; i++ {
			files[fmt.Sprintf("file-%d.json", i)] = "{}"
		}
		zipData := buildZipBytes(t, files)
		_, err := extractZipWithLimits(zipData, 1024, 4096, 4)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "too many entries")
	})

	t.Run("non-letterboxd watched.csv falls back to json precedence", func(t *testing.T) {
		zipData := buildZipBytes(t, map[string]string{
			"watched.csv": "Title,Type,Year\nNot Letterboxd,movie,2020\n",
			"backup.json": `{"movies":[]}`,
		})
		extracted, err := extractZipWithLimits(zipData, 1024, 4096, 10)
		require.NoError(t, err)
		assert.Empty(t, extracted.letterboxdFiles)
		assert.Equal(t, "backup.json", extracted.filename)
	})
}
