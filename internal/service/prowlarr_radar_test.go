package service_test

import (
	"testing"

	"github.com/Soviann/trackarr/internal/service"
	"github.com/stretchr/testify/assert"
)

func TestParseReleaseMeta(t *testing.T) {
	t.Run("nominal_4k_dv_remux_multi_vff_hevc", func(t *testing.T) {
		q := service.ParseReleaseMeta("Dune.Part.Two.2024.2160p.UHD.BluRay.REMUX.DV.HDR10.MULTI.VFF.HEVC-FGT")
		assert.Equal(t, "4K", q.Resolution)
		assert.Equal(t, "REMUX", q.Source)
		assert.Equal(t, "DV", q.HDR)
		assert.Equal(t, "HEVC", q.Codec)
		assert.False(t, q.IsCAM)
		assert.Equal(t, []string{"MULTI", "VFF"}, q.Languages)
	})

	t.Run("boundary_cam_ts_detected", func(t *testing.T) {
		q := service.ParseReleaseMeta("Some.Movie.2026.1080p.HDCAM.FRENCH.x264")
		assert.Equal(t, "1080p", q.Resolution)
		assert.True(t, q.IsCAM)
		assert.Equal(t, []string{"FRENCH"}, q.Languages)
	})

	t.Run("boundary_empty_or_no_tags", func(t *testing.T) {
		q := service.ParseReleaseMeta("")
		assert.Empty(t, q.Resolution)
		assert.Empty(t, q.Source)
		assert.Empty(t, q.Languages)
		assert.False(t, q.IsCAM)
	})
}
