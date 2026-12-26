package service

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/notifications"
)

type ArrWebhookService struct {
	writeDB     *sql.DB
	titleRepo   *repository.TitleRepository
	settings    *repository.SettingRepository
	push        PushNotifier
	eventBroker *EventBroker
}

// SetEventBroker attaches an optional SSE broker to broadcast post-commit webhook mutations.
func (s *ArrWebhookService) SetEventBroker(b *EventBroker) {
	if s == nil {
		return
	}
	s.eventBroker = b
}

func (s *ArrWebhookService) publishTitleMutated(titleID int64) {
	s.eventBroker.Publish("title.mutated", map[string]any{
		"title_id": titleID,
		"source":   "arr_webhook",
	})
}

func NewArrWebhookService(
	writeDB *sql.DB,
	titleRepo *repository.TitleRepository,
	settings *repository.SettingRepository,
	push PushNotifier,
) *ArrWebhookService {
	return &ArrWebhookService{
		writeDB:   writeDB,
		titleRepo: titleRepo,
		settings:  settings,
		push:      push,
	}
}

// ProcessArrWebhook handles an incoming webhook from Radarr or Sonarr.
func (s *ArrWebhookService) ProcessArrWebhook(ctx context.Context, payload *model.ArrWebhookPayload) error {
	if payload == nil {
		return nil
	}

	switch payload.EventType {
	case "Test":
		log.Printf("arr webhook: test event received (instance: %s)", payload.InstanceName)
		return nil
	case "Download", "Upgrade":
		if payload.Movie != nil {
			return s.processRadarrDownload(ctx, payload.Movie)
		}
		if payload.Series != nil {
			return s.processSonarrDownload(ctx, payload.Series, payload.Episodes)
		}
		return nil
	case "MovieFileDelete":
		if payload.Movie != nil {
			return s.processRadarrDelete(ctx, payload.Movie, false)
		}
		return nil
	case "MovieDelete":
		if payload.Movie != nil {
			return s.processRadarrDelete(ctx, payload.Movie, true)
		}
		return nil
	case "EpisodeFileDelete":
		if payload.Series != nil {
			return s.processSonarrEpisodeFileDelete(ctx, payload.Series, payload.Episodes)
		}
		return nil
	case "SeriesDelete":
		if payload.Series != nil {
			return s.processSonarrSeriesDelete(ctx, payload.Series)
		}
		return nil
	default:
		log.Printf("arr webhook: ignored unhandled eventType %q", payload.EventType)
		return nil
	}
}

func (s *ArrWebhookService) findMovieTitle(movie *model.ArrMoviePayload) (*model.Title, error) {
	var targetTitle *model.Title
	var err error
	if movie.ID > 0 {
		targetTitle, err = s.titleRepo.FindByRadarrID(movie.ID)
	}
	if targetTitle == nil && movie.TMDBID > 0 {
		movieType := model.TitleTypeMovie
		targetTitle, err = s.titleRepo.FindByExternalID(nil, &movie.TMDBID, nil, nil, nil, &movieType)
	}
	if targetTitle == nil && movie.IMDBID != "" {
		movieType := model.TitleTypeMovie
		targetTitle, err = s.titleRepo.FindByExternalID(&movie.IMDBID, nil, nil, nil, nil, &movieType)
	}
	return targetTitle, err
}

func (s *ArrWebhookService) findSeriesTitle(series *model.ArrSeriesPayload) (*model.Title, error) {
	var targetTitle *model.Title
	var err error
	if series.ID > 0 {
		targetTitle, err = s.titleRepo.FindBySonarrID(series.ID)
	}
	if targetTitle == nil && series.TVDBID > 0 {
		seriesType := model.TitleTypeSeries
		targetTitle, err = s.titleRepo.FindByExternalID(nil, nil, nil, nil, &series.TVDBID, &seriesType)
	}
	if targetTitle == nil && series.IMDBID != "" {
		seriesType := model.TitleTypeSeries
		targetTitle, err = s.titleRepo.FindByExternalID(&series.IMDBID, nil, nil, nil, nil, &seriesType)
	}
	return targetTitle, err
}

func (s *ArrWebhookService) processRadarrDelete(ctx context.Context, movie *model.ArrMoviePayload, clearRadarrID bool) error {
	targetTitle, _ := s.findMovieTitle(movie)
	if targetTitle == nil {
		return nil
	}

	err := database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		return repository.NewTitleWriter(tx).Update(ctx, targetTitle.ID, repository.TitleUpdate{
			ClearRadarrID:     clearRadarrID,
			ClearDownloadedAt: true,
		})
	})
	if err != nil {
		return fmt.Errorf("process radarr delete: %w", err)
	}
	s.publishTitleMutated(targetTitle.ID)
	return nil
}

func (s *ArrWebhookService) processSonarrEpisodeFileDelete(ctx context.Context, series *model.ArrSeriesPayload, episodes []model.ArrEpisodePayload) error {
	targetTitle, _ := s.findSeriesTitle(series)
	if targetTitle == nil {
		return nil
	}

	targeted := false
	err := database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		ew := repository.NewEpisodeWriter(tx)
		for _, ep := range episodes {
			if ep.SeasonNumber >= 0 && ep.EpisodeNumber > 0 {
				if err := ew.ClearDownloadedBySeasonAndEpisode(ctx, targetTitle.ID, ep.SeasonNumber, ep.EpisodeNumber); err != nil {
					return err
				}
				targeted = true
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("process sonarr episode file delete: %w", err)
	}
	if targeted {
		s.publishTitleMutated(targetTitle.ID)
	}
	return nil
}

func (s *ArrWebhookService) processSonarrSeriesDelete(ctx context.Context, series *model.ArrSeriesPayload) error {
	targetTitle, _ := s.findSeriesTitle(series)
	if targetTitle == nil {
		return nil
	}

	err := database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		if err := repository.NewTitleWriter(tx).Update(ctx, targetTitle.ID, repository.TitleUpdate{
			ClearSonarrID:      true,
			SetSonarrDeletedAt: true,
			ClearDownloadedAt:  true,
		}); err != nil {
			return err
		}
		return repository.NewEpisodeWriter(tx).ClearDownloadedForTitle(ctx, targetTitle.ID)
	})
	if err != nil {
		return fmt.Errorf("process sonarr series delete: %w", err)
	}
	s.publishTitleMutated(targetTitle.ID)
	return nil
}

func (s *ArrWebhookService) processRadarrDownload(ctx context.Context, movie *model.ArrMoviePayload) error {
	targetTitle, err := s.findMovieTitle(movie)

	if targetTitle == nil {
		log.Printf("arr webhook: movie not found in library: %q (tmdb: %d, radarr: %d, err: %v)", movie.Title, movie.TMDBID, movie.ID, err)
		return nil
	}

	now := time.Now().UTC()
	err = database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		tw := repository.NewTitleWriter(tx)
		if err := tw.MarkDownloaded(ctx, targetTitle.ID, now); err != nil {
			return err
		}
		if targetTitle.RadarrID == nil && movie.ID > 0 {
			if err := tw.Update(ctx, targetTitle.ID, repository.TitleUpdate{RadarrID: &movie.ID}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("process radarr download: %w", err)
	}
	s.publishTitleMutated(targetTitle.ID)

	// Post-commit side effect: send notification if enabled
	if s.push != nil && IsNotificationEnabled(s.settings, NotifMediaDownloaded) {
		name := targetTitle.PrimaryName()
		if name == "" {
			name = movie.Title
		}
		body := FormatMovieDownloaded(s.settings, name)
		link := fmt.Sprintf("/title/%d", targetTitle.ID)
		notifCtx := notifications.WithEvent(ctx, notifications.EventMediaDownloaded)
		notifCtx = notifications.WithTag(notifCtx, fmt.Sprintf("media_downloaded:%d", targetTitle.ID))
		notifCtx = notifications.WithDownloadMeta(notifCtx, notifications.DownloadMeta{
			TitleID:   targetTitle.ID,
			TitleName: name,
			IsMovie:   true,
		})
		if pushErr := s.push.SendNotification(notifCtx, "Trackarr", body, link); pushErr != nil {
			log.Printf("arr webhook: send notification error: %v", pushErr)
		}
	}

	return nil
}

func (s *ArrWebhookService) processSonarrDownload(ctx context.Context, series *model.ArrSeriesPayload, episodes []model.ArrEpisodePayload) error {
	targetTitle, err := s.findSeriesTitle(series)

	if targetTitle == nil {
		log.Printf("arr webhook: series not found in library: %q (tvdb: %d, sonarr: %d, err: %v)", series.Title, series.TVDBID, series.ID, err)
		return nil
	}

	now := time.Now().UTC()
	mutated := false
	err = database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		tw := repository.NewTitleWriter(tx)
		ew := repository.NewEpisodeWriter(tx)

		if targetTitle.SonarrID == nil && series.ID > 0 {
			if err := tw.Update(ctx, targetTitle.ID, repository.TitleUpdate{SonarrID: &series.ID}); err != nil {
				return err
			}
			mutated = true
		}

		for _, ep := range episodes {
			if ep.SeasonNumber >= 0 && ep.EpisodeNumber > 0 {
				if _, err := ew.MarkDownloadedBySeasonAndEpisode(ctx, targetTitle.ID, ep.SeasonNumber, ep.EpisodeNumber, now); err != nil {
					log.Printf("arr webhook: mark episode downloaded error (title %d S%dE%d): %v", targetTitle.ID, ep.SeasonNumber, ep.EpisodeNumber, err)
					continue
				}
				mutated = true
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("process sonarr download: %w", err)
	}
	if mutated {
		s.publishTitleMutated(targetTitle.ID)
	}

	// Post-commit side effect: send notification if enabled
	if s.push != nil && IsNotificationEnabled(s.settings, NotifMediaDownloaded) && len(episodes) > 0 {
		name := targetTitle.PrimaryName()
		if name == "" {
			name = series.Title
		}
		var body string
		if len(episodes) == 1 {
			body = FormatEpisodeDownloaded(s.settings, name, episodes[0].SeasonNumber, episodes[0].EpisodeNumber)
		} else {
			body = FormatEpisodesDownloaded(s.settings, name, len(episodes))
		}
		link := fmt.Sprintf("/title/%d", targetTitle.ID)
		notifCtx := notifications.WithEvent(ctx, notifications.EventMediaDownloaded)
		notifCtx = notifications.WithTag(notifCtx, fmt.Sprintf("media_downloaded:%d", targetTitle.ID))
		notifCtx = notifications.WithDownloadMeta(notifCtx, notifications.DownloadMeta{
			TitleID:      targetTitle.ID,
			TitleName:    name,
			EpisodeCount: len(episodes),
			IsMovie:      false,
		})
		if pushErr := s.push.SendNotification(notifCtx, "Trackarr", body, link); pushErr != nil {
			log.Printf("arr webhook: send notification error: %v", pushErr)
		}
	}

	return nil
}
