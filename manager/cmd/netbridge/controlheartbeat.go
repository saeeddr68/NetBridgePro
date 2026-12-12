package main

import "time"

const (
	controlHeartbeatInterval = 10 * time.Second
	controlHeartbeatTimeout  = 45 * time.Second
)

func (d *controlDuplex) heartbeatLoop() {
	ticker := time.NewTicker(controlHeartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-d.ctx.Done():
			return

		case <-ticker.C:
			id, err := controlNewID()
			if err != nil {
				d.Close()
				return
			}

			if err := d.send(controlDuplexFrame{
				Kind: "heartbeat",
				Call: id,
			}); err != nil {
				d.Close()
				return
			}
		}
	}
}
