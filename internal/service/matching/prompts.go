package matching

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Soviann/trackarr/internal/model"
)

type promptGenerator func(ctx context.Context, prompt string) (string, error)

func formatEpisodeHints(h EpisodeHints, nameLabel, guidance string) string {
	if h.EpisodeName == "" && h.SeasonNumber <= 0 && h.EpisodeNumber <= 0 && h.EpisodeIMDBID == "" {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\nEpisode clues (from scrobble):\n")
	if h.EpisodeName != "" {
		fmt.Fprintf(&sb, "- %s: %q\n", nameLabel, h.EpisodeName)
	}
	if h.SeasonNumber > 0 || h.EpisodeNumber > 0 {
		fmt.Fprintf(&sb, "- Season: %d, Episode: %d\n", h.SeasonNumber, h.EpisodeNumber)
	}
	if h.EpisodeIMDBID != "" {
		fmt.Fprintf(&sb, "- Episode IMDb ID: %s\n", h.EpisodeIMDBID)
	}
	sb.WriteString(guidance)
	sb.WriteByte('\n')
	return sb.String()
}

func generateJSON[T any](ctx context.Context, gen promptGenerator, genOp, parseOp, prompt string) (*T, error) {
	body, err := gen(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", genOp, err)
	}
	var result T
	if err := parseJSONFromResponse(body, &result); err != nil {
		return nil, fmt.Errorf("%s: %w", parseOp, err)
	}
	return &result, nil
}

func aiVerifyMatch(ctx context.Context, gen promptGenerator, source PlexInfo, candidate MatchCandidate, hints ...EpisodeHints) (*MatchVerification, error) {
	var episodeSection string
	if len(hints) > 0 {
		episodeSection = formatEpisodeHints(
			hints[0],
			"Episode Name",
			"Use these episode clues to confirm if this specific episode belongs to the candidate's catalog.",
		)
	}

	prompt := fmt.Sprintf(`You are a media matching verification system. Determine if the candidate match is correct for the source title.

Source (from Plex):
- Title: %q
- Year: %d
- Type: %s
%s
Candidate match:
- Title: %q
- Year: %d
- TMDB ID: %d
- IMDB ID: %s

Respond with ONLY a JSON object (no markdown, no explanation outside JSON):
{"confirmed": true/false, "confidence": "high"/"medium"/"low", "reason": "brief explanation"}`,
		source.Title, source.Year, source.Type,
		episodeSection,
		candidate.Title, candidate.Year, candidate.TMDBID, candidate.IMDBID)

	return generateJSON[MatchVerification](ctx, gen, "verify match", "parse verify response", prompt)
}

func aiDisambiguateCandidates(ctx context.Context, gen promptGenerator, source PlexInfo, candidates []DisambiguationCandidate, hints EpisodeHints) (*DisambiguationResult, error) {
	if len(candidates) == 0 {
		return nil, nil
	}

	var sb strings.Builder
	sb.WriteString("You are a media matching disambiguation system. Determine which candidate from TMDB is the exact correct match for the source title.\n\n")
	sb.WriteString("Source title:\n")
	fmt.Fprintf(&sb, "- Title: %q\n", source.Title)
	if source.Year > 0 {
		fmt.Fprintf(&sb, "- Year: %d\n", source.Year)
	}
	if source.Type != "" {
		fmt.Fprintf(&sb, "- Type: %s\n", source.Type)
	}

	sb.WriteString(formatEpisodeHints(
		hints,
		"Episode Title",
		"Use these episode clues to determine which candidate series this specific episode belongs to (e.g. check which candidate series has this episode name, episode number, or episode IMDb ID in its catalog).",
	))

	sb.WriteString("\nCandidate matches:\n")
	for i, cand := range candidates {
		fmt.Fprintf(&sb, "Candidate %d:\n", i+1)
		fmt.Fprintf(&sb, "- TMDB ID: %d\n", cand.TMDBID)
		fmt.Fprintf(&sb, "- Title: %q\n", cand.Title)
		fmt.Fprintf(&sb, "- Year: %d\n", cand.Year)
		if cand.Overview != "" {
			fmt.Fprintf(&sb, "- Overview: %s\n", cand.Overview)
		}
	}

	sb.WriteString(`
Respond with ONLY a JSON object (no markdown, no explanation outside JSON):
{
  "matched_tmdb_id": <tmdb_id integer of best candidate, or 0 if none match>,
  "confidence": "high"/"medium"/"low"/"none",
  "reason": "brief explanation"
}`)

	return generateJSON[DisambiguationResult](ctx, gen, "disambiguate candidates", "parse disambiguation response", sb.String())
}

func aiFuzzyResolve(ctx context.Context, gen promptGenerator, source PlexInfo) (*FuzzyResolution, error) {
	prompt := fmt.Sprintf(`You are a media identification system. Given the following partial information, identify the most likely title.

Source (from Plex):
- Title: %q
- Year: %d
- Type: %s

Respond with ONLY a JSON object (no markdown, no explanation outside JSON):
{"candidate_title": "official title", "candidate_year": year, "confidence": "high"/"medium"/"low", "reason": "brief explanation"}`,
		source.Title, source.Year, source.Type)

	return generateJSON[FuzzyResolution](ctx, gen, "fuzzy resolve", "parse fuzzy response", prompt)
}

func aiIdentifyAnimeSeason(ctx context.Context, gen promptGenerator, title string, year int) (*AnimeSeasonIdentification, error) {
	prompt := fmt.Sprintf(`You are an anime metadata expert. Identify if the following title is a specific season of a parent series.
Many anime sequels have distinct names instead of "Season 2".

Input:
- Title: %q
- Year: %d

Respond with ONLY a JSON object:
{
  "is_season": true/false,
  "parent_series_name": "The main series name (e.g. 'Solo Leveling')",
  "season_number": 1, 2, 3, etc,
  "confidence": "high"/"medium"/"low",
  "reason": "brief explanation"
}`, title, year)

	return generateJSON[AnimeSeasonIdentification](ctx, gen, "identify anime season", "parse identification response", prompt)
}

func aiGenerateWrappedStory(ctx context.Context, gen promptGenerator, stats *model.WrappedRawStats) (*model.WrappedAIPersona, error) {
	if stats == nil {
		return FallbackWrappedPersona(stats), nil
	}

	statsJSON, err := json.Marshal(stats)
	if err != nil {
		return FallbackWrappedPersona(stats), nil
	}

	prompt := fmt.Sprintf(`You are Trackarr Wrapped's creative narrator and pop-culture commentator.
Given the following raw annual viewing statistics for the user in year %d:
%s

Generate an engaging, witty, perceptive, and concise annual retrospective in JSON format.
CRITICAL CONSTRAINT: Keep all texts short and punchy so that the entire persona fits cleanly on a single mobile screen without scrolling.

Requirements:
1. "title": A catchy, evocative viewing archetype title (max 4-5 words, e.g. "The Nocturnal Crime Sleuth", "The Weekend Marathoner").
2. "badges": An array of exactly 2-3 short badge labels (1-2 words each, e.g. ["Night Owl", "Binge Legend"]).
3. "quote": Exactly 1 short, witty, memorable one-liner quote (max 15 words).
4. "summary": Exactly 1 concise sentence celebrating their year in media (max 25 words).
5. "fun_facts": An array of exactly 2 short, crisp bullet points highlighting surprising numbers from their raw stats (each max 12-15 words).

Respond with ONLY a valid JSON object:
{
  "title": "string",
  "badges": ["badge 1", "badge 2"],
  "quote": "string",
  "summary": "string",
  "fun_facts": ["fact 1", "fact 2"]
}`, stats.Year, string(statsJSON))

	body, err := gen(ctx, prompt)
	if err != nil {
		return FallbackWrappedPersona(stats), nil
	}

	var result model.WrappedAIPersona
	if err := parseJSONFromResponse(body, &result); err != nil || result.Title == "" {
		return FallbackWrappedPersona(stats), nil
	}

	if len(result.FunFacts) == 0 {
		fallback := FallbackWrappedPersona(stats)
		result.FunFacts = fallback.FunFacts
	}

	return &result, nil
}

// parseJSONFromResponse extracts JSON from an LLM response that may contain markdown fences.
func parseJSONFromResponse(text string, dest any) error {
	cleaned := text
	if idx := strings.Index(cleaned, "```json"); idx != -1 {
		cleaned = cleaned[idx+7:]
	} else if idx := strings.Index(cleaned, "```"); idx != -1 {
		cleaned = cleaned[idx+3:]
	}
	if idx := strings.LastIndex(cleaned, "```"); idx != -1 {
		cleaned = cleaned[:idx]
	}
	cleaned = strings.TrimSpace(cleaned)

	return json.Unmarshal([]byte(cleaned), dest)
}
