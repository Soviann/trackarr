package notifications

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func sanitizeHeaderValue(v string) string {
	v = strings.ReplaceAll(v, "\r", " ")
	v = strings.ReplaceAll(v, "\n", " ")
	return strings.TrimSpace(v)
}

func doPost(
	ctx context.Context,
	client *http.Client,
	channelName string,
	targetURL string,
	headers map[string]string,
	body []byte,
) error {
	if client == nil {
		client = NewSafeHTTPClient(defaultChannelTimeout)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%s: build request: %w", channelName, err)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		// Unwrap every *url.Error layer so secret tokens in paths/queries (Discord, Gotify, Telegram) never leak.
		for {
			var uErr *url.Error
			if !errors.As(err, &uErr) {
				break
			}
			err = uErr.Err
		}
		return fmt.Errorf("%s: request failed: %w", channelName, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		msg := strings.TrimSpace(string(respBody))
		if msg != "" {
			return fmt.Errorf("%s: HTTP %d: %s", channelName, resp.StatusCode, msg)
		}
		return fmt.Errorf("%s: HTTP %d", channelName, resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

// WebPushChannel delegates delivery to the existing Web Push service.
type WebPushChannel struct {
	Backend WebPushBackend
}

func (c *WebPushChannel) Name() string { return ChannelWebPush }

func (c *WebPushChannel) Send(ctx context.Context, msg Message) error {
	if c.Backend == nil {
		return fmt.Errorf("%w: webpush backend not available", ErrChannelNotConfigured)
	}
	return c.Backend.SendNotification(ctx, msg.Title, msg.Body, msg.URL)
}

// NtfyChannel sends notifications via HTTP POST to an ntfy server/topic.
type NtfyChannel struct {
	ServerURL string
	Topic     string
	Token     string
	PublicURL string
	Client    *http.Client
}

func (c *NtfyChannel) Name() string { return ChannelNtfy }

func (c *NtfyChannel) Send(ctx context.Context, msg Message) error {
	base, err := ValidateChannelURL(c.ServerURL)
	if err != nil {
		return err
	}
	topic := strings.Trim(strings.TrimSpace(c.Topic), "/")
	if topic == "" {
		return fmt.Errorf("%w: ntfy topic is required", ErrChannelNotConfigured)
	}

	target := strings.TrimRight(base.String(), "/") + "/" + url.PathEscape(topic)
	headers := map[string]string{
		"Content-Type": "text/plain; charset=utf-8",
		"Tags":         "tv,clapper",
	}
	if title := sanitizeHeaderValue(msg.Title); title != "" {
		headers["Title"] = title
	}
	if deepLink := ResolveDeepLink(c.PublicURL, msg.URL); deepLink != "" {
		headers["Click"] = deepLink
	}
	if auth := strings.TrimSpace(c.Token); auth != "" {
		switch {
		case strings.HasPrefix(auth, "Bearer ") || strings.HasPrefix(auth, "Basic "):
			headers["Authorization"] = auth
		case strings.Contains(auth, ":"):
			headers["Authorization"] = "Basic " + base64.StdEncoding.EncodeToString([]byte(auth))
		default:
			headers["Authorization"] = "Bearer " + auth
		}
	}

	return doPost(ctx, c.Client, ChannelNtfy, target, headers, []byte(msg.Body))
}

// GenericWebhookChannel sends JSON payloads with an optional HMAC-SHA256 signature.
type GenericWebhookChannel struct {
	URL       string
	Secret    string
	PublicURL string
	Client    *http.Client
}

func (c *GenericWebhookChannel) Name() string { return ChannelWebhook }

func (c *GenericWebhookChannel) Send(ctx context.Context, msg Message) error {
	target, err := ValidateChannelURL(c.URL)
	if err != nil {
		return err
	}

	event := msg.Event
	if event == "" {
		event = EventNotification
	}
	link := ResolveDeepLink(c.PublicURL, msg.URL)
	if link == "" {
		link = msg.URL
	}

	payload, err := json.Marshal(struct {
		Event     string `json:"event"`
		Title     string `json:"title"`
		Body      string `json:"body"`
		URL       string `json:"url"`
		Timestamp string `json:"timestamp"`
	}{
		Event:     event,
		Title:     msg.Title,
		Body:      msg.Body,
		URL:       link,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("webhook: marshal payload: %w", err)
	}

	headers := map[string]string{
		"Content-Type": "application/json",
	}
	if secret := strings.TrimSpace(c.Secret); secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(payload)
		headers["X-Trackarr-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}

	return doPost(ctx, c.Client, ChannelWebhook, target.String(), headers, payload)
}

// DiscordChannel delivers rich embed notifications to a Discord webhook URL.
type DiscordChannel struct {
	WebhookURL string
	PublicURL  string
	Client     *http.Client
}

func (c *DiscordChannel) Name() string { return ChannelDiscord }

func (c *DiscordChannel) Send(ctx context.Context, msg Message) error {
	target, err := ValidateChannelURL(c.WebhookURL)
	if err != nil {
		return err
	}

	type discordEmbed struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		URL         string `json:"url,omitempty"`
		Color       int    `json:"color"`
		Timestamp   string `json:"timestamp"`
	}

	payload, err := json.Marshal(struct {
		Username string         `json:"username"`
		Embeds   []discordEmbed `json:"embeds"`
	}{
		Username: "Trackarr",
		Embeds: []discordEmbed{{
			Title:       msg.Title,
			Description: msg.Body,
			URL:         ResolveDeepLink(c.PublicURL, msg.URL),
			Color:       3447003,
			Timestamp:   time.Now().UTC().Format(time.RFC3339),
		}},
	})
	if err != nil {
		return fmt.Errorf("discord: marshal payload: %w", err)
	}

	return doPost(ctx, c.Client, ChannelDiscord, target.String(), map[string]string{
		"Content-Type": "application/json",
	}, payload)
}

// GotifyChannel sends push messages to a Gotify server endpoint.
type GotifyChannel struct {
	ServerURL string
	Token     string
	PublicURL string
	Client    *http.Client
}

func (c *GotifyChannel) Name() string { return ChannelGotify }

func (c *GotifyChannel) Send(ctx context.Context, msg Message) error {
	base, err := ValidateChannelURL(c.ServerURL)
	if err != nil {
		return err
	}
	token := strings.TrimSpace(c.Token)
	if token == "" {
		return fmt.Errorf("%w: gotify token is required", ErrChannelNotConfigured)
	}

	target := strings.TrimRight(base.String(), "/") + "/message?token=" + url.QueryEscape(token)

	bodyMap := map[string]any{
		"title":    msg.Title,
		"message":  msg.Body,
		"priority": 5,
	}
	if deepLink := ResolveDeepLink(c.PublicURL, msg.URL); deepLink != "" {
		bodyMap["extras"] = map[string]any{
			"client::notification": map[string]any{
				"click": map[string]any{
					"url": deepLink,
				},
			},
		}
	}

	payload, err := json.Marshal(bodyMap)
	if err != nil {
		return fmt.Errorf("gotify: marshal payload: %w", err)
	}

	return doPost(ctx, c.Client, ChannelGotify, target, map[string]string{
		"Content-Type": "application/json",
	}, payload)
}

// TelegramChannel sends messages via the Telegram Bot API sendMessage endpoint.
type TelegramChannel struct {
	BotToken  string
	ChatID    string
	PublicURL string
	BaseURL   string
	Client    *http.Client
}

func (c *TelegramChannel) Name() string { return ChannelTelegram }

func (c *TelegramChannel) Send(ctx context.Context, msg Message) error {
	token := strings.TrimSpace(c.BotToken)
	chatID := strings.TrimSpace(c.ChatID)
	if token == "" || chatID == "" {
		return fmt.Errorf("%w: telegram bot token and chat ID are required", ErrChannelNotConfigured)
	}

	apiBase := strings.TrimSpace(c.BaseURL)
	if apiBase == "" {
		apiBase = "https://api.telegram.org"
	}
	parsedBase, err := ValidateChannelURL(apiBase)
	if err != nil {
		return err
	}

	target := strings.TrimRight(parsedBase.String(), "/") + "/bot" + url.PathEscape(token) + "/sendMessage"

	text := msg.Body
	if msg.Title != "" && msg.Title != "Trackarr" {
		text = msg.Title + "\n" + msg.Body
	}
	if deepLink := ResolveDeepLink(c.PublicURL, msg.URL); deepLink != "" {
		text += "\n" + deepLink
	}

	payload, err := json.Marshal(struct {
		ChatID                string `json:"chat_id"`
		Text                  string `json:"text"`
		DisableWebPagePreview bool   `json:"disable_web_page_preview"`
	}{
		ChatID:                chatID,
		Text:                  text,
		DisableWebPagePreview: false,
	})
	if err != nil {
		return fmt.Errorf("telegram: marshal payload: %w", err)
	}

	return doPost(ctx, c.Client, ChannelTelegram, target, map[string]string{
		"Content-Type": "application/json",
	}, payload)
}
