package matching

import (
	"context"
	"fmt"
	"math"
)

const saveMediaListEntryMutation = `
mutation ($mediaId: Int!, $status: MediaListStatus!, $progress: Int, $scoreRaw: Int) {
  SaveMediaListEntry(mediaId: $mediaId, status: $status, progress: $progress, scoreRaw: $scoreRaw) {
    id
  }
}`

const (
	viewerIDQuery = `query { Viewer { id } }`

	viewerMediaListQuery = `
query ($userId: Int!, $chunk: Int!, $perChunk: Int!) {
  MediaListCollection(userId: $userId, type: ANIME, chunk: $chunk, perChunk: $perChunk) {
    hasNextChunk
    lists {
      isCustomList
      entries {
        mediaId
        status
        progress
        score(format: POINT_100)
        updatedAt
        media {
          id
          idMal
          title { romaji english }
          format
          episodes
          seasonYear
          duration
          countryOfOrigin
          description(asHtml: false)
          genres
          coverImage { extraLarge large }
          startDate { year month day }
        }
      }
    }
  }
}`

	mediaListPerChunk  = 500
	mediaListMaxChunks = 20
)

// AniListMediaListEntry represents a single deduplicated entry from the
// authenticated viewer's AniList ANIME MediaListCollection.
type AniListMediaListEntry struct {
	MediaID   int64          `json:"mediaId"`
	Status    string         `json:"status"`
	Progress  int            `json:"progress"`
	ScoreRaw  int            `json:"scoreRaw"` // rounded 0..100 from score(format: POINT_100)
	UpdatedAt int64          `json:"updatedAt"`
	Media     AniListDetails `json:"media"`
}

// SaveMediaListEntryInput captures every field SaveMediaListEntry ever sends.
// Score is on our 1..10 scale; AniList stores out of 100 (scoreRaw), so we
// multiply by 10 before sending. A nil Score omits the field entirely.
type SaveMediaListEntryInput struct {
	MediaID  int64
	Status   string // CURRENT | COMPLETED | PLANNING | DROPPED | PAUSED | REPEATING
	Progress int
	Score    *int // nil → omit; otherwise 1..10 (converted to /100 on the wire)
}

// SaveMediaListEntry upserts a media list entry on AniList.
// Returns TokenInvalidError when the token is rejected (HTTP 401).
func (c *AniListClient) SaveMediaListEntry(ctx context.Context, in SaveMediaListEntryInput, accessToken string) error {
	if in.MediaID == 0 {
		return fmt.Errorf("anilist: missing mediaId")
	}
	vars := map[string]any{
		"mediaId":  in.MediaID,
		"status":   in.Status,
		"progress": in.Progress,
	}
	if in.Score != nil {
		vars["scoreRaw"] = *in.Score * 10
	}
	return c.queryAuthenticated(ctx, saveMediaListEntryMutation, vars, accessToken)
}

// SyncRating remains as a thin wrapper for backward compatibility with the
// existing test (TestAniListSyncRating). New callers MUST use SaveMediaListEntry.
func (c *AniListClient) SyncRating(ctx context.Context, anilistID int64, rating int, accessToken string) error {
	return c.SaveMediaListEntry(ctx, SaveMediaListEntryInput{
		MediaID: anilistID,
		Status:  "COMPLETED",
		Score:   &rating,
	}, accessToken)
}

type rawAniListMediaListResponse struct {
	MediaListCollection struct {
		HasNextChunk bool `json:"hasNextChunk"`
		Lists        []struct {
			IsCustomList bool `json:"isCustomList"`
			Entries      []struct {
				MediaID   int64   `json:"mediaId"`
				Status    string  `json:"status"`
				Progress  int     `json:"progress"`
				Score     float64 `json:"score"`
				UpdatedAt int64   `json:"updatedAt"`
				Media     struct {
					ID    int64  `json:"id"`
					MALID *int64 `json:"idMal"`
					Title struct {
						Romaji  string `json:"romaji"`
						English string `json:"english"`
					} `json:"title"`
					Format          string   `json:"format"`
					Episodes        *int     `json:"episodes"`
					SeasonYear      *int     `json:"seasonYear"`
					Duration        *int     `json:"duration"`
					CountryOfOrigin string   `json:"countryOfOrigin"`
					Description     string   `json:"description"`
					Genres          []string `json:"genres"`
					CoverImage      struct {
						ExtraLarge string `json:"extraLarge"`
						Large      string `json:"large"`
					} `json:"coverImage"`
					StartDate struct {
						Year  *int `json:"year"`
						Month *int `json:"month"`
						Day   *int `json:"day"`
					} `json:"startDate"`
				} `json:"media"`
			} `json:"entries"`
		} `json:"lists"`
	} `json:"MediaListCollection"`
}

// GetViewerMediaList fetches the authenticated viewer's ANIME list from AniList,
// paginating across chunks (capped at 20) and deduplicating entries by mediaId
// (preferring non-custom list entries over custom lists, and newer updatedAt on tie).
func (c *AniListClient) GetViewerMediaList(ctx context.Context, accessToken string) ([]AniListMediaListEntry, error) {
	var viewerResp struct {
		Viewer struct {
			ID int64 `json:"id"`
		} `json:"Viewer"`
	}
	if err := c.queryAuthenticatedJSON(ctx, viewerIDQuery, nil, accessToken, &viewerResp); err != nil {
		return nil, fmt.Errorf("get viewer: %w", err)
	}
	if viewerResp.Viewer.ID == 0 {
		return nil, fmt.Errorf("anilist: viewer id missing")
	}

	type dedupedEntry struct {
		entry    AniListMediaListEntry
		isCustom bool
	}
	idxByMediaID := make(map[int64]int)
	deduped := make([]dedupedEntry, 0)

	for chunk := 1; chunk <= mediaListMaxChunks; chunk++ {
		var colResp rawAniListMediaListResponse
		vars := map[string]any{
			"userId":   viewerResp.Viewer.ID,
			"chunk":    chunk,
			"perChunk": mediaListPerChunk,
		}
		if err := c.queryAuthenticatedJSON(ctx, viewerMediaListQuery, vars, accessToken, &colResp); err != nil {
			return nil, fmt.Errorf("get viewer media list (chunk %d): %w", chunk, err)
		}

		for _, list := range colResp.MediaListCollection.Lists {
			for _, e := range list.Entries {
				if e.MediaID == 0 {
					continue
				}
				coverURL := e.Media.CoverImage.ExtraLarge
				if coverURL == "" {
					coverURL = e.Media.CoverImage.Large
				}
				candidate := dedupedEntry{
					isCustom: list.IsCustomList,
					entry: AniListMediaListEntry{
						MediaID:   e.MediaID,
						Status:    e.Status,
						Progress:  e.Progress,
						ScoreRaw:  int(math.Round(e.Score)),
						UpdatedAt: e.UpdatedAt,
						Media: AniListDetails{
							ID:              e.Media.ID,
							MALID:           e.Media.MALID,
							RomajiTitle:     e.Media.Title.Romaji,
							EnglishTitle:    e.Media.Title.English,
							Episodes:        e.Media.Episodes,
							Format:          e.Media.Format,
							SeasonYear:      e.Media.SeasonYear,
							CoverURL:        coverURL,
							Description:     cleanAniListDescription(e.Media.Description),
							Genres:          e.Media.Genres,
							Duration:        e.Media.Duration,
							StartDate:       formatAniListDate(e.Media.StartDate.Year, e.Media.StartDate.Month, e.Media.StartDate.Day),
							CountryOfOrigin: normalizeCountry(e.Media.CountryOfOrigin),
						},
					},
				}

				if idx, exists := idxByMediaID[e.MediaID]; !exists {
					idxByMediaID[e.MediaID] = len(deduped)
					deduped = append(deduped, candidate)
				} else {
					existing := deduped[idx]
					replace := (existing.isCustom && !candidate.isCustom) ||
						(existing.isCustom == candidate.isCustom && candidate.entry.UpdatedAt > existing.entry.UpdatedAt)
					if replace {
						deduped[idx] = candidate
					}
				}
			}
		}

		if !colResp.MediaListCollection.HasNextChunk {
			break
		}
	}

	entries := make([]AniListMediaListEntry, len(deduped))
	for i, d := range deduped {
		entries[i] = d.entry
	}
	return entries, nil
}
