package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"api_crawl/crawler"
	"api_crawl/util"
)

type crawlRequest struct {
	URL                    string   `json:"url"`
	OutputDir              string   `json:"outputDir"`
	AddBaseTag             bool     `json:"addBaseTag"`
	StrictVisual           bool     `json:"strictVisual"`
	ScriptWhitelistDomains []string `json:"scriptWhitelistDomains"`
	ScriptWhitelistPaths   []string `json:"scriptWhitelistPaths"`
}

type crawlResponse struct {
	URL       string `json:"url"`
	FinalURL  string `json:"finalUrl"`
	OutputDir string `json:"outputDir"`
	Status    string `json:"status"`
}

func main() {
	workers := envInt("CRAWL_WORKERS", 5)
	if workers <= 0 {
		workers = 5
	}

	engine := crawler.NewEngine(45 * time.Second)
	defer func() {
		if err := engine.Close(); err != nil {
			log.Printf("engine close warning: %v", err)
		}
	}()

	slots := make(chan struct{}, workers)

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/crawl", crawlHandler(engine, slots))

	addr := ":8080"
	log.Printf("API running on %s with %d crawl workers", addr, workers)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatalf("server stopped: %v", err)
	}
}

func crawlHandler(engine *crawler.Engine, slots chan struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "use POST"})
			return
		}

		var req crawlRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
			return
		}

		req.URL = strings.TrimSpace(req.URL)
		if req.URL == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "url is required"})
			return
		}

		if req.OutputDir == "" {
			req.OutputDir = defaultOutputRoot()
		}
		req.OutputDir = buildPerCrawlOutputDir(req.OutputDir, req.URL)

		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()

		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		case <-ctx.Done():
			writeJSON(w, http.StatusRequestTimeout, map[string]string{"error": "request timeout while waiting worker"})
			return
		}

		finalURL, html, err := engine.Render(ctx, req.URL)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}

		proc := crawler.NewProcessor(util.NewDownloader(20*time.Second, ""), 16)
		proc.Options.AddBaseTag = req.AddBaseTag
		proc.Options.StrictVisual = req.StrictVisual
		proc.Options.ScriptAllowDomains = req.ScriptWhitelistDomains
		proc.Options.ScriptAllowPaths = req.ScriptWhitelistPaths
		if err := proc.ProcessAndSave(ctx, html, finalURL, req.OutputDir); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}

		writeJSON(w, http.StatusOK, crawlResponse{
			URL:       req.URL,
			FinalURL:  finalURL,
			OutputDir: req.OutputDir,
			Status:    "success",
		})
	}
}

func defaultOutputRoot() string {
	cwd, err := os.Getwd()
	if err != nil {
		return "crawls"
	}
	return filepath.Join(cwd, "crawls")
}

func buildPerCrawlOutputDir(rootDir, rawURL string) string {
	timestamp := time.Now().Format("20060102_150405")
	uniq := time.Now().UnixNano() % 1000000
	hostPart := strings.NewReplacer("https://", "", "http://", "", "/", "_", ":", "_").Replace(rawURL)
	hostPart = strings.Trim(hostPart, "_")
	if hostPart == "" {
		hostPart = "site"
	}
	folder := fmt.Sprintf("crawl_%s_%s_%06d", hostPart, timestamp, uniq)
	return filepath.Join(rootDir, folder)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func envInt(key string, defaultValue int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return defaultValue
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return defaultValue
	}
	return v
}
