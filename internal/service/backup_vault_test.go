package service_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBackupVault_Operations(t *testing.T) {
	deps := setupBackupService(t)
	backupDir := t.TempDir()

	t.Run("boundary_empty_or_missing_dir", func(t *testing.T) {
		items, err := deps.svc.ListAutomatedBackups(filepath.Join(backupDir, "nonexistent"))
		require.NoError(t, err)
		assert.Empty(t, items)
	})

	t.Run("nominal_write_list_restore_delete", func(t *testing.T) {
		// Seed a title
		tmdbID := int64(998877)
		createdID := createTestTitle(t, deps.db, &model.Title{
			Type:        model.TitleTypeMovie,
			Year:        2024,
			Status:      model.TitleStatusCompleted,
			MatchStatus: model.MatchStatusConfirmed,
			TMDBID:      &tmdbID,
		}, []model.TitleName{{Language: "en", Name: "Vault Movie", IsPrimary: true}})
		require.Greater(t, createdID, int64(0))

		require.NoError(t, deps.svc.WriteAutomatedBackups(context.Background(), backupDir, 7))

		items, err := deps.svc.ListAutomatedBackups(backupDir)
		require.NoError(t, err)
		require.Len(t, items, 2)

		var jsonFile, dbFile string
		for _, item := range items {
			assert.True(t, item.ValidHeader)
			assert.Greater(t, item.SizeBytes, int64(0))
			if item.Format == "json" {
				jsonFile = item.Filename
			} else {
				dbFile = item.Filename
			}
		}
		require.NotEmpty(t, jsonFile)
		require.NotEmpty(t, dbFile)

		// Dry-run restore of .json.gz
		res, err := deps.svc.RestoreAutomatedJSONBackup(backupDir, jsonFile, true)
		require.NoError(t, err)
		assert.True(t, res.DryRun)
		assert.Equal(t, 1, res.Total)

		// Reject restoring .db.gz from UI
		_, err = deps.svc.RestoreAutomatedJSONBackup(backupDir, dbFile, true)
		assert.Error(t, err)

		// Delete .db.gz
		require.NoError(t, deps.svc.DeleteAutomatedBackup(backupDir, dbFile))
		itemsAfter, err := deps.svc.ListAutomatedBackups(backupDir)
		require.NoError(t, err)
		assert.Len(t, itemsAfter, 1)
	})

	t.Run("error_path_traversal_and_invalid_names", func(t *testing.T) {
		for _, bad := range []string{"", "../etc/passwd", "trackarr-2026-12-18.zip", "foo/trackarr-2026-12-18.json.gz", "trackarr-2026-12-18.db.gz.bak"} {
			_, err := service.ResolveAutomatedBackupPath(backupDir, bad)
			assert.Error(t, err, "expected error for %q", bad)
		}
		err := deps.svc.DeleteAutomatedBackup(backupDir, "trackarr-2000-01-01.json.gz")
		assert.ErrorIs(t, err, os.ErrNotExist)
	})
}
