package service_test

import (
	"testing"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotifI18n_FR_And_EN(t *testing.T) {
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	defer db.Close()

	settings := repository.NewSettingRepository(db)

	// 1. Default (unset metadata_language) resolves to French
	assert.Equal(t, "fr", service.ResolveNotifLang(nil))
	assert.Equal(t, "fr", service.ResolveNotifLang(settings))
	assert.Equal(t, "« Inception » est disponible au visionnage", service.FormatMovieDownloaded(settings, "Inception"))
	assert.Equal(t, "« Arcane » S01E03 est disponible", service.FormatEpisodeDownloaded(settings, "Arcane", 1, 3))
	assert.Equal(t, "« Arcane » (4 épisodes) sont disponibles", service.FormatEpisodesDownloaded(settings, "Arcane", 4))
	assert.Equal(t, "Andor — Série terminée", service.FormatSeriesEnded(settings, "Andor"))
	assert.Equal(t, "Citadelle — Série annulée", service.FormatSeriesCancelled(settings, "Citadelle"))
	assert.Equal(t, "Noter « Dune » ? Vous venez de voir ce film", service.FormatRatingPromptMovie(settings, "Dune"))
	assert.Equal(t, "Noter « Severance » ? Vous avez terminé la saison 2", service.FormatRatingPromptSeason(settings, "Severance", 2))
	assert.Equal(t, "Tâche échouée — Impossible de traiter : Frieren", service.FormatDeadTask(settings, "Frieren"))
	wTitle, wBody := service.FormatWrappedReady(settings, 2026)
	assert.Equal(t, "Trackarr Wrapped", wTitle)
	assert.Contains(t, wBody, "2026")
	assert.Contains(t, wBody, "prêt")
	tTitle, tBody := service.FormatTestNotification(settings, "ntfy")
	assert.Equal(t, "Trackarr — Test", tTitle)
	assert.Contains(t, tBody, "réussi")

	// 2. English setting ("en" and "en-US")
	for _, lang := range []string{"en", "en-US"} {
		testutil.SetSetting(t, db, repository.SettingKeyMetadataLanguage, lang)
		assert.Equal(t, "en", service.ResolveNotifLang(settings))
		assert.Equal(t, `"Inception" is now available to watch`, service.FormatMovieDownloaded(settings, "Inception"))
		assert.Equal(t, `"Arcane" S01E03 is now available`, service.FormatEpisodeDownloaded(settings, "Arcane", 1, 3))
		assert.Equal(t, `"Arcane" (4 episodes) are now available`, service.FormatEpisodesDownloaded(settings, "Arcane", 4))
		assert.Equal(t, "Andor — Series ended", service.FormatSeriesEnded(settings, "Andor"))
		assert.Equal(t, "Citadelle — Series cancelled", service.FormatSeriesCancelled(settings, "Citadelle"))
		assert.Equal(t, `Rate "Dune"? You just watched this movie`, service.FormatRatingPromptMovie(settings, "Dune"))
		assert.Equal(t, `Rate "Severance"? You finished season 2`, service.FormatRatingPromptSeason(settings, "Severance", 2))
		assert.Equal(t, "Task failed — Unable to process: Frieren", service.FormatDeadTask(settings, "Frieren"))
		_, wBodyEN := service.FormatWrappedReady(settings, 2026)
		assert.Contains(t, wBodyEN, "ready")
		_, tBodyEN := service.FormatTestNotification(settings, "ntfy")
		assert.Contains(t, tBodyEN, "succeeded")
	}
}
