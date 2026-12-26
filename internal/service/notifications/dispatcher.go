package notifications

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
)

const defaultChannelTimeout = 5 * time.Second

// Option configures a Dispatcher instance.
type Option func(*Dispatcher)

// WithHTTPClient overrides the HTTP client used by external channels (intended for tests).
func WithHTTPClient(client *http.Client) Option {
	return func(d *Dispatcher) {
		if client != nil {
			d.httpClient = client
		}
	}
}

// WithChannelTimeout overrides the per-channel delivery timeout (intended for tests).
func WithChannelTimeout(timeout time.Duration) Option {
	return func(d *Dispatcher) {
		if timeout > 0 {
			d.channelTimeout = timeout
		}
	}
}

// WithTelegramBaseURL overrides the Telegram API base URL (intended for tests).
func WithTelegramBaseURL(baseURL string) Option {
	return func(d *Dispatcher) {
		d.telegramBaseURL = strings.TrimSpace(baseURL)
	}
}

// WithLogger sets a custom structured logger.
func WithLogger(logger *slog.Logger) Option {
	return func(d *Dispatcher) {
		if logger != nil {
			d.logger = logger
		}
	}
}

// WithLogDB enables notification_log persistence and Quiet Hours digest resolution.
func WithLogDB(writeDB *sql.DB) Option {
	return func(d *Dispatcher) {
		d.logDB = writeDB
	}
}

// WithEventPublisher registers a callback invoked after notification_log commits.
func WithEventPublisher(fn func(eventType string, data any)) Option {
	return func(d *Dispatcher) {
		d.eventPublisher = fn
	}
}

// WithClock overrides time.Now for deterministic Quiet Hours evaluation in tests.
func WithClock(fn func() time.Time) Option {
	return func(d *Dispatcher) {
		if fn != nil {
			d.clock = fn
		}
	}
}

// Dispatcher routes notifications to Web Push and all enabled external channels
// concurrently with per-channel timeouts and error isolation. It implements
// service.PushNotifier so existing services require no signature changes.
type Dispatcher struct {
	mu              sync.RWMutex
	digestMu        sync.Mutex
	settings        SettingsReader
	webPush         WebPushBackend
	logDB           *sql.DB
	eventPublisher  func(eventType string, data any)
	coalescer       *Coalescer
	clock           func() time.Time
	httpClient      *http.Client
	channelTimeout  time.Duration
	telegramBaseURL string
	logger          *slog.Logger
}

// NewDispatcher constructs a multi-channel notification dispatcher.
func NewDispatcher(settings SettingsReader, webPush WebPushBackend, opts ...Option) *Dispatcher {
	d := &Dispatcher{
		settings:       settings,
		webPush:        webPush,
		clock:          time.Now,
		httpClient:     NewSafeHTTPClient(defaultChannelTimeout),
		channelTimeout: defaultChannelTimeout,
		logger:         slog.Default(),
	}
	for _, opt := range opts {
		opt(d)
	}
	return d
}

// SetWebPush replaces the Web Push backend safely at runtime.
func (d *Dispatcher) SetWebPush(webPush WebPushBackend) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.webPush = webPush
}

// SetEventPublisher replaces the SSE event publisher safely at runtime.
func (d *Dispatcher) SetEventPublisher(fn func(eventType string, data any)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.eventPublisher = fn
}

// SetCoalescer configures the download event coalescer safely at runtime.
func (d *Dispatcher) SetCoalescer(c *Coalescer) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.coalescer = c
}

func (d *Dispatcher) getWebPush() WebPushBackend {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.webPush
}

func (d *Dispatcher) getEventPublisher() func(eventType string, data any) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.eventPublisher
}

func (d *Dispatcher) getCoalescer() *Coalescer {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.coalescer
}

func (d *Dispatcher) now() time.Time {
	if d.clock != nil {
		return d.clock()
	}
	return time.Now()
}

// Subscribe delegates Web Push subscription registration to the Web Push backend.
func (d *Dispatcher) Subscribe(ctx context.Context, rawJSON string) error {
	wp := d.getWebPush()
	if wp == nil {
		return fmt.Errorf("push notifications not configured")
	}
	return wp.Subscribe(ctx, rawJSON)
}

// Unsubscribe delegates Web Push subscription removal to the Web Push backend.
func (d *Dispatcher) Unsubscribe(ctx context.Context) error {
	wp := d.getWebPush()
	if wp == nil {
		return fmt.Errorf("push notifications not configured")
	}
	return wp.Unsubscribe(ctx)
}

// HasSubscription reports whether an active Web Push subscription exists.
func (d *Dispatcher) HasSubscription() bool {
	wp := d.getWebPush()
	if wp == nil {
		return false
	}
	return wp.HasSubscription()
}

// SendNotification routes EventMediaDownloaded through the configured coalescer
// when present; all other notifications are delivered via SendImmediate.
func (d *Dispatcher) SendNotification(ctx context.Context, title, body, url string) error {
	if EventFromContext(ctx) == EventMediaDownloaded {
		if c := d.getCoalescer(); c != nil {
			return c.Enqueue(ctx, title, body, url)
		}
	}
	return d.SendImmediate(ctx, title, body, url)
}

// SendImmediate evaluates Quiet Hours, fans out directly to enabled channels
// (never re-entering the coalescer), persists the notification log entry, and
// publishes a post-commit notification.created SSE event.
func (d *Dispatcher) SendImmediate(ctx context.Context, title, body, url string) error {
	event := EventFromContext(ctx)
	safeURL := SanitizeNotificationURL(url)

	if event != EventTest && IsQuietHours(LoadQuietHoursConfig(d.settings), d.now()) {
		d.logAndPublish(ctx, event, title, body, safeURL, model.NotificationStatusDeferred, true)
		return nil
	}

	status, dispatchErr := d.dispatchNow(ctx, Message{
		Event: event,
		Title: title,
		Body:  body,
		URL:   safeURL,
	})
	d.logAndPublish(ctx, event, title, body, safeURL, status, false)
	return dispatchErr
}

// ProcessQuietHoursDigest delivers or clears deferred Quiet Hours notifications
// once the active window ends. Guarded by TryLock so overlapping ticks cannot
// send duplicate digests.
func (d *Dispatcher) ProcessQuietHoursDigest(ctx context.Context) error {
	if !d.digestMu.TryLock() {
		return nil
	}
	defer d.digestMu.Unlock()

	if d.logDB == nil {
		return nil
	}

	cfg := LoadQuietHoursConfig(d.settings)
	if IsQuietHours(cfg, d.now()) {
		return nil
	}

	deferred, err := repository.NewNotificationLogRepository(d.logDB).ListDeferred(ctx)
	if err != nil {
		return fmt.Errorf("quiet hours digest: list deferred: %w", err)
	}
	if len(deferred) == 0 {
		return nil
	}

	ids := make([]int64, len(deferred))
	for i, item := range deferred {
		ids[i] = item.ID
	}

	resolvedStatus := model.NotificationStatusSkipped
	var dispatchErr error
	if cfg.MorningDigest {
		title, body, link := formatMorningDigest(resolveNotifLang(d.settings), deferred)
		resolvedStatus, dispatchErr = d.dispatchNow(ctx, Message{
			Event: EventMorningDigest,
			Title: title,
			Body:  body,
			URL:   link,
		})
	}

	var unreadCount int
	if err := database.WithTxContext(ctx, d.logDB, func(tx *sql.Tx) error {
		if err := repository.NewNotificationLogWriter(tx).ResolveDeferred(ctx, ids, resolvedStatus); err != nil {
			return err
		}
		var countErr error
		unreadCount, countErr = repository.NewNotificationLogRepository(tx).CountUnread(ctx)
		return countErr
	}); err != nil {
		return fmt.Errorf("quiet hours digest: resolve deferred: %w", err)
	}

	if pub := d.getEventPublisher(); pub != nil {
		pub("notification.read", map[string]any{
			"unread_count": unreadCount,
		})
	}
	return dispatchErr
}

// dispatchNow fans out msg concurrently to all enabled channels and derives the
// aggregate log status from deliverable channels (Web Push counts only when subscribed).
func (d *Dispatcher) dispatchNow(ctx context.Context, msg Message) (string, error) {
	channels := d.buildEnabledChannels()
	if len(channels) == 0 {
		return model.NotificationStatusSkipped, nil
	}

	var (
		wg                  sync.WaitGroup
		mu                  sync.Mutex
		errs                []error
		deliverableCount    int
		deliverableErrCount int
	)

	for _, ch := range channels {
		deliverable := isChannelDeliverable(ch)
		if deliverable {
			deliverableCount++
		}
		wg.Add(1)
		go func(c Channel, isDeliverable bool) {
			defer wg.Done()
			chCtx, cancel := context.WithTimeout(ctx, d.channelTimeout)
			defer cancel()

			if err := c.Send(chCtx, msg); err != nil {
				d.logger.Warn("notification delivery failed", "channel", c.Name(), "err", err)
				mu.Lock()
				errs = append(errs, fmt.Errorf("%s: %w", c.Name(), err))
				if isDeliverable {
					deliverableErrCount++
				}
				mu.Unlock()
			}
		}(ch, deliverable)
	}

	wg.Wait()

	status := model.NotificationStatusSent
	if deliverableCount == 0 {
		status = model.NotificationStatusSkipped
	} else if deliverableErrCount == deliverableCount {
		status = model.NotificationStatusFailed
	}
	return status, errors.Join(errs...)
}

func isChannelDeliverable(ch Channel) bool {
	if wp, ok := ch.(*WebPushChannel); ok {
		return wp.Backend != nil && wp.Backend.HasSubscription()
	}
	return true
}

func (d *Dispatcher) logAndPublish(ctx context.Context, event, title, body, safeURL, status string, deferred bool) {
	if d.logDB == nil {
		return
	}

	var (
		id          int64
		unreadCount int
	)
	err := database.WithTxContext(ctx, d.logDB, func(tx *sql.Tx) error {
		writer := repository.NewNotificationLogWriter(tx)
		var createErr error
		id, createErr = writer.Create(ctx, &model.NotificationLog{
			Event:     event,
			Title:     title,
			Body:      body,
			URL:       safeURL,
			Status:    status,
			Deferred:  deferred,
			CreatedAt: d.now().UTC(),
		})
		if createErr != nil {
			return createErr
		}
		unreadCount, createErr = repository.NewNotificationLogRepository(tx).CountUnread(ctx)
		return createErr
	})
	if err != nil {
		d.logger.Warn("failed to persist notification log", "event", event, "status", status, "err", err)
		return
	}

	if pub := d.getEventPublisher(); pub != nil {
		pub("notification.created", map[string]any{
			"id":           id,
			"event":        event,
			"title":        title,
			"body":         body,
			"url":          safeURL,
			"status":       status,
			"deferred":     deferred,
			"unread_count": unreadCount,
		})
	}
}

// TestChannel dispatches a single test notification to the named channel,
// merging any optional non-masked form overrides with stored settings.
func (d *Dispatcher) TestChannel(ctx context.Context, channel string, override *ChannelOverride, title, body, link string) error {
	ch, err := d.buildChannelForTest(strings.ToLower(strings.TrimSpace(channel)), override)
	if err != nil {
		return err
	}

	chCtx, cancel := context.WithTimeout(ctx, d.channelTimeout)
	defer cancel()

	return ch.Send(chCtx, Message{
		Event: EventTest,
		Title: title,
		Body:  body,
		URL:   link,
	})
}

func (d *Dispatcher) getSetting(key string) string {
	if d.settings == nil {
		return ""
	}
	val, err := d.settings.Get(key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(val)
}

func resolveOverride(overrideVal, storedVal string) string {
	trimmed := strings.TrimSpace(overrideVal)
	if trimmed != "" && !strings.HasPrefix(trimmed, "••••") {
		return trimmed
	}
	return storedVal
}

func (d *Dispatcher) buildEnabledChannels() []Channel {
	var channels []Channel

	if wp := d.getWebPush(); wp != nil {
		channels = append(channels, &WebPushChannel{Backend: wp})
	}

	publicURL := d.getSetting(repository.SettingKeyNotifPublicURL)

	if d.getSetting(repository.SettingKeyNotifNtfyEnabled) == "true" {
		serverURL := d.getSetting(repository.SettingKeyNotifNtfyURL)
		topic := d.getSetting(repository.SettingKeyNotifNtfyTopic)
		if serverURL != "" && topic != "" {
			channels = append(channels, &NtfyChannel{
				ServerURL: serverURL,
				Topic:     topic,
				Token:     d.getSetting(repository.SettingKeyNotifNtfyToken),
				PublicURL: publicURL,
				Client:    d.httpClient,
			})
		}
	}

	if d.getSetting(repository.SettingKeyNotifWebhookEnabled) == "true" {
		if webhookURL := d.getSetting(repository.SettingKeyNotifWebhookURL); webhookURL != "" {
			channels = append(channels, &GenericWebhookChannel{
				URL:       webhookURL,
				Secret:    d.getSetting(repository.SettingKeyNotifWebhookSecret),
				PublicURL: publicURL,
				Client:    d.httpClient,
			})
		}
	}

	if d.getSetting(repository.SettingKeyNotifDiscordEnabled) == "true" {
		if discordURL := d.getSetting(repository.SettingKeyNotifDiscordWebhookURL); discordURL != "" {
			channels = append(channels, &DiscordChannel{
				WebhookURL: discordURL,
				PublicURL:  publicURL,
				Client:     d.httpClient,
			})
		}
	}

	if d.getSetting(repository.SettingKeyNotifGotifyEnabled) == "true" {
		gotifyURL := d.getSetting(repository.SettingKeyNotifGotifyURL)
		gotifyToken := d.getSetting(repository.SettingKeyNotifGotifyToken)
		if gotifyURL != "" && gotifyToken != "" {
			channels = append(channels, &GotifyChannel{
				ServerURL: gotifyURL,
				Token:     gotifyToken,
				PublicURL: publicURL,
				Client:    d.httpClient,
			})
		}
	}

	if d.getSetting(repository.SettingKeyNotifTelegramEnabled) == "true" {
		botToken := d.getSetting(repository.SettingKeyNotifTelegramBotToken)
		chatID := d.getSetting(repository.SettingKeyNotifTelegramChatID)
		if botToken != "" && chatID != "" {
			channels = append(channels, &TelegramChannel{
				BotToken:  botToken,
				ChatID:    chatID,
				PublicURL: publicURL,
				BaseURL:   d.telegramBaseURL,
				Client:    d.httpClient,
			})
		}
	}

	return channels
}

func (d *Dispatcher) buildChannelForTest(channel string, override *ChannelOverride) (Channel, error) {
	if override == nil {
		override = &ChannelOverride{}
	}
	publicURL := resolveOverride(override.PublicURL, d.getSetting(repository.SettingKeyNotifPublicURL))

	switch channel {
	case ChannelWebPush:
		wp := d.getWebPush()
		if wp == nil || !wp.HasSubscription() {
			return nil, fmt.Errorf("%w: no active Web Push subscription found", ErrChannelNotConfigured)
		}
		return &WebPushChannel{Backend: wp}, nil

	case ChannelNtfy:
		serverURL := resolveOverride(override.NtfyURL, d.getSetting(repository.SettingKeyNotifNtfyURL))
		topic := resolveOverride(override.NtfyTopic, d.getSetting(repository.SettingKeyNotifNtfyTopic))
		token := resolveOverride(override.NtfyToken, d.getSetting(repository.SettingKeyNotifNtfyToken))
		if serverURL == "" || topic == "" {
			return nil, fmt.Errorf("%w: ntfy server URL and topic are required", ErrChannelNotConfigured)
		}
		if _, err := ValidateChannelURL(serverURL); err != nil {
			return nil, err
		}
		return &NtfyChannel{
			ServerURL: serverURL,
			Topic:     topic,
			Token:     token,
			PublicURL: publicURL,
			Client:    d.httpClient,
		}, nil

	case ChannelWebhook:
		webhookURL := resolveOverride(override.WebhookURL, d.getSetting(repository.SettingKeyNotifWebhookURL))
		secret := resolveOverride(override.WebhookSecret, d.getSetting(repository.SettingKeyNotifWebhookSecret))
		if webhookURL == "" {
			return nil, fmt.Errorf("%w: webhook URL is required", ErrChannelNotConfigured)
		}
		if _, err := ValidateChannelURL(webhookURL); err != nil {
			return nil, err
		}
		return &GenericWebhookChannel{
			URL:       webhookURL,
			Secret:    secret,
			PublicURL: publicURL,
			Client:    d.httpClient,
		}, nil

	case ChannelDiscord:
		discordURL := resolveOverride(override.DiscordWebhookURL, d.getSetting(repository.SettingKeyNotifDiscordWebhookURL))
		if discordURL == "" {
			return nil, fmt.Errorf("%w: Discord webhook URL is required", ErrChannelNotConfigured)
		}
		if _, err := ValidateChannelURL(discordURL); err != nil {
			return nil, err
		}
		return &DiscordChannel{
			WebhookURL: discordURL,
			PublicURL:  publicURL,
			Client:     d.httpClient,
		}, nil

	case ChannelGotify:
		gotifyURL := resolveOverride(override.GotifyURL, d.getSetting(repository.SettingKeyNotifGotifyURL))
		gotifyToken := resolveOverride(override.GotifyToken, d.getSetting(repository.SettingKeyNotifGotifyToken))
		if gotifyURL == "" || gotifyToken == "" {
			return nil, fmt.Errorf("%w: Gotify URL and app token are required", ErrChannelNotConfigured)
		}
		if _, err := ValidateChannelURL(gotifyURL); err != nil {
			return nil, err
		}
		return &GotifyChannel{
			ServerURL: gotifyURL,
			Token:     gotifyToken,
			PublicURL: publicURL,
			Client:    d.httpClient,
		}, nil

	case ChannelTelegram:
		botToken := resolveOverride(override.TelegramBotToken, d.getSetting(repository.SettingKeyNotifTelegramBotToken))
		chatID := resolveOverride(override.TelegramChatID, d.getSetting(repository.SettingKeyNotifTelegramChatID))
		if botToken == "" || chatID == "" {
			return nil, fmt.Errorf("%w: Telegram bot token and chat ID are required", ErrChannelNotConfigured)
		}
		return &TelegramChannel{
			BotToken:  botToken,
			ChatID:    chatID,
			PublicURL: publicURL,
			BaseURL:   d.telegramBaseURL,
			Client:    d.httpClient,
		}, nil

	default:
		return nil, fmt.Errorf("%w: %q", ErrInvalidChannel, channel)
	}
}
