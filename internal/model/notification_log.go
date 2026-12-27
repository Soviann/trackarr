package model

import "time"

const (
	NotificationStatusSent     = "sent"
	NotificationStatusFailed   = "failed"
	NotificationStatusSkipped  = "skipped"
	NotificationStatusDeferred = "deferred"
)

// NotificationLog records an in-app notification delivered or deferred by the
// notification dispatcher so users can review recent alerts in the bell sheet.
type NotificationLog struct {
	ID        int64      `json:"id"`
	Event     string     `json:"event"`
	Title     string     `json:"title"`
	Body      string     `json:"body"`
	URL       string     `json:"url"`
	Status    string     `json:"status"`
	Deferred  bool       `json:"deferred"`
	ReadAt    *time.Time `json:"read_at"`
	CreatedAt time.Time  `json:"created_at"`
}
