package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"db"
	"golang.org/x/time/rate"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type fixtureProvider struct {
	name string
	job  db.Job
}

func (p fixtureProvider) Name() string                   { return p.name }
func (fixtureProvider) CompanyEndpoints(string) []string { return nil }
func (fixtureProvider) FallbackOnNotFound() bool         { return false }
func (fixtureProvider) CheckCompany(context.Context, *http.Client, *proxyPool, *requestLimiter, string, *benchmarkStats) (bool, error) {
	return true, nil
}
func (p fixtureProvider) FetchJobs(context.Context, *http.Client, *proxyPool, *requestLimiter, string) ([]db.Job, error) {
	return []db.Job{p.job}, nil
}

func TestUpdateAllJobsIncludesEveryRegisteredProvider(t *testing.T) {
	ctx := context.Background()
	database, err := db.New(ctx, filepath.Join(t.TempDir(), "all-providers.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	const fixtureName = "fixtureboard"
	const secondFixtureName = "secondfixture"
	registerProvider(fixtureProvider{name: fixtureName, job: db.Job{JobKey: "fixture-1", Title: "Fixture role"}})
	defer delete(providerRegistry, fixtureName)
	registerProvider(fixtureProvider{name: secondFixtureName, job: db.Job{JobKey: "fixture-2", Title: "Another fixture role"}})
	defer delete(providerRegistry, secondFixtureName)

	if err := database.AddCompanyForProvider(ctx, fixtureName, "fixtureco"); err != nil {
		t.Fatal(err)
	}
	if err := database.AddCompanyForProvider(ctx, secondFixtureName, "anotherco"); err != nil {
		t.Fatal(err)
	}
	if err := updateAllJobs(ctx, database, &http.Client{}, nil, newRequestLimiter(rate.NewLimiter(rate.Inf, 1), 0), 2); err != nil {
		t.Fatal(err)
	}
	jobs, total, err := database.ListJobs(ctx, db.JobFilters{}, false, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(jobs) != 2 {
		t.Fatalf("all-provider update indexed %d jobs: %+v", total, jobs)
	}
	foundProviders := make(map[string]bool)
	for _, job := range jobs {
		foundProviders[job.Provider] = true
	}
	if !foundProviders[fixtureName] || !foundProviders[secondFixtureName] {
		t.Fatalf("provider registered through adapter was not updated: %+v", jobs)
	}
}

func TestUpdateCompanyJobsReplacesStaleJobsOnlyAfterCompleteResponse(t *testing.T) {
	ctx := context.Background()
	database, err := db.New(ctx, filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}

	defer database.Close()
	if err := database.AddCompany(ctx, "mcecleanenergy"); err != nil {
		t.Fatal(err)
	}

	body := `{"jobs":[
		{"id":5256222007,"title":"Internship","company_name":"MCE","location":{"name":"Hybrid"},"metadata":{"team":"operations"},"content":"Job description"},
		{"id":5209945007,"title":"Administrator","company_name":"MCE","location":{"name":"Remote"}}
	],"meta":{"total":2}}`
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(body)),
			Request:    req,
		}, nil
	})}
	limiter := newRequestLimiter(rate.NewLimiter(rate.Inf, 1), 0)

	count, err := updateCompanyJobs(ctx, database, client, nil, limiter, "mcecleanenergy")
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("indexed %d jobs, want 2", count)
	}
	listed, total, err := database.ListJobs(ctx, db.JobFilters{}, false, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(listed) != 2 {
		t.Fatalf("stored total=%d rows=%d, want 2", total, len(listed))
	}
	hasMetadata := false
	for _, job := range listed {
		if job.LocationName == "" {
			t.Fatalf("stored job lost its location: %+v", job)
		}
		if strings.Contains(job.AttributesJSON, `"metadata"`) {
			hasMetadata = true
		}
	}
	if !hasMetadata {
		t.Fatal("stored jobs lost raw metadata")
	}

	body = `{"jobs":[{"id":5256222007,"title":"Changed"}],"meta":{"total":2}}`
	if _, err := updateCompanyJobs(ctx, database, client, nil, limiter, "mcecleanenergy"); err == nil {
		t.Fatal("incomplete response unexpectedly replaced existing jobs")
	}
	_, total, err = database.ListJobs(ctx, db.JobFilters{}, false, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Fatalf("incomplete response left %d jobs, want existing 2", total)
	}

	body = `{"jobs":[{"id":5256222007,"title":"Changed"}],"meta":{"total":1}}`
	count, err = updateCompanyJobs(ctx, database, client, nil, limiter, "mcecleanenergy")
	if err != nil {
		t.Fatal(err)
	}
	listed, total, err = database.ListJobs(ctx, db.JobFilters{Query: "Changed"}, false, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || total != 1 || len(listed) != 1 {
		t.Fatalf("successful replacement returned count=%d total=%d rows=%d, want 1", count, total, len(listed))
	}
}

func TestListJobsSearchesTitlesByDefault(t *testing.T) {
	ctx := context.Background()
	database, err := db.New(ctx, filepath.Join(t.TempDir(), "search.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	err = database.ReplaceCompanyJobs(ctx, "example", []db.Job{
		{ID: 1, Title: "Summer Internship", Description: "Learn about our internal tools"},
		{ID: 2, Title: "Senior Product Owner", Description: "Build internal systems"},
		{ID: 3, Title: "Data Analyst", Description: "Join our intern program"},
	})
	if err != nil {
		t.Fatal(err)
	}

	titles, total, err := database.ListJobs(ctx, db.JobFilters{Query: "intern"}, false, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(titles) != 1 || titles[0].Title != "Summer Internship" {
		t.Fatalf("title-only search returned total=%d jobs=%v, want only internship", total, titles)
	}

	broad, total, err := database.ListJobs(ctx, db.JobFilters{Query: "intern", IncludeDescriptions: true}, false, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(broad) != 2 {
		t.Fatalf("broader search returned total=%d rows=%d, want 2", total, len(broad))
	}
	for _, job := range broad {
		if job.Title == "Senior Product Owner" {
			t.Fatal("description search treated 'internal' as a match for the whole word 'intern'")
		}
	}

}

func TestDashboardJobsAcrossProvidersAndCommonFilters(t *testing.T) {
	ctx := context.Background()
	database, err := db.New(ctx, filepath.Join(t.TempDir(), "combined.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	if err := database.ReplaceProviderJobs(ctx, providerGreenhouse, "green", []db.Job{
		{ID: 1, Title: "Research Engineer", CompanyName: "Green Example", LocationName: "Boston, MA",
			FirstPublished: "2026-10-15", EmploymentType: "Full-time", WorkplaceType: "remote"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := database.ReplaceProviderJobs(ctx, providerLever, "leverco", []db.Job{
		{JobKey: "lever-1", Title: "Research Engineer", CompanyName: "Lever Example",
			LocationName: "Boston, MA", FirstPublished: "2026-10-15T00:00:00Z",
			EmploymentType: "Full-time or part-time", WorkplaceType: "remote"},
		{JobKey: "lever-2", Title: "Research Associate", CompanyName: "Lever Example",
			LocationName: "New York", FirstPublished: "2026-09-01", EmploymentType: "Contract",
			WorkplaceType: "onsite"},
	}); err != nil {
		t.Fatal(err)
	}

	filters := db.JobFilters{
		Query: "Research", Location: "Boston", PostedAfter: "2026-10-14",
		PostedBefore: "2026-10-15", EmploymentType: "full-time", WorkplaceType: "remote",
	}
	jobs, total, err := database.ListJobs(ctx, filters, false, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(jobs) != 2 {
		t.Fatalf("filtered combined listing returned %d jobs: %+v", total, jobs)
	}
	providers := map[string]bool{}
	for _, job := range jobs {
		providers[job.Provider] = true
	}
	if !providers[providerGreenhouse] || !providers[providerLever] {
		t.Fatalf("combined results missing provider listings: %v", providers)
	}
}

func TestCheckCompanyTreatsNoContentAsFound(t *testing.T) {
	ctx := context.Background()
	database, err := db.New(ctx, filepath.Join(t.TempDir(), "no-content.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusNoContent,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    req,
		}, nil
	})}
	if err := checkCompany(ctx, client, nil, newRequestLimiter(rate.NewLimiter(rate.Inf, 1), 0), database, "foundcompany", nil); err != nil {
		t.Fatalf("checkCompany returned error for 204: %v", err)
	}
	companies, err := database.Companies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(companies) != 1 || companies[0] != "foundcompany" {
		t.Fatalf("companies=%v, want [foundcompany]", companies)
	}
}

func TestBookmarksPersistWhenJobsAreRemoved(t *testing.T) {
	ctx := context.Background()
	database, err := db.New(ctx, filepath.Join(t.TempDir(), "bookmarks.db"))
	if err != nil {
		t.Fatal(err)
	}

	defer database.Close()

	if err := database.ReplaceCompanyJobs(ctx, "example", []db.Job{
		{ID: 42, Title: "Research Intern", CompanyName: "Example", LocationName: "Remote", DetailsURL: "https://example.test/jobs/42"},
	}); err != nil {
		t.Fatal(err)
	}
	saved, err := database.ToggleBookmark(ctx, "example", 42)
	if err != nil || !saved {
		t.Fatalf("first toggle saved=%t err=%v, want saved", saved, err)
	}
	count, err := database.BookmarkCount(ctx)
	if err != nil || count != 1 {
		t.Fatalf("bookmark count=%d err=%v, want 1", count, err)
	}

	if err := database.ReplaceCompanyJobs(ctx, "example", []db.Job{
		{ID: 42, Title: "Research Intern - Updated", CompanyName: "Example", LocationName: "Hybrid", DetailsURL: "https://example.test/jobs/42"},
	}); err != nil {
		t.Fatal(err)
	}
	jobs, total, err := database.ListJobs(ctx, db.JobFilters{}, true, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(jobs) != 1 || jobs[0].Title != "Research Intern - Updated" || jobs[0].LocationName != "Hybrid" {
		t.Fatalf("bookmark snapshot was not refreshed: %+v", jobs)
	}

	if err := database.ReplaceCompanyJobs(ctx, "example", nil); err != nil {
		t.Fatal(err)
	}
	jobs, total, err = database.ListJobs(ctx, db.JobFilters{Query: "intern"}, true, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(jobs) != 1 || jobs[0].ID != 42 || !jobs[0].IsBookmarked || jobs[0].IsAvailable {
		t.Fatalf("saved jobs after refresh = total %d, jobs %+v; want saved snapshot", total, jobs)
	}
	removed, err := database.ToggleBookmark(ctx, "example", 42)
	if err != nil || removed {
		t.Fatalf("remove toggle returned saved=%t err=%v, want removed", removed, err)
	}
	count, err = database.BookmarkCount(ctx)
	if err != nil || count != 0 {
		t.Fatalf("bookmark count=%d err=%v, want 0", count, err)
	}
}

func TestDashboardTemplateRendersWorkspace(t *testing.T) {
	var rendered bytes.Buffer
	if err := dashboardPageTemplate.Execute(&rendered, dashboardHome{BookmarkCount: 3}); err != nil {
		t.Fatal(err)
	}
	html := rendered.String()
	for _, expected := range []string{
		"<title>Job Dashboard</title>",
		"All jobs",
		"Saved",
		"class=\"dashboard-workspace\"",
		"class=\"search-panel\"",
		"aria-label=\"Role title, keywords, or company\"",
		"aria-label=\"City, country, or remote\"",
		"selected_job",
	} {
		if !strings.Contains(html, expected) {
			t.Errorf("dashboard shell missing %q:\n%s", expected, html)
		}
	}
	searchRow := strings.Index(html, "class=\"search-row\"")
	queryInput := strings.Index(html, "id=\"job-search\"")
	locationInput := strings.Index(html, "id=\"job-location\"")
	if searchRow < 0 || queryInput < searchRow || locationInput < queryInput {
		t.Errorf("keyword and location inputs are not in the same search row")
	}
	filterRow := strings.Index(html, "class=\"filter-row\"")
	descriptionOption := strings.Index(html, "id=\"include-descriptions\"")
	if filterRow < 0 || descriptionOption < filterRow {
		t.Errorf("description checkbox is not in the filter row")
	}
	for _, removed := range []string{
		"class=\"brand\"",
		"class=\"breadcrumb\"",
		"class=\"dashboard-heading\"",
		"Explore and save indexed roles across your job boards.",
		"class=\"search-label\"",
	} {
		if strings.Contains(html, removed) {
			t.Errorf("dashboard shell still contains removed element %q:\n%s", removed, html)
		}
	}
}

func TestDashboardDataManagementLinkIsLoopbackOnly(t *testing.T) {
	for _, tt := range []struct {
		address string
		want    bool
	}{
		{address: "127.0.0.1:8080", want: true},
		{address: "[::1]:8080", want: true},
		{address: "localhost:8080", want: true},
		{address: "0.0.0.0:8080", want: false},
		{address: ":8080", want: false},
		{address: "192.0.2.10:8080", want: false},
	} {
		if got := dashboardDataEnabled(tt.address); got != tt.want {
			t.Errorf("dashboardDataEnabled(%q) = %t, want %t", tt.address, got, tt.want)
		}
	}

	var page bytes.Buffer
	if err := dashboardPageTemplate.Execute(&page, dashboardHome{DataManagementEnabled: true, Tables: []string{"provider_companies"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page.String(), `href="/?table=provider_companies"`) {
		t.Fatal("loopback dashboard did not render the data-management link")
	}
	page.Reset()
	if err := dashboardPageTemplate.Execute(&page, dashboardHome{Tables: []string{"provider_companies"}}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page.String(), `href="/?table=provider_companies"`) {
		t.Fatal("dashboard rendered the data-management link when disabled")
	}
}

func TestDashboardDataViewRendersInShell(t *testing.T) {
	ctx := context.Background()
	database, err := db.New(ctx, filepath.Join(t.TempDir(), "dashboard-data-view.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := database.CreateTableRow(ctx, "provider_companies", map[string]string{"provider": "lever", "name": "acme"}); err != nil {
		t.Fatal(err)
	}

	page, err := dashboardDataView(database, ctx, url.Values{
		"table": {"provider_companies"}, "q": {"acme"}, "notice": {"Row added."},
	})
	if err != nil {
		t.Fatal(err)
	}
	if page.Table != "provider_companies" || page.Notice != "Row added." || page.Query != "acme" || len(page.Rows) != 1 {
		t.Fatalf("data view = %+v", page)
	}

	var body bytes.Buffer
	if err := dashboardPageTemplate.Execute(&body, dashboardHome{
		BookmarkCount:         0,
		DataManagementEnabled: true,
		Tables:                database.ManagedTableNames(),
		DataView:              true,
		Data:                  page,
	}); err != nil {
		t.Fatal(err)
	}
	html := body.String()
	for _, want := range []string{
		"Manage database data", "provider companies", "acme", "Row added.",
		`href="/?table=job_update_runs"`, `value="acme"`, "Page 1 of 1",
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("data view missing %q in %s", want, html)
		}
	}
	if strings.Contains(html, "Job properties") {
		t.Fatal("data view rendered the jobs workspace alongside the table")
	}
}

func dashboardFormRequest(method, target string, form url.Values, origin string) *http.Request {
	var request *http.Request
	if form == nil {
		request = httptest.NewRequest(method, target, nil)
	} else {
		request = httptest.NewRequest(method, target, strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	request.Host = "localhost:8080"
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	return request
}

func TestDashboardTableHandlerCRUD(t *testing.T) {
	ctx := context.Background()
	database, err := db.New(ctx, filepath.Join(t.TempDir(), "dashboard-data.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	handler := dashboardTableHandler(database)

	listResponse := httptest.NewRecorder()
	handler.ServeHTTP(listResponse, dashboardFormRequest(http.MethodGet, "/data?table=provider_companies", nil, ""))
	if listResponse.Code != http.StatusOK {
		t.Fatalf("list status = %d, body %s", listResponse.Code, listResponse.Body.String())
	}
	body := listResponse.Body.String()
	for _, want := range []string{"Manage database data", "provider companies", "job update runs", "indexed_jobs"} {
		if want == "indexed_jobs" {
			if strings.Contains(body, "indexed_jobs") {
				t.Fatalf("table navigation exposed indexed_jobs: %s", body)
			}
			continue
		}
		if !strings.Contains(body, want) {
			t.Fatalf("list page missing %q", want)
		}
	}

	create := url.Values{
		"action": {"create"}, "table": {"provider_companies"},
		"provider": {"lever"}, "name": {"acme"},
	}
	createResponse := httptest.NewRecorder()
	handler.ServeHTTP(createResponse, dashboardFormRequest(http.MethodPost, "/data", create, "http://localhost:8080"))
	if createResponse.Code != http.StatusSeeOther {
		t.Fatalf("create status = %d, body %s; want redirect", createResponse.Code, createResponse.Body.String())
	}
	row, _, err := database.GetTableRow(ctx, "provider_companies", map[string]string{"provider": "lever", "name": "acme"})
	if err != nil || row["name"] != "acme" {
		t.Fatalf("created row = %+v, err %v", row, err)
	}

	duplicateResponse := httptest.NewRecorder()
	handler.ServeHTTP(duplicateResponse, dashboardFormRequest(http.MethodPost, "/data", create, "http://localhost:8080"))
	if duplicateResponse.Code != http.StatusConflict ||
		!strings.Contains(duplicateResponse.Body.String(), "already exists") {
		t.Fatalf("duplicate create status=%d body=%s", duplicateResponse.Code, duplicateResponse.Body.String())
	}

	companyList := httptest.NewRecorder()
	handler.ServeHTTP(companyList, dashboardFormRequest(http.MethodGet, "/data?table=provider_companies", nil, ""))
	if companyList.Code != http.StatusOK ||
		!strings.Contains(companyList.Body.String(), "/data/edit?") ||
		!strings.Contains(companyList.Body.String(), "table=provider_companies") {
		t.Fatalf("provider company table did not render an edit action: status=%d body=%s",
			companyList.Code, companyList.Body.String())
	}

	companyEdit := httptest.NewRecorder()
	handler.ServeHTTP(companyEdit, dashboardFormRequest(http.MethodGet,
		"/data/edit?table=provider_companies&provider=lever&name=acme", nil, ""))
	if companyEdit.Code != http.StatusOK ||
		!strings.Contains(companyEdit.Body.String(), `value="acme"`) ||
		!strings.Contains(companyEdit.Body.String(), "does not update references") {
		t.Fatalf("company edit response status=%d body=%s", companyEdit.Code, companyEdit.Body.String())
	}
	companyUpdate := url.Values{
		"action": {"update"}, "table": {"provider_companies"},
		"key_provider": {"lever"}, "key_name": {"acme"},
		"provider": {"lever"}, "name": {"acme-renamed"},
	}
	companyUpdateResponse := httptest.NewRecorder()
	handler.ServeHTTP(companyUpdateResponse, dashboardFormRequest(http.MethodPost, "/data", companyUpdate, "http://localhost:8080"))
	if companyUpdateResponse.Code != http.StatusSeeOther {
		t.Fatalf("company update status = %d, body %s; want redirect", companyUpdateResponse.Code, companyUpdateResponse.Body.String())
	}
	row, _, err = database.GetTableRow(ctx, "provider_companies", map[string]string{"provider": "lever", "name": "acme-renamed"})
	if err != nil || row["name"] != "acme-renamed" {
		t.Fatalf("renamed company row = %+v, err %v", row, err)
	}

	if err := database.CreateTableRow(ctx, "job_update_runs", map[string]string{
		"run_id": "run-1", "status": "running", "target_count": "2",
	}); err != nil {
		t.Fatal(err)
	}

	editResponse := httptest.NewRecorder()
	handler.ServeHTTP(editResponse, dashboardFormRequest(http.MethodGet,
		"/data/edit?table=job_update_runs&run_id=run-1", nil, ""))
	if editResponse.Code != http.StatusOK ||
		!strings.Contains(editResponse.Body.String(), `value="running"`) ||
		!strings.Contains(editResponse.Body.String(), "Edit row") {
		t.Fatalf("edit response status=%d body=%s", editResponse.Code, editResponse.Body.String())
	}

	update := url.Values{
		"action": {"update"}, "table": {"job_update_runs"},
		"key_run_id": {"run-1"}, "run_id": {"run-1"},
		"status": {"complete"}, "target_count": {"2"},
	}
	updateResponse := httptest.NewRecorder()
	handler.ServeHTTP(updateResponse, dashboardFormRequest(http.MethodPost, "/data", update, "http://localhost:8080"))
	if updateResponse.Code != http.StatusSeeOther {
		t.Fatalf("update status = %d, body %s; want redirect", updateResponse.Code, updateResponse.Body.String())
	}
	row, _, err = database.GetTableRow(ctx, "job_update_runs", map[string]string{"run_id": "run-1"})
	if err != nil || row["status"] != "complete" {
		t.Fatalf("updated row = %+v, err %v", row, err)
	}

	confirmResponse := httptest.NewRecorder()
	handler.ServeHTTP(confirmResponse, dashboardFormRequest(http.MethodGet,
		"/data/delete/confirm?table=job_update_runs&run_id=run-1", nil, ""))
	if confirmResponse.Code != http.StatusOK ||
		!strings.Contains(confirmResponse.Body.String(), "Delete row?") ||
		!strings.Contains(confirmResponse.Body.String(), "run-1") {
		t.Fatalf("delete confirmation status=%d body=%s", confirmResponse.Code, confirmResponse.Body.String())
	}

	deleteForm := url.Values{
		"action": {"delete"}, "table": {"job_update_runs"},
		"key_run_id": {"run-1"},
	}
	crossOrigin := httptest.NewRecorder()
	handler.ServeHTTP(crossOrigin, dashboardFormRequest(http.MethodPost, "/data", deleteForm, "https://attacker.test"))
	if crossOrigin.Code != http.StatusForbidden {
		t.Fatalf("cross-origin delete status = %d, want forbidden", crossOrigin.Code)
	}
	if _, _, err := database.GetTableRow(ctx, "job_update_runs", map[string]string{"run_id": "run-1"}); err != nil {
		t.Fatalf("cross-origin request changed the row: %v", err)
	}

	deleteResponse := httptest.NewRecorder()
	handler.ServeHTTP(deleteResponse, dashboardFormRequest(http.MethodPost, "/data", deleteForm, "http://localhost:8080"))
	if deleteResponse.Code != http.StatusSeeOther {
		t.Fatalf("delete status = %d, body %s; want redirect", deleteResponse.Code, deleteResponse.Body.String())
	}
	if _, _, err := database.GetTableRow(ctx, "job_update_runs", map[string]string{"run_id": "run-1"}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted row lookup error = %v, want not found", err)
	}
}

func TestDashboardTableHandlerValidation(t *testing.T) {
	database, err := db.New(context.Background(), filepath.Join(t.TempDir(), "dashboard-data-errors.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	handler := dashboardTableHandler(database)

	missingRequired := url.Values{
		"action": {"create"}, "table": {"provider_companies"}, "provider": {"lever"},
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, dashboardFormRequest(http.MethodPost, "/data", missingRequired, "http://localhost:8080"))
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "name is required") {
		t.Fatalf("missing required status=%d body=%s", response.Code, response.Body.String())
	}

	badInteger := url.Values{
		"action": {"create"}, "table": {"brute_checkpoints"}, "provider": {"lever"},
		"min_length": {"1"}, "max_length": {"4"}, "alphabet": {"abc"},
		"next_index": {"nope"}, "total": {"10"},
	}
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, dashboardFormRequest(http.MethodPost, "/data", badInteger, "http://localhost:8080"))
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "whole number") {
		t.Fatalf("bad integer status=%d body=%s", response.Code, response.Body.String())
	}

	for _, table := range []string{"indexed_jobs", "indexed_bookmarks", "indexed_jobs_fts", "sqlite_master"} {
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, dashboardFormRequest(http.MethodGet, "/data?table="+url.QueryEscape(table), nil, ""))
		if response.Code != http.StatusBadRequest {
			t.Errorf("GET table %q status = %d, want 400", table, response.Code)
		}
		form := url.Values{"action": {"create"}, "table": {table}, "title": {"blocked"}}
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, dashboardFormRequest(http.MethodPost, "/data", form, "http://localhost:8080"))
		if response.Code != http.StatusBadRequest {
			t.Errorf("POST table %q status = %d, want 400", table, response.Code)
		}
	}
}

func TestDashboardTableHandlerRejectsInvalidMethodsAndMissingRows(t *testing.T) {
	database, err := db.New(context.Background(), filepath.Join(t.TempDir(), "dashboard-data-methods.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	handler := dashboardTableHandler(database)

	for _, tt := range []struct {
		method string
		path   string
		want   int
	}{
		{method: http.MethodPut, path: "/data", want: http.StatusMethodNotAllowed},
		{method: http.MethodPost, path: "/data/edit", want: http.StatusMethodNotAllowed},
		{method: http.MethodPost, path: "/data/delete/confirm", want: http.StatusMethodNotAllowed},
		{method: http.MethodGet, path: "/data/edit?table=provider_companies", want: http.StatusBadRequest},
		{method: http.MethodGet, path: "/data/edit?table=provider_companies&provider=lever&name=acme", want: http.StatusNotFound},
		{method: http.MethodGet, path: "/data/edit?table=job_update_runs&run_id=missing", want: http.StatusNotFound},
		{method: http.MethodGet, path: "/data/delete/confirm?table=job_update_runs&run_id=missing", want: http.StatusNotFound},
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, dashboardFormRequest(tt.method, tt.path, nil, ""))
		if response.Code != tt.want {
			t.Errorf("%s %s status = %d, want %d", tt.method, tt.path, response.Code, tt.want)
		}
	}

	remoteHostRequest := httptest.NewRequest(http.MethodGet, "/data", nil)
	remoteHostRequest.Host = "attacker.test"
	remoteHostResponse := httptest.NewRecorder()
	handler.ServeHTTP(remoteHostResponse, remoteHostRequest)
	if remoteHostResponse.Code != http.StatusForbidden {
		t.Errorf("remote Host data request status = %d, want forbidden", remoteHostResponse.Code)
	}
}

func TestDashboardSameOriginRequiresLoopbackHost(t *testing.T) {
	for _, tt := range []struct {
		host   string
		origin string
		want   bool
	}{
		{host: "localhost:8080", origin: "http://localhost:8080", want: true},
		{host: "127.0.0.1:8080", origin: "http://127.0.0.1:8080", want: true},
		{host: "attacker.test", origin: "http://attacker.test", want: false},
		{host: "localhost:8080", origin: "https://attacker.test", want: false},
	} {
		request := httptest.NewRequest(http.MethodPost, "/data", nil)
		request.Host = tt.host
		request.Header.Set("Origin", tt.origin)
		if got := dashboardSameOrigin(request); got != tt.want {
			t.Errorf("dashboardSameOrigin(%q, %q) = %t, want %t", tt.host, tt.origin, got, tt.want)
		}
	}
}

func TestDashboardBookmarkButtonRendersSelectedJobAndProperties(t *testing.T) {
	job := db.Job{
		Provider:     providerGreenhouse,
		CompanySlug:  "example",
		ID:           42,
		JobKey:       "42",
		Title:        "Research Intern",
		DetailsURL:   "https://example.test/jobs/42",
		ApplyURL:     "https://example.test/jobs/42/application?source=board",
		IsBookmarked: true,
		IsAvailable:  true,
	}
	var rendered bytes.Buffer
	err := dashboardResultsTemplate.Execute(&rendered, dashboardPage{
		SavedOnly:        true,
		Page:             1,
		TotalPages:       1,
		Total:            1,
		Jobs:             []db.Job{job},
		SelectedJob:      job,
		HasSelectedJob:   true,
		SelectedProvider: job.Provider,
		SelectedCompany:  job.CompanySlug,
		SelectedJobKey:   job.JobKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	html := rendered.String()
	for _, expected := range []string{
		"class=\"job-list-pane\"",
		"class=\"job job-detail-pane\"",
		"class=\"properties-pane\"",
		"Properties",
		"Research Intern",
		"♥ Saved",
		"Apply ↗",
		"href=\"https://example.test/jobs/42?source=board\"",
		"hx-post=\"/bookmarks/toggle?provider=greenhouse&amp;company=example&amp;id=42&amp;saved=true\"",
		"hx-target=\"closest .job\"",
	} {
		if !strings.Contains(html, expected) {
			t.Errorf("rendered saved-job list missing %q:\n%s", expected, html)
		}
	}
	if strings.Contains(html, "View role") {
		t.Errorf("rendered job detail still has a separate view-role link:\n%s", html)
	}
}

func TestDashboardApplyURLRemovesApplicationSuffix(t *testing.T) {
	tests := []struct {
		name string
		job  db.Job
		want string
	}{
		{
			name: "apply suffix",
			job:  db.Job{ApplyURL: "https://jobs.example.test/role/42/apply?source=board"},
			want: "https://jobs.example.test/role/42?source=board",
		},
		{
			name: "application suffix",
			job:  db.Job{ApplyURL: "https://jobs.example.test/role/42/application"},
			want: "https://jobs.example.test/role/42",
		},
		{
			name: "details fallback",
			job:  db.Job{DetailsURL: "https://jobs.example.test/role/42"},
			want: "https://jobs.example.test/role/42",
		},
		{
			name: "unrelated suffix",
			job:  db.Job{ApplyURL: "https://jobs.example.test/role/42/apply-now"},
			want: "https://jobs.example.test/role/42/apply-now",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := dashboardApplyURL(tt.job); got != tt.want {
				t.Errorf("dashboardApplyURL() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSelectDashboardJobUsesValidSelectionOrDefaultsFirst(t *testing.T) {
	jobs := []db.Job{
		{Provider: providerGreenhouse, CompanySlug: "first", JobKey: "1", Title: "First"},
		{Provider: providerLever, CompanySlug: "second", JobKey: "2", Title: "Second"},
	}
	selected, ok := selectDashboardJob(jobs, url.Values{})
	if !ok || selected.JobKey != "1" {
		t.Fatalf("default selection = %+v, %t; want first job", selected, ok)
	}
	selected, ok = selectDashboardJob(jobs, url.Values{
		"selected_provider": {"lever"},
		"selected_company":  {"second"},
		"selected_job":      {"2"},
	})
	if !ok || selected.JobKey != "2" {
		t.Fatalf("requested selection = %+v, %t; want second job", selected, ok)
	}
	selected, ok = selectDashboardJob(jobs, url.Values{
		"selected_provider": {"unknown"},
		"selected_company":  {"missing"},
		"selected_job":      {"nope"},
	})
	if !ok || selected.JobKey != "1" {
		t.Fatalf("invalid selection fallback = %+v, %t; want first job", selected, ok)
	}
	if _, ok := selectDashboardJob(nil, url.Values{}); ok {
		t.Fatal("empty results unexpectedly selected a job")
	}
}

func TestDashboardURLsKeepFiltersAndSelection(t *testing.T) {
	page := dashboardPage{
		Query:               "senior engineer",
		Location:            "New York",
		PostedAfter:         "2026-01-01",
		EmploymentType:      "full-time",
		WorkplaceType:       "remote",
		IncludeDescriptions: true,
		SavedOnly:           true,
		Page:                3,
	}
	job := db.Job{Provider: providerLever, CompanySlug: "example", JobKey: "role/42"}
	selectedURL, err := url.Parse(dashboardSelectionURL(page, job))
	if err != nil {
		t.Fatal(err)
	}
	query := selectedURL.Query()
	if query.Get("q") != page.Query || query.Get("location") != page.Location ||
		query.Get("saved") != "true" || query.Get("details") != "true" ||
		query.Get("page") != "3" || query.Get("selected_provider") != providerLever ||
		query.Get("selected_company") != "example" || query.Get("selected_job") != "role/42" {
		t.Fatalf("selection URL lost state: %s", selectedURL)
	}

	pageURL, err := url.Parse(dashboardPageURL(page, 4))
	if err != nil {
		t.Fatal(err)
	}
	if pageURL.Query().Get("page") != "4" || pageURL.Query().Get("q") != page.Query ||
		pageURL.Query().Get("selected_job") != "" {
		t.Fatalf("pagination URL lost filters or retained stale selection: %s", pageURL)
	}
}

func TestGreenhouseFetchJobsUnauthorizedStops(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			requests := 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				return &http.Response{
					StatusCode: status,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			})}
			limiter := newRequestLimiter(rate.NewLimiter(rate.Inf, 1), 0)
			jobs, err := (greenhouseProvider{}).FetchJobs(context.Background(), client, nil, limiter, "example")
			if !errors.Is(err, errProviderStopped) {
				t.Fatalf("fetch error = %v, want provider stop", err)
			}
			if len(jobs) != 0 {
				t.Fatalf("unexpected jobs after restriction response: %+v", jobs)
			}
			if requests != 1 {
				t.Fatalf("made %d requests, want 1", requests)
			}
			if limiter.providerStop(providerGreenhouse) == nil {
				t.Fatal("provider-wide stop was not recorded")
			}
		})
	}
}

func TestGreenhouseFetchJobsRateLimitsRetryWithoutStopping(t *testing.T) {
	for _, status := range []int{http.StatusTooManyRequests, http.StatusForbidden, http.StatusNotAcceptable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			requests := 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				return &http.Response{
					StatusCode: status,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader("")),
					Request:    req,
				}, nil
			})}
			limiter := newRequestLimiter(rate.NewLimiter(rate.Inf, 1), 0)
			jobs, err := (greenhouseProvider{}).FetchJobs(context.Background(), client, nil, limiter, "example")
			if errors.Is(err, errProviderStopped) {
				t.Fatalf("fetch error = %v, want rate-limit retry failure, not a provider stop", err)
			}
			if !strings.Contains(err.Error(), "rate limited") {
				t.Fatalf("fetch error = %v, want it to mention rate limiting", err)
			}
			if len(jobs) != 0 {
				t.Fatalf("unexpected jobs after rate limit responses: %+v", jobs)
			}
			if requests != 4 {
				t.Fatalf("made %d requests, want 4 bounded attempts", requests)
			}
			if limiter.providerStop(providerGreenhouse) != nil {
				t.Fatal("provider-wide stop was recorded for a rate limit")
			}
		})
	}
}
