package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
)

// JellyfinMovieSyncSummary tracks the outcome of an inbound unwatched media sync run.
type JellyfinMovieSyncSummary struct {
	DryRun    bool `json:"dry_run"`
	Fetched   int  `json:"fetched"`
	Unwatched int  `json:"unwatched"`
	Created   int  `json:"created"`
	Skipped   int  `json:"skipped"`
	Errors    int  `json:"errors"`
}

// SyncUnwatchedMovies fetches movies from Jellyfin, filters to unwatched movies not yet in
// Trackarr, creates them as plan_to_watch with downloaded_at set, and enqueues enrichment tasks.
func (s *JellyfinSyncService) SyncUnwatchedMovies(ctx context.Context) (JellyfinMovieSyncSummary, error) {
	return s.syncUnwatched(ctx, false)
}

// SyncUnwatchedMedia fetches movies and series from Jellyfin, filters to unwatched items not yet in
// Trackarr, creates them as plan_to_watch (with downloaded_at set on movies only), and enqueues enrichment tasks.
func (s *JellyfinSyncService) SyncUnwatchedMedia(ctx context.Context) (JellyfinMovieSyncSummary, error) {
	return s.syncUnwatched(ctx, true)
}

func (s *JellyfinSyncService) syncUnwatched(ctx context.Context, includeSeries bool) (JellyfinMovieSyncSummary, error) {
	var summary JellyfinMovieSyncSummary
	if s == nil {
		return summary, nil
	}

	baseURL, apiKey, userID := s.resolveConfig()
	if baseURL == "" || apiKey == "" || userID == "" {
		return summary, nil
	}
	if s.db == nil {
		if includeSeries {
			return summary, fmt.Errorf("jellyfin unwatched sync: database is not initialized")
		}
		return summary, fmt.Errorf("jellyfin movie sync: database is not initialized")
	}

	var (
		items []JellyfinLibraryItem
		err   error
	)
	if includeSeries {
		items, err = s.FetchUserUnwatchedCandidates(ctx)
		if err != nil {
			return summary, fmt.Errorf("jellyfin unwatched sync: fetch user media: %w", err)
		}
	} else {
		items, err = s.FetchUserMovies(ctx)
		if err != nil {
			return summary, fmt.Errorf("jellyfin movie sync: fetch user movies: %w", err)
		}
	}

	summary.DryRun = s.cfg.DryRun
	summary.Fetched = len(items)

	readTitles := s.titles
	if readTitles == nil {
		readTitles = repository.NewTitleRepository(s.db)
	}
	exclRepo := repository.NewJellyfinExclusionRepository(s.db)

	for _, item := range items {
		if ctx.Err() != nil {
			return summary, ctx.Err()
		}

		titleType, ok := resolveUnwatchedItemType(item.Type, includeSeries)
		if !ok {
			continue
		}
		if item.UserData != nil && item.UserData.Played {
			continue
		}
		summary.Unwatched++

		ids := extractJellyfinProviderIDs(item.ProviderIds)
		externalSourceID := strings.TrimSpace(item.ID)
		name := strings.TrimSpace(item.Name)
		year := clampJellyfinYear(item.ProductionYear)

		if !isIdentifiableJellyfinTitle(titleType, name, ids) {
			summary.Skipped++
			continue
		}

		if externalSourceID != "" {
			excluded, exclErr := exclRepo.IsExcluded(ctx, externalSourceID)
			if exclErr != nil {
				summary.Errors++
				s.log.Error("failed to check Jellyfin exclusion during media sync", "type", titleType, "name", name, "jellyfinID", externalSourceID, "err", exclErr)
				continue
			}
			if excluded {
				summary.Skipped++
				continue
			}
		}

		lookupTVDB := titleType == model.TitleTypeSeries
		imdbPtr, tmdbPtr, tvdbPtr, extIDPtr := optionalJellyfinIDPointers(ids, externalSourceID)
		var lookupTVDBPtr *int64
		if lookupTVDB {
			lookupTVDBPtr = tvdbPtr
		}
		titleName := resolveSyncedTitleName(titleType, name, ids)

		existing, lookupErr := findExistingJellyfinTitle(readTitles, titleType, imdbPtr, tmdbPtr, lookupTVDBPtr, extIDPtr, name, year)
		if lookupErr != nil {
			summary.Errors++
			s.log.Error("failed to lookup existing title during Jellyfin sync", "type", titleType, "name", titleName, "jellyfinID", externalSourceID, "err", lookupErr)
			continue
		}
		if existing != nil {
			summary.Skipped++
			continue
		}

		if s.cfg.DryRun {
			summary.Created++
			continue
		}

		created, createErr := createJellyfinTitleIfMissing(ctx, s.db, jellyfinTitleImport{
			TitleType:        titleType,
			TitleName:        titleName,
			OriginalName:     name,
			Year:             year,
			IDs:              ids,
			ExternalSourceID: externalSourceID,
			MatchSource:      "jellyfin_sync",
			LookupTVDB:       lookupTVDB,
		})
		if createErr != nil {
			summary.Errors++
			s.log.Error("failed to create unwatched title from Jellyfin", "type", titleType, "name", titleName, "jellyfinID", externalSourceID, "err", createErr)
			continue
		}
		if !created {
			summary.Skipped++
			continue
		}
		summary.Created++
	}

	return summary, nil
}

func resolveUnwatchedItemType(rawType string, includeSeries bool) (model.TitleType, bool) {
	if includeSeries {
		switch {
		case strings.EqualFold(rawType, "Movie"):
			return model.TitleTypeMovie, true
		case strings.EqualFold(rawType, "Series"):
			return model.TitleTypeSeries, true
		default:
			return "", false
		}
	}
	if rawType == "" || strings.EqualFold(rawType, "Movie") {
		return model.TitleTypeMovie, true
	}
	return "", false
}
