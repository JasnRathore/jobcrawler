package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"db"
)

// A dead company board must not pause the whole job-update run. The target
// becomes terminal, the run completes, and the company is skipped by later
// update runs until discovery re-adds it.
func TestUpdateJobTargetsMarksGoneCompaniesTerminal(t *testing.T) {
	ctx := context.Background()
	database, err := db.New(ctx, filepath.Join(t.TempDir(), "gone-targets.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	for _, slug := range []string{"dead", "alive"} {
		if err := database.AddCompanyForProvider(ctx, providerGreenhouse, slug); err != nil {
			t.Fatal(err)
		}
	}
	run, pending, err := database.BeginOrResumeJobUpdateRun(ctx, []db.JobUpdateTarget{
		{Provider: providerGreenhouse, CompanySlug: "dead"},
		{Provider: providerGreenhouse, CompanySlug: "alive"},
	})
	if err != nil {
		t.Fatal(err)
	}

	err = updateJobTargets(ctx, database, run, pending, 1, func(_ context.Context, target companyTarget) ([]db.Job, error) {
		if target.slug == "dead" {
			return nil, fmt.Errorf("greenhouse company %q was not found: %w", target.slug, errCompanyNotFound)
		}
		return []db.Job{{JobKey: "job-1", Title: "Engineer"}}, nil
	})
	if err != nil {
		t.Fatalf("update targets: %v", err)
	}

	progress, err := database.JobUpdateRunProgress(ctx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if progress.GoneCount != 1 || progress.PendingCount != 0 {
		t.Fatalf("progress = %+v, want 1 gone and no pending", progress)
	}
	if err := database.CompleteJobUpdateRun(ctx, run); err != nil {
		t.Fatalf("complete run: %v", err)
	}
	companies, err := database.CompaniesForProvider(ctx, providerGreenhouse)
	if err != nil {
		t.Fatal(err)
	}
	if len(companies) != 1 || companies[0] != "alive" {
		t.Fatalf("active companies = %v, want [alive]", companies)
	}
}

// A definitive 404 must retire the target even when another worker cancels the
// run while the request is in flight. Otherwise the dead board stays pending
// and is fetched again on resume.
func TestUpdateJobTargetsMarksGoneWhenRunIsCancelled(t *testing.T) {
	setupCtx := context.Background()
	database, err := db.New(setupCtx, filepath.Join(t.TempDir(), "gone-cancel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	if err := database.AddCompanyForProvider(setupCtx, providerGreenhouse, "dead"); err != nil {
		t.Fatal(err)
	}
	run, pending, err := database.BeginOrResumeJobUpdateRun(setupCtx, []db.JobUpdateTarget{
		{Provider: providerGreenhouse, CompanySlug: "dead"},
	})
	if err != nil {
		t.Fatal(err)
	}

	runCtx, cancel := context.WithCancel(setupCtx)
	defer cancel()
	err = updateJobTargets(runCtx, database, run, pending, 1, func(context.Context, companyTarget) ([]db.Job, error) {
		cancel()
		return nil, fmt.Errorf("greenhouse company %q was not found: %w", "dead", errCompanyNotFound)
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("update targets error = %v, want context.Canceled", err)
	}

	progress, err := database.JobUpdateRunProgress(setupCtx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if progress.GoneCount != 1 || progress.PendingCount != 0 {
		t.Fatalf("progress = %+v, want 1 gone and no pending", progress)
	}
}

// The 404 must still win when a different worker records a provider stop and
// cancels the run while the 404 response is being handled.
func TestUpdateJobTargetsMarksGoneWhenAnotherWorkerStops(t *testing.T) {
	setupCtx := context.Background()
	database, err := db.New(setupCtx, filepath.Join(t.TempDir(), "gone-stop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	for _, slug := range []string{"stopper", "dead"} {
		if err := database.AddCompanyForProvider(setupCtx, providerGreenhouse, slug); err != nil {
			t.Fatal(err)
		}
	}
	run, pending, err := database.BeginOrResumeJobUpdateRun(setupCtx, []db.JobUpdateTarget{
		{Provider: providerGreenhouse, CompanySlug: "stopper"},
		{Provider: providerGreenhouse, CompanySlug: "dead"},
	})
	if err != nil {
		t.Fatal(err)
	}

	stopReady := make(chan struct{})
	err = updateJobTargets(setupCtx, database, run, pending, 2, func(_ context.Context, target companyTarget) ([]db.Job, error) {
		switch target.slug {
		case "stopper":
			close(stopReady)
			return nil, &providerStopError{provider: providerGreenhouse, status: 403, reason: "test stop"}
		case "dead":
			<-stopReady
			return nil, fmt.Errorf("greenhouse company %q was not found: %w", target.slug, errCompanyNotFound)
		}
		return nil, nil
	})
	var stop *providerStopError
	if !errors.As(err, &stop) {
		t.Fatalf("update targets error = %v, want a provider stop", err)
	}

	progress, err := database.JobUpdateRunProgress(setupCtx, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if progress.GoneCount != 1 || progress.PendingCount != 1 {
		t.Fatalf("progress = %+v, want the dead target gone and the stopped target pending", progress)
	}
}