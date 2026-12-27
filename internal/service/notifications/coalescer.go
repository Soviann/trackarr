package notifications

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// DefaultCoalesceWindow is the sliding window used to group burst download alerts.
const DefaultCoalesceWindow = 15 * time.Second

// DispatchFunc delivers a single coalesced or pass-through notification.
type DispatchFunc func(ctx context.Context, title, body, url string) error

type coalesceBucket struct {
	key           string
	gen           uint64
	timer         *time.Timer
	itemCount     int
	title         string
	body          string
	url           string
	hasMeta       bool
	metaTitleName string
	metaIsMovie   bool
	totalEpisodes int
}

// Coalescer buffers EventMediaDownloaded alerts per grouping key over a sliding
// window so episode packs and movie upgrades collapse into a single notification.
type Coalescer struct {
	dispatch   DispatchFunc
	settings   SettingsReader
	window     time.Duration
	logger     *slog.Logger
	mu         sync.Mutex
	buckets    map[string]*coalesceBucket
	dispatchWG sync.WaitGroup
}

// NewCoalescer creates a Coalescer that dispatches merged buckets via dispatch.
// Non-positive window durations fall back to DefaultCoalesceWindow.
func NewCoalescer(dispatch DispatchFunc, settings SettingsReader, window time.Duration) *Coalescer {
	if window <= 0 {
		window = DefaultCoalesceWindow
	}
	return &Coalescer{
		dispatch: dispatch,
		settings: settings,
		window:   window,
		logger:   slog.Default(),
		buckets:  make(map[string]*coalesceBucket),
	}
}

// Enqueue buffers EventMediaDownloaded notifications per grouping key and resets
// the key's sliding timer. All other events pass through to dispatch immediately.
func (c *Coalescer) Enqueue(ctx context.Context, title, body, url string) error {
	if c == nil || c.dispatch == nil {
		return nil
	}
	if EventFromContext(ctx) != EventMediaDownloaded {
		return c.dispatch(ctx, title, body, url)
	}

	safeURL := SanitizeNotificationURL(url)
	key := coalesceKey(ctx, title, safeURL)
	meta, hasMeta := DownloadMetaFromContext(ctx)

	c.mu.Lock()
	defer c.mu.Unlock()

	b, exists := c.buckets[key]
	if !exists {
		b = &coalesceBucket{
			key:   key,
			title: title,
			body:  body,
			url:   safeURL,
		}
		c.buckets[key] = b
	} else {
		if title != "" {
			b.title = title
		}
		if body != "" {
			b.body = body
		}
		if safeURL != "" {
			b.url = safeURL
		}
		if b.timer != nil {
			b.timer.Stop()
		}
	}

	b.itemCount++
	if hasMeta {
		b.hasMeta = true
		if meta.TitleName != "" {
			b.metaTitleName = meta.TitleName
		}
		b.metaIsMovie = b.metaIsMovie || meta.IsMovie
		if meta.EpisodeCount > 0 {
			b.totalEpisodes += meta.EpisodeCount
		}
	}

	b.gen++
	gen := b.gen
	b.timer = time.AfterFunc(c.window, func() {
		c.onTimer(key, gen)
	})
	return nil
}

// Start waits for ctx cancellation and flushes any remaining buffered buckets
// using a fresh 5-second timeout context.
func (c *Coalescer) Start(ctx context.Context) {
	if c == nil || ctx == nil {
		return
	}
	go func() {
		<-ctx.Done()
		flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c.Flush(flushCtx)
	}()
}

// Flush stops all pending timers, dispatches remaining buckets outside the lock,
// and waits for any in-flight timer dispatches until completion or ctx expiration.
// Safe to call multiple times or on a nil receiver.
func (c *Coalescer) Flush(ctx context.Context) {
	if c == nil {
		return
	}

	c.mu.Lock()
	var drained []coalesceBucket
	if len(c.buckets) > 0 {
		drained = make([]coalesceBucket, 0, len(c.buckets))
		for key, b := range c.buckets {
			if b.timer != nil {
				b.timer.Stop()
			}
			drained = append(drained, *b)
			delete(c.buckets, key)
		}
	}
	c.mu.Unlock()

	for _, b := range drained {
		c.dispatchBucket(ctx, b)
	}

	if ctx == nil {
		c.dispatchWG.Wait()
		return
	}

	done := make(chan struct{})
	go func() {
		c.dispatchWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (c *Coalescer) onTimer(key string, gen uint64) {
	c.mu.Lock()
	b, ok := c.buckets[key]
	if !ok || b.gen != gen {
		c.mu.Unlock()
		return
	}
	delete(c.buckets, key)
	snapshot := *b
	c.dispatchWG.Add(1)
	c.mu.Unlock()

	defer c.dispatchWG.Done()
	c.dispatchBucket(context.Background(), snapshot)
}

func (c *Coalescer) dispatchBucket(parentCtx context.Context, b coalesceBucket) {
	if c.dispatch == nil {
		return
	}
	title, body, url := formatBurst(resolveNotifLang(c.settings), b)
	dispatchCtx := WithTag(WithEvent(context.Background(), EventMediaDownloaded), b.key)
	if parentCtx != nil {
		if deadline, ok := parentCtx.Deadline(); ok {
			var cancel context.CancelFunc
			dispatchCtx, cancel = context.WithDeadline(dispatchCtx, deadline)
			defer cancel()
		}
	}
	if err := c.dispatch(dispatchCtx, title, body, url); err != nil {
		c.logger.Warn("coalesced notification dispatch failed", "key", b.key, "items", b.itemCount, "err", err)
	}
}

func coalesceKey(ctx context.Context, title, url string) string {
	if tag := strings.TrimSpace(TagFromContext(ctx)); tag != "" {
		return tag
	}
	if u := strings.TrimSpace(url); u != "" {
		return u
	}
	if t := strings.TrimSpace(title); t != "" {
		return t
	}
	return EventMediaDownloaded
}

func formatBurst(lang string, b coalesceBucket) (title, body, url string) {
	if b.itemCount <= 1 {
		return b.title, b.body, b.url
	}

	title = b.title
	if title == "" {
		title = "Trackarr"
	}
	isEN := normalizeNotifLang(lang) == "en"

	if b.hasMeta && b.metaTitleName != "" {
		if b.metaIsMovie {
			if isEN {
				return title, fmt.Sprintf("%q is now available to watch", b.metaTitleName), b.url
			}
			return title, fmt.Sprintf("« %s » est disponible au visionnage", b.metaTitleName), b.url
		}
		if b.totalEpisodes > 1 {
			if isEN {
				return title, fmt.Sprintf("%q (%d episodes) are now available", b.metaTitleName, b.totalEpisodes), b.url
			}
			return title, fmt.Sprintf("« %s » (%d épisodes) sont disponibles", b.metaTitleName, b.totalEpisodes), b.url
		}
	}

	baseBody := b.body
	if baseBody == "" {
		baseBody = title
	}
	extra := b.itemCount - 1
	if isEN {
		return title, fmt.Sprintf("%s (+%d more)", baseBody, extra), b.url
	}
	if extra == 1 {
		return title, fmt.Sprintf("%s (+1 autre)", baseBody), b.url
	}
	return title, fmt.Sprintf("%s (+%d autres)", baseBody, extra), b.url
}
