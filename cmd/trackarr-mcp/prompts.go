package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func registerPrompts(s *server.MCPServer) {
	// 1. nightly_pick
	nightlyPick := mcp.NewPrompt("nightly_pick",
		mcp.WithPromptDescription("Recommend what to watch tonight based on in-progress series, plan-to-watch backlog, and active playback."),
		mcp.WithArgument("mood", mcp.ArgumentDescription("Optional mood or genre preference (e.g. sci-fi, comedy, thriller)")),
		mcp.WithArgument("type", mcp.ArgumentDescription("Optional media type preference: 'movie', 'series', or 'any'")),
	)
	s.AddPrompt(nightlyPick, func(_ context.Context, req mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		mood := strings.TrimSpace(req.Params.Arguments["mood"])
		mediaType := strings.TrimSpace(req.Params.Arguments["type"])

		var constraints []string
		if mood != "" {
			constraints = append(constraints, fmt.Sprintf("Mood/genre preference: %s.", mood))
		}
		if mediaType != "" && mediaType != "any" {
			constraints = append(constraints, fmt.Sprintf("Preferred media type: %s.", mediaType))
		}
		constraintText := ""
		if len(constraints) > 0 {
			constraintText = "\n" + strings.Join(constraints, " ")
		}

		promptText := fmt.Sprintf(`Help me pick something to watch tonight from my Trackarr library.%s

Follow these steps:
1. Call 'trackarr_get_active_playback' to check if something is already playing.
2. Call 'trackarr_get_continue_watching' to see in-progress series and their next unwatched episodes.
3. Call 'trackarr_search' with status='plan_to_watch' (and type filter if specified) to browse my backlog.
4. Recommend 3 concise, varied picks (1 top recommendation + 2 alternatives), explaining why each fits tonight and noting episode progress or release year.`, constraintText)

		return mcp.NewGetPromptResult(
			"Nightly watch recommendation workflow",
			[]mcp.PromptMessage{
				mcp.NewPromptMessage(mcp.RoleUser, mcp.NewTextContent(promptText)),
			},
		), nil
	})

	// 2. director_catchup
	directorCatchup := mcp.NewPrompt("director_catchup",
		mcp.WithPromptDescription("Audit a director, actor, writer, or composer's filmography against your library and find missing works."),
		mcp.WithArgument("name", mcp.RequiredArgument(), mcp.ArgumentDescription("Full name of the person (e.g. Denis Villeneuve)")),
	)
	s.AddPrompt(directorCatchup, func(_ context.Context, req mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		name := strings.TrimSpace(req.Params.Arguments["name"])
		if name == "" {
			return nil, fmt.Errorf("argument 'name' is required")
		}

		promptText := fmt.Sprintf(`Audit %q's filmography in my Trackarr library.

Follow these steps:
1. Call 'trackarr_get_person_radar' with name=%q (if unsure of exact spelling, call 'trackarr_search_people' first).
2. Summarize my completion rate, average rating on owned titles, and which works I have already watched vs. still have in plan_to_watch.
3. List the top missing works from TMDB (sorted by popularity/rating) and ask which ones I want to add via 'trackarr_add_title' or push to Radarr/Sonarr via 'trackarr_push_to_arr'.`, name, name)

		return mcp.NewGetPromptResult(
			fmt.Sprintf("Filmography catch-up for %s", name),
			[]mcp.PromptMessage{
				mcp.NewPromptMessage(mcp.RoleUser, mcp.NewTextContent(promptText)),
			},
		), nil
	})

	// 3. weekly_briefing
	weeklyBriefing := mcp.NewPrompt("weekly_briefing",
		mcp.WithPromptDescription("Generate a concise weekly media briefing: upcoming episodes/movies, Arr queue health, and library progress."),
		mcp.WithArgument("days", mcp.ArgumentDescription("Number of days ahead to include in the calendar (default: 7)")),
	)
	s.AddPrompt(weeklyBriefing, func(_ context.Context, req mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
		days := strings.TrimSpace(req.Params.Arguments["days"])
		if days == "" {
			days = "7"
		}

		promptText := fmt.Sprintf(`Prepare my Trackarr weekly media briefing for the next %s days.

Follow these steps:
1. Call 'trackarr_get_upcoming' with days=%s to see upcoming episodes and movie releases (or 'trackarr_get_calendar' with explicit 'start'/'end' YYYY-MM-DD dates and an optional 'type' filter for custom ranges).
2. Call 'trackarr_get_arr_status' (without title_id) to check active Radarr/Sonarr downloads and any health warnings.
3. Call 'trackarr_get_continue_watching' and 'trackarr_get_stats' for current series progress and overall library stats.
4. Present a scannable briefing grouped into: Upcoming Releases, Active Downloads & Health, and In-Progress Series.`, days, days)

		return mcp.NewGetPromptResult(
			"Weekly Trackarr media briefing",
			[]mcp.PromptMessage{
				mcp.NewPromptMessage(mcp.RoleUser, mcp.NewTextContent(promptText)),
			},
		), nil
	})
}
