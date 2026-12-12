package multiplex

import (
	"sync"
	"testing"
)

func TestFinalSupervisorAtomicStatus(t *testing.T) {
	s := &ReconnectSupervisor{
		config:           SupervisorConfig{Sessions: 1},
		slots:            []SupervisorSlotStatus{{Slot: 1}},
		telemetryEngines: make(map[int]*Engine),
	}

	var workers sync.WaitGroup

	workers.Add(2)

	go func() {
		defer workers.Done()

		for i := 0; i < 1000; i++ {
			s.update(0, func(st *SupervisorSlotStatus) {
				st.Online = true
				st.Connections++
			})

			s.update(0, func(st *SupervisorSlotStatus) {
				st.Online = false
				st.Disconnects++
			})
		}
	}()

	go func() {
		defer workers.Done()

		for i := 0; i < 1000; i++ {
			status := s.Status()
			slot := status.Slots[0]

			if slot.Online != (status.Online == 1) {
				t.Error("inconsistent online count")
				return
			}

			if slot.Disconnects > slot.Connections {
				t.Error("inconsistent connection counters")
				return
			}
		}
	}()

	workers.Wait()

	status := s.Status()

	if status.Online != 0 ||
		status.Slots[0].Connections != 1000 ||
		status.Slots[0].Disconnects != 1000 {
		t.Fatalf("unexpected final status: %+v", status)
	}
}
