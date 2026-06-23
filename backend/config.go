package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

type Config struct {
	Router struct {
		BaseURL               string `json:"base_url"`
		Username              string `json:"username"`
		Password              string `json:"password"`
		InsecureSkipTLSVerify bool   `json:"insecure_skip_tls_verify"`
	} `json:"router"`
	PollIntervalSeconds int `json:"poll_interval_seconds"`
	API                 struct {
		ListenAddr string `json:"listen_addr"`
	} `json:"api"`
	DBPath       string `json:"db_path"`
	DownloadFrom string `json:"download_from"` // "rx" (standard) or "tx" (override)
}

func loadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if c.PollIntervalSeconds <= 0 {
		c.PollIntervalSeconds = 30
	}
	if c.API.ListenAddr == "" {
		c.API.ListenAddr = "127.0.0.1:8765"
	}
	if c.DownloadFrom != "tx" {
		c.DownloadFrom = "rx"
	}
	if c.DBPath == "" {
		appdata := os.Getenv("APPDATA")
		if appdata == "" {
			appdata = "."
		}
		dir := filepath.Join(appdata, "bandwidth-monitor")
		_ = os.MkdirAll(dir, 0o755)
		c.DBPath = filepath.Join(dir, "usage.db")
	}
	return &c, nil
}
