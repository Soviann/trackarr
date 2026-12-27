package notifications_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type dispatchedCall struct {
	event string
	tag   string
	title string
	body  string
	url   string
	at    time.Time
	err   error
}

type callRecorder struct {
	mu    sync.Mutex
	calls []dispatchedCall
	ch    chan dispatchedCall
	delay time.Duration
}

func newCallRecorder() *callRecorder {
	return &callRecorder{ch: make(chan dispatchedCall, 32)}
}

func (r *callRecorder) dispatch(ctx context.Context, title, body, url string) error {
	if r.delay > 0 {
		time.Sleep(r.delay)
	}
	c := dispatchedCall{
		event: notifications.EventFromContext(ctx),
		tag:   notifications.TagFromContext(ctx),
		title: title,
		body:  body,
		url:   url,
		at:    time.Now(),
		err:   ctx.Err(),
	}
	r.mu.Lock()
	r.calls = append(r.calls, c)
	r.mu.Unlock()
	r.ch <- c
	return nil
}

func (r *callRecorder) snapshot() []dispatchedCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]dispatchedCall, len(r.calls))
	copy(out, r.calls)
	return out
}

func TestCoalescer_SingleItemAndPassThrough(t *testing.T) {
	t.Run("non-download event passes through immediately", func(t *testing.T) {
		rec := newCallRecorder()
		c := notifications.NewCoalescer(rec.dispatch, nil, 40*time.Millisecond)
		t.Cleanup(func() { c.Flush(context.Background()) })

		ctx := notifications.WithEvent(context.Background(), notifications.EventSeriesEnded)
		require.NoError(t, c.Enqueue(ctx, "Trackarr", "Ended", "/title/1"))
		calls := rec.snapshot()
		require.Len(t, calls, 1)
		assert.Equal(t, notifications.EventSeriesEnded, calls[0].event)
		assert.Equal(t, "Ended", calls[0].body)
		assert.Equal(t, "/title/1", calls[0].url)
	})

	t.Run("single download event dispatches verbatim after window", func(t *testing.T) {
		rec := newCallRecorder()
		c := notifications.NewCoalescer(rec.dispatch, nil, 40*time.Millisecond)
		t.Cleanup(func() { c.Flush(context.Background()) })

		ctx, cancel := context.WithCancel(context.Background())
		ctx = notifications.WithEvent(ctx, notifications.EventMediaDownloaded)
		ctx = notifications.WithTag(ctx, "media_downloaded:42")
		ctx = notifications.WithDownloadMeta(ctx, notifications.DownloadMeta{
			TitleID:      42,
			TitleName:    "Arcane",
			EpisodeCount: 1,
			IsMovie:      false,
		})
		require.NoError(t, c.Enqueue(ctx, "Trackarr", "« Arcane » S01E01 est disponible", "/title/42"))
		// Cancel caller webhook context immediately; timer flush must still succeed.
		cancel()

		select {
		case got := <-rec.ch:
			assert.Equal(t, notifications.EventMediaDownloaded, got.event)
			assert.Equal(t, "media_downloaded:42", got.tag)
			assert.Equal(t, "Trackarr", got.title)
			assert.Equal(t, "« Arcane » S01E01 est disponible", got.body)
			assert.Equal(t, "/title/42", got.url)
			assert.NoError(t, got.err)
		case <-time.After(500 * time.Millisecond):
			t.Fatal("timed out waiting for single download flush")
		}
	})
}

func TestCoalescer_SeriesBurstSlidingWindowAndIsolation(t *testing.T) {
	settings, set := setupNotifSettings(t)
	set(repository.SettingKeyMetadataLanguage, "fr")

	rec := newCallRecorder()
	c := notifications.NewCoalescer(rec.dispatch, settings, 70*time.Millisecond)
	t.Cleanup(func() { c.Flush(context.Background()) })

	epCtx := func(tag string, id int64, name string, count int) context.Context {
		ctx := notifications.WithEvent(context.Background(), notifications.EventMediaDownloaded)
		ctx = notifications.WithTag(ctx, tag)
		return notifications.WithDownloadMeta(ctx, notifications.DownloadMeta{
			TitleID:      id,
			TitleName:    name,
			EpisodeCount: count,
		})
	}

	start := time.Now()
	require.NoError(t, c.Enqueue(epCtx("media_downloaded:1", 1, "Arcane", 1), "Trackarr", "« Arcane » S01E01 est disponible", "/title/1"))
	time.Sleep(40 * time.Millisecond)
	// Second episode resets title 1's sliding timer; unrelated title 2 starts independently.
	require.NoError(t, c.Enqueue(epCtx("media_downloaded:1", 1, "Arcane", 2), "Trackarr", "« Arcane » S01E02-E03 sont disponibles", "/title/1"))
	require.NoError(t, c.Enqueue(epCtx("media_downloaded:2", 2, "Andor", 1), "Trackarr", "« Andor » S01E01 est disponible", "/title/2"))
	time.Sleep(40 * time.Millisecond)
	require.NoError(t, c.Enqueue(epCtx("media_downloaded:1", 1, "Arcane", 1), "Trackarr", "« Arcane » S01E04 est disponible", "/title/1"))

	// Title 2 should flush on its own timer while Title 1 is still sliding.
	gotByTag := make(map[string]dispatchedCall)
	deadline := time.After(600 * time.Millisecond)
	for len(gotByTag) < 2 {
		select {
		case got := <-rec.ch:
			gotByTag[got.tag] = got
		case <-deadline:
			t.Fatalf("timed out waiting for both titles; got %d", len(gotByTag))
		}
	}

	arcane := gotByTag["media_downloaded:1"]
	andor := gotByTag["media_downloaded:2"]
	assert.Equal(t, "« Arcane » (4 épisodes) sont disponibles", arcane.body)
	assert.Equal(t, "/title/1", arcane.url)
	assert.Equal(t, "« Andor » S01E01 est disponible", andor.body)
	assert.Equal(t, "/title/2", andor.url)
	assert.True(t, andor.at.Before(arcane.at), "independent title timers must flush separately")
	assert.GreaterOrEqual(t, arcane.at.Sub(start), 130*time.Millisecond, "sliding window should delay burst flush")
}

func TestCoalescer_FormatsAndSanitization(t *testing.T) {
	t.Run("EN series burst and movie deduplication", func(t *testing.T) {
		settings, set := setupNotifSettings(t)
		set(repository.SettingKeyMetadataLanguage, "en")

		rec := newCallRecorder()
		c := notifications.NewCoalescer(rec.dispatch, settings, time.Second)

		seriesCtx := notifications.WithDownloadMeta(
			notifications.WithTag(notifications.WithEvent(context.Background(), notifications.EventMediaDownloaded), "s:10"),
			notifications.DownloadMeta{TitleID: 10, TitleName: "Severance", EpisodeCount: 1},
		)
		require.NoError(t, c.Enqueue(seriesCtx, "Trackarr", "ep1", "/title/10"))
		require.NoError(t, c.Enqueue(seriesCtx, "Trackarr", "ep2", "/title/10"))

		movieCtx := notifications.WithDownloadMeta(
			notifications.WithTag(notifications.WithEvent(context.Background(), notifications.EventMediaDownloaded), "m:20"),
			notifications.DownloadMeta{TitleID: 20, TitleName: "Dune", IsMovie: true},
		)
		require.NoError(t, c.Enqueue(movieCtx, "Trackarr", "download", "/title/20"))
		require.NoError(t, c.Enqueue(movieCtx, "Trackarr", "upgrade", "javascript:alert(1)"))

		// No meta fallback uses sanitized URL as grouping key.
		noMetaCtx := notifications.WithEvent(context.Background(), notifications.EventMediaDownloaded)
		require.NoError(t, c.Enqueue(noMetaCtx, "Trackarr", "first", "/title/30"))
		require.NoError(t, c.Enqueue(noMetaCtx, "Trackarr", "second", "/title/30"))

		// Empty tag/url/title falls back to "media_downloaded".
		require.NoError(t, c.Enqueue(noMetaCtx, "", "", "javascript:alert(1)"))
		require.NoError(t, c.Enqueue(noMetaCtx, "", "last body", "//evil.com"))

		c.Flush(context.Background())

		byTag := make(map[string]dispatchedCall)
		for _, call := range rec.snapshot() {
			byTag[call.tag] = call
		}
		require.Len(t, byTag, 4)

		assert.Equal(t, `"Severance" (2 episodes) are now available`, byTag["s:10"].body)
		assert.Equal(t, `"Dune" is now available to watch`, byTag["m:20"].body)
		assert.Equal(t, "/title/20", byTag["m:20"].url, "unsafe upgrade URL must not overwrite safe URL")
		assert.Equal(t, "second (+1 more)", byTag["/title/30"].body)
		assert.Equal(t, "last body (+1 more)", byTag[notifications.EventMediaDownloaded].body)
		assert.Equal(t, "", byTag[notifications.EventMediaDownloaded].url)
	})

	t.Run("FR movie deduplication and fallback", func(t *testing.T) {
		settings, set := setupNotifSettings(t)
		set(repository.SettingKeyMetadataLanguage, "fr")

		rec := newCallRecorder()
		c := notifications.NewCoalescer(rec.dispatch, settings, time.Second)

		movieCtx := notifications.WithDownloadMeta(
			notifications.WithTag(notifications.WithEvent(context.Background(), notifications.EventMediaDownloaded), "m:5"),
			notifications.DownloadMeta{TitleID: 5, TitleName: "Inception", IsMovie: true},
		)
		require.NoError(t, c.Enqueue(movieCtx, "Trackarr", "d1", "/title/5"))
		require.NoError(t, c.Enqueue(movieCtx, "Trackarr", "d2", "/title/5"))

		// Title fallback key when tag and url are absent (plural).
		noMetaCtx := notifications.WithEvent(context.Background(), notifications.EventMediaDownloaded)
		require.NoError(t, c.Enqueue(noMetaCtx, "Custom Title", "b1", ""))
		require.NoError(t, c.Enqueue(noMetaCtx, "Custom Title", "b2", ""))
		require.NoError(t, c.Enqueue(noMetaCtx, "Custom Title", "b3", ""))

		// Singular fallback (+1 autre).
		require.NoError(t, c.Enqueue(noMetaCtx, "Singular Title", "s1", ""))
		require.NoError(t, c.Enqueue(noMetaCtx, "Singular Title", "s2", ""))

		c.Flush(context.Background())

		byTag := make(map[string]dispatchedCall)
		for _, call := range rec.snapshot() {
			byTag[call.tag] = call
		}
		assert.Equal(t, "« Inception » est disponible au visionnage", byTag["m:5"].body)
		assert.Equal(t, "b3 (+2 autres)", byTag["Custom Title"].body)
		assert.Equal(t, "s2 (+1 autre)", byTag["Singular Title"].body)
	})
}

func TestCoalescer_LifecycleFlushAndStart(t *testing.T) {
	t.Run("nil receiver and repeated flush are safe", func(t *testing.T) {
		var nilCoalescer *notifications.Coalescer
		nilCoalescer.Start(context.Background())
		nilCoalescer.Flush(context.Background())
		assert.NoError(t, nilCoalescer.Enqueue(context.Background(), "t", "b", "/"))

		rec := newCallRecorder()
		c := notifications.NewCoalescer(rec.dispatch, nil, 0)
		ctx := notifications.WithEvent(context.Background(), notifications.EventMediaDownloaded)
		require.NoError(t, c.Enqueue(ctx, "T", "B", "/title/1"))
		c.Flush(context.Background())
		c.Flush(context.Background())
		assert.Len(t, rec.snapshot(), 1)
	})

	t.Run("Start flushes pending items on ctx.Done", func(t *testing.T) {
		rec := newCallRecorder()
		c := notifications.NewCoalescer(rec.dispatch, nil, 10*time.Second)

		runCtx, cancel := context.WithCancel(context.Background())
		c.Start(runCtx)

		dlCtx := notifications.WithEvent(context.Background(), notifications.EventMediaDownloaded)
		require.NoError(t, c.Enqueue(dlCtx, "Trackarr", "Shutdown flush", "/title/99"))
		cancel()

		select {
		case got := <-rec.ch:
			assert.Equal(t, "Shutdown flush", got.body)
			assert.Equal(t, "/title/99", got.url)
			assert.NoError(t, got.err)
		case <-time.After(500 * time.Millisecond):
			t.Fatal("Start did not flush pending notification on ctx cancellation")
		}
	})

	t.Run("Flush waits for in-flight timer dispatch", func(t *testing.T) {
		rec := newCallRecorder()
		rec.delay = 60 * time.Millisecond
		c := notifications.NewCoalescer(rec.dispatch, nil, 20*time.Millisecond)

		dlCtx := notifications.WithEvent(context.Background(), notifications.EventMediaDownloaded)
		require.NoError(t, c.Enqueue(dlCtx, "Trackarr", "In-flight", "/title/77"))
		// Allow timer to fire and enter dispatch before calling Flush.
		time.Sleep(35 * time.Millisecond)

		c.Flush(context.Background())
		assert.Len(t, rec.snapshot(), 1, "Flush must wait for active timer dispatch to complete")
	})
}
