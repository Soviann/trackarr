package notifications

import (
	"context"
	"errors"
)

// Canonical event names sent in Generic JSON Webhook payloads.
const (
	EventNotification        = "notification"
	EventMediaDownloaded     = "media_downloaded"
	EventSeriesEnded         = "series_ended"
	EventSeriesCancelled     = "series_cancelled"
	EventRatingPrompt        = "rating_prompt"
	EventDeadTask            = "dead_task"
	EventWrappedReady        = "wrapped_ready"
	EventAniListTokenExpired = "anilist_token_expired"
	EventMorningDigest       = "morning_digest"
	EventTest                = "test"
)

// Channel identifiers for routing and per-channel test requests.
const (
	ChannelWebPush  = "webpush"
	ChannelNtfy     = "ntfy"
	ChannelWebhook  = "webhook"
	ChannelDiscord  = "discord"
	ChannelGotify   = "gotify"
	ChannelTelegram = "telegram"
)

// Sentinel errors for validation vs delivery failures.
var (
	ErrInvalidChannel       = errors.New("unknown notification channel")
	ErrInvalidURL           = errors.New("invalid channel URL")
	ErrChannelNotConfigured = errors.New("notification channel is not configured")
)

type eventCtxKey struct{}
type tagCtxKey struct{}
type downloadMetaCtxKey struct{}

// DownloadMeta carries structured media download information so the coalescer
// can merge episode bursts and deduplicate movie notifications per title.
type DownloadMeta struct {
	TitleID      int64
	TitleName    string
	EpisodeCount int
	IsMovie      bool
}

// WithEvent attaches a semantic event name to ctx so GenericWebhookChannel
// can emit a specific event identifier without altering PushNotifier signatures.
func WithEvent(ctx context.Context, event string) context.Context {
	if ctx == nil || event == "" {
		return ctx
	}
	return context.WithValue(ctx, eventCtxKey{}, event)
}

// EventFromContext returns the semantic event name from ctx, defaulting to EventNotification.
func EventFromContext(ctx context.Context) string {
	if ctx == nil {
		return EventNotification
	}
	if ev, ok := ctx.Value(eventCtxKey{}).(string); ok && ev != "" {
		return ev
	}
	return EventNotification
}

// WithTag attaches an optional notification tag to ctx so Web Push payloads
// can coalesce related notifications without altering PushNotifier signatures.
func WithTag(ctx context.Context, tag string) context.Context {
	if ctx == nil || tag == "" {
		return ctx
	}
	return context.WithValue(ctx, tagCtxKey{}, tag)
}

// TagFromContext returns the optional notification tag from ctx, or "" when unset.
func TagFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if tag, ok := ctx.Value(tagCtxKey{}).(string); ok {
		return tag
	}
	return ""
}

// WithDownloadMeta attaches download metadata to ctx for event coalescing.
func WithDownloadMeta(ctx context.Context, meta DownloadMeta) context.Context {
	if ctx == nil {
		return ctx
	}
	return context.WithValue(ctx, downloadMetaCtxKey{}, meta)
}

// DownloadMetaFromContext extracts download metadata from ctx if present.
func DownloadMetaFromContext(ctx context.Context) (DownloadMeta, bool) {
	if ctx == nil {
		return DownloadMeta{}, false
	}
	meta, ok := ctx.Value(downloadMetaCtxKey{}).(DownloadMeta)
	return meta, ok
}

// Message represents a notification dispatched across channels.
type Message struct {
	Event string
	Title string
	Body  string
	URL   string
}

// SettingsReader reads key-value configuration from persistent storage.
type SettingsReader interface {
	Get(key string) (string, error)
}

// WebPushBackend abstracts the existing Web Push service without importing service.
type WebPushBackend interface {
	Subscribe(ctx context.Context, rawJSON string) error
	Unsubscribe(ctx context.Context) error
	HasSubscription() bool
	SendNotification(ctx context.Context, title, body, url string) error
}

// Channel delivers a notification message to a single destination.
type Channel interface {
	Name() string
	Send(ctx context.Context, msg Message) error
}

// ChannelOverride carries optional form values when testing a channel before saving.
// Blank fields or masked values ("••••...") fall back to stored settings.
type ChannelOverride struct {
	PublicURL         string `json:"notif_public_url"`
	NtfyURL           string `json:"notif_ntfy_url"`
	NtfyTopic         string `json:"notif_ntfy_topic"`
	NtfyToken         string `json:"notif_ntfy_token"`
	WebhookURL        string `json:"notif_webhook_url"`
	WebhookSecret     string `json:"notif_webhook_secret"`
	DiscordWebhookURL string `json:"notif_discord_webhook_url"`
	GotifyURL         string `json:"notif_gotify_url"`
	GotifyToken       string `json:"notif_gotify_token"`
	TelegramBotToken  string `json:"notif_telegram_bot_token"`
	TelegramChatID    string `json:"notif_telegram_chat_id"`
}
