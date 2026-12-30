package events

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

func TestBulkChangesKeepControlEventsAndLastDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		bus := NewBus()
		stream, stop := bus.Subscribe()
		defer stop()
		for i := range 1000 {
			bus.QueueUpdated(time.Now())
			bus.DeliveryUpdated(time.Now(), strconv.Itoa(i), "channel", "success")
		}
		bus.Publish(Event{Type: "channel.test.updated"})
		if event := <-stream; event.Type != "channel.test.updated" {
			t.Fatal(event)
		}
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		if len(stream) != 2 {
			t.Fatal("expected one queue and one delivery notification", len(stream))
		}
		if queue, delivery := <-stream, <-stream; queue.Type != "queue.stats.updated" || delivery.Type != "delivery.updated" || delivery.Data["delivery_id"] != "999" {
			t.Fatal(queue, delivery)
		}
	})
}
