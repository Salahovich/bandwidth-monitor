package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/msalah/bandwidth-monitor/api"
	"github.com/msalah/bandwidth-monitor/poller"
	"github.com/msalah/bandwidth-monitor/router"
	"github.com/msalah/bandwidth-monitor/store"
)

func main() {
	exe, _ := os.Executable()
	defaultCfg := filepath.Join(filepath.Dir(exe), "config.json")
	if _, err := os.Stat(defaultCfg); err != nil {
		defaultCfg = "config.json"
	}
	cfgPath := flag.String("config", defaultCfg, "path to config.json")
	probe := flag.Bool("probe", false, "log in, fetch one snapshot, print it, and exit")
	flag.Parse()

	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	rc, err := router.New(
		cfg.Router.BaseURL,
		cfg.Router.Username,
		cfg.Router.Password,
		cfg.Router.InsecureSkipTLSVerify,
	)
	if err != nil {
		log.Fatalf("router client: %v", err)
	}

	if *probe {
		log.Printf("probing %s as %s...", cfg.Router.BaseURL, cfg.Router.Username)
		if err := rc.Login(); err != nil {
			log.Fatalf("login: %v", err)
		}
		snap, err := rc.FetchSnapshot()
		if err != nil {
			log.Fatalf("fetch: %v", err)
		}
		fmt.Printf("ts=%s conn=%s\nrxBytes=%d (%.2f GiB) txBytes=%d (%.2f GiB)\nrxPackets=%d txPackets=%d\n",
			snap.Timestamp.Format("2006-01-02 15:04:05"),
			snap.ConnDomain,
			snap.RxBytes, float64(snap.RxBytes)/(1<<30),
			snap.TxBytes, float64(snap.TxBytes)/(1<<30),
			snap.RxPackets, snap.TxPackets)
		return
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer st.Close()
	log.Printf("store: %s", cfg.DBPath)

	p := poller.New(rc, st, time.Duration(cfg.PollIntervalSeconds)*time.Second)
	srv := api.NewServer(st, api.Direction{DownloadFrom: cfg.DownloadFrom})
	httpSrv := &http.Server{
		Addr:    cfg.API.ListenAddr,
		Handler: srv.Routes(),
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	go p.Run(ctx)
	log.Printf("polling every %ds", cfg.PollIntervalSeconds)
	log.Printf("api listening on http://%s", cfg.API.ListenAddr)

	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("http: %v", err)
			cancel()
		}
	}()

	<-ctx.Done()
	log.Printf("shutting down...")
	shutdownCtx, shCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer shCancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}
