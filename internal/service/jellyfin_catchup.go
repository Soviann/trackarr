package service

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
)

const maxJellyfinCatchupPreviewItems = 50

// JellyfinCatchupPreviewItem summarizes one affected movie or series in a watched catchup run.
type JellyfinCatchupPreviewItem struct {
	Name          string          `json:"name"`
	Type          model.TitleType `json:"type"`
	Year          int             `json:"year,omitempty"`
	Action        string          `json:"action"`
	EpisodesCount int             `json:"episodes_count,omitempty"`
}

// JellyfinWatchedCatchupSummary tracks the outcome of a manual watched-media catchup run.
type JellyfinWatchedCatchupSummary struct {
	DryRun          bool                         `json:"dry_run"`
	MoviesCreated   int                          `json:"movies_created"`
	MoviesUpdated   int                          `json:"movies_updated"`
	MoviesSkipped   int                          `json:"movies_skipped"`
	SeriesCreated   int                          `json:"series_created"`
	EpisodesMarked  int                          `json:"episodes_marked"`
	EpisodesSkipped int                          `json:"episodes_skipped"`
	Errors          int                          `json:"errors"`
	PreviewItems    []JellyfinCatchupPreviewItem `json:"preview_items"`
}

type jfCatchupEpisode struct {
	SeasonNumber  int
	EpisodeNumber int
	Name          string
	AirDate       string
	WatchedAt     time.Time
}

type jfSeriesCatchupGroup struct {
	SeriesID   string
	SeriesName string
	Episodes   []jfCatchupEpisode
	IndexBySE  map[[2]int]int
}

// CatchupWatchedMedia performs a manual, idempotent catchup of already-played Jellyfin
// movies and series episodes. All Jellyfin HTTP fetches complete before any SQLite write
// transaction is opened. Never scheduled automatically.
func (s *JellyfinSyncService) CatchupWatchedMedia(ctx context.Context) (JellyfinWatchedCatchupSummary, error) {
	summary := JellyfinWatchedCatchupSummary{
		PreviewItems: []JellyfinCatchupPreviewItem{},
	}
	if s == nil {
		return summary, fmt.Errorf("jellyfin watched catchup: service is nil")
	}
	if s.db == nil {
		return summary, fmt.Errorf("jellyfin watched catchup: database is not initialized")
	}
	summary.DryRun = s.cfg.DryRun

	items, err := s.fetchItemsWithConfig(ctx, "Movie,Episode", "ProviderIds,PremiereDate", true)
	if err != nil {
		return summary, fmt.Errorf("jellyfin watched catchup: fetch played items: %w", err)
	}

	now := time.Now().UTC()
	var playedMovies []JellyfinLibraryItem
	var seriesOrder []string
	seriesGroups := make(map[string]*jfSeriesCatchupGroup)

	for _, item := range items {
		if item.UserData == nil || !item.UserData.Played {
			continue
		}
		switch {
		case strings.EqualFold(item.Type, "Movie"):
			playedMovies = append(playedMovies, item)
		case strings.EqualFold(item.Type, "Episode"):
			if item.ParentIndexNumber == nil || *item.ParentIndexNumber < 0 || item.IndexNumber == nil || *item.IndexNumber <= 0 {
				summary.EpisodesSkipped++
				continue
			}
			jfSeriesID := strings.TrimSpace(item.SeriesID)
			jfSeriesName := strings.TrimSpace(item.SeriesName)
			if jfSeriesID == "" && jfSeriesName == "" {
				summary.EpisodesSkipped++
				continue
			}

			key := "name:" + strings.ToLower(jfSeriesName)
			if jfSeriesID != "" {
				key = "id:" + jfSeriesID
			}
			grp, ok := seriesGroups[key]
			if !ok {
				grp = &jfSeriesCatchupGroup{
					SeriesID:   jfSeriesID,
					SeriesName: jfSeriesName,
					IndexBySE:  make(map[[2]int]int),
				}
				seriesGroups[key] = grp
				seriesOrder = append(seriesOrder, key)
			} else if grp.SeriesName == "" && jfSeriesName != "" {
				grp.SeriesName = jfSeriesName
			}

			se := [2]int{*item.ParentIndexNumber, *item.IndexNumber}
			epData := jfCatchupEpisode{
				SeasonNumber:  *item.ParentIndexNumber,
				EpisodeNumber: *item.IndexNumber,
				Name:          strings.TrimSpace(item.Name),
				AirDate:       parseJellyfinAirDate(item.PremiereDate),
				WatchedAt:     parseJellyfinLastPlayedDate(item.UserData, now),
			}
			if idx, dup := grp.IndexBySE[se]; dup {
				summary.EpisodesSkipped++
				existingEp := grp.Episodes[idx]
				if existingEp.Name == "" && epData.Name != "" {
					existingEp.Name = epData.Name
				}
				if existingEp.AirDate == "" && epData.AirDate != "" {
					existingEp.AirDate = epData.AirDate
				}
				if epData.WatchedAt.After(existingEp.WatchedAt) {
					existingEp.WatchedAt = epData.WatchedAt
				}
				grp.Episodes[idx] = existingEp
				continue
			}
			grp.IndexBySE[se] = len(grp.Episodes)
			grp.Episodes = append(grp.Episodes, epData)
		}
	}

	seriesByID := make(map[string]JellyfinLibraryItem)
	if len(seriesOrder) > 0 {
		seriesItems, err := s.fetchItemsWithConfig(ctx, "Series", "ProviderIds", false)
		if err != nil {
			return summary, fmt.Errorf("jellyfin watched catchup: fetch series: %w", err)
		}
		for _, si := range seriesItems {
			if !strings.EqualFold(si.Type, "Series") {
				continue
			}
			if sid := strings.TrimSpace(si.ID); sid != "" {
				seriesByID[sid] = si
			}
		}
	}

	readTitles := s.titles
	if readTitles == nil {
		readTitles = repository.NewTitleRepository(s.db)
	}

	for _, item := range playedMovies {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}
		s.catchupWatchedMovie(ctx, readTitles, item, now, &summary)
	}

	for _, key := range seriesOrder {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}
		s.catchupWatchedSeries(ctx, readTitles, seriesGroups[key], seriesByID, now, &summary)
	}

	return summary, nil
}

func (s *JellyfinSyncService) catchupWatchedMovie(
	ctx context.Context,
	readTitles *repository.TitleRepository,
	item JellyfinLibraryItem,
	now time.Time,
	summary *JellyfinWatchedCatchupSummary,
) {
	ids := extractJellyfinProviderIDs(item.ProviderIds)
	externalSourceID := strings.TrimSpace(item.ID)
	name := strings.TrimSpace(item.Name)
	year := clampJellyfinYear(item.ProductionYear)

	if !isIdentifiableJellyfinTitle(model.TitleTypeMovie, name, ids) {
		summary.MoviesSkipped++
		return
	}

	imdbPtr, tmdbPtr, _, extIDPtr := optionalJellyfinIDPointers(ids, externalSourceID)
	titleName := resolveSyncedTitleName(model.TitleTypeMovie, name, ids)
	watchedAt := parseJellyfinLastPlayedDate(item.UserData, now)

	existing, lookupErr := findExistingJellyfinTitle(readTitles, model.TitleTypeMovie, imdbPtr, tmdbPtr, nil, extIDPtr, name, year)
	if lookupErr != nil {
		summary.Errors++
		s.log.Error("failed to lookup movie during Jellyfin watched catchup", "name", titleName, "jellyfinID", externalSourceID, "err", lookupErr)
		return
	}

	if existing != nil && existing.Status == model.TitleStatusCompleted {
		summary.MoviesSkipped++
		return
	}

	if s.cfg.DryRun {
		if existing == nil {
			summary.MoviesCreated++
			appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
				Name:   titleName,
				Type:   model.TitleTypeMovie,
				Year:   year,
				Action: "create",
			})
		} else {
			summary.MoviesUpdated++
			displayName := titleName
			if dn := strings.TrimSpace(existing.PrimaryName()); dn != "" {
				displayName = dn
			}
			appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
				Name:   displayName,
				Type:   model.TitleTypeMovie,
				Year:   existing.Year,
				Action: "update",
			})
		}
		return
	}

	var (
		outcome     string
		displayName = titleName
		displayYear = year
	)

	err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		txTitles := repository.NewTitleRepository(tx)
		txWriter := repository.NewTitleWriter(tx)
		eventRepo := repository.NewWatchEventRepository(tx)
		eventWriter := repository.NewWatchEventWriter(tx)

		existingInTx, err := findExistingJellyfinTitle(txTitles, model.TitleTypeMovie, imdbPtr, tmdbPtr, nil, extIDPtr, name, year)
		if err != nil {
			return err
		}

		if existingInTx == nil {
			titleID, dup, created, err := createJellyfinTitleInTx(ctx, tx, jellyfinTitleImport{
				TitleType:        model.TitleTypeMovie,
				TitleName:        titleName,
				OriginalName:     name,
				Year:             year,
				IDs:              ids,
				ExternalSourceID: externalSourceID,
				MatchSource:      "jellyfin_sync",
				LookupTVDB:       false,
				Status:           model.TitleStatusCompleted,
			}, now)
			if err != nil {
				return err
			}
			if created {
				if _, err := eventWriter.Create(ctx, &model.WatchEvent{
					TitleID:   titleID,
					Source:    model.WatchEventSourceJellyfin,
					CreatedAt: watchedAt,
				}); err != nil {
					return err
				}
				if err := txWriter.WatchStatsRecalc(ctx, titleID); err != nil {
					return err
				}
				outcome = "create"
				return nil
			}
			existingInTx = dup
		}

		if existingInTx.Status == model.TitleStatusCompleted {
			outcome = "skip"
			return nil
		}

		if dn := strings.TrimSpace(existingInTx.PrimaryName()); dn != "" {
			displayName = dn
		}
		displayYear = existingInTx.Year

		completedStatus := model.TitleStatusCompleted
		if err := txWriter.Update(ctx, existingInTx.ID, repository.TitleUpdate{Status: &completedStatus}); err != nil {
			return err
		}
		if existingInTx.DownloadedAt == nil {
			if err := txWriter.MarkDownloaded(ctx, existingInTx.ID, now); err != nil {
				return err
			}
		}

		evCount, err := eventRepo.CountByTitleID(existingInTx.ID)
		if err != nil {
			return err
		}
		if evCount == 0 {
			if _, err := eventWriter.Create(ctx, &model.WatchEvent{
				TitleID:   existingInTx.ID,
				Source:    model.WatchEventSourceJellyfin,
				CreatedAt: watchedAt,
			}); err != nil {
				return err
			}
		}

		if err := txWriter.WatchStatsRecalc(ctx, existingInTx.ID); err != nil {
			return err
		}
		outcome = "update"
		return nil
	})
	if err != nil {
		summary.Errors++
		s.log.Error("failed to catch up watched movie from Jellyfin", "name", titleName, "jellyfinID", externalSourceID, "err", err)
		return
	}

	switch outcome {
	case "create":
		summary.MoviesCreated++
		appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
			Name:   displayName,
			Type:   model.TitleTypeMovie,
			Year:   displayYear,
			Action: "create",
		})
	case "update":
		summary.MoviesUpdated++
		appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
			Name:   displayName,
			Type:   model.TitleTypeMovie,
			Year:   displayYear,
			Action: "update",
		})
	default:
		summary.MoviesSkipped++
	}
}

func (s *JellyfinSyncService) catchupWatchedSeries(
	ctx context.Context,
	readTitles *repository.TitleRepository,
	grp *jfSeriesCatchupGroup,
	seriesByID map[string]JellyfinLibraryItem,
	now time.Time,
	summary *JellyfinWatchedCatchupSummary,
) {
	if grp == nil || len(grp.Episodes) == 0 {
		return
	}

	var (
		seriesName       = grp.SeriesName
		year             int
		ids              ExternalIDs
		externalSourceID = grp.SeriesID
	)
	if parent, ok := seriesByID[grp.SeriesID]; ok {
		if pn := strings.TrimSpace(parent.Name); pn != "" {
			seriesName = pn
		}
		year = clampJellyfinYear(parent.ProductionYear)
		ids = extractJellyfinProviderIDs(parent.ProviderIds)
		if pid := strings.TrimSpace(parent.ID); pid != "" {
			externalSourceID = pid
		}
	}

	if !isIdentifiableJellyfinTitle(model.TitleTypeSeries, seriesName, ids) {
		summary.EpisodesSkipped += len(grp.Episodes)
		return
	}

	imdbPtr, tmdbPtr, tvdbPtr, extIDPtr := optionalJellyfinIDPointers(ids, externalSourceID)
	titleName := resolveSyncedTitleName(model.TitleTypeSeries, seriesName, ids)

	existing, lookupErr := findExistingJellyfinTitle(readTitles, model.TitleTypeSeries, imdbPtr, tmdbPtr, tvdbPtr, extIDPtr, seriesName, year)
	if lookupErr != nil {
		summary.Errors++
		s.log.Error("failed to lookup series during Jellyfin watched catchup", "name", titleName, "jellyfinID", externalSourceID, "err", lookupErr)
		return
	}

	toMark, alreadyWatched, needsMeta := analyzeSeriesCatchupEpisodes(existing, grp.Episodes)
	if s.cfg.DryRun {
		if existing == nil {
			summary.SeriesCreated++
		}
		summary.EpisodesMarked += toMark
		summary.EpisodesSkipped += alreadyWatched
		if toMark > 0 {
			action := "create"
			displayName := titleName
			displayYear := year
			if existing != nil {
				action = "update"
				displayYear = existing.Year
				if dn := strings.TrimSpace(existing.PrimaryName()); dn != "" {
					displayName = dn
				}
			}
			appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
				Name:          displayName,
				Type:          model.TitleTypeSeries,
				Year:          displayYear,
				Action:        action,
				EpisodesCount: toMark,
			})
		}
		return
	}

	if existing != nil && toMark == 0 && !needsMeta {
		summary.EpisodesSkipped += alreadyWatched
		return
	}

	sortedEpisodes := make([]jfCatchupEpisode, len(grp.Episodes))
	copy(sortedEpisodes, grp.Episodes)
	sort.Slice(sortedEpisodes, func(i, j int) bool {
		if sortedEpisodes[i].SeasonNumber != sortedEpisodes[j].SeasonNumber {
			return sortedEpisodes[i].SeasonNumber < sortedEpisodes[j].SeasonNumber
		}
		return sortedEpisodes[i].EpisodeNumber < sortedEpisodes[j].EpisodeNumber
	})

	var (
		createdSeries bool
		markedInTx    int
		skippedInTx   int
		displayName   = titleName
		displayYear   = year
	)

	err := database.WithTxContext(ctx, s.db, func(tx *sql.Tx) error {
		txTitles := repository.NewTitleRepository(tx)
		txWriter := repository.NewTitleWriter(tx)
		seasonWriter := repository.NewSeasonWriter(tx)
		epWriter := repository.NewEpisodeWriter(tx)
		eventRepo := repository.NewWatchEventRepository(tx)
		eventWriter := repository.NewWatchEventWriter(tx)

		existingInTx, err := findExistingJellyfinTitle(txTitles, model.TitleTypeSeries, imdbPtr, tmdbPtr, tvdbPtr, extIDPtr, seriesName, year)
		if err != nil {
			return err
		}

		var (
			titleID      int64
			isAnime      bool
			titleStatus  model.TitleStatus
			seriesStatus *model.SeriesStatus
		)

		if existingInTx == nil {
			createdID, dup, created, err := createJellyfinTitleInTx(ctx, tx, jellyfinTitleImport{
				TitleType:        model.TitleTypeSeries,
				TitleName:        titleName,
				OriginalName:     seriesName,
				Year:             year,
				IDs:              ids,
				ExternalSourceID: externalSourceID,
				MatchSource:      "jellyfin_sync",
				LookupTVDB:       true,
				Status:           model.TitleStatusWatching,
			}, now)
			if err != nil {
				return err
			}
			if created {
				titleID = createdID
				createdSeries = true
				titleStatus = model.TitleStatusWatching
			} else {
				existingInTx = dup
			}
		}

		if existingInTx != nil {
			titleID = existingInTx.ID
			isAnime = existingInTx.IsAnime
			titleStatus = existingInTx.Status
			seriesStatus = existingInTx.SeriesStatus
			if dn := strings.TrimSpace(existingInTx.PrimaryName()); dn != "" {
				displayName = dn
			}
			displayYear = existingInTx.Year
		}

		seasonCache := make(map[int]*model.Season)
		touchedSeasons := make(map[int64]struct{})
		var touchedSeasonOrder []int64

		for _, jfEp := range sortedEpisodes {
			season, ok := seasonCache[jfEp.SeasonNumber]
			if !ok {
				season, err = seasonWriter.GetOrCreate(ctx, titleID, jfEp.SeasonNumber)
				if err != nil {
					return err
				}
				seasonCache[jfEp.SeasonNumber] = season
			}

			ep, err := epWriter.GetOrCreate(ctx, season.ID, jfEp.EpisodeNumber)
			if err != nil {
				return err
			}

			var fillName, fillAirDate string
			if (ep.Name == nil || strings.TrimSpace(*ep.Name) == "") && jfEp.Name != "" {
				fillName = jfEp.Name
			}
			if (ep.AirDate == nil || strings.TrimSpace(*ep.AirDate) == "") && jfEp.AirDate != "" {
				fillAirDate = jfEp.AirDate
			}
			if fillName != "" || fillAirDate != "" {
				if err := epWriter.UpdateMetadata(ctx, ep.ID, fillName, fillAirDate); err != nil {
					return err
				}
			}

			if ep.Watched {
				skippedInTx++
				continue
			}

			if err := epWriter.MarkWatched(ctx, ep.ID, jfEp.WatchedAt); err != nil {
				return err
			}

			evCount, _, _, err := eventRepo.SummarizeByEpisodeID(ctx, ep.ID)
			if err != nil {
				return err
			}
			if evCount == 0 {
				if _, err := eventWriter.Create(ctx, &model.WatchEvent{
					TitleID:   titleID,
					EpisodeID: &ep.ID,
					Source:    model.WatchEventSourceJellyfin,
					CreatedAt: jfEp.WatchedAt,
				}); err != nil {
					return err
				}
			}

			markedInTx++
			if _, seen := touchedSeasons[season.ID]; !seen {
				touchedSeasons[season.ID] = struct{}{}
				touchedSeasonOrder = append(touchedSeasonOrder, season.ID)
			}
		}

		if markedInTx > 0 {
			if err := txWriter.WatchStatsRecalc(ctx, titleID); err != nil {
				return err
			}

			if titleStatus != model.TitleStatusDropped && titleStatus != model.TitleStatusCompleted {
				var nextStatus *model.TitleStatus
				isEndedOrCancelled := seriesStatus != nil &&
					(*seriesStatus == model.SeriesStatusEnded || *seriesStatus == model.SeriesStatusCancelled)
				if isEndedOrCancelled {
					hasUnwatched, err := txTitles.HasUnwatchedEpisodes(titleID)
					if err != nil {
						return err
					}
					if !hasUnwatched {
						completed := model.TitleStatusCompleted
						nextStatus = &completed
					}
				}
				if nextStatus == nil && titleStatus == model.TitleStatusPlanToWatch {
					watching := model.TitleStatusWatching
					nextStatus = &watching
				}
				if nextStatus != nil {
					if err := txWriter.Update(ctx, titleID, repository.TitleUpdate{Status: nextStatus}); err != nil {
						return err
					}
				}
			}

			if isAnime {
				for _, seasonID := range touchedSeasonOrder {
					EnqueueAniListSeasonPush(ctx, tx, seasonID)
				}
			}
		}

		return nil
	})
	if err != nil {
		summary.Errors++
		s.log.Error("failed to catch up watched series from Jellyfin", "name", titleName, "jellyfinID", externalSourceID, "err", err)
		return
	}

	if createdSeries {
		summary.SeriesCreated++
	}
	summary.EpisodesMarked += markedInTx
	summary.EpisodesSkipped += skippedInTx
	if markedInTx > 0 {
		action := "update"
		if createdSeries {
			action = "create"
		}
		appendCatchupPreview(summary, JellyfinCatchupPreviewItem{
			Name:          displayName,
			Type:          model.TitleTypeSeries,
			Year:          displayYear,
			Action:        action,
			EpisodesCount: markedInTx,
		})
	}
}

func analyzeSeriesCatchupEpisodes(existing *model.Title, episodes []jfCatchupEpisode) (toMark, alreadyWatched int, needsMeta bool) {
	if existing == nil {
		return len(episodes), 0, false
	}
	existingEps := make(map[[2]int]model.Episode)
	for _, season := range existing.Seasons {
		for _, ep := range season.Episodes {
			existingEps[[2]int{season.SeasonNumber, ep.Episode}] = ep
		}
	}
	for _, jfEp := range episodes {
		ex, ok := existingEps[[2]int{jfEp.SeasonNumber, jfEp.EpisodeNumber}]
		if ok && ex.Watched {
			alreadyWatched++
			if ((ex.Name == nil || strings.TrimSpace(*ex.Name) == "") && jfEp.Name != "") ||
				((ex.AirDate == nil || strings.TrimSpace(*ex.AirDate) == "") && jfEp.AirDate != "") {
				needsMeta = true
			}
			continue
		}
		toMark++
	}
	return toMark, alreadyWatched, needsMeta
}

func appendCatchupPreview(summary *JellyfinWatchedCatchupSummary, item JellyfinCatchupPreviewItem) {
	if summary == nil || len(summary.PreviewItems) >= maxJellyfinCatchupPreviewItems {
		return
	}
	summary.PreviewItems = append(summary.PreviewItems, item)
}

func parseJellyfinLastPlayedDate(userData *JellyfinUserData, fallback time.Time) time.Time {
	if userData == nil {
		return fallback
	}
	raw := strings.TrimSpace(userData.LastPlayedDate)
	if raw == "" {
		return fallback
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		"2006-01-02",
	} {
		if t, err := time.Parse(layout, raw); err == nil {
			utc := t.UTC()
			if !utc.IsZero() && utc.Year() >= 1900 {
				return utc
			}
		}
	}
	return fallback
}

func parseJellyfinAirDate(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, layout := range []string{
		"2006-01-02",
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
	} {
		if t, err := time.Parse(layout, trimmed); err == nil {
			utc := t.UTC()
			if !utc.IsZero() && utc.Year() >= 1900 {
				return utc.Format("2006-01-02")
			}
		}
	}
	return ""
}
