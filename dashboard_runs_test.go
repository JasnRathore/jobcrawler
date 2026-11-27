package main

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"db"
)

func dashboardRunTestBase() *cliOptions {
	return &cliOptions{
		workers: 64, rps: 50, requestTimeout: 10 * time.Second, cooldown: 2 * time.Minute,
		proxiesPath: "off", proxyFailures: 5, proxyProbeTimeout: 3 * time.Second,
		minSlugLength: 4, maxSlugLength: 5,
	}
}

func TestDashboardRunParamsFromForm(t *testing.T) {
	base := dashboardRunTestBase()
	params, err := dashboardRunParamsFromForm(url.Values{
		"kind": {"discover"}, "provider": {"lever"}, "words": {" companies.txt "},
		"workers": {"8"}, "rps": {"12.5"}, "timeout": {"5s"}, "cooldown": {"1m"},
		"min": {"3"}, "max": {"4"}, "brute": {"true"}, "proxies": {""},
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	if params.kind != dashboardRunDiscover || params.provider != "lever" ||
		params.words != "companies.txt" || !params.brute || params.proxiesPath != "off" ||
		params.workers != 8 || params.rps != 12.5 || params.timeout != 5*time.Second ||
		params.cooldown != time.Minute || params.minLength != 3 || params.maxLength != 4 {
		t.Fatalf("params = %+v", params)
	}

	if _, err := dashboardRunParamsFromForm(url.Values{"kind": {"nope"}}, base); err == nil {
		t.Fatal("unknown task accepted")
	}
	if _, err := dashboardRunParamsFromForm(url.Values{"kind": {"discover"}, "workers": {"lots"}}, base); err == nil {
		t.Fatal("non-numeric worker count accepted")
	}
	if _, err := dashboardRunParamsFromForm(url.Values{"kind": {"discover"}, "timeout": {"soon"}}, base); err == nil {
		t.Fatal("invalid duration accepted")
	}
}

func TestDashboardRunCLIOptionsReusesValidation(t *testing.T) {
	base := dashboardRunTestBase()
	params := dashboardRunParams{
		kind: dashboardRunDiscover, provider: providerLever, brute: true,
		workers: 8, rps: 5, timeout: 5 * time.Second, cooldown: time.Minute,
		proxiesPath: "off", minLength: 6, maxLength: 6,
	}
	opts, provider, err := dashboardRunCLIOptions(params, base)
	if err != nil {
		t.Fatal(err)
	}
	if provider != providerLever || !opts.brute || opts.words != "" || *opts.providerFlags[providerLever] != true {
		t.Fatalf("opts = %+v provider = %q", opts, provider)
	}

	params.provider = ""
	if _, provider, err = dashboardRunCLIOptions(params, base); err != nil || provider != providerGreenhouse {
		t.Fatalf("default provider = %q err = %v", provider, err)
	}

	missing := params
	missing.words = "does-not-exist-xyz.txt"
	if _, _, err := dashboardRunCLIOptions(missing, base); err == nil {
		t.Fatal("missing word list accepted")
	}

	empty := params
	empty.brute = false
	if _, _, err := dashboardRunCLIOptions(empty, base); err == nil {
		t.Fatal("discovery with neither words nor brute force accepted")
	}

	update := dashboardRunParams{kind: dashboardRunUpdateJobs, workers: 4, rps: 5, timeout: 5 * time.Second, cooldown: time.Minute, proxiesPath: "off"}
	opts, _, err = dashboardRunCLIOptions(update, base)
	if err != nil {
		t.Fatal(err)
	}
	if !opts.update || !opts.updateJobs {
		t.Fatalf("update options = %+v", opts)
	}
}

func TestDashboardRunsLifecycle(t *testing.T) {
	runs := newDashboardRuns(context.Background(), nil)
	started := make(chan struct{})
	release := make(chan struct{})
	if err := runs.start(dashboardRunDiscover, func(_ context.Context, _ io.Writer) error {
		close(started)
		log.Printf("hello from the task")
		<-release
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	<-started
	if snapshot := runs.snapshot(); !snapshot.Running || snapshot.Status != dashboardRunRunning || snapshot.Label == "" {
		t.Fatalf("running snapshot = %+v", snapshot)
	}
	if err := runs.start(dashboardRunUpdateJobs, func(context.Context, io.Writer) error { return nil }); err == nil {
		t.Fatal("second concurrent task was accepted")
	}
	close(release)

	snapshot := waitForDashboardRun(t, runs)
	if snapshot.Status != dashboardRunSucceeded || !strings.Contains(snapshot.Log, "hello from the task") {
		t.Fatalf("final snapshot = %+v", snapshot)
	}
}

func TestDashboardRunsCancel(t *testing.T) {
	runs := newDashboardRuns(context.Background(), nil)
	started := make(chan struct{})
	if err := runs.start(dashboardRunBenchmark, func(ctx context.Context, _ io.Writer) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	<-started
	if !runs.cancelActive() {
		t.Fatal("cancelActive returned false for a running task")
	}
	snapshot := waitForDashboardRun(t, runs)
	if snapshot.Status != dashboardRunCancelled {
		t.Fatalf("status = %q, want %q", snapshot.Status, dashboardRunCancelled)
	}
}

func waitForDashboardRun(t *testing.T, runs *dashboardRuns) dashboardRunSnapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		snapshot := runs.snapshot()
		if !snapshot.Running {
			return snapshot
		}
		if time.Now().After(deadline) {
			t.Fatal("task did not reach a terminal state")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestDashboardRunsHandlerGuards(t *testing.T) {
	database, err := db.New(context.Background(), filepath.Join(t.TempDir(), "runs-handler.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	handler := dashboardRunsHandler(newDashboardRuns(context.Background(), database), dashboardRunTestBase())

	page := httptest.NewRecorder()
	handler.ServeHTTP(page, dashboardFormRequest(http.MethodGet, "/runs", nil, ""))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Run tasks") ||
		!strings.Contains(page.Body.String(), "Discover companies") {
		t.Fatalf("runs page status=%d body=%s", page.Code, page.Body.String())
	}
	if !strings.Contains(page.Body.String(), "htmx:beforeSwap") {
		t.Fatal("runs page is missing the log scroll-preservation hook")
	}

	remote := httptest.NewRequest(http.MethodGet, "/runs", nil)
	remote.Host = "192.0.2.10:8080"
	blocked := httptest.NewRecorder()
	handler.ServeHTTP(blocked, remote)
	if blocked.Code != http.StatusForbidden {
		t.Fatalf("non-loopback host status = %d, want forbidden", blocked.Code)
	}

	crossOrigin := httptest.NewRecorder()
	handler.ServeHTTP(crossOrigin, dashboardFormRequest(http.MethodPost, "/runs", url.Values{"kind": {"discover"}}, "https://attacker.test"))
	if crossOrigin.Code != http.StatusForbidden {
		t.Fatalf("cross-origin status = %d, want forbidden", crossOrigin.Code)
	}

	put := httptest.NewRecorder()
	handler.ServeHTTP(put, dashboardFormRequest(http.MethodPut, "/runs", nil, ""))
	if put.Code != http.StatusMethodNotAllowed {
		t.Fatalf("PUT status = %d, want method not allowed", put.Code)
	}

	badKind := httptest.NewRecorder()
	handler.ServeHTTP(badKind, dashboardFormRequest(http.MethodPost, "/runs", url.Values{"kind": {"nope"}}, "http://localhost:8080"))
	if badKind.Code != http.StatusBadRequest || !strings.Contains(badKind.Body.String(), "unknown task") {
		t.Fatalf("bad kind status=%d body=%s", badKind.Code, badKind.Body.String())
	}

	missingWords := httptest.NewRecorder()
	handler.ServeHTTP(missingWords, dashboardFormRequest(http.MethodPost, "/runs",
		url.Values{"kind": {"discover"}, "provider": {"lever"}, "words": {"does-not-exist-xyz.txt"}}, "http://localhost:8080"))
	if missingWords.Code != http.StatusBadRequest {
		t.Fatalf("missing word list status = %d, want bad request", missingWords.Code)
	}
}
