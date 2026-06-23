package poller

import (
	"context"
	"log"
	"time"

	"github.com/msalah/bandwidth-monitor/router"
	"github.com/msalah/bandwidth-monitor/store"
)

type Poller struct {
	client   *router.Client
	store    *store.Store
	interval time.Duration
}

func New(client *router.Client, st *store.Store, interval time.Duration) *Poller {
	return &Poller{client: client, store: st, interval: interval}
}

func (p *Poller) Run(ctx context.Context) {
	p.tickOnce()
	t := time.NewTicker(p.interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.tickOnce()
		}
	}
}

func (p *Poller) tickOnce() {
	snap, err := p.client.FetchSnapshot()
	if err != nil {
		log.Printf("poll: %v", err)
		return
	}
	if err := p.store.Insert(snap); err != nil {
		log.Printf("store insert: %v", err)
	}
}
