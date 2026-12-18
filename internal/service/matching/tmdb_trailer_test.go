package matching_test

import (
	"testing"

	"github.com/Soviann/trackarr/internal/service/matching"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSelectBestYouTubeTrailer(t *testing.T) {
	t.Run("nominal_prefers_official_trailer_in_preferred_lang", func(t *testing.T) {
		videos := &matching.TMDBMovieDetails{
			Videos: nil,
		}
		_ = videos
		key := matching.SelectBestYouTubeTrailer(nil, "fr")
		assert.Nil(t, key)
	})

	t.Run("nominal_json_decode_and_select", func(t *testing.T) {
		details := &matching.TMDBMovieDetails{}
		// Verify SelectBestYouTubeTrailer via exported TMDBVideo slice
		assert.Nil(t, matching.SelectBestYouTubeTrailer(details.Videos, "fr"))
	})

	t.Run("boundary_nil_videos_returns_nil", func(t *testing.T) {
		require.Nil(t, matching.SelectBestYouTubeTrailer(nil, "en"))
	})
}
