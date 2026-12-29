export interface WatchProvider {
  id: number
  name: string
}

export interface Settings {
  anilist_connected: boolean
  anilist_token_invalid: boolean
  push_subscribed: boolean
  tvdb_connected: boolean
  jellyfin_configured: boolean
  prowlarr_configured?: boolean
  jellyfin_last_scrobble_at?: string | null
  plex_last_scrobble_at?: string | null
  enabled_watch_providers?: string
  saga_chronological_next_up?: boolean
  auto_open_imdb_on_rate?: boolean
  spoiler_shield?: boolean
}

export interface PublicConfig {
  google_client_id?: string
  google_auth_enabled: boolean
  password_auth_enabled: boolean
  passkey_auth_enabled?: boolean
  auth_mode: string
  setup_required: boolean
  proxy_auth_enabled?: boolean
  proxy_logout_url?: string
  vapid_public_key?: string
  metadata_language?: string
  enabled_watch_providers?: string
  saga_chronological_next_up?: boolean
  auto_open_imdb_on_rate?: boolean
  spoiler_shield?: boolean
}

export type TitleType = 'movie' | 'series'
export type TitleStatus = 'watching' | 'completed' | 'dropped' | 'plan_to_watch'
export type SeriesStatus = 'returning' | 'ended' | 'cancelled' | 'in_production'
export type MatchStatus = 'confirmed' | 'pending_review' | 'unconfirmed'

export interface Title {
  id: number
  type: TitleType
  is_anime: boolean
  year: number
  cover_url: string | null
  accent_hex: string | null
  imdb_id: string | null
  simkl_id: number | null
  simkl_slug: string | null
  anilist_id: number | null
  tmdb_id: number | null
  tvdb_id: number | null
  radarr_id?: number | null
  sonarr_id?: number | null
  sonarr_deleted_at?: string | null
  downloaded_at?: string | null
  my_rating: number | null
  status: TitleStatus
  series_status: SeriesStatus | null
  match_status: MatchStatus
  original_title: string | null
  match_source: string | null
  overview: string | null
  genres: string[] | null
  watch_providers?: WatchProvider[]
  runtime: number | null
  total_watch_minutes: number
  watch_count?: number
  tmdb_rating: number | null
  credits: string | null
  anilist_rating: number | null
  release_date: string | null
  next_air_date?: string | null
  next_air_episode?: string | null
  first_watched_at?: string
  last_watched_at?: string
  last_refreshed_at?: string
  caught_up?: boolean
  created_at: string
  updated_at: string
  names: TitleName[]
  seasons: Season[]
  relations?: TitleRelation[]
  next_episode?: NextEpisode
  personal_notes?: string | null
  trailer_key?: string | null
  matched_name?: string
  matched_language?: string
}

export interface DiscoveryItem {
  id: string
  title: string
  year: number
  type: TitleType
  isAnime: boolean
  posterUrl: string | null
  source: 'TMDB' | 'AniList'
  tmdbId?: number
  anilistId?: number
  imdbId?: string | null
  localTitleId?: number
  adding?: boolean
}

export type TrendingMediaType = 'all' | 'movie' | 'series' | 'anime'

export interface TMDBDiscoveryItem {
  tmdb_id: number
  media_type: 'movie' | 'tv'
  type: TitleType
  title: string
  original_title?: string
  release_date?: string
  year: number
  cover_url: string | null
  overview?: string
  vote_average: number
  popularity: number
  is_anime: boolean
  in_library: boolean
  local_title_id?: number | null
  status?: TitleStatus | null
  my_rating?: number | null
  imdb_id?: string | null
  radarr_id?: number | null
  sonarr_id?: number | null
}

export interface TitleRelation {
  id: number
  title_id: number
  season_id?: number | null
  season_number?: number | null
  provider: string
  external_id: number
  relation_type: string
  format: string
  title: string
  romaji_title?: string | null
  cover_url?: string | null
  year?: number | null
  score?: number | null
  episode_count?: number | null
  duration?: number | null
  overview?: string | null
  sort_order: number
  created_at: string
  updated_at: string

  matched_title_id?: number | null
  matched_status?: TitleStatus | null
  matched_rating?: number | null
  matched_type?: TitleType | null
  matched_radarr_id?: number | null
  matched_sonarr_id?: number | null
}

export interface GenreCount {
  genre: string
  count: number
}

export interface CountryCount {
  country: string
  count: number
}

export interface NextEpisode {
  id: number
  season_id: number
  episode: number
  season_number: number
  name?: string | null
  air_date?: string | null
  downloaded_at?: string | null
  is_tba?: boolean
}

export interface TitleName {
  id: number
  title_id: number
  name: string
  language: string
  is_primary: boolean
}

export interface AniListPart {
  external_id: string
  score: number | null
  episode_count: number | null
  start_date: string | null
  sort_order: number | null
}

export interface AniListSearchResult {
  id: number
  romaji_title: string
  english_title: string
  title: string
  year: number | null
  format: string
  episodes: number | null
  poster_url: string | null
}

export type AniListSpanStoppedReason =
  | 'matched'
  | 'incomplete_seasons'
  | 'already_mapped'
  | 'end_of_seasons'

export interface AniListSpanPreviewSeason {
  id: number
  season_number: number
  total_episodes: number
  already_linked: boolean
}

export interface AniListSpanPreview {
  should_span: boolean
  anilist_id?: number
  anilist_episodes?: number
  cumulative_episodes?: number
  exact_match: boolean
  stopped_reason?: AniListSpanStoppedReason
  proposed_seasons: AniListSpanPreviewSeason[]
}

export interface AniListMissingSeasonItem {
  title_id: number
  title_name: string
  year: number
  season_id: number
  season_number: number
}

export interface AniListMissingMovieItem {
  title_id: number
  title_name: string
  year: number
}

export interface AniListCoverage {
  mapped_anime_count: number
  missing_seasons_count: number
  missing_movies_count: number
  missing_seasons: AniListMissingSeasonItem[]
  missing_movies: AniListMissingMovieItem[]
}

export interface AniListPushAllSummary {
  seasons_queued: number
  seasons_skipped: number
  movies_queued: number
  movies_skipped: number
  total_queued: number
  total_skipped: number
}

export interface AniListInboundPreviewItem {
  anilist_id: number
  title_id?: number
  name: string
  type: TitleType
  year?: number
  action: 'create' | 'update'
  episodes_count?: number
  rating_to_add?: number
  status_change?: string
}

export interface AniListInboundSummary {
  dry_run: boolean
  fetched: number
  movies_created: number
  movies_updated: number
  movies_skipped: number
  series_created: number
  episodes_marked: number
  episodes_skipped: number
  ratings_added: number
  errors: number
  preview_items: AniListInboundPreviewItem[]
}

export interface Season {
  id: number
  title_id: number
  season_number: number
  total_episodes: number | null
  anilist_id?: string | null
  anilist_community_score?: number | null
  anilist_parts?: AniListPart[]
  episode_count?: number
  watched_count?: number
  episodes: Episode[]
}

export interface SuggestedParent {
  title_id: number
  title_name: string
  season_number: number
  season_exists: boolean
  season_id?: number
  match_reason: 'shared_ids' | 'anilist_sequel'
  root_anilist_id: number
}

export interface MatchResult {
  imdb_id: string | null
  tmdb_id: number | null
  tvdb_id: number | null
  anilist_id: number | null
  match_status: MatchStatus
  match_source: string
  names: TitleName[]
  cover_file: string | null
  type: TitleType
  is_anime: boolean
  overview: string | null
  genres: string[] | null
  runtime: number | null
  tmdb_rating: number | null
  credits: string | null
  anilist_rating: number | null
  release_date: string | null
  suggested_parent?: SuggestedParent
}

export interface PaginatedResponse {
  titles: Title[]
  total: number
  has_more: boolean
  counts?: StatusCounts
}

export interface StatusCounts {
  pending_review: number
  unconfirmed: number
}

export interface Episode {
  id: number
  season_id: number
  episode: number
  name: string | null
  overview?: string | null
  runtime?: number | null
  air_date: string | null
  watched: boolean
  first_watched_at: string | null
  last_watched_at: string | null
  downloaded_at?: string | null
}

// Stats & People
export type PersonRole = 'actor' | 'director' | 'writer' | 'composer'
export type PersonRadarRole = PersonRole | 'crew'
export type PersonRoleFilter = 'all' | PersonRadarRole
export type PersonRadarSort = 'year_desc' | 'year_asc' | 'rating_desc' | 'popularity_desc' | 'title_asc'

export interface PersonStat {
  name: string
  count: number
}

export interface PersonSearchResult {
  name: string
  roles: PersonRole[]
  title_count: number
}

export interface PersonProfile {
  tmdb_id: number
  name: string
  biography?: string
  birthday?: string
  deathday?: string
  place_of_birth?: string
  known_for_department?: string
  imdb_id?: string
  profile_url: string | null
}

export interface PersonRadarStats {
  total_works: number
  owned_count: number
  completed_count: number
  completion_pct: number
  rated_count: number
  average_rating: number | null
}

export interface PersonCollectionItem {
  title: Title
  roles: PersonRadarRole[]
  characters?: string[]
  jobs?: string[]
  vote_average?: number
  popularity?: number
  release_date?: string
}

export interface PersonMissingWork {
  tmdb_id: number
  media_type: 'movie' | 'tv'
  type: TitleType
  title: string
  original_title?: string
  release_date?: string
  year: number
  cover_url: string | null
  overview?: string
  vote_average: number
  popularity: number
  is_anime: boolean
  roles: PersonRadarRole[]
  characters?: string[]
  jobs?: string[]
  episode_count?: number
}

export interface PersonRadarResponse {
  query: string
  person: PersonProfile | null
  tmdb_configured: boolean
  tmdb_available: boolean
  stats: PersonRadarStats
  collection: PersonCollectionItem[]
  missing: PersonMissingWork[]
}

export interface StatsResponse {
  overview: StatsOverview
  ratings: StatsRatings
  breakdown: StatsBreakdown
  fun_stats: FunStat[]
  year_summary: StatsYear
  genres: Array<{ genre: string; count: number }>
  top_actors?: PersonStat[]
  top_directors?: PersonStat[]
  top_writers?: PersonStat[]
  top_composers?: PersonStat[]
  streaks: {
    current: number
    best: number
  }
  total_watch_minutes: number
  watched_this_year: number
  avg_rating_this_year: number
  minutes_this_week: number
  available_years?: number[]
}

export interface ActivityEvent {
  title_id: number
  title_name: string
  cover_url: string | null
  title_type: string
  episode_id: number | null
  episode_name: string | null
  season_number: number | null
  episode_number: number | null
  watched_at: string
  is_completion: boolean
}

export type WatchEventSource = 'plex' | 'jellyfin' | 'emby' | 'simkl' | 'manual' | 'backfill'

export interface WatchEventEntry {
  id: number
  source: WatchEventSource
  created_at: string
}

export interface WatchEventSnapshot {
  id: number
  title_id: number
  episode_id: number | null
  source: WatchEventSource
  raw_payload: string | null
  created_at: string
}

export interface EpisodeHistory {
  episode_id: number | null
  episode_name: string | null
  season_number: number | null
  episode_number: number | null
  watch_count: number
  last_watched_at: string
  watches: string[]
  events: WatchEventEntry[]
}

export interface DeleteWatchEventResponse {
  title: Title
  deleted_event: WatchEventSnapshot
  previous_status: TitleStatus
}

export interface RestoreWatchEventRequest {
  episode_id: number | null
  source: WatchEventSource
  created_at: string
  raw_payload?: string | null
  previous_status?: TitleStatus | null
}

export type RewatchScope = 'movie' | 'series' | 'season' | 'episode'

export interface RewatchRequest {
  scope?: RewatchScope
  season_id?: number
  episode_id?: number
  watched_at?: string
}

export interface StatsOverview {
  total_titles: number
  total_movies: number
  total_series: number
  total_anime: number
  episodes_watched: number
  completion_rate: number
  average_rating: number
}

export interface StatsRatings {
  distribution: number[]
  average_by_type: Record<string, number>
  insight: string
}

export interface StatsBreakdown {
  by_status: Record<string, number>
  by_type: Record<string, number>
}

export interface FunStat {
  id: string
  icon: string
  title: string
  value: string
  detail: string
}

export interface StatsYear {
  titles_added: number
  episodes_watched: number
  completions: number
}

export interface ContinueWatchingTitle {
  id: number
  type: TitleType
  is_anime?: boolean
  cover_url: string | null
  name: string
  next_air_episode: string | null
  watched_episodes: number
  total_episodes: number
  last_watched_at: string | null
  watch_providers?: WatchProvider[]
  sonarr_id?: number | null
  radarr_id?: number | null
  next_episode?: NextEpisode | null
  is_saga_next_up?: boolean
  saga_source_title?: string
  saga_source_id?: number
}

export type MatchEventKind = 'auto_confirmed' | 'season_attached'

export interface MatchEvent {
  id: number
  title_id: number | null
  kind: MatchEventKind
  detail: string
  created_at: string
  cover_url?: string | null
}

export interface UpcomingTitle {
  id: number
  type: TitleType
  is_anime?: boolean
  cover_url: string | null
  name: string
  next_air_date: string
  next_air_episode: string | null
  status: string
  watch_providers?: WatchProvider[]
  sonarr_id?: number | null
  radarr_id?: number | null
}

export interface CalendarEvent {
  id: string
  title_id: number
  title_name: string
  type: TitleType
  is_anime: boolean
  cover_url: string | null
  air_date: string
  episode_id?: number | null
  season_number?: number | null
  episode_number?: number | null
  episode_name?: string | null
  next_air_episode?: string | null
  status: string
  watch_providers?: WatchProvider[]
  accent_hex?: string | null
  overview?: string | null
  sonarr_id?: number | null
  radarr_id?: number | null
}

export interface CalendarTokenResponse {
  token: string
  feed_url: string
  http_url: string
  webcal_url: string
}

export type CalendarViewMode = 'month' | 'week' | 'list'

export type SeasonAuditMergeMode = 'direct' | 'season'

export interface SeasonAuditProposal {
  source_title_id: number
  source_name: string
  source_year: number
  source_cover_url?: string | null
  source_seasons_count: number
  source_match_status?: MatchStatus
  target_title_id: number
  target_name: string
  target_year: number
  target_cover_url?: string | null
  target_seasons_count: number
  target_match_status?: MatchStatus
  title_type?: TitleType
  merge_mode?: SeasonAuditMergeMode
  season_number: number
  shared_id: string
}

export interface JellyfinUnwatchedSyncResult {
  dry_run: boolean
  fetched: number
  unwatched: number
  created: number
  skipped: number
  errors: number
}

export interface JellyfinCatchupPreviewItem {
  name: string
  type: TitleType
  year?: number
  action: 'create' | 'update'
  episodes_count?: number
}

export interface JellyfinWatchedCatchupResult {
  dry_run: boolean
  movies_created: number
  movies_updated: number
  movies_skipped: number
  series_created: number
  episodes_marked: number
  episodes_skipped: number
  errors: number
  preview_items: JellyfinCatchupPreviewItem[]
}

export interface ReleaseQuality {
  resolution?: string
  source?: string
  hdr?: string
  languages?: string[]
  codec?: string
  is_cam: boolean
}

export interface ProwlarrRelease {
  guid: string
  title: string
  clean_title: string
  year: number
  type: TitleType
  size: number
  publish_date: string
  seeders: number
  leechers: number
  grabs: number
  indexer: string
  indexer_id: number
  download_url: string
  info_url: string
  tmdb_id: number
  imdb_id: string
  poster_url: string
  quality?: ReleaseQuality
  existing_title_id?: number
  existing_status?: TitleStatus
}

export interface ArrSeasonDetails {
  season_number: number
  monitored: boolean
  episode_file_count: number
  total_episode_count: number
  size_on_disk: number
}

export interface ArrTitleDetails {
  app: 'radarr' | 'sonarr'
  exists: boolean
  arr_id?: number
  title_slug?: string
  web_url?: string
  status?: string
  monitored: boolean
  quality_profile_id: number
  root_folder_path: string
  has_file: boolean
  size_on_disk?: number
  episode_file_count?: number
  total_episode_count?: number
  seasons?: ArrSeasonDetails[]
}

export interface WrappedTitleItem {
  id: number
  title: string
  original_title?: string | null
  year: number
  type: TitleType
  is_anime: boolean
  cover_url?: string | null
  accent_hex?: string | null
  my_rating?: number | null
  watch_count: number
  distinct_episodes?: number
  rewatch_count?: number
  release_date?: string | null
  genres?: string[] | null
}

export interface WrappedCategoryTop {
  movies: WrappedTitleItem[]
  series: WrappedTitleItem[]
  anime: WrappedTitleItem[]
}

export interface WrappedRewatch {
  title: WrappedTitleItem
  total_plays: number
  is_movie: boolean
  distinct_episodes?: number
  total_episodes?: number
}

export interface WrappedAIPersona {
  title: string
  summary: string
  quote: string
  fun_facts: string[]
  badges?: string[]
}

export interface WrappedHabits {
  night_owl_pct: number
  peak_day_of_week?: string
  peak_month?: string
  longest_binge_eps?: number
  longest_binge_title?: string
  longest_binge_cover_url?: string | null
  longest_binge_accent_hex?: string | null
  longest_binge_date?: string
  best_streak_days?: number
}

export interface WrappedResponse {
  year: number
  available_years: number[]
  overview: StatsOverview
  total_watch_minutes: number
  top_favorites: WrappedCategoryTop
  top_releases: WrappedCategoryTop
  rewatch_champion?: WrappedRewatch | null
  habits?: WrappedHabits | null
  top_genres: { genre: string; count: number }[]
  top_actors: PersonStat[]
  top_directors: PersonStat[]
  persona: WrappedAIPersona
  created_at?: string | null
}

export interface WrappedArchiveItem {
  year: number
  persona_title: string
  persona_badges?: string[]
  total_watch_minutes: number
  total_titles: number
  top_cover_url?: string | null
  created_at: string
}

export type RefreshJobStatus = 'idle' | 'running' | 'paused' | 'completed' | 'failed'

export interface RefreshAllProgress {
  status: RefreshJobStatus
  total_titles: number
  processed_titles: number
  current_title?: string
  cursor_id?: number
  started_at?: string
  updated_at?: string
  completed_at?: string
  last_error?: string
}

export type APIKeyScope = 'library:read' | 'library:write' | 'library:delete' | 'arr:read' | 'arr:write'

export interface APIKey {
  id: number
  name: string
  key_prefix: string
  scopes: APIKeyScope[]
  created_at: string
  last_used_at?: string | null
  revoked_at?: string | null
}

export interface CreateAPIKeyResponse {
  key: APIKey
  token: string
}

export interface ActivePlaybackSession {
  source: 'plex' | 'jellyfin'
  player?: string
  user?: string
  title_id: number
  title_name: string
  title_type: 'movie' | 'series'
  year: number
  cover_url?: string | null
  accent_hex?: string | null
  season_number?: number | null
  episode_number?: number | null
  episode_name?: string | null
  overview?: string
  duration_sec?: number
  view_offset_sec?: number
  started_at: string
  updated_at: string
}

export interface ArrHealthIssue {
  source: string
  type: 'warning' | 'error' | string
  message: string
  wiki_url?: string
}

export interface ArrAppStatus {
  configured: boolean
  reachable: boolean
  error?: string
  health: ArrHealthIssue[]
}

export interface ArrQueueItem {
  app: 'radarr' | 'sonarr'
  id: number
  title_id?: number
  title: string
  status: string
  tracked_download_status?: string
  tracked_download_state?: string
  progress_percent: number
  size_bytes: number
  size_left_bytes: number
  time_left?: string
  estimated_completion_at?: string
  protocol?: string
  download_client?: string
  season_number?: number
  episode_number?: number
  episode_title?: string
  error_message?: string
}

export interface ArrDiskSpace {
  path: string
  label?: string
  free_bytes: number
  total_bytes: number
  free_pct: number
  sources: string[]
}

export interface ArrActivityResponse {
  radarr: ArrAppStatus
  sonarr: ArrAppStatus
  queue: ArrQueueItem[]
  disk_space?: ArrDiskSpace[]
  fetched_at: string
}

export interface DiagnosticsSchedulerJob {
  job: string
  last_run_at: string
  duration_ms: number
  status: 'ok' | 'error' | 'skipped'
  summary?: string
  last_error?: string
}

export interface DiagnosticsClientError {
  timestamp: string
  message: string
  stack?: string
}

export interface DiagnosticsBackupFile {
  name: string
  size_bytes: number
  modified_at: string
}

export interface DiagnosticsResponse {
  database: {
    db_size_bytes: number
    wal_size_bytes: number
    page_count: number
    freelist_count: number
    page_size: number
  }
  covers: {
    count: number
    total_bytes: number
  }
  backups: {
    count: number
    total_bytes: number
    files: DiagnosticsBackupFile[]
  }
  cache: {
    entries: number
    max_entries: number
    hits: number
    misses: number
    evictions: number
    invalidations: number
    hit_rate: number
  }
  scheduler: DiagnosticsSchedulerJob[]
  client_errors: DiagnosticsClientError[]
  generated_at: string
}

export interface TitleShare {
  id: number
  title_id: number
  token_prefix: string
  created_at: string
  revoked_at?: string
}

export interface CreateTitleShareResponse {
  share: TitleShare
  share_url: string
}

export interface TitleShareWithTitle {
  id: number
  title_id: number
  title_name: string
  title_type: TitleType
  is_anime: boolean
  year: number
  cover_url?: string
  token_prefix: string
  share_url: string
  created_at: string
}

export interface PublicSharedTitle {
  title: string
  original_title?: string
  year: number
  release_date?: string
  type: TitleType
  is_anime: boolean
  series_status?: SeriesStatus
  origin_country?: string
  runtime?: number
  season_count?: number
  overview?: string
  genres?: string[]
  watch_providers?: WatchProvider[]
  cover_url?: string
  accent_hex?: string
  my_rating?: number
  tmdb_rating?: number
  anilist_rating?: number
  tmdb_id?: number
  imdb_id?: string
  anilist_id?: number
  credits?: string
}

export interface AutomatedBackupItem {
  filename: string
  format: 'sqlite' | 'json'
  size_bytes: number
  created_at: string
  valid_header: boolean
}

export interface AutomatedBackupsResponse {
  backups: AutomatedBackupItem[]
}

export interface BatchCreateItem {
  title: string
  type?: TitleType
  year?: number
  url?: string
  imdb_id?: string | null
  tmdb_id?: number | null
  tvdb_id?: number | null
  anilist_id?: number | null
  is_anime?: boolean
  status?: TitleStatus
}

export type BatchCreateResultStatus = 'created' | 'existing' | 'error'

export interface BatchCreateResultItem {
  index: number
  title_id?: number
  title?: string
  status: BatchCreateResultStatus
  error?: string
}

export interface BatchCreateResult {
  total: number
  created: number
  existing: number
  failed: number
  items: BatchCreateResultItem[]
}

export type NotificationLogStatus = 'sent' | 'failed' | 'skipped' | 'deferred'

export interface NotificationLogItem {
  id: number
  event: string
  title: string
  body: string
  url: string
  status: NotificationLogStatus
  deferred: boolean
  read_at: string | null
  created_at: string
}

export interface NotificationsResponse {
  items: NotificationLogItem[]
  unread_count: number
}



