package notifications_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/database"
	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/Soviann/trackarr/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeWebPush struct {
	mu     sync.Mutex
	calls  int
	hasSub bool
	err    error
	last   struct{ title, body, url string }
}

func (f *fakeWebPush) Subscribe(context.Context, string) error { return nil }
func (f *fakeWebPush) Unsubscribe(context.Context) error       { return nil }
func (f *fakeWebPush) HasSubscription() bool                   { return f.hasSub }
func (f *fakeWebPush) SendNotification(_ context.Context, title, body, url string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.last.title = title
	f.last.body = body
	f.last.url = url
	return f.err
}

func setupNotifSettings(t *testing.T) (*repository.SettingRepository, func(k, v string)) {
	t.Helper()
	db, _, err := database.Open(":memory:")
	require.NoError(t, err)
	require.NoError(t, database.Migrate(db))
	t.Cleanup(func() { db.Close() })

	repo := repository.NewSettingRepository(db)
	set := func(k, v string) {
		testutil.SetSetting(t, db, k, v)
	}
	return repo, set
}

func TestValidateChannelURL(t *testing.T) {
	t.Run("allows self-hosted LAN, localhost, and https URLs", func(t *testing.T) {
		valid := []string{
			"https://ntfy.sh",
			"http://localhost:8085",
			"http://127.0.0.1:8080/webhook",
			"http://192.168.1.50:8085",
			"http://10.0.0.12:3000/notify",
			"http://172.16.5.2:8080",
			"https://discord.com/api/webhooks/123/abc",
		}
		for _, raw := range valid {
			u, err := notifications.ValidateChannelURL(raw)
			require.NoError(t, err, "expected %q to be valid", raw)
			assert.NotEmpty(t, u.Hostname())
		}
	})

	t.Run("rejects invalid schemes, empty URLs, and cloud metadata IPs", func(t *testing.T) {
		invalid := []string{
			"",
			"   ",
			"ftp://example.com/file",
			"file:///etc/passwd",
			"javascript:alert(1)",
			"not-a-url",
			"http:///missing-host",
			"http://169.254.169.254/latest/meta-data/",
			"https://169.254.0.1/metadata",
			"http://[::ffff:169.254.169.254]/latest/meta-data/",
			"http://metadata.google.internal/computeMetadata/v1/",
			"http://metadata.goog/computeMetadata/v1/",
			"http://[fd00:ec2::254]/latest/meta-data/",
		}
		for _, raw := range invalid {
			_, err := notifications.ValidateChannelURL(raw)
			require.Error(t, err, "expected %q to be rejected", raw)
			assert.ErrorIs(t, err, notifications.ErrInvalidURL)
		}

		// Malformed URL with embedded secret must not leak the secret token in error output.
		_, err := notifications.ValidateChannelURL("https://discord.com/api/webhooks/1/supersecret\x7f")
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "supersecret")
	})
}

func TestNtfyChannel_NominalAndAuth(t *testing.T) {
	var (
		gotPath  string
		gotTitle string
		gotClick string
		gotTags  string
		gotAuth  string
		gotBody  string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotTitle = r.Header.Get("Title")
		gotClick = r.Header.Get("Click")
		gotTags = r.Header.Get("Tags")
		gotAuth = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// Bearer token
	ch := &notifications.NtfyChannel{
		ServerURL: srv.URL,
		Topic:     "trackarr-alerts",
		Token:     "tk_secret123",
		PublicURL: "https://trackarr.example.com/",
		Client:    srv.Client(),
	}
	err := ch.Send(context.Background(), notifications.Message{
		Title: "Trackarr\nAlert",
		Body:  "« Inception » est disponible",
		URL:   "/title/42",
	})
	require.NoError(t, err)
	assert.Equal(t, "/trackarr-alerts", gotPath)
	assert.Equal(t, "Trackarr Alert", gotTitle)
	assert.Equal(t, "https://trackarr.example.com/title/42", gotClick)
	assert.Equal(t, "tv,clapper", gotTags)
	assert.Equal(t, "Bearer tk_secret123", gotAuth)
	assert.Equal(t, "« Inception » est disponible", gotBody)

	// Basic auth (user:pass) + no public URL (Click omitted)
	chBasic := &notifications.NtfyChannel{
		ServerURL: srv.URL,
		Topic:     "alerts",
		Token:     "alice:s3cr3t",
		Client:    srv.Client(),
	}
	require.NoError(t, chBasic.Send(context.Background(), notifications.Message{
		Title: "Trackarr",
		Body:  "Hello",
		URL:   "/title/1",
	}))
	expectedBasic := "Basic " + base64.StdEncoding.EncodeToString([]byte("alice:s3cr3t"))
	assert.Equal(t, expectedBasic, gotAuth)
	assert.Empty(t, gotClick, "relative path without public URL must omit Click header")
}

func TestGenericWebhookChannel_HMAC(t *testing.T) {
	var (
		gotSig  string
		gotBody []byte
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSig = r.Header.Get("X-Trackarr-Signature")
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()

	secret := "my-webhook-hmac-secret"
	ch := &notifications.GenericWebhookChannel{
		URL:       srv.URL + "/hook",
		Secret:    secret,
		PublicURL: "https://media.example.com",
		Client:    srv.Client(),
	}

	err := ch.Send(context.Background(), notifications.Message{
		Event: notifications.EventMediaDownloaded,
		Title: "Trackarr",
		Body:  "Arcane S01E01",
		URL:   "/title/7",
	})
	require.NoError(t, err)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(gotBody)
	expectedSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	assert.Equal(t, expectedSig, gotSig)

	var decoded map[string]string
	require.NoError(t, json.Unmarshal(gotBody, &decoded))
	assert.Equal(t, "media_downloaded", decoded["event"])
	assert.Equal(t, "Trackarr", decoded["title"])
	assert.Equal(t, "Arcane S01E01", decoded["body"])
	assert.Equal(t, "https://media.example.com/title/7", decoded["url"])
	assert.NotEmpty(t, decoded["timestamp"])
}

func TestDiscordGotifyTelegramChannels(t *testing.T) {
	t.Run("Discord embed payload", func(t *testing.T) {
		var payload map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			w.WriteHeader(http.StatusNoContent)
		}))
		defer srv.Close()

		ch := &notifications.DiscordChannel{
			WebhookURL: srv.URL + "/api/webhooks/1/tok",
			PublicURL:  "https://trackarr.example.com",
			Client:     srv.Client(),
		}
		require.NoError(t, ch.Send(context.Background(), notifications.Message{
			Title: "Trackarr",
			Body:  "Dune available",
			URL:   "/title/99",
		}))

		assert.Equal(t, "Trackarr", payload["username"])
		embeds := payload["embeds"].([]any)
		require.Len(t, embeds, 1)
		emb := embeds[0].(map[string]any)
		assert.Equal(t, "Dune available", emb["description"])
		assert.Equal(t, "https://trackarr.example.com/title/99", emb["url"])
	})

	t.Run("Gotify query token and payload", func(t *testing.T) {
		var gotPath, gotToken string
		var payload map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			gotToken = r.URL.Query().Get("token")
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		ch := &notifications.GotifyChannel{
			ServerURL: srv.URL,
			Token:     "AppToken123",
			Client:    srv.Client(),
		}
		require.NoError(t, ch.Send(context.Background(), notifications.Message{
			Title: "Trackarr",
			Body:  "Series ended",
			URL:   "/title/5",
		}))

		assert.Equal(t, "/message", gotPath)
		assert.Equal(t, "AppToken123", gotToken)
		assert.Equal(t, "Series ended", payload["message"])
		assert.Equal(t, float64(5), payload["priority"])
	})

	t.Run("Telegram sendMessage payload", func(t *testing.T) {
		var gotPath string
		var payload map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			require.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		ch := &notifications.TelegramChannel{
			BotToken: "123456:ABC-DEF",
			ChatID:   "-100999888",
			BaseURL:  srv.URL,
			Client:   srv.Client(),
		}
		require.NoError(t, ch.Send(context.Background(), notifications.Message{
			Title: "Trackarr — Test",
			Body:  "Hello Telegram",
			URL:   "/admin/notifications",
		}))

		assert.Equal(t, "/bot123456:ABC-DEF/sendMessage", gotPath)
		assert.Equal(t, "-100999888", payload["chat_id"])
		assert.Contains(t, payload["text"], "Hello Telegram")
	})
}

func TestDispatcher_FanOut_Timeout_And_PartialFailure(t *testing.T) {
	t.Run("nominal fan-out across enabled channels and skips disabled", func(t *testing.T) {
		settings, set := setupNotifSettings(t)
		var ntfyCalls, webhookCalls, discordCalls int
		var mu sync.Mutex

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			defer mu.Unlock()
			switch {
			case strings.HasPrefix(r.URL.Path, "/ntfy"):
				ntfyCalls++
			case strings.HasPrefix(r.URL.Path, "/hook"):
				webhookCalls++
			case strings.HasPrefix(r.URL.Path, "/discord"):
				discordCalls++
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		set(repository.SettingKeyNotifNtfyEnabled, "true")
		set(repository.SettingKeyNotifNtfyURL, srv.URL+"/ntfy")
		set(repository.SettingKeyNotifNtfyTopic, "movies")
		set(repository.SettingKeyNotifWebhookEnabled, "true")
		set(repository.SettingKeyNotifWebhookURL, srv.URL+"/hook")
		// Discord disabled explicitly
		set(repository.SettingKeyNotifDiscordEnabled, "false")
		set(repository.SettingKeyNotifDiscordWebhookURL, srv.URL+"/discord")

		wp := &fakeWebPush{hasSub: true}
		d := notifications.NewDispatcher(settings, wp, notifications.WithHTTPClient(srv.Client()))

		ctx := notifications.WithEvent(context.Background(), notifications.EventSeriesEnded)
		err := d.SendNotification(ctx, "Trackarr", "Breaking Bad — Série terminée", "/title/10")
		require.NoError(t, err)

		assert.Equal(t, 1, wp.calls)
		assert.Equal(t, 1, ntfyCalls)
		assert.Equal(t, 1, webhookCalls)
		assert.Equal(t, 0, discordCalls)
	})

	t.Run("boundary: slow channel times out without blocking fast channel", func(t *testing.T) {
		settings, set := setupNotifSettings(t)
		var fastCalled int
		var mu sync.Mutex

		slowRelease := make(chan struct{})
		slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-slowRelease:
			}
		}))
		defer slowSrv.Close()
		defer close(slowRelease)

		fastSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			fastCalled++
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		}))
		defer fastSrv.Close()

		set(repository.SettingKeyNotifNtfyEnabled, "true")
		set(repository.SettingKeyNotifNtfyURL, fastSrv.URL)
		set(repository.SettingKeyNotifNtfyTopic, "fast")
		set(repository.SettingKeyNotifWebhookEnabled, "true")
		set(repository.SettingKeyNotifWebhookURL, slowSrv.URL)

		d := notifications.NewDispatcher(
			settings,
			nil,
			notifications.WithChannelTimeout(80*time.Millisecond),
		)

		start := time.Now()
		err := d.SendNotification(context.Background(), "Trackarr", "Timeout test", "/title/1")
		elapsed := time.Since(start)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "webhook")
		assert.Equal(t, 1, fastCalled, "fast channel must still succeed")
		assert.Less(t, elapsed, time.Second, "per-channel timeout must bound total fan-out time")
	})

	t.Run("boundary: partial channel failure isolates error", func(t *testing.T) {
		settings, set := setupNotifSettings(t)
		var okCalls int

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "fail") {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("boom"))
				return
			}
			okCalls++
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		set(repository.SettingKeyNotifNtfyEnabled, "true")
		set(repository.SettingKeyNotifNtfyURL, srv.URL)
		set(repository.SettingKeyNotifNtfyTopic, "ok")
		set(repository.SettingKeyNotifGotifyEnabled, "true")
		set(repository.SettingKeyNotifGotifyURL, srv.URL+"/fail")
		set(repository.SettingKeyNotifGotifyToken, "secret-gotify-token")

		d := notifications.NewDispatcher(settings, nil, notifications.WithHTTPClient(srv.Client()))
		err := d.SendNotification(context.Background(), "Trackarr", "Partial fail", "/title/2")

		require.Error(t, err)
		assert.Contains(t, err.Error(), "gotify")
		assert.NotContains(t, err.Error(), "secret-gotify-token")
		assert.Equal(t, 1, okCalls)
	})

	t.Run("error: TestChannel rejects invalid channel, missing config, and metadata IP; redacts masked overrides", func(t *testing.T) {
		settings, set := setupNotifSettings(t)
		var gotAuth string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		set(repository.SettingKeyNotifNtfyToken, "stored-secret-token")

		d := notifications.NewDispatcher(settings, nil, notifications.WithHTTPClient(srv.Client()))

		err := d.TestChannel(context.Background(), "fax", nil, "t", "b", "/")
		assert.True(t, errors.Is(err, notifications.ErrInvalidChannel))

		err = d.TestChannel(context.Background(), "gotify", nil, "t", "b", "/")
		assert.True(t, errors.Is(err, notifications.ErrChannelNotConfigured))

		err = d.TestChannel(context.Background(), "webhook", &notifications.ChannelOverride{
			WebhookURL: "http://169.254.169.254/latest/meta-data/",
		}, "t", "b", "/")
		assert.True(t, errors.Is(err, notifications.ErrInvalidURL))

		// Masked token override falls back to stored secret
		err = d.TestChannel(context.Background(), "ntfy", &notifications.ChannelOverride{
			NtfyURL:   srv.URL,
			NtfyTopic: "test",
			NtfyToken: "••••••••oken",
		}, "Trackarr", "Test", "/admin/notifications")
		require.NoError(t, err)
		assert.Equal(t, "Bearer stored-secret-token", gotAuth)
	})
}

type failingRoundTripper struct {
	err error
}

func (f failingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return nil, f.err
}

func TestSecurity_RedirectSSRF_And_SecretRedaction(t *testing.T) {
	t.Run("blocks HTTP redirects targeting cloud metadata IPs or unsafe schemes", func(t *testing.T) {
		for _, target := range []string{
			"http://169.254.169.254/latest/meta-data/",
			"http://metadata.google.internal/",
			"file:///etc/passwd",
		} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, target, http.StatusFound)
			}))
			ch := &notifications.GenericWebhookChannel{
				URL:    srv.URL + "/hook",
				Client: notifications.NewSafeHTTPClient(2 * time.Second),
			}
			err := ch.Send(context.Background(), notifications.Message{
				Title: "Trackarr",
				Body:  "Redirect test",
				URL:   "/title/1",
			})
			srv.Close()
			require.Error(t, err, "redirect to %s must be blocked", target)
			assert.ErrorIs(t, err, notifications.ErrInvalidURL)
		}
	})

	t.Run("redacts secret tokens on transport *url.Error across Gotify, Telegram, and Discord", func(t *testing.T) {
		gotifySecret := "gotify-super-secret-xyz"
		telegramSecret := "999888:telegram-secret-token"
		discordSecret := "discord-webhook-secret-token"

		clientFor := func(rawURL string) *http.Client {
			return &http.Client{
				Transport: failingRoundTripper{
					err: &url.Error{Op: "Post", URL: rawURL, Err: errors.New("connection refused")},
				},
			}
		}

		err := (&notifications.GotifyChannel{
			ServerURL: "https://gotify.example.com",
			Token:     gotifySecret,
			Client:    clientFor("https://gotify.example.com/message?token=" + gotifySecret),
		}).Send(context.Background(), notifications.Message{Title: "T", Body: "B"})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), gotifySecret)

		err = (&notifications.TelegramChannel{
			BotToken: telegramSecret,
			ChatID:   "-1001",
			BaseURL:  "https://tg.example.com",
			Client:   clientFor("https://tg.example.com/bot" + telegramSecret + "/sendMessage"),
		}).Send(context.Background(), notifications.Message{Title: "T", Body: "B"})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), telegramSecret)

		discordURL := "https://discord.com/api/webhooks/123/" + discordSecret
		err = (&notifications.DiscordChannel{
			WebhookURL: discordURL,
			Client:     clientFor(discordURL),
		}).Send(context.Background(), notifications.Message{Title: "T", Body: "B"})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), discordSecret)
	})

	t.Run("boundary: webhook defaults event and omits signature when secret empty; telegram omits duplicate Trackarr title", func(t *testing.T) {
		var gotSig string
		var gotBody map[string]string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotSig = r.Header.Get("X-Trackarr-Signature")
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.WriteHeader(http.StatusOK)
		}))
		defer srv.Close()

		require.NoError(t, (&notifications.GenericWebhookChannel{
			URL:    srv.URL,
			Client: srv.Client(),
		}).Send(context.Background(), notifications.Message{
			Title: "Trackarr",
			Body:  "Plain alert",
			URL:   "/title/3",
		}))
		assert.Empty(t, gotSig)
		assert.Equal(t, notifications.EventNotification, gotBody["event"])
		assert.Equal(t, "/title/3", gotBody["url"])

		var tgBody map[string]any
		tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&tgBody)
			w.WriteHeader(http.StatusOK)
		}))
		defer tgSrv.Close()

		require.NoError(t, (&notifications.TelegramChannel{
			BotToken: "123:tok",
			ChatID:   "42",
			BaseURL:  tgSrv.URL,
			Client:   tgSrv.Client(),
		}).Send(context.Background(), notifications.Message{
			Title: "Trackarr",
			Body:  "Body only",
		}))
		assert.Equal(t, "Body only", tgBody["text"])
	})
}
