package service_test

import (
	"testing"

	"github.com/Soviann/trackarr/internal/service"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEventBroker(t *testing.T) {
	t.Run("nominal_publish_and_unsubscribe", func(t *testing.T) {
		broker := service.NewEventBroker()
		ch, unsub := broker.Subscribe()
		assert.Equal(t, 1, broker.ClientCount())

		broker.Publish("playback.changed", map[string]any{"title_id": 42})
		evt := <-ch
		assert.Equal(t, "playback.changed", evt.Type)

		unsub()
		assert.Equal(t, 0, broker.ClientCount())
	})

	t.Run("boundary_slow_consumer_does_not_block", func(t *testing.T) {
		broker := service.NewEventBroker()
		_, unsub := broker.Subscribe()
		defer unsub()

		// Fill buffer (16) + extra without reading: must not block.
		for i := 0; i < 32; i++ {
			broker.Publish("title.mutated", i)
		}
		assert.Equal(t, 1, broker.ClientCount())
	})

	t.Run("boundary_close_closes_subscribers", func(t *testing.T) {
		broker := service.NewEventBroker()
		ch, _ := broker.Subscribe()
		broker.Close()
		_, open := <-ch
		require.False(t, open)
	})
}
