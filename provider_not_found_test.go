package main

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

// A 404 from a provider's job-list endpoint means the board is gone. Every
// adapter must surface errCompanyNotFound so the job-update run can treat the
// target as terminal instead of retrying it forever.
func TestProviderFetchJobsReportsGoneCompany(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return providerResponse(req, http.StatusNotFound, ""), nil
	})}
	providers := []jobBoardProvider{
		greenhouseProvider{},
		ashbyHQProvider{},
		workableProvider{},
		leverProvider{name: providerLever, apiHost: "api.lever.co"},
		leverProvider{name: providerLeverEU, apiHost: "api.eu.lever.co"},
	}
	for _, provider := range providers {
		provider := provider
		t.Run(provider.Name(), func(t *testing.T) {
			_, err := provider.FetchJobs(context.Background(), client, nil, testLimiter(), "gone")
			if !errors.Is(err, errCompanyNotFound) {
				t.Fatalf("FetchJobs error = %v, want errCompanyNotFound", err)
			}
		})
	}
}