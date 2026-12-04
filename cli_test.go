package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRootHelpListsCommandsAndDropsLegacyFlags(t *testing.T) {
	root := newRootCommand()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"--help"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute help: %v", err)
	}
	for _, want := range []string{"discover", "update", "dashboard", "bench", "proxy"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help output missing %q", want)
		}
	}
	for _, legacy := range []string{"--words", "--brute", "--update", "--jobs", "--dashboard", "--browse", "--collect-proxies", "--allow-direct-fallback"} {
		if strings.Contains(out.String(), legacy) {
			t.Errorf("help output still advertises legacy flag %q", legacy)
		}
	}
	for _, line := range strings.Split(out.String(), "\n") {
		if len(line) > 80 {
			t.Errorf("help line exceeds 80 columns (%d): %q", len(line), line)
		}
	}
}

func TestRootNoArgumentsPrintsHelpWithoutRunning(t *testing.T) {
	calls := 0
	root := newRootCommandWithRunner(func(*cliOptions, string) error {
		calls++
		return nil
	})
	root.SetArgs(nil)
	if err := root.Execute(); err != nil {
		t.Fatalf("execute no-argument root: %v", err)
	}
	if calls != 0 {
		t.Fatalf("runner called %d times for a bare invocation, want 0", calls)
	}
}

func TestDiscoverWordsDispatch(t *testing.T) {
	var got *cliOptions
	var gotProvider string
	root := newRootCommandWithRunner(func(opts *cliOptions, provider string) error {
		got = opts
		gotProvider = provider
		return nil
	})
	root.SetArgs([]string{"discover", "words", "companies.txt", "--provider", "greenhouse"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute discover words: %v", err)
	}
	if got == nil || got.words != "companies.txt" || gotProvider != providerGreenhouse {
		t.Fatalf("words=%q provider=%q, want companies.txt and greenhouse", got.words, gotProvider)
	}
	if got.workers != 64 || got.rps != 50 || got.proxiesPath != "" {
		t.Errorf("unexpected defaults: workers=%d rps=%g proxies=%q", got.workers, got.rps, got.proxiesPath)
	}
}

func TestDiscoverBruteDispatch(t *testing.T) {
	var got *cliOptions
	root := newRootCommandWithRunner(func(opts *cliOptions, _ string) error {
		got = opts
		return nil
	})
	root.SetArgs([]string{"discover", "brute", "--provider", "lever", "--min", "6", "--max", "6", "--resume"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute discover brute: %v", err)
	}
	if got == nil || !got.brute || !got.resume || got.minSlugLength != 6 || got.maxSlugLength != 6 {
		t.Fatalf("options = %+v, want brute, resume, and length 6", got)
	}
}

func TestUpdateAndDashboardAndBenchDispatch(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		check       func(*cliOptions) bool
	}{
		{
			name:  "update does not need a provider",
			args:  []string{"update"},
			check: func(o *cliOptions) bool { return o.update && o.updateJobs },
		},
		{
			name:  "dashboard address",
			args:  []string{"dashboard", "--addr", "127.0.0.1:9090"},
			check: func(o *cliOptions) bool { return o.dashboard && o.dashboardAddress == "127.0.0.1:9090" },
		},
		{
			name:  "bench brute",
			args:  []string{"bench", "brute", "--provider", "greenhouse", "--min", "1", "--max", "1"},
			check: func(o *cliOptions) bool { return o.bench && o.brute },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got *cliOptions
			root := newRootCommandWithRunner(func(opts *cliOptions, _ string) error {
				got = opts
				return nil
			})
			root.SetArgs(tt.args)
			if err := root.Execute(); err != nil {
				t.Fatalf("execute %v: %v", tt.args, err)
			}
			if got == nil || !tt.check(got) {
				t.Fatalf("options = %+v did not satisfy the check", got)
			}
		})
	}
}

func TestCommandValidation(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "provider required", args: []string{"discover", "words", "companies.txt"}, want: "provider"},
		{name: "unknown provider", args: []string{"discover", "words", "companies.txt", "--provider", "bogus"}, want: "unknown provider"},
		{name: "resume needs brute", args: []string{"update", "--resume"}, want: "--resume"},
		{name: "unknown subcommand", args: []string{"frobnicate"}, want: "unknown command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := newRootCommandWithRunner(func(*cliOptions, string) error {
				t.Fatal("runner called despite invalid options")
				return nil
			})
			root.SetArgs(tt.args)
			err := root.Execute()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("execute error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestLegacyRootFlagsAreRejected(t *testing.T) {
	for _, args := range [][]string{
		{"--words", "companies.txt"},
		{"--brute"},
		{"--update"},
		{"--jobs"},
		{"--dashboard"},
		{"--browse"},
		{"--collect-proxies", "proxies.json"},
		{"--allow-direct-fallback"},
		{"--greenhouse"},
		{"--proxy-probe-timeout", "3s"},
	} {
		root := newRootCommandWithRunner(func(*cliOptions, string) error {
			t.Fatalf("runner called for removed invocation %v", args)
			return nil
		})
		root.SetArgs(args)
		if err := root.Execute(); err == nil {
			t.Errorf("removed invocation %v was accepted", args)
		}
	}
}

func TestCommandOptionsDoNotLeakBetweenInvocations(t *testing.T) {
	first := newRootCommandWithRunner(func(opts *cliOptions, _ string) error {
		if !opts.brute || opts.minSlugLength != 6 || opts.maxSlugLength != 6 {
			t.Errorf("first invocation options = %+v", opts)
		}
		return nil
	})
	first.SetArgs([]string{"discover", "brute", "--provider", "greenhouse", "--min", "6", "--max", "6"})
	if err := first.Execute(); err != nil {
		t.Fatalf("execute first invocation: %v", err)
	}

	second := newRootCommandWithRunner(func(opts *cliOptions, _ string) error {
		if opts.brute || opts.minSlugLength != 4 || opts.maxSlugLength != 5 {
			t.Errorf("second invocation inherited state: %+v", opts)
		}
		return nil
	})
	second.SetArgs([]string{"update"})
	if err := second.Execute(); err != nil {
		t.Fatalf("execute second invocation: %v", err)
	}
}

func TestShorthandFlags(t *testing.T) {
	var got *cliOptions
	var gotProvider string
	root := newRootCommandWithRunner(func(opts *cliOptions, provider string) error {
		got = opts
		gotProvider = provider
		return nil
	})
	root.SetArgs([]string{
		"discover", "brute",
		"-p", "lever", "-w", "8", "-r", "2.5", "-t", "5s", "-d", "1m",
		"-x", "proxies.json", "-g", "2s", "-f", "3", "-s", "proven.json",
		"-m", "1", "-M", "2", "-R",
	})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute with shorthands: %v", err)
	}
	if gotProvider != providerLever || got.workers != 8 || got.rps != 2.5 ||
		got.requestTimeout != 5*time.Second || got.cooldown != time.Minute ||
		got.proxiesPath != "proxies.json" || got.proxyReuseGap != 2*time.Second ||
		got.proxyFailures != 3 || got.proxySavePath != "proven.json" ||
		got.minSlugLength != 1 || got.maxSlugLength != 2 || !got.resume {
		t.Fatalf("shorthand options = %+v provider=%q", got, gotProvider)
	}
}

func TestProxyRefreshCommandHelpDocumentsBuiltInSourcesAndNoRouting(t *testing.T) {
	root := newRootCommand()
	var help bytes.Buffer
	root.SetOut(&help)
	root.SetErr(&help)
	root.SetArgs([]string{"proxy", "refresh", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"HProxy", "Proxifly", "ProxyScrape", "Geonode", "--source", "--limit",
		"stdout", "not probed", "rate limit cools",
		"Storage and reuse", "--proxies FILE", "--proxy-save", "Examples:",
	} {
		if !strings.Contains(help.String(), expected) {
			t.Errorf("proxy refresh help missing %q:\n%s", expected, help.String())
		}
	}
}

func TestProviderStopAfterWordFlushPreventsBrute(t *testing.T) {
	stopErr := errors.Join(errors.New("provider stopped"), errProviderStopped)
	bruteStarted := false
	err := runBruteUnlessStopped(true, nil, stopErr, func() error {
		bruteStarted = true
		return nil
	})

	if bruteStarted {
		t.Fatal("brute force started after a provider stop")
	}
	if !errors.Is(err, errProviderStopped) {
		t.Fatalf("returned error = %v, want provider stop", err)
	}
}