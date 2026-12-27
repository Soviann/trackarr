package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func registerTools(s *server.MCPServer, client *Client) {
	// 1. trackarr_search
	searchTool := mcp.NewTool("trackarr_search",
		mcp.WithDescription("Search movies and series in the Trackarr library by keyword, media type, or watch status."),
		mcp.WithString("query", mcp.Description("Search keyword, title name, or external URL")),
		mcp.WithString("type", mcp.Description("Filter by media type ('movie' or 'series')"), mcp.Enum("movie", "series")),
		mcp.WithString("status", mcp.Description("Filter by watch status ('plan_to_watch', 'watching', 'completed', 'dropped')"), mcp.Enum("plan_to_watch", "watching", "completed", "dropped")),
		mcp.WithInteger("limit", mcp.Description("Maximum number of results to return (default: 20, max: 100)")),
	)
	s.AddTool(searchTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		query := req.GetString("query", "")
		titleType := req.GetString("type", "")
		status := req.GetString("status", "")
		limit := req.GetInt("limit", 20)

		res, err := client.SearchTitles(ctx, query, titleType, status, limit)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("search failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 2. trackarr_get_title
	getTitleTool := mcp.NewTool("trackarr_get_title",
		mcp.WithDescription("Get comprehensive details of a title by its ID, including seasons, episodes, and external IDs."),
		mcp.WithInteger("id", mcp.Required(), mcp.Description("Trackarr title ID")),
	)
	s.AddTool(getTitleTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireInt("id")
		if err != nil {
			return mcp.NewToolResultError("parameter 'id' is required and must be an integer"), nil
		}
		detail, err := client.GetTitle(ctx, int64(id))
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("get title failed: %v", err)), nil
		}
		return jsonResult(detail)
	})

	// 3. trackarr_get_continue_watching
	continueWatchingTool := mcp.NewTool("trackarr_get_continue_watching",
		mcp.WithDescription("Get currently in-progress series with their next unwatched episode."),
	)
	s.AddTool(continueWatchingTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		items, err := client.GetContinueWatching(ctx)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("get continue watching failed: %v", err)), nil
		}
		return jsonResult(items)
	})

	// 4. trackarr_resolve_url
	resolveURLTool := mcp.NewTool("trackarr_resolve_url",
		mcp.WithDescription("Resolve an external URL (IMDb, TMDb, TVDB, AniList) to check if the title exists in the library or retrieve its metadata."),
		mcp.WithString("url", mcp.Required(), mcp.Description("External URL (e.g. https://www.imdb.com/title/tt0137523/)")),
	)
	s.AddTool(resolveURLTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		rawURL, err := req.RequireString("url")
		if err != nil {
			return mcp.NewToolResultError("parameter 'url' is required"), nil
		}
		res, err := client.ResolveURL(ctx, rawURL)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("resolve URL failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 5. trackarr_get_stats
	getStatsTool := mcp.NewTool("trackarr_get_stats",
		mcp.WithDescription("Get library statistics including total movies, series, watch time, and episodes watched."),
	)
	s.AddTool(getStatsTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		stats, err := client.GetStats(ctx)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("get stats failed: %v", err)), nil
		}
		return jsonResult(stats)
	})

	// 6. trackarr_add_title
	addTitleTool := mcp.NewTool("trackarr_add_title",
		mcp.WithDescription("Add a new movie or TV series to Trackarr, optionally via external URL or IDs."),
		mcp.WithString("title", mcp.Description("Title name (optional if URL or external IDs provided)")),
		mcp.WithString("type", mcp.Description("Media type ('movie' or 'series')"), mcp.Enum("movie", "series")),
		mcp.WithInteger("year", mcp.Description("Release year")),
		mcp.WithString("url", mcp.Description("External URL to auto-extract IDs and metadata")),
		mcp.WithInteger("tmdb_id", mcp.Description("TMDb ID")),
		mcp.WithInteger("tvdb_id", mcp.Description("TVDB ID")),
		mcp.WithString("imdb_id", mcp.Description("IMDb ID (e.g. tt1234567)")),
		mcp.WithInteger("anilist_id", mcp.Description("AniList ID")),
		mcp.WithBoolean("is_anime", mcp.Description("Flag indicating whether title is anime")),
		mcp.WithString("status", mcp.Description("Watch status ('plan_to_watch', 'watching', 'completed', 'dropped')"), mcp.Enum("plan_to_watch", "watching", "completed", "dropped")),
	)
	s.AddTool(addTitleTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var item BatchCreateItem
		if err := req.BindArguments(&item); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("invalid arguments: %v", err)), nil
		}
		if item.Title == "" && item.URL == "" && item.IMDBID == nil && item.TMDBID == nil && item.TVDBID == nil && item.AniListID == nil {
			return mcp.NewToolResultError("at least one identifier ('title', 'url', 'imdb_id', 'tmdb_id', 'tvdb_id', 'anilist_id') is required"), nil
		}

		res, err := client.AddTitle(ctx, item)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("add title failed: %v", err)), nil
		}
		if res.Status == "error" {
			return mcp.NewToolResultError(fmt.Sprintf("failed to add title: %s", res.Error)), nil
		}
		return jsonResult(res)
	})

	// 7. trackarr_batch_add
	batchAddTool := mcp.NewTool("trackarr_batch_add",
		mcp.WithDescription("Batch ingest up to 100 titles in a single atomic request."),
		mcp.WithArray("items", mcp.Required(), mcp.Description("Array of title items to add (each with title, url, type, year, external IDs, status)")),
	)
	s.AddTool(batchAddTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args struct {
			Items []BatchCreateItem `json:"items"`
		}
		if err := req.BindArguments(&args); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("invalid arguments: %v", err)), nil
		}
		if len(args.Items) == 0 {
			return mcp.NewToolResultError("'items' must contain between 1 and 100 items"), nil
		}
		if len(args.Items) > 100 {
			return mcp.NewToolResultError("'items' cannot exceed 100 items"), nil
		}

		res, err := client.BatchAddTitles(ctx, args.Items)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("batch add failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 8. trackarr_update_title
	updateTitleTool := mcp.NewTool("trackarr_update_title",
		mcp.WithDescription("Update title status, user rating (0-10), personal notes, or settings."),
		mcp.WithInteger("id", mcp.Required(), mcp.Description("Trackarr title ID")),
		mcp.WithString("status", mcp.Description("Watch status ('plan_to_watch', 'watching', 'completed', 'dropped')"), mcp.Enum("plan_to_watch", "watching", "completed", "dropped")),
		mcp.WithInteger("my_rating", mcp.Description("User rating (0-10)")),
		mcp.WithString("personal_notes", mcp.Description("Personal notes / user review")),
		mcp.WithBoolean("is_anime", mcp.Description("Mark whether title is anime")),
		mcp.WithBoolean("arr_ignored", mcp.Description("Exclude from Sonarr/Radarr sync")),
	)
	s.AddTool(updateTitleTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireInt("id")
		if err != nil {
			return mcp.NewToolResultError("parameter 'id' is required"), nil
		}
		var payload TitleUpdatePayload
		if err := req.BindArguments(&payload); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("invalid arguments: %v", err)), nil
		}

		updated, err := client.UpdateTitle(ctx, int64(id), payload)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("update title failed: %v", err)), nil
		}
		return jsonResult(updated)
	})

	// 9. trackarr_set_episode_watched
	setEpisodeWatchedTool := mcp.NewTool("trackarr_set_episode_watched",
		mcp.WithDescription("Mark a specific TV series episode as watched or unwatched. Provide either episode_id, season_number + episode_number, or next_unwatched=true."),
		mcp.WithInteger("title_id", mcp.Required(), mcp.Description("Trackarr series title ID")),
		mcp.WithInteger("episode_id", mcp.Description("Episode ID (optional if season_number + episode_number or next_unwatched is provided)")),
		mcp.WithInteger("season_number", mcp.Description("Season number (used with episode_number)")),
		mcp.WithInteger("episode_number", mcp.Description("Episode number within the season (used with season_number)")),
		mcp.WithBoolean("next_unwatched", mcp.Description("If true, automatically targets the next unwatched episode")),
		mcp.WithBoolean("watched", mcp.Required(), mcp.Description("True to mark as watched, false to mark as unwatched")),
	)
	s.AddTool(setEpisodeWatchedTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		titleID, err := req.RequireInt("title_id")
		if err != nil {
			return mcp.NewToolResultError("parameter 'title_id' is required"), nil
		}
		watched, err := req.RequireBool("watched")
		if err != nil {
			return mcp.NewToolResultError("parameter 'watched' is required"), nil
		}

		args := req.GetArguments()
		var episodeID int64
		var resolvedLabel string
		if rawID, ok := args["episode_id"]; ok && rawID != nil {
			episodeID = int64(req.GetInt("episode_id", 0))
		}
		if episodeID <= 0 {
			var sPtr, ePtr *int
			if _, ok := args["season_number"]; ok {
				sv := req.GetInt("season_number", -1)
				if sv >= 0 {
					sPtr = &sv
				}
			}
			if _, ok := args["episode_number"]; ok {
				ev := req.GetInt("episode_number", -1)
				if ev >= 0 {
					ePtr = &ev
				}
			}
			nextUnwatched := req.GetBool("next_unwatched", false)
			resolvedID, sNum, eNum, resErr := client.ResolveEpisodeID(ctx, int64(titleID), sPtr, ePtr, nextUnwatched)
			if resErr != nil {
				return mcp.NewToolResultError(resErr.Error()), nil
			}
			episodeID = resolvedID
			resolvedLabel = fmt.Sprintf(" (S%02dE%02d)", sNum, eNum)
		}

		if err := client.SetEpisodeWatched(ctx, int64(titleID), episodeID, watched); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("set episode watched failed: %v", err)), nil
		}
		action := "watched"
		if !watched {
			action = "unwatched"
		}
		return mcp.NewToolResultText(fmt.Sprintf("Episode %d%s of title %d successfully marked as %s.", episodeID, resolvedLabel, titleID, action)), nil
	})

	// 10. trackarr_delete_title (Destructive, requires library:delete scope)
	deleteTitleTool := mcp.NewTool("trackarr_delete_title",
		mcp.WithDescription("Delete a title from the Trackarr library. Requires an API key with the 'library:delete' scope."),
		mcp.WithDestructiveHintAnnotation(true),
		mcp.WithInteger("id", mcp.Required(), mcp.Description("Trackarr title ID to delete")),
	)
	s.AddTool(deleteTitleTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireInt("id")
		if err != nil {
			return mcp.NewToolResultError("parameter 'id' is required"), nil
		}
		if err := client.DeleteTitle(ctx, int64(id)); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("delete title failed: %v", err)), nil
		}
		return mcp.NewToolResultText(fmt.Sprintf("Title %d successfully deleted.", id)), nil
	})

	// 11. trackarr_push_to_arr (Arr write, requires arr:write scope)
	pushToArrTool := mcp.NewTool("trackarr_push_to_arr",
		mcp.WithDescription("Push a movie or series to Radarr or Sonarr. Requires an API key with the 'arr:write' scope."),
		mcp.WithInteger("id", mcp.Required(), mcp.Description("Trackarr title ID to push")),
	)
	s.AddTool(pushToArrTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireInt("id")
		if err != nil {
			return mcp.NewToolResultError("parameter 'id' is required"), nil
		}
		arrID, err := client.PushToArr(ctx, int64(id))
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("push to Arr failed: %v", err)), nil
		}
		return mcp.NewToolResultText(fmt.Sprintf("Successfully pushed title %d to Arr (Arr ID: %d).", id, arrID)), nil
	})

	// 12. trackarr_get_upcoming
	getUpcomingTool := mcp.NewTool("trackarr_get_upcoming",
		mcp.WithDescription("Get upcoming episodes and movies from the Trackarr calendar for the next N days."),
		mcp.WithInteger("days", mcp.Description("Number of days ahead to query (default 7, max 90)")),
		mcp.WithString("type", mcp.Description("Optional media type filter"), mcp.Enum("all", "movie", "series", "anime")),
	)
	s.AddTool(getUpcomingTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		days := req.GetInt("days", 7)
		mediaType := req.GetString("type", "all")
		res, err := client.GetUpcoming(ctx, days, mediaType)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("get upcoming failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 13. trackarr_get_active_playback
	getActivePlaybackTool := mcp.NewTool("trackarr_get_active_playback",
		mcp.WithDescription("Get the currently active Plex/Jellyfin playback session, or idle status if nothing is playing."),
	)
	s.AddTool(getActivePlaybackTool, func(ctx context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		res, err := client.GetActivePlayback(ctx)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("get active playback failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 14. trackarr_search_people
	searchPeopleTool := mcp.NewTool("trackarr_search_people",
		mcp.WithDescription("Search cast and crew (actors, directors, writers, composers) across the Trackarr library."),
		mcp.WithString("search", mcp.Description("Person name or partial name to search for")),
		mcp.WithInteger("limit", mcp.Description("Maximum number of results to return (default: 20, max: 50)")),
	)
	s.AddTool(searchPeopleTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		search := req.GetString("search", "")
		limit := req.GetInt("limit", 20)
		res, err := client.SearchPeople(ctx, search, limit)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("search people failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 15. trackarr_get_person_radar
	getPersonRadarTool := mcp.NewTool("trackarr_get_person_radar",
		mcp.WithDescription("Get a person's filmography radar: bio, library completion stats, owned titles, and missing TMDB works."),
		mcp.WithString("name", mcp.Required(), mcp.Description("Full name of the actor, director, writer, or composer")),
	)
	s.AddTool(getPersonRadarTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		name, err := req.RequireString("name")
		if err != nil || name == "" {
			return mcp.NewToolResultError("parameter 'name' is required"), nil
		}
		res, err := client.GetPersonRadar(ctx, name)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("get person radar failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 16. trackarr_get_history
	getHistoryTool := mcp.NewTool("trackarr_get_history",
		mcp.WithDescription("Get watch history grouped by episode (or movie) for a title, including timestamps and sources."),
		mcp.WithInteger("id", mcp.Required(), mcp.Description("Trackarr title ID")),
	)
	s.AddTool(getHistoryTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireInt("id")
		if err != nil {
			return mcp.NewToolResultError("parameter 'id' is required and must be an integer"), nil
		}
		res, err := client.GetTitleHistory(ctx, int64(id))
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("get history failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 17. trackarr_record_rewatch
	recordRewatchTool := mcp.NewTool("trackarr_record_rewatch",
		mcp.WithDescription("Record a manual rewatch on a completed movie or series (full series, single season, or single episode)."),
		mcp.WithInteger("id", mcp.Required(), mcp.Description("Trackarr title ID")),
		mcp.WithString("scope", mcp.Description("Rewatch scope ('movie', 'series', 'season', or 'episode'). Defaults to 'movie' or 'series'."), mcp.Enum("movie", "series", "season", "episode")),
		mcp.WithInteger("season_id", mcp.Description("Season ID (required when scope is 'season')")),
		mcp.WithInteger("episode_id", mcp.Description("Episode ID (required when scope is 'episode')")),
		mcp.WithString("watched_at", mcp.Description("Optional RFC3339 or YYYY-MM-DD timestamp (defaults to now)")),
	)
	s.AddTool(recordRewatchTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireInt("id")
		if err != nil {
			return mcp.NewToolResultError("parameter 'id' is required"), nil
		}
		payload := RewatchPayload{
			Scope:     req.GetString("scope", ""),
			SeasonID:  int64(req.GetInt("season_id", 0)),
			EpisodeID: int64(req.GetInt("episode_id", 0)),
			WatchedAt: req.GetString("watched_at", ""),
		}
		res, err := client.RecordRewatch(ctx, int64(id), payload)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("record rewatch failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 18. trackarr_get_arr_status (requires arr:read scope)
	getArrStatusTool := mcp.NewTool("trackarr_get_arr_status",
		mcp.WithDescription("Get Radarr/Sonarr status for a specific title (when title_id is provided) or live Radarr/Sonarr download queue and health (when omitted). Requires 'arr:read' scope."),
		mcp.WithInteger("title_id", mcp.Description("Optional Trackarr title ID to inspect in Radarr/Sonarr")),
	)
	s.AddTool(getArrStatusTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		titleID := req.GetInt("title_id", 0)
		if titleID > 0 {
			res, err := client.GetArrTitleStatus(ctx, int64(titleID))
			if err != nil {
				return mcp.NewToolResultError(fmt.Sprintf("get arr title status failed: %v", err)), nil
			}
			return jsonResult(res)
		}
		res, err := client.GetArrActivity(ctx)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("get arr activity failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 19. trackarr_set_sonarr_season_monitoring (requires arr:write scope)
	setSonarrSeasonMonitoringTool := mcp.NewTool("trackarr_set_sonarr_season_monitoring",
		mcp.WithDescription("Enable or disable monitoring for a specific season of a series in Sonarr. Requires 'arr:write' scope."),
		mcp.WithInteger("title_id", mcp.Required(), mcp.Description("Trackarr series title ID")),
		mcp.WithInteger("season_number", mcp.Required(), mcp.Description("Season number (0 for specials, 1+ for regular seasons)")),
		mcp.WithBoolean("monitored", mcp.Required(), mcp.Description("True to monitor the season, false to unmonitor")),
	)
	s.AddTool(setSonarrSeasonMonitoringTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		titleID, err := req.RequireInt("title_id")
		if err != nil {
			return mcp.NewToolResultError("parameter 'title_id' is required"), nil
		}
		seasonNumber, err := req.RequireInt("season_number")
		if err != nil {
			return mcp.NewToolResultError("parameter 'season_number' is required"), nil
		}
		monitored, err := req.RequireBool("monitored")
		if err != nil {
			return mcp.NewToolResultError("parameter 'monitored' is required"), nil
		}
		res, err := client.SetSonarrSeasonMonitoring(ctx, int64(titleID), seasonNumber, monitored)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("set sonarr season monitoring failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 20. trackarr_trigger_arr_search (requires arr:write scope)
	triggerArrSearchTool := mcp.NewTool("trackarr_trigger_arr_search",
		mcp.WithDescription("Trigger an immediate Radarr MoviesSearch or Sonarr SeriesSearch for a title. Requires 'arr:write' scope."),
		mcp.WithInteger("title_id", mcp.Required(), mcp.Description("Trackarr title ID to search in Radarr/Sonarr")),
	)
	s.AddTool(triggerArrSearchTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		titleID, err := req.RequireInt("title_id")
		if err != nil {
			return mcp.NewToolResultError("parameter 'title_id' is required"), nil
		}
		if err := client.TriggerArrSearch(ctx, int64(titleID)); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("trigger arr search failed: %v", err)), nil
		}
		return mcp.NewToolResultText(fmt.Sprintf("Search triggered in Arr for title %d.", titleID)), nil
	})

	// 21. trackarr_list_releases
	listReleasesTool := mcp.NewTool("trackarr_list_releases",
		mcp.WithDescription("List recent movie and series releases from Prowlarr indexers."),
		mcp.WithString("type", mcp.Description("Optional media type filter ('movie' or 'series')"), mcp.Enum("movie", "series")),
		mcp.WithString("query", mcp.Description("Optional search query to filter releases")),
		mcp.WithBoolean("refresh", mcp.Description("Force refresh from Prowlarr instead of using cache")),
		mcp.WithInteger("limit", mcp.Description("Maximum number of releases to return (default: 25, max: 100)")),
	)
	s.AddTool(listReleasesTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		releaseType := req.GetString("type", "")
		query := req.GetString("query", "")
		refresh := req.GetBool("refresh", false)
		limit := req.GetInt("limit", 25)
		res, err := client.ListReleases(ctx, releaseType, query, refresh, limit)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("list releases failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 22. trackarr_get_calendar
	getCalendarTool := mcp.NewTool("trackarr_get_calendar",
		mcp.WithDescription("Get calendar events (movies and TV/anime episodes) for a date range."),
		mcp.WithString("start", mcp.Description("Optional start date in YYYY-MM-DD format")),
		mcp.WithString("end", mcp.Description("Optional end date in YYYY-MM-DD format")),
		mcp.WithString("type", mcp.Description("Optional media type filter ('all', 'movie', 'series', or 'anime')"), mcp.Enum("all", "movie", "series", "anime")),
	)
	s.AddTool(getCalendarTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		start := req.GetString("start", "")
		end := req.GetString("end", "")
		mediaType := req.GetString("type", "")
		res, err := client.GetCalendarEvents(ctx, start, end, mediaType)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("get calendar failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 23. trackarr_get_recommendations
	getRecommendationsTool := mcp.NewTool("trackarr_get_recommendations",
		mcp.WithDescription("Get TMDB recommendations for a library title, reconciled against owned titles."),
		mcp.WithInteger("id", mcp.Required(), mcp.Description("Trackarr title ID (must be a positive integer)")),
	)
	s.AddTool(getRecommendationsTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireInt("id")
		if err != nil || id <= 0 {
			return mcp.NewToolResultError("parameter 'id' is required and must be a positive integer"), nil
		}
		res, err := client.GetRecommendations(ctx, int64(id))
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("get recommendations failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 24. trackarr_get_trending
	getTrendingTool := mcp.NewTool("trackarr_get_trending",
		mcp.WithDescription("Get weekly TMDB trending movies, series, and anime reconciled against the local library."),
		mcp.WithString("type", mcp.Description("Optional media type filter ('all', 'movie', 'series', or 'anime', default: 'all')"), mcp.Enum("all", "movie", "series", "anime")),
	)
	s.AddTool(getTrendingTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		mediaType := req.GetString("type", "all")
		res, err := client.GetTrending(ctx, mediaType)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("get trending failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 25. trackarr_batch_watch_episodes (requires library:write scope)
	batchWatchEpisodesTool := mcp.NewTool("trackarr_batch_watch_episodes",
		mcp.WithDescription("Mark multiple episodes of a TV series as watched or unwatched in one request (32768-byte JSON payload limit). Requires an API key with the 'library:write' scope."),
		mcp.WithInteger("title_id", mcp.Required(), mcp.Description("Trackarr series title ID (must be a positive integer)")),
		mcp.WithArray("episode_ids", mcp.Required(), mcp.Description("Non-empty array of positive integer episode IDs to update")),
		mcp.WithBoolean("watched", mcp.Required(), mcp.Description("True to mark episodes as watched, false to mark as unwatched")),
	)
	s.AddTool(batchWatchEpisodesTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		titleID, err := req.RequireInt("title_id")
		if err != nil || titleID <= 0 {
			return mcp.NewToolResultError("parameter 'title_id' is required and must be a positive integer"), nil
		}
		watched, err := req.RequireBool("watched")
		if err != nil {
			return mcp.NewToolResultError("parameter 'watched' is required and must be a boolean"), nil
		}
		var args struct {
			EpisodeIDs []int64 `json:"episode_ids"`
		}
		if err := req.BindArguments(&args); err != nil {
			return mcp.NewToolResultError("parameter 'episode_ids' must be a non-empty array of positive integers"), nil
		}
		if len(args.EpisodeIDs) == 0 {
			return mcp.NewToolResultError("parameter 'episode_ids' must contain at least one positive integer"), nil
		}
		for _, epID := range args.EpisodeIDs {
			if epID <= 0 {
				return mcp.NewToolResultError("parameter 'episode_ids' must contain only positive integers"), nil
			}
		}

		res, err := client.BatchWatchEpisodes(ctx, int64(titleID), args.EpisodeIDs, watched)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("batch watch episodes failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 26. trackarr_manage_share (split scope: get=library:read; create/revoke=library:write)
	manageShareTool := mcp.NewTool("trackarr_manage_share",
		mcp.WithDescription("Get, create, or revoke a public share link for a title. Split scope: action='get' requires 'library:read'; action='create' and action='revoke' require 'library:write'."),
		mcp.WithInteger("id", mcp.Required(), mcp.Description("Trackarr title ID (must be a positive integer)")),
		mcp.WithString("action", mcp.Required(), mcp.Description("Share action ('get', 'create', or 'revoke')"), mcp.Enum("get", "create", "revoke")),
	)
	s.AddTool(manageShareTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireInt("id")
		if err != nil || id <= 0 {
			return mcp.NewToolResultError("parameter 'id' is required and must be a positive integer"), nil
		}
		action, err := req.RequireString("action")
		if err != nil {
			return mcp.NewToolResultError("parameter 'action' is required and must be one of get, create, revoke"), nil
		}
		res, err := client.ManageShare(ctx, int64(id), action)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("manage share failed: %v", err)), nil
		}
		return jsonResult(res)
	})

	// 27. trackarr_refresh_title (requires library:write scope)
	refreshTitleTool := mcp.NewTool("trackarr_refresh_title",
		mcp.WithDescription("Trigger a metadata refresh for a single title (async by default, returning accepted). Setting sync=true waits for completion and can take up to 30 seconds (matching default TRACKARR_TIMEOUT). Requires an API key with the 'library:write' scope."),
		mcp.WithInteger("id", mcp.Required(), mcp.Description("Trackarr title ID (must be a positive integer)")),
		mcp.WithBoolean("sync", mcp.Description("If true, wait for refresh completion and return the refreshed compact title (default: false)")),
	)
	s.AddTool(refreshTitleTool, func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		id, err := req.RequireInt("id")
		if err != nil || id <= 0 {
			return mcp.NewToolResultError("parameter 'id' is required and must be a positive integer"), nil
		}
		sync := req.GetBool("sync", false)
		res, err := client.RefreshTitle(ctx, int64(id), sync)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("refresh title failed: %v", err)), nil
		}
		return jsonResult(res)
	})
}

func jsonResult(data any) (*mcp.CallToolResult, error) {
	b, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to format result: %v", err)), nil
	}
	return mcp.NewToolResultText(string(b)), nil
}
