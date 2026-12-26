package notifications

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Soviann/trackarr/internal/model"
	"github.com/Soviann/trackarr/internal/repository"
)

const (
	// DefaultQuietStart is the default Quiet Hours start time (24-hour HH:MM).
	DefaultQuietStart = "23:00"
	// DefaultQuietEnd is the default Quiet Hours end time (24-hour HH:MM).
	DefaultQuietEnd = "08:00"

	maxDigestSnippetRunes = 120
)

// QuietHoursConfig controls time-window suppression and morning digest delivery.
type QuietHoursConfig struct {
	Enabled       bool
	Start         string
	End           string
	MorningDigest bool
}

// ParseClockTime parses a strict 24-hour "HH:MM" clock time using ASCII digits only.
func ParseClockTime(raw string) (hour, minute int, err error) {
	if len(raw) != 5 || raw[2] != ':' {
		return 0, 0, fmt.Errorf("invalid clock time %q: expected HH:MM", raw)
	}
	for _, idx := range []int{0, 1, 3, 4} {
		if raw[idx] < '0' || raw[idx] > '9' {
			return 0, 0, fmt.Errorf("invalid clock time %q: expected ASCII digits", raw)
		}
	}
	hour = int(raw[0]-'0')*10 + int(raw[1]-'0')
	minute = int(raw[3]-'0')*10 + int(raw[4]-'0')
	if hour > 23 || minute > 59 {
		return 0, 0, fmt.Errorf("invalid clock time %q: out of range", raw)
	}
	return hour, minute, nil
}

// LoadQuietHoursConfig reads Quiet Hours settings and applies defaults when keys
// are absent or blank.
func LoadQuietHoursConfig(settings SettingsReader) QuietHoursConfig {
	cfg := QuietHoursConfig{
		Enabled:       false,
		Start:         DefaultQuietStart,
		End:           DefaultQuietEnd,
		MorningDigest: true,
	}
	if settings == nil {
		return cfg
	}

	read := func(key string) string {
		val, err := settings.Get(key)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(val)
	}

	cfg.Enabled = read(repository.SettingKeyNotifQuietEnabled) == "true"
	if start := read(repository.SettingKeyNotifQuietStart); start != "" {
		cfg.Start = start
	}
	if end := read(repository.SettingKeyNotifQuietEnd); end != "" {
		cfg.End = end
	}
	cfg.MorningDigest = read(repository.SettingKeyNotifMorningDigest) != "false"
	return cfg
}

// IsQuietHours reports whether now (evaluated in time.Local) falls inside the
// configured Quiet Hours window [start, end). Ambiguous windows (start == end)
// and invalid clock strings return false so alerts are never muted permanently.
func IsQuietHours(cfg QuietHoursConfig, now time.Time) bool {
	if !cfg.Enabled {
		return false
	}
	sh, sm, err := ParseClockTime(cfg.Start)
	if err != nil {
		return false
	}
	eh, em, err := ParseClockTime(cfg.End)
	if err != nil {
		return false
	}

	startMin := sh*60 + sm
	endMin := eh*60 + em
	if startMin == endMin {
		return false
	}

	local := now.In(time.Local)
	curMin := local.Hour()*60 + local.Minute()
	if startMin < endMin {
		return curMin >= startMin && curMin < endMin
	}
	return curMin >= startMin || curMin < endMin
}

func normalizeNotifLang(raw string) string {
	norm := strings.ToLower(strings.TrimSpace(raw))
	if norm == "en" || strings.HasPrefix(norm, "en-") || strings.HasPrefix(norm, "en_") || norm == "english" {
		return "en"
	}
	return "fr"
}

func resolveNotifLang(settings SettingsReader) string {
	if settings == nil {
		return "fr"
	}
	raw, err := settings.Get(repository.SettingKeyMetadataLanguage)
	if err != nil {
		return "fr"
	}
	return normalizeNotifLang(raw)
}

func digestSnippet(item model.NotificationLog) string {
	text := strings.TrimSpace(item.Body)
	if text == "" {
		text = strings.TrimSpace(item.Title)
	}
	if text == "" {
		text = item.Event
	}
	if utf8.RuneCountInString(text) > maxDigestSnippetRunes {
		runes := []rune(text)
		return string(runes[:maxDigestSnippetRunes-1]) + "…"
	}
	return text
}

func formatMorningDigest(lang string, items []model.NotificationLog) (title, body, url string) {
	if len(items) == 0 {
		return "", "", "/"
	}

	isEN := normalizeNotifLang(lang) == "en"
	if isEN {
		title = "Trackarr — Morning digest"
	} else {
		title = "Trackarr — Résumé matinal"
	}

	if len(items) == 1 {
		link := SanitizeNotificationURL(items[0].URL)
		if link == "" {
			link = "/"
		}
		summary := digestSnippet(items[0])
		if isEN {
			return title, "1 deferred notification: " + summary, link
		}
		return title, "1 notification différée : " + summary, link
	}

	previewCount := min(3, len(items))
	snippets := make([]string, 0, previewCount)
	for i := range previewCount {
		snippets = append(snippets, digestSnippet(items[i]))
	}
	remaining := len(items) - previewCount

	if isEN {
		body = fmt.Sprintf("%d notifications received during quiet hours:\n- %s", len(items), strings.Join(snippets, "\n- "))
		if remaining > 0 {
			body += fmt.Sprintf("\n+ %d more", remaining)
		}
		return title, body, "/"
	}

	body = fmt.Sprintf("%d notifications reçues pendant les heures calmes :\n- %s", len(items), strings.Join(snippets, "\n- "))
	if remaining == 1 {
		body += "\n+ 1 autre"
	} else if remaining > 1 {
		body += fmt.Sprintf("\n+ %d autres", remaining)
	}
	return title, body, "/"
}
