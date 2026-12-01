package history

import (
	"testing"

	"smarthome/internal/devices"
)

func TestShutdownFlushWorksThroughAllDeferred(t *testing.T) {
	e := newEnv(t)
	id, _ := e.capability(t, devices.CapSensor)
	w := brokenWriter(t, e)
	total := 3*insertChunk + 20 // more than the old 3 x 100
	for i := 0; i < total; i++ {
		w.add(stateEvent(id, i))
	}
	w.db = e.db
	w.shutdownFlush()
	if n := e.count(t); n != total || len(w.deferred) != 0 {
		t.Fatalf("rows = %d, deferred = %d; want %d and 0", n, len(w.deferred), total)
	}
}
