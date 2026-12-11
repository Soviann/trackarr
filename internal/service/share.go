package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
)

var (
	ErrShareNotFound = errors.New("share not found or revoked")
)

// ShareService manages revocable public single-title share links.
type ShareService struct {
	writeDB       *sql.DB
	shareReadRepo *repository.ShareRepository
	titleReadRepo *repository.TitleRepository
}

// NewShareService creates a new ShareService.
func NewShareService(writeDB *sql.DB, shareReadRepo *repository.ShareRepository, titleReadRepo *repository.TitleRepository) *ShareService {
	return &ShareService{
		writeDB:       writeDB,
		shareReadRepo: shareReadRepo,
		titleReadRepo: titleReadRepo,
	}
}

func hashShareToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// CreateOrGetShare returns the active share link for a title, or creates a new one if none is active.
func (s *ShareService) CreateOrGetShare(ctx context.Context, titleID int64) (*model.CreateTitleShareResponse, error) {
	if _, err := s.titleReadRepo.GetByID(titleID); err != nil {
		return nil, fmt.Errorf("lookup title %d: %w", titleID, err)
	}

	existing, err := s.shareReadRepo.GetActiveByTitleID(ctx, titleID)
	if err != nil {
		return nil, err
	}
	if existing != nil && existing.Token != "" {
		return &model.CreateTitleShareResponse{
			Share:    existing,
			ShareURL: "/s/" + existing.Token,
		}, nil
	}

	rawBytes := make([]byte, 32)
	if _, err := rand.Read(rawBytes); err != nil {
		return nil, fmt.Errorf("generate share token: %w", err)
	}
	rawToken := base64.RawURLEncoding.EncodeToString(rawBytes)
	tokenHash := hashShareToken(rawToken)
	tokenPrefix := rawToken
	if len(tokenPrefix) > 8 {
		tokenPrefix = tokenPrefix[:8]
	}

	var created *model.TitleShare
	err = database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		writer := repository.NewShareWriter(tx)
		// Revoke any legacy active share without a stored token before inserting.
		if existing != nil {
			if _, revErr := writer.RevokeByTitleID(ctx, titleID); revErr != nil {
				return revErr
			}
		}
		var crErr error
		created, crErr = writer.Create(ctx, titleID, rawToken, tokenHash, tokenPrefix)
		return crErr
	})
	if err != nil {
		return nil, err
	}

	return &model.CreateTitleShareResponse{
		Share:    created,
		ShareURL: "/s/" + rawToken,
	}, nil
}

// GetActiveByTitleID returns the active share link for a title, or nil if none is active.
func (s *ShareService) GetActiveByTitleID(ctx context.Context, titleID int64) (*model.CreateTitleShareResponse, error) {
	existing, err := s.shareReadRepo.GetActiveByTitleID(ctx, titleID)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, nil
	}
	shareURL := ""
	if existing.Token != "" {
		shareURL = "/s/" + existing.Token
	}
	return &model.CreateTitleShareResponse{
		Share:    existing,
		ShareURL: shareURL,
	}, nil
}

// RevokeByTitleID revokes any active share link for the given title.
func (s *ShareService) RevokeByTitleID(ctx context.Context, titleID int64) error {
	return database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		_, err := repository.NewShareWriter(tx).RevokeByTitleID(ctx, titleID)
		return err
	})
}

// RevokeByID revokes a specific share link by its ID.
func (s *ShareService) RevokeByID(ctx context.Context, id int64) error {
	err := database.WithTxContext(ctx, s.writeDB, func(tx *sql.Tx) error {
		return repository.NewShareWriter(tx).RevokeByID(ctx, id)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return ErrShareNotFound
	}
	return err
}

// ListActive returns all active share links with title metadata for Admin management.
func (s *ShareService) ListActive(ctx context.Context) ([]*model.TitleShareWithTitle, error) {
	shares, err := s.shareReadRepo.ListActiveWithTitle(ctx)
	if err != nil {
		return nil, err
	}
	if shares == nil {
		return []*model.TitleShareWithTitle{}, nil
	}
	return shares, nil
}

// GetPublicTitle resolves a raw share token into a strictly whitelisted PublicSharedTitle DTO.
func (s *ShareService) GetPublicTitle(ctx context.Context, rawToken string) (*model.PublicSharedTitle, error) {
	if rawToken == "" {
		return nil, ErrShareNotFound
	}
	tokenHash := hashShareToken(rawToken)
	share, err := s.shareReadRepo.GetActiveByTokenHash(ctx, tokenHash)
	if err != nil {
		return nil, err
	}
	if share == nil {
		return nil, ErrShareNotFound
	}

	title, err := s.titleReadRepo.GetByID(share.TitleID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrShareNotFound
		}
		return nil, err
	}

	displayName := title.PrimaryName()
	if displayName == "" && title.OriginalTitle != nil {
		displayName = *title.OriginalTitle
	}

	seasonCount := 0
	for _, sec := range title.Seasons {
		if sec.SeasonNumber > 0 {
			seasonCount++
		}
	}
	if seasonCount == 0 && len(title.Seasons) > 0 {
		seasonCount = len(title.Seasons)
	}

	return &model.PublicSharedTitle{
		Title:          displayName,
		OriginalTitle:  title.OriginalTitle,
		Year:           title.Year,
		ReleaseDate:    title.ReleaseDate,
		Type:           title.Type,
		IsAnime:        title.IsAnime,
		SeriesStatus:   title.SeriesStatus,
		OriginCountry:  title.OriginCountry,
		Runtime:        title.Runtime,
		SeasonCount:    seasonCount,
		Overview:       title.Overview,
		Genres:         title.Genres,
		WatchProviders: title.WatchProviders,
		CoverURL:       title.CoverURL,
		AccentHex:      title.AccentHex,
		MyRating:       title.MyRating,
		TMDBRating:     title.TMDBRating,
		AniListRating:  title.AniListRating,
		TMDBID:         title.TMDBID,
		IMDBID:         title.IMDBID,
		AniListID:      title.AniListID,
		Credits:        title.Credits,
	}, nil
}
