package notifications_test

import (
	"testing"
	"time"

	"github.com/Soviann/trackarr/internal/repository"
	"github.com/Soviann/trackarr/internal/service/notifications"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseClockTime(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		hour    int
		minute  int
		wantErr bool
	}{
		{name: "midnight", raw: "00:00", hour: 0, minute: 0},
		{name: "morning", raw: "08:30", hour: 8, minute: 30},
		{name: "end of day", raw: "23:59", hour: 23, minute: 59},
		{name: "empty", raw: "", wantErr: true},
		{name: "single digit hour", raw: "8:00", wantErr: true},
		{name: "single digit minute", raw: "08:5", wantErr: true},
		{name: "hour 24", raw: "24:00", wantErr: true},
		{name: "hour 25", raw: "25:00", wantErr: true},
		{name: "minute 60", raw: "12:60", wantErr: true},
		{name: "negative hour", raw: "-1:00", wantErr: true},
		{name: "with seconds", raw: "12:00:00", wantErr: true},
		{name: "non-digit", raw: "12:0a", wantErr: true},
		{name: "leading space", raw: " 08:00", wantErr: true},
		{name: "wrong separator", raw: "08-00", wantErr: true},
		{name: "non-ascii digits", raw: "٠٨:٠٠", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h, m, err := notifications.ParseClockTime(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.hour, h)
			assert.Equal(t, tc.minute, m)
		})
	}
}

func TestLoadQuietHoursConfig(t *testing.T) {
	t.Run("nil settings uses defaults", func(t *testing.T) {
		cfg := notifications.LoadQuietHoursConfig(nil)
		assert.False(t, cfg.Enabled)
		assert.Equal(t, "23:00", cfg.Start)
		assert.Equal(t, "08:00", cfg.End)
		assert.True(t, cfg.MorningDigest)
	})

	t.Run("unset and blank keys keep defaults", func(t *testing.T) {
		settings, set := setupNotifSettings(t)
		set(repository.SettingKeyNotifQuietStart, "   ")
		set(repository.SettingKeyNotifQuietEnd, "")

		cfg := notifications.LoadQuietHoursConfig(settings)
		assert.False(t, cfg.Enabled)
		assert.Equal(t, "23:00", cfg.Start)
		assert.Equal(t, "08:00", cfg.End)
		assert.True(t, cfg.MorningDigest)
	})

	t.Run("explicit values and strict booleans", func(t *testing.T) {
		settings, set := setupNotifSettings(t)
		set(repository.SettingKeyNotifQuietEnabled, "true")
		set(repository.SettingKeyNotifQuietStart, "22:15")
		set(repository.SettingKeyNotifQuietEnd, "07:45")
		set(repository.SettingKeyNotifMorningDigest, "false")

		cfg := notifications.LoadQuietHoursConfig(settings)
		assert.True(t, cfg.Enabled)
		assert.Equal(t, "22:15", cfg.Start)
		assert.Equal(t, "07:45", cfg.End)
		assert.False(t, cfg.MorningDigest)

		// Non-"true" keeps enabled false; non-"false" keeps morning digest true.
		set(repository.SettingKeyNotifQuietEnabled, "yes")
		set(repository.SettingKeyNotifMorningDigest, "no")
		cfg = notifications.LoadQuietHoursConfig(settings)
		assert.False(t, cfg.Enabled)
		assert.True(t, cfg.MorningDigest)
	})
}

func TestIsQuietHours(t *testing.T) {
	origLocal := time.Local
	fixedZone := time.FixedZone("UTC+2", 2*60*60)
	time.Local = fixedZone
	t.Cleanup(func() { time.Local = origLocal })

	localTime := func(h, m int) time.Time {
		return time.Date(2026, 6, 15, h, m, 0, 0, fixedZone)
	}

	tests := []struct {
		name string
		cfg  notifications.QuietHoursConfig
		now  time.Time
		want bool
	}{
		{
			name: "disabled",
			cfg:  notifications.QuietHoursConfig{Enabled: false, Start: "23:00", End: "08:00"},
			now:  localTime(23, 30),
			want: false,
		},
		{
			name: "invalid start",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "24:00", End: "08:00"},
			now:  localTime(1, 0),
			want: false,
		},
		{
			name: "invalid end",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "23:00", End: "bad"},
			now:  localTime(23, 30),
			want: false,
		},
		{
			name: "start equals end returns false",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "23:00", End: "23:00"},
			now:  localTime(23, 0),
			want: false,
		},
		{
			name: "same-day before start",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "09:00", End: "17:00"},
			now:  localTime(8, 59),
			want: false,
		},
		{
			name: "same-day exact start inclusive",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "09:00", End: "17:00"},
			now:  localTime(9, 0),
			want: true,
		},
		{
			name: "same-day inside",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "09:00", End: "17:00"},
			now:  localTime(12, 30),
			want: true,
		},
		{
			name: "same-day exact end exclusive",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "09:00", End: "17:00"},
			now:  localTime(17, 0),
			want: false,
		},
		{
			name: "wrap-around before start",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "23:00", End: "08:00"},
			now:  localTime(22, 59),
			want: false,
		},
		{
			name: "wrap-around exact start inclusive",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "23:00", End: "08:00"},
			now:  localTime(23, 0),
			want: true,
		},
		{
			name: "wrap-around midnight",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "23:00", End: "08:00"},
			now:  localTime(0, 0),
			want: true,
		},
		{
			name: "wrap-around before end",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "23:00", End: "08:00"},
			now:  localTime(7, 59),
			want: true,
		},
		{
			name: "wrap-around exact end exclusive",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "23:00", End: "08:00"},
			now:  localTime(8, 0),
			want: false,
		},
		{
			name: "UTC instant converted to time.Local",
			cfg:  notifications.QuietHoursConfig{Enabled: true, Start: "23:00", End: "08:00"},
			// 21:15 UTC == 23:15 in UTC+2
			now:  time.Date(2026, 6, 15, 21, 15, 0, 0, time.UTC),
			want: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, notifications.IsQuietHours(tc.cfg, tc.now))
		})
	}
}

func TestSanitizeNotificationURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "whitespace only", raw: "   ", want: ""},
		{name: "root", raw: "/", want: "/"},
		{name: "title deep link", raw: "/title/42", want: "/title/42"},
		{name: "query and fragment", raw: "/title/42?season=2#ep-3", want: "/title/42?season=2#ep-3"},
		{name: "trimmed valid path", raw: " /title/7 ", want: "/title/7"},
		{name: "CRLF injection", raw: "/title/1\r\nLocation: https://evil.com", want: ""},
		{name: "LF control", raw: "/title/1\nfoo", want: ""},
		{name: "TAB control", raw: "\t/title/1", want: ""},
		{name: "NUL byte", raw: "/title/1\x00", want: ""},
		{name: "DEL byte", raw: "/title/1\x7f", want: ""},
		{name: "javascript scheme", raw: "javascript:alert(1)", want: ""},
		{name: "data scheme", raw: "data:text/html,<script>alert(1)</script>", want: ""},
		{name: "vbscript scheme", raw: "vbscript:msgbox(1)", want: ""},
		{name: "file scheme", raw: "file:///etc/passwd", want: ""},
		{name: "protocol relative", raw: "//evil.com/path", want: ""},
		{name: "backslash protocol relative", raw: `/\evil.com`, want: ""},
		{name: "external https", raw: "https://example.com/title/42", want: ""},
		{name: "relative without leading slash", raw: "title/42", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, notifications.SanitizeNotificationURL(tc.raw))
		})
	}
}
