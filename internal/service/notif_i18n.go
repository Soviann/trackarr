package service

import (
	"fmt"
	"strings"

	"github.com/Soviann/trackarr/internal/repository"
)

// ResolveNotifLang returns "en" when metadata_language is configured to English,
// and defaults to "fr" (matching Trackarr's default metadata_language).
func ResolveNotifLang(settings *repository.SettingRepository) string {
	if settings == nil {
		return "fr"
	}
	raw, err := settings.Get(repository.SettingKeyMetadataLanguage)
	if err != nil {
		return "fr"
	}
	norm := strings.ToLower(strings.TrimSpace(raw))
	if norm == "en" || strings.HasPrefix(norm, "en-") || strings.HasPrefix(norm, "en_") || norm == "english" {
		return "en"
	}
	return "fr"
}

// FormatMovieDownloaded formats a localized alert when a movie is imported by Radarr.
func FormatMovieDownloaded(settings *repository.SettingRepository, name string) string {
	if ResolveNotifLang(settings) == "en" {
		return fmt.Sprintf("%q is now available to watch", name)
	}
	return fmt.Sprintf("« %s » est disponible au visionnage", name)
}

// FormatEpisodeDownloaded formats a localized alert when a single episode is imported by Sonarr.
func FormatEpisodeDownloaded(settings *repository.SettingRepository, name string, season, episode int) string {
	if ResolveNotifLang(settings) == "en" {
		return fmt.Sprintf("%q S%02dE%02d is now available", name, season, episode)
	}
	return fmt.Sprintf("« %s » S%02dE%02d est disponible", name, season, episode)
}

// FormatEpisodesDownloaded formats a localized alert when multiple episodes are imported by Sonarr.
func FormatEpisodesDownloaded(settings *repository.SettingRepository, name string, count int) string {
	if ResolveNotifLang(settings) == "en" {
		return fmt.Sprintf("%q (%d episodes) are now available", name, count)
	}
	return fmt.Sprintf("« %s » (%d épisodes) sont disponibles", name, count)
}

// FormatSeriesEnded formats a localized alert when a series flips to ended.
func FormatSeriesEnded(settings *repository.SettingRepository, name string) string {
	if ResolveNotifLang(settings) == "en" {
		return fmt.Sprintf("%s — Series ended", name)
	}
	return fmt.Sprintf("%s — Série terminée", name)
}

// FormatSeriesCancelled formats a localized alert when a series flips to cancelled.
func FormatSeriesCancelled(settings *repository.SettingRepository, name string) string {
	if ResolveNotifLang(settings) == "en" {
		return fmt.Sprintf("%s — Series cancelled", name)
	}
	return fmt.Sprintf("%s — Série annulée", name)
}

// FormatRatingPromptMovie formats a localized rating reminder after finishing a movie.
func FormatRatingPromptMovie(settings *repository.SettingRepository, name string) string {
	if ResolveNotifLang(settings) == "en" {
		return fmt.Sprintf("Rate %q? You just watched this movie", name)
	}
	return fmt.Sprintf("Noter « %s » ? Vous venez de voir ce film", name)
}

// FormatRatingPromptSeason formats a localized rating reminder after finishing a season.
func FormatRatingPromptSeason(settings *repository.SettingRepository, name string, season int) string {
	if ResolveNotifLang(settings) == "en" {
		return fmt.Sprintf("Rate %q? You finished season %d", name, season)
	}
	return fmt.Sprintf("Noter « %s » ? Vous avez terminé la saison %d", name, season)
}

// FormatDeadTask formats a localized alert when a background enrichment task permanently fails.
func FormatDeadTask(settings *repository.SettingRepository, name string) string {
	if ResolveNotifLang(settings) == "en" {
		return fmt.Sprintf("Task failed — Unable to process: %s", name)
	}
	return fmt.Sprintf("Tâche échouée — Impossible de traiter : %s", name)
}

// FormatWrappedReady formats a localized alert when an annual Trackarr Wrapped snapshot completes.
func FormatWrappedReady(settings *repository.SettingRepository, year int) (title, body string) {
	if ResolveNotifLang(settings) == "en" {
		return "Trackarr Wrapped", fmt.Sprintf("✨ Your %d Trackarr Wrapped is ready! Explore your year in media.", year)
	}
	return "Trackarr Wrapped", fmt.Sprintf("✨ Votre Trackarr Wrapped %d est prêt ! Découvrez votre rétrospective de l'année.", year)
}

// FormatAniListTokenExpired formats a localized alert when the stored AniList OAuth token is rejected.
func FormatAniListTokenExpired(settings *repository.SettingRepository) (title, body string) {
	if ResolveNotifLang(settings) == "en" {
		return "AniList token expired", "Your AniList session was rejected. Reconnect your account to resume syncing."
	}
	return "Jeton AniList expiré", "Votre session AniList a été rejetée. Reconnectez votre compte pour reprendre la synchronisation."
}

// FormatTestNotification formats a localized test notification for a specific channel.
func FormatTestNotification(settings *repository.SettingRepository, channel string) (title, body string) {
	if ResolveNotifLang(settings) == "en" {
		return "Trackarr — Test", fmt.Sprintf("Test notification (%s) succeeded!", channel)
	}
	return "Trackarr — Test", fmt.Sprintf("Test de notification (%s) réussi !", channel)
}
