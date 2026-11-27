package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"db"
)

type dashboardPage struct {
	Query               string
	Location            string
	PostedAfter         string
	PostedBefore        string
	EmploymentType      string
	WorkplaceType       string
	IncludeDescriptions bool
	SavedOnly           bool
	Page                int
	TotalPages          int
	Total               int
	Jobs                []db.Job
	SelectedJob         db.Job
	HasSelectedJob      bool
	SelectedProvider    string
	SelectedCompany     string
	SelectedJobKey      string
}

type dashboardHome struct {
	SavedOnly             bool
	BookmarkCount         int
	DataManagementEnabled bool
	RunsEnabled           bool
	Tables                []string
	DataView              bool
	Data                  dashboardTablePage
	RunsView              bool
	Runs                  dashboardRunsView
	Query                 string
	Location              string
	PostedAfter           string
	PostedBefore          string
	EmploymentType        string
	WorkplaceType         string
	IncludeDescriptions   bool
	SelectedProvider      string
	SelectedCompany       string
	SelectedJobKey        string
}

type dashboardTablePage struct {
	Tables        []string
	Table         string
	Columns       []db.TableColumn
	Rows          []db.TableRow
	Query         string
	Page          int
	TotalPages    int
	Total         int
	Notice        string
	Error         string
	Creating      bool
	Editing       bool
	DeleteConfirm bool
	Row           db.TableRow
}

var dashboardPageTemplate = template.Must(template.New("dashboard").Funcs(template.FuncMap{
	"tableName": func(value string) string {
		return strings.ReplaceAll(value, "_", " ")
	},
	"providerName": providerDisplayName,
	"identity": func(table string, columns []db.TableColumn, row db.TableRow) string {
		return "/data/edit?" + tableIdentityValues(table, columns, row).Encode()
	},
	"deleteIdentity": func(table string, columns []db.TableColumn, row db.TableRow) string {
		return "/data/delete/confirm?" + tableIdentityValues(table, columns, row).Encode()
	},
	"pageURL": func(table, query string, page int) string {
		return "/?" + url.Values{"table": {table}, "q": {query}, "page": {strconv.Itoa(page)}}.Encode()
	},
	"field": func(row db.TableRow, name string) string {
		if row == nil {
			return ""
		}
		value, ok := row[name]
		if !ok || value == nil {
			return ""
		}
		return fmt.Sprint(value)
	},
	"add":      func(a, b int) int { return a + b },
	"subtract": func(a, b int) int { return a - b },
}).Parse(`<!doctype html>
<html lang="en">
<head>
	<meta charset="utf-8">
	<meta name="viewport" content="width=device-width, initial-scale=1">
	<title>Job Dashboard</title>
	<script src="https://unpkg.com/htmx.org@2.0.4"></script>
	<style>
		:root { color-scheme: dark; --ink: #e6e8eb; --muted: #92959d; --line: #292a2e; --accent: #91a0ff; --accent-soft: #1d2030; --surface: #111214; --surface-raised: #17181b; --surface-hover: #1c1d21; --canvas: #090a0c; --danger: #f08b98; }
		* { box-sizing: border-box; }
		html, body { width: 100%; height: 100%; overflow: hidden; }
		body { margin: 0; background: var(--canvas); color: var(--ink); font: 14px/1.5 Inter, "Segoe UI", system-ui, sans-serif; -webkit-font-smoothing: antialiased; }
		a { color: inherit; }
		.dashboard-shell { display: grid; width: 100%; height: 100vh; height: 100dvh; min-height: 0; grid-template-columns: 190px minmax(0, 1fr); overflow: hidden; }
		.sidebar { display: flex; min-height: 0; flex-direction: column; gap: 1.35rem; overflow-y: auto; overflow-x: hidden; padding: .9rem .6rem 1.1rem; background: #0b0c0e; border-right: 1px solid var(--line); }
		.sidebar-group { display: grid; gap: .3rem; min-height: 0; }
		.sidebar-label { margin: 0 .55rem; color: #71747c; font-size: .66rem; font-weight: 700; letter-spacing: .09em; text-transform: uppercase; }
		.sidebar-nav { display: grid; gap: .12rem; }
		.sidebar-link { position: relative; display: flex; min-width: 0; align-items: center; justify-content: space-between; gap: .5rem; padding: .5rem .6rem; border-radius: 7px; color: var(--muted); font-weight: 500; text-decoration: none; transition: background .15s ease, color .15s ease; }
		.sidebar-link:hover { background: var(--surface-hover); color: var(--ink); }
		.sidebar-link:active { background: #232428; }
		.sidebar-link.active { background: var(--surface-raised); color: var(--ink); font-weight: 600; }
		.sidebar-link.active::before { position: absolute; left: 0; top: 50%; width: 3px; height: 1.05rem; border-radius: 0 3px 3px 0; background: var(--accent); content: ""; transform: translateY(-50%); }
		.sidebar-text { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
		.sidebar-sublink { padding-left: 1rem; font-size: .8rem; }
		.count { min-width: 1.4rem; margin-left: auto; padding: .05rem .4rem; border-radius: 1rem; background: var(--surface-raised); color: var(--muted); text-align: center; font-size: .72rem; font-variant-numeric: tabular-nums; }
		.dashboard-main { display: flex; min-width: 0; min-height: 0; height: 100vh; height: 100dvh; flex-direction: column; overflow: hidden; }
		.search-panel { flex: 0 0 auto; padding: 1.25rem 1.25rem 1rem; border: 0; border-radius: 0; }
		.search-row { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto; gap: .5rem; }
		.search-row input { min-width: 0; }
		.filter-row { display: grid; grid-template-columns: repeat(auto-fit, minmax(130px, 1fr)); align-items: end; gap: .55rem; margin-top: .7rem; }
		.filter-row label { display: grid; gap: .25rem; color: var(--muted); font-size: .78rem; font-weight: 550; }
		.filter-row input, .filter-row select, input[type=search] { width: 100%; padding: .55rem .65rem; border: 1px solid var(--line); border-radius: 6px; background: #0d0e10; color: var(--ink); font: inherit; }
		input[type=search]::placeholder, .filter-row input::placeholder { color: #70737b; }
		input[type=search]:focus, .filter-row input:focus, .filter-row select:focus { outline: 2px solid #91a0ff55; border-color: var(--accent); }
		button, .button { display: inline-flex; align-items: center; justify-content: center; gap: .35rem; padding: .55rem .8rem; border: 1px solid var(--line); border-radius: 6px; background: var(--surface-raised); color: var(--ink); font: inherit; font-weight: 550; text-decoration: none; cursor: pointer; transition: background .15s, border-color .15s, color .15s; }
		button.primary, .button.primary { border-color: var(--accent); background: var(--accent); color: #101116; }
		button:hover, .button:hover { background: var(--surface-hover); border-color: #3a3b42; }
		button.primary:hover, .button.primary:hover { background: #a4afff; border-color: #a4afff; }
		:where(button, a, input, select, summary):focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
		input[type=checkbox] { accent-color: var(--accent); }
		.check-option, .search-help { color: var(--muted); font-size: .8rem; }
		.check-option { display: flex !important; min-height: 2.45rem; align-items: center; gap: .45rem !important; }
		.check-option input { width: auto; }
		.dashboard-workspace { display: grid; min-height: 0; flex: 1; grid-template-columns: minmax(220px, 280px) minmax(320px, 1fr) 230px; overflow: hidden; border-top: 1px solid var(--line); }
		.job-list-pane, .job-detail-pane, .properties-pane { min-width: 0; }
		.job-list-pane { display: flex; min-height: 0; flex-direction: column; overflow: hidden; border-right: 1px solid var(--line); background: #0d0e10; }
		.pane-heading { display: flex; min-height: 3.4rem; align-items: center; justify-content: space-between; gap: .6rem; padding: .65rem .85rem; border-bottom: 1px solid var(--line); }
		.pane-heading h2 { margin: 0; font-size: .85rem; font-weight: 600; }
		.pane-heading p { margin: .1rem 0 0; color: var(--muted); font-size: .72rem; }
		.page-indicator { color: var(--muted); font-size: .7rem; white-space: nowrap; }
		.job-list { min-height: 0; flex: 1; overflow-y: auto; overscroll-behavior: contain; }
		.job-row { display: grid; gap: .18rem; padding: .75rem .85rem; border-bottom: 1px solid #202125; color: var(--muted); text-decoration: none; transition: background .15s, color .15s; }
		.job-row:hover { background: #17181b; color: var(--ink); }
		.job-row.active { background: #1b1c20; box-shadow: inset 2px 0 var(--accent); color: var(--ink); }
		.job-row-title { overflow: hidden; color: var(--ink); font-size: .82rem; font-weight: 600; text-overflow: ellipsis; white-space: nowrap; }
		.job-row-company { overflow: hidden; font-size: .76rem; text-overflow: ellipsis; white-space: nowrap; }
		.job-row-meta { overflow: hidden; color: #777a82; font-size: .7rem; text-overflow: ellipsis; white-space: nowrap; }
		.job-row-status { color: var(--danger); font-size: .7rem; }
		.pagination { display: flex; align-items: center; justify-content: space-between; gap: .4rem; padding: .65rem; border-top: 1px solid var(--line); }
		.pagination .button { padding: .4rem .55rem; font-size: .75rem; }
		.pagination-label { color: var(--muted); font-size: .7rem; }
		.job-detail-pane { min-height: 0; overflow-y: auto; overscroll-behavior: contain; padding: 1.35rem 1.5rem 2rem; background: #101113; }
		.detail-kicker { display: flex; align-items: center; gap: .5rem; margin-bottom: .85rem; color: var(--muted); font-size: .73rem; }
		.detail-dot { width: .42rem; height: .42rem; border-radius: 50%; background: var(--accent); }
		.detail-heading { display: flex; align-items: flex-start; justify-content: space-between; gap: 1rem; }
		.detail-heading h2 { margin: 0; font-size: 1.35rem; font-weight: 600; letter-spacing: -.03em; line-height: 1.3; }
		.detail-company { margin: .4rem 0 1.2rem; color: var(--muted); font-size: .85rem; }
		.detail-actions { display: flex; flex-wrap: wrap; gap: .45rem; margin-bottom: 1.25rem; }
		.detail-section { border-top: 1px solid var(--line); padding-top: 1rem; }
		.detail-section h3 { margin: 0 0 .7rem; font-size: .8rem; font-weight: 600; }
		.description { color: #b8bac1; font-size: .85rem; line-height: 1.7; white-space: pre-wrap; overflow-wrap: anywhere; }
		.job-attributes { max-height: 22rem; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere; font-size: .75rem; }
		.properties-pane { min-height: 0; overflow-y: auto; overscroll-behavior: contain; padding: .9rem .8rem; background: #131416; }
		.properties-heading { margin: .15rem .35rem .8rem; color: var(--ink); font-size: .8rem; font-weight: 600; }
		.property { padding: .55rem .35rem; border-bottom: 1px solid #242529; }
		.property:last-child { border-bottom: 0; }
		.property-label { display: block; margin-bottom: .15rem; color: #777a82; font-size: .68rem; }
		.property-value { color: #d7d8dc; font-size: .76rem; overflow-wrap: anywhere; }
		.property-value.unavailable { color: var(--danger); }
		.empty { padding: 2.5rem 1rem; color: var(--muted); text-align: center; }
		.empty strong { display: block; margin-bottom: .3rem; color: var(--ink); font-size: .85rem; }
		.empty p { margin: 0; font-size: .78rem; }
		.empty-main { display: grid; min-height: 15rem; place-items: center; padding: 1rem; }
		.htmx-indicator { display: none; color: var(--muted); }
		.htmx-request .htmx-indicator, .htmx-request.htmx-indicator { display: inline; }
		@media (max-width: 1120px) {
			.dashboard-workspace { grid-template-columns: minmax(220px, 280px) minmax(0, 1fr); grid-template-rows: minmax(0, 1fr) minmax(5rem, 9rem); }
			.properties-pane { display: grid; grid-column: 1 / -1; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: .25rem .8rem; overflow-y: auto; border-top: 1px solid var(--line); }
			.properties-heading { grid-column: 1 / -1; }
		}
		@media (max-width: 760px) {
			.dashboard-shell { display: block; }
			.sidebar { height: 3.5rem; min-height: 3.5rem; flex-direction: row; align-items: center; justify-content: flex-start; gap: .5rem; padding: .5rem .85rem; border-right: 0; border-bottom: 1px solid var(--line); overflow-x: auto; overflow-y: hidden; }
			.sidebar-group { flex: 0 0 auto; display: block; }
			.sidebar-label { display: none; }
			.sidebar-nav { display: flex; gap: .2rem; }
			.sidebar-link { padding: .4rem .6rem; font-size: .78rem; }
			.sidebar-link.active { box-shadow: inset 0 -2px var(--accent); }
			.sidebar-link.active::before { display: none; }
			.sidebar-sublink { padding-left: .6rem; }
			.dashboard-main { height: calc(100vh - 3.5rem); height: calc(100dvh - 3.5rem); min-height: 0; }
			.dashboard-workspace { grid-template-columns: minmax(190px, .75fr) minmax(0, 1.25fr); }
		}
		@media (max-width: 560px) {
			.search-panel { padding: .8rem; }
			.filter-row { grid-template-columns: repeat(2, minmax(0, 1fr)); }
			.dashboard-workspace { grid-template-columns: minmax(0, 1fr); grid-template-rows: minmax(0, .35fr) minmax(0, .65fr) minmax(0, .25fr); }
			.job-list-pane { border-right: 0; border-bottom: 1px solid var(--line); }
			.job-detail-pane { padding: 1rem; }
			.properties-pane { display: block; border-top: 1px solid var(--line); }
			.detail-heading { display: block; }
			.detail-actions { margin-top: .85rem; }
		}
		.data-main { min-height: 0; flex: 1; overflow-y: auto; padding: 1.25rem; }
		.data-main h1 { margin: 0; font-size: 1.35rem; letter-spacing: -.025em; }
		.data-subhead { margin: .25rem 0 1rem; color: var(--muted); }
		.data-main input, .data-main textarea { width: 100%; padding: .55rem .65rem; border: 1px solid var(--line); border-radius: 6px; background: #0d0e10; color: var(--ink); font: inherit; }
		.data-main input:focus, .data-main textarea:focus { outline: 2px solid #91a0ff55; border-color: var(--accent); }
		.data-main textarea { min-height: 5rem; }
		.data-panel { margin: 1rem 0; padding: 1rem; border: 1px solid var(--line); border-radius: 8px; background: var(--surface); }
		.data-panel h2 { margin: 0 0 .8rem; font-size: 1rem; }
		.data-fields { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: .7rem; }
		.data-fields label { display: grid; gap: .25rem; color: var(--muted); font-size: .78rem; }
		.data-actions { display: flex; flex-wrap: wrap; align-items: center; gap: .5rem; }
		.data-toolbar { display: flex; align-items: center; justify-content: space-between; gap: .5rem; margin: .8rem 0; }
		.data-notice, .data-error, .data-confirm { margin: .8rem 0; padding: .7rem .85rem; border: 1px solid var(--line); border-radius: 6px; }
		.data-notice { color: #a9e3be; border-color: #294735; }
		.data-error, .data-confirm { color: var(--danger); border-color: #58313a; }
		.data-table-wrap { overflow-x: auto; border: 1px solid var(--line); border-radius: 8px; }
		.data-table { width: 100%; border-collapse: collapse; }
		.data-table th, .data-table td { padding: .65rem .75rem; border-bottom: 1px solid var(--line); text-align: left; vertical-align: top; }
		.data-table th { color: var(--muted); font-size: .72rem; font-weight: 600; white-space: nowrap; }
		.data-table td { font-size: .78rem; max-width: 22rem; overflow-wrap: anywhere; }
		.data-row-actions { display: flex; flex-wrap: wrap; gap: .5rem; white-space: nowrap; }
		.data-pagination { display: flex; align-items: center; justify-content: space-between; margin-top: .8rem; color: var(--muted); font-size: .78rem; }
		.danger { color: var(--danger); border-color: #58313a; }
		.run-panel { margin: 1rem 0 1.4rem; padding: 1rem; border: 1px solid var(--line); border-radius: 8px; background: var(--surface); }
		.run-panel.running { border-color: #3a4a8a; box-shadow: 0 0 0 1px #3a4a8a55; }
		.run-head { display: flex; flex-wrap: wrap; align-items: center; gap: .6rem; }
		.run-title { font-size: .92rem; }
		.run-elapsed { color: var(--muted); font-size: .75rem; }
		.run-cancel { margin-left: auto; }
		.run-badge { padding: .12rem .5rem; border: 1px solid var(--line); border-radius: 1rem; color: var(--muted); font-size: .68rem; font-weight: 600; letter-spacing: .04em; text-transform: uppercase; }
		.run-panel.running .run-badge { border-color: #3a4a8a; color: #9fb0ff; }
		.run-message { margin: .6rem 0 0; color: var(--muted); font-size: .8rem; }
		.run-log { margin: .8rem 0 0; max-height: 22rem; overflow: auto; padding: .75rem; border: 1px solid var(--line); border-radius: 6px; background: #0d0e10; color: #c3c5cb; font: 12px/1.55 "Cascadia Code", "Consolas", monospace; white-space: pre-wrap; overflow-wrap: anywhere; }
		.run-card { margin: 0 0 .7rem; border: 1px solid var(--line); border-radius: 8px; background: var(--surface); }
		.run-card > summary { padding: .75rem .9rem; color: var(--ink); font-weight: 600; font-size: .85rem; cursor: pointer; }
		.run-card > summary:hover { color: var(--ink); background: var(--surface-hover); border-radius: 8px; }
		.run-card[open] > summary { border-bottom: 1px solid var(--line); border-radius: 8px 8px 0 0; }
		.run-card > form { padding: .9rem; }
		.run-flags { margin-top: .8rem; }
		.run-flags .check-option { min-height: auto; }
		.run-flags button { margin-left: auto; }
		@media (max-width: 560px) { .run-cancel { margin-left: 0; } .run-flags button { margin-left: 0; } }
		@media (max-width: 760px) { .data-fields { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
		@media (max-width: 480px) { .data-fields { grid-template-columns: 1fr; } .data-toolbar { align-items: stretch; flex-direction: column; } }
	</style>
</head>
<body>
	<div class="dashboard-shell">
		<aside class="sidebar">
			<div class="sidebar-group">
				<p class="sidebar-label">Workspace</p>
				<nav class="sidebar-nav" aria-label="Job views">
					<a class="sidebar-link {{if and (not .DataView) (not .RunsView) (not .SavedOnly)}}active{{end}}" href="/?saved=false"><span class="sidebar-text">All jobs</span></a>
					<a class="sidebar-link {{if and (not .DataView) (not .RunsView) .SavedOnly}}active{{end}}" href="/?saved=true"><span class="sidebar-text">Saved</span><span id="bookmark-count" class="count"
						hx-get="/bookmarks/count" hx-trigger="load, bookmarksChanged from:body" hx-swap="innerHTML">{{.BookmarkCount}}</span></a>
				</nav>
			</div>
			{{if .DataManagementEnabled}}<div class="sidebar-group">
				<p class="sidebar-label">Manage data</p>
				<nav class="sidebar-nav" aria-label="Database tables">
					{{range .Tables}}<a class="sidebar-link sidebar-sublink {{if and $.DataView (eq . $.Data.Table)}}active{{end}}" href="/?table={{.}}"><span class="sidebar-text">{{tableName .}}</span></a>{{end}}
				</nav>
			</div>{{end}}
			{{if .RunsEnabled}}<div class="sidebar-group">
				<p class="sidebar-label">Tools</p>
				<nav class="sidebar-nav" aria-label="Task runner">
					<a class="sidebar-link {{if .RunsView}}active{{end}}" href="/runs"><span class="sidebar-text">Run tasks</span></a>
				</nav>
			</div>{{end}}
		</aside>
		<main class="dashboard-main">
		{{if .RunsView}}{{template "runs" .}}{{else if .DataView}}{{template "data" .}}{{else}}
		<form id="search-form" class="search-panel" action="/jobs" method="get"
			hx-get="/jobs" hx-trigger="submit, keyup changed delay:350ms from:input, change from:input"
			hx-target="#results" hx-swap="innerHTML" hx-push-url="true">
			<input type="hidden" name="saved" value="{{.SavedOnly}}">
			<div id="selection-fields">
				<input type="hidden" name="selected_provider" value="{{.SelectedProvider}}">
				<input type="hidden" name="selected_company" value="{{.SelectedCompany}}">
				<input type="hidden" name="selected_job" value="{{.SelectedJobKey}}">
			</div>
			<div class="search-row">
				<input id="job-search" type="search" name="q" value="{{.Query}}" aria-label="Role title, keywords, or company" placeholder="Role title, keywords, or company..."
					autocomplete="off">
				<input id="job-location" type="search" name="location" value="{{.Location}}" aria-label="City, country, or remote" placeholder="City, country, or remote..."
					autocomplete="off">
				<button class="primary" type="submit">Search</button>
			</div>
			<div class="filter-row">
				<label>Posted after <input type="date" name="posted_after" value="{{.PostedAfter}}"></label>
				<label>Posted before <input type="date" name="posted_before" value="{{.PostedBefore}}"></label>
				<label>Employment
					<select name="employment">
						<option value="">Any type</option>
						<option value="full-time" {{if eq .EmploymentType "full-time"}}selected{{end}}>Full-time</option>
						<option value="part-time" {{if eq .EmploymentType "part-time"}}selected{{end}}>Part-time</option>
						<option value="contract" {{if eq .EmploymentType "contract"}}selected{{end}}>Contract</option>
						<option value="internship" {{if eq .EmploymentType "internship"}}selected{{end}}>Internship</option>
					</select>
				</label>
				<label>Workplace
					<select name="workplace">
						<option value="">Any workplace</option>
						<option value="remote" {{if eq .WorkplaceType "remote"}}selected{{end}}>Remote</option>
						<option value="hybrid" {{if eq .WorkplaceType "hybrid"}}selected{{end}}>Hybrid</option>
						<option value="onsite" {{if eq .WorkplaceType "onsite"}}selected{{end}}>On-site</option>
					</select>
				</label>
				<label class="check-option"><input id="include-descriptions" type="checkbox" name="details" value="true" {{if .IncludeDescriptions}}checked{{end}}>
					Search descriptions</label>
			</div>
		</form>
		<section id="results" class="dashboard-workspace" aria-label="Job dashboard results" hx-get="/jobs" hx-include="#search-form"
			hx-trigger="load, bookmarksChanged from:body" hx-target="this" hx-swap="innerHTML">
			<div class="job-list-pane"><p class="empty">Loading jobs…</p></div>
			<section class="job-detail-pane" aria-live="polite"><p class="empty">Loading selected role…</p></section>
			<aside class="properties-pane"><p class="muted">Job properties</p></aside>
		</section>
		{{end}}
		</main>
		</div>
</body>
</html>

{{define "data"}}<div class="data-main">
	<h1>Manage database data</h1>
	<p class="data-subhead">{{tableName .Data.Table}} · configured local or Turso database</p>
	{{if .Data.Notice}}<div class="data-notice" role="status">{{.Data.Notice}}</div>{{end}}
	{{if .Data.Error}}<div class="data-error" role="alert">{{.Data.Error}}</div>{{end}}
	{{if .Data.DeleteConfirm}}
		<section class="data-panel"><h2>Delete row?</h2><p class="data-confirm">This permanently removes the selected row from {{tableName .Data.Table}}.</p>
			{{range .Data.Columns}}{{if .PrimaryKey}}<p><strong>{{.Name}}</strong>: {{field $.Data.Row .Name}}</p>{{end}}{{end}}
			<form method="post" action="/data" class="data-actions"><input type="hidden" name="action" value="delete"><input type="hidden" name="table" value="{{.Data.Table}}">
				{{range .Data.Columns}}{{if .PrimaryKey}}<input type="hidden" name="key_{{.Name}}" value="{{field $.Data.Row .Name}}">{{end}}{{end}}
				<button class="danger" type="submit">Delete row</button><a class="button" href="/?table={{.Data.Table}}">Cancel</a></form></section>
	{{else if or .Data.Creating .Data.Editing}}
		<section class="data-panel"><h2>{{if .Data.Editing}}Edit row{{else}}Add row{{end}}</h2>
			{{if .Data.Editing}}<p class="data-subhead">Changing a primary key does not update references in other tables.</p>{{end}}
			<form method="post" action="/data" autocomplete="off"><input type="hidden" name="action" value="{{if .Data.Editing}}update{{else}}create{{end}}"><input type="hidden" name="table" value="{{.Data.Table}}">
				<div class="data-fields">{{range .Data.Columns}}
					<label>{{.Name}}{{if .Required}} <span title="Required">*</span>{{end}}{{if and $.Data.Editing .PrimaryKey}}<input type="hidden" name="key_{{.Name}}" value="{{field $.Data.Row .Name}}">{{end}}<input name="{{.Name}}" value="{{field $.Data.Row .Name}}" {{if and .Required $.Data.Creating}}required{{end}}></label>
				{{end}}</div><p class="data-actions"><button class="primary" type="submit">{{if .Data.Editing}}Save changes{{else}}Add row{{end}}</button><a class="button" href="/?table={{.Data.Table}}">Cancel</a></p>
			</form></section>
	{{end}}
	<div class="data-toolbar"><form method="get" action="/" class="data-actions"><input type="hidden" name="table" value="{{.Data.Table}}"><input type="search" name="q" value="{{.Data.Query}}" placeholder="Search this table..."><button type="submit">Search</button></form><a class="button" href="/?table={{.Data.Table}}&new=true">Add row</a></div>
	<p class="data-subhead">{{.Data.Total}} rows</p><div class="data-table-wrap"><table class="data-table"><thead><tr>{{range .Data.Columns}}<th>{{.Name}}</th>{{end}}<th>Actions</th></tr></thead><tbody>
		{{range $row := .Data.Rows}}<tr>{{range $.Data.Columns}}<td>{{field $row .Name}}</td>{{end}}<td class="data-row-actions"><a class="button" href="{{identity $.Data.Table $.Data.Columns $row}}&edit=true">Edit</a> <a class="button" href="{{deleteIdentity $.Data.Table $.Data.Columns $row}}">Delete</a></td></tr>
		{{else}}<tr><td class="empty" colspan="99">No rows found.</td></tr>{{end}}
	</tbody></table></div>
	<div class="data-pagination">{{if gt .Data.Page 1}}<a class="button" href="{{pageURL .Data.Table .Data.Query (subtract .Data.Page 1)}}">← Prev</a>{{else}}<span></span>{{end}}<span>Page {{.Data.Page}} of {{.Data.TotalPages}}</span>{{if lt .Data.Page .Data.TotalPages}}<a class="button" href="{{pageURL .Data.Table .Data.Query (add .Data.Page 1)}}">Next →</a>{{else}}<span></span>{{end}}</div>
</div>{{end}}

{{define "runs"}}<div class="data-main">
	<h1>Run tasks</h1>
	<p class="data-subhead">Start the same discovery, job-update, benchmark, and proxy jobs the CLI runs, without leaving the dashboard.</p>
	{{if .Runs.Error}}<div class="data-error" role="alert">{{.Runs.Error}}</div>{{end}}
	{{template "run-panel" .Runs}}

	<details class="run-card" open><summary>Discover companies</summary>
		<form method="post" action="/runs" autocomplete="off">
			<input type="hidden" name="kind" value="discover">
			<div class="data-fields">
				<label>Provider<select name="provider">{{range .Runs.Providers}}<option value="{{.}}">{{providerName .}}</option>{{end}}</select></label>
				<label>Word list file<input name="words" placeholder="companies.txt"></label>
				<label>Workers<input name="workers" type="number" min="1" value="{{.Runs.Workers}}"></label>
				<label>Requests/sec<input name="rps" type="number" step="0.1" min="0.1" value="{{.Runs.RPS}}"></label>
				<label>Timeout<input name="timeout" value="{{.Runs.Timeout}}"></label>
				<label>Cooldown<input name="cooldown" value="{{.Runs.Cooldown}}"></label>
				<label>Min length<input name="min" type="number" min="1" value="{{.Runs.MinLength}}"></label>
				<label>Max length<input name="max" type="number" min="1" value="{{.Runs.MaxLength}}"></label>
				<label>Proxies<input name="proxies" value="{{.Runs.Proxies}}" placeholder="off or list.json"></label>
				<label>Proxy save<input name="proxy_save" placeholder="optional"></label>
			</div>
			<div class="data-actions run-flags">
				<label class="check-option"><input type="checkbox" name="brute" value="true"> Brute force</label>
				<label class="check-option"><input type="checkbox" name="resume" value="true"> Resume checkpoint</label>
				<button class="primary" type="submit">Start discovery</button>
			</div>
		</form>
	</details>

	<details class="run-card"><summary>Update jobs</summary>
		<form method="post" action="/runs" autocomplete="off">
			<input type="hidden" name="kind" value="update-jobs">
			<div class="data-fields">
				<label>Workers<input name="workers" type="number" min="1" value="{{.Runs.Workers}}"></label>
				<label>Requests/sec<input name="rps" type="number" step="0.1" min="0.1" value="{{.Runs.RPS}}"></label>
				<label>Timeout<input name="timeout" value="{{.Runs.Timeout}}"></label>
				<label>Cooldown<input name="cooldown" value="{{.Runs.Cooldown}}"></label>
				<label>Proxies<input name="proxies" value="{{.Runs.Proxies}}" placeholder="off or list.json"></label>
				<label>Proxy save<input name="proxy_save" placeholder="optional"></label>
			</div>
			<p class="data-actions"><button class="primary" type="submit">Refresh all jobs</button></p>
		</form>
	</details>

	<details class="run-card"><summary>Benchmark</summary>
		<form method="post" action="/runs" autocomplete="off">
			<input type="hidden" name="kind" value="benchmark">
			<div class="data-fields">
				<label>Provider<select name="provider">{{range .Runs.Providers}}<option value="{{.}}">{{providerName .}}</option>{{end}}</select></label>
				<label>Word list file<input name="words" placeholder="companies.txt"></label>
				<label>Min length<input name="min" type="number" min="1" value="{{.Runs.MinLength}}"></label>
				<label>Max length<input name="max" type="number" min="1" value="{{.Runs.MaxLength}}"></label>
				<label>Workers<input name="workers" type="number" min="1" value="{{.Runs.Workers}}"></label>
				<label>Requests/sec<input name="rps" type="number" step="0.1" min="0.1" value="{{.Runs.RPS}}"></label>
				<label>Timeout<input name="timeout" value="{{.Runs.Timeout}}"></label>
			</div>
			<div class="data-actions run-flags">
				<label class="check-option"><input type="checkbox" name="brute" value="true"> Brute force</label>
				<button class="primary" type="submit">Run benchmark</button>
			</div>
		</form>
	</details>

	<details class="run-card"><summary>Gather proxy lists</summary>
		<form method="post" action="/runs" autocomplete="off">
			<input type="hidden" name="kind" value="proxy-refresh">
			<div class="data-fields">
				<label>Custom HTTPS source<input name="source" placeholder="optional single source"></label>
				<label>Output file<input name="output" placeholder="proxies.json" required></label>
				<label>Limit<input name="limit" type="number" min="1" max="2000" value="{{.Runs.Limit}}"></label>
				<label>Timeout<input name="timeout" value="{{.Runs.Timeout}}"></label>
			</div>
			<p class="data-actions"><button class="primary" type="submit">Gather lists</button></p>
		</form>
	</details>

	<details class="run-card"><summary>Filter proxy list</summary>
		<form method="post" action="/runs" autocomplete="off">
			<input type="hidden" name="kind" value="proxy-filter">
			<div class="data-fields">
				<label>List file or URL<input name="input" placeholder="proxies.json" required></label>
				<label>Survivors output<input name="output" placeholder="proven.json" required></label>
				<label>Dead output<input name="failures" placeholder="optional"></label>
				<label>Rounds<input name="rounds" type="number" min="1" max="10" value="{{.Runs.Rounds}}"></label>
				<label>Concurrency<input name="concurrency" type="number" min="1" max="512" value="{{.Runs.Concurrency}}"></label>
				<label>Timeout<input name="timeout" value="{{.Runs.Timeout}}"></label>
			</div>
			<div class="data-actions run-flags">
				<label class="check-option"><input type="checkbox" name="all_rounds" value="true"> Require every round</label>
				<label class="check-option"><input type="checkbox" name="unique_hosts" value="true"> One entry per host</label>
				<button class="primary" type="submit">Filter list</button>
			</div>
		</form>
	</details>

	<script>
	(function () {
		var stickToBottom = true;
		var savedTop = 0;
		function logElement() {
			return document.querySelector('#run-panel .run-log');
		}
		function nearBottom(el) {
			return el.scrollHeight - el.scrollTop - el.clientHeight < 12;
		}
		// Remember whether the reader is following the newest output. Capture
		// phase catches scroll events from the log itself, which do not bubble.
		document.addEventListener('scroll', function (event) {
			var el = logElement();
			if (el && event.target === el) {
				stickToBottom = nearBottom(el);
			}
		}, true);
		// The poll replaces the whole panel, so preserve the log position:
		// stay pinned to the newest line when it was at the bottom, otherwise
		// restore the reader's place instead of snapping back to the start.
		document.addEventListener('htmx:beforeSwap', function () {
			var el = logElement();
			if (!el) {
				return;
			}
			stickToBottom = nearBottom(el);
			savedTop = el.scrollTop;
		});
		document.addEventListener('htmx:afterSwap', function () {
			var el = logElement();
			if (!el) {
				return;
			}
			el.scrollTop = stickToBottom ? el.scrollHeight : savedTop;
		});
		var initial = logElement();
		if (initial) {
			initial.scrollTop = initial.scrollHeight;
		}
	})();
	</script>
</div>{{end}}`))

var dashboardResultsTemplate = template.Must(template.New("dashboard-results").Funcs(template.FuncMap{
	"add":      func(a, b int) int { return a + b },
	"subtract": func(a, b int) int { return a - b },
	"date": func(value string) string {
		for _, layout := range []string{time.RFC3339, "2006-01-02"} {
			parsed, err := time.Parse(layout, value)
			if err == nil {
				return parsed.Format("Jan 2, 2006")
			}
		}
		return value
	},
	"providerName":      providerDisplayName,
	"selectURL":         dashboardSelectionURL,
	"pageURL":           dashboardPageURL,
	"dashboardApplyURL": dashboardApplyURL,
	"bookmarkButton": func(provider, companySlug, jobKey string, isBookmarked, savedOnly bool) template.HTML {
		var label, action string
		if isBookmarked {
			label, action = "♥ Saved", "Remove bookmark"
		} else {
			label, action = "♡ Save job", "Save job"
		}
		target, swap, savedQuery := "closest .bookmark-toggle", "outerHTML", "false"
		if savedOnly {
			target, swap, savedQuery = "closest .job", "outerHTML", "true"
		}
		return template.HTML(fmt.Sprintf(
			`<button class="bookmark-toggle" type="button" aria-label="%s" title="%s"
				hx-post="/bookmarks/toggle?provider=%s&amp;company=%s&amp;id=%s&amp;saved=%s"
				hx-target="%s" hx-swap="%s">%s</button>`,
			template.HTMLEscapeString(action), template.HTMLEscapeString(action),
			url.QueryEscape(provider), url.QueryEscape(companySlug), url.QueryEscape(jobKey), savedQuery, target, swap,
			template.HTMLEscapeString(label),
		))
	},
}).Parse(`{{if .Jobs}}
	<div class="job-list-pane">
		<div class="pane-heading">
			<div><h2>{{if .SavedOnly}}Saved jobs{{else}}All jobs{{end}}</h2><p>{{.Total}} matching roles</p></div>
			<span class="page-indicator">{{.Page}} / {{.TotalPages}}</span>
		</div>
		<div class="job-list">
			{{range .Jobs}}
			<a class="job-row {{if and (eq .Provider $.SelectedProvider) (eq .CompanySlug $.SelectedCompany) (eq .JobKey $.SelectedJobKey)}}active{{end}}"
				href="{{selectURL $ .}}" hx-get="{{selectURL $ .}}" hx-target="#results" hx-swap="innerHTML" hx-push-url="true"
				{{if and (eq .Provider $.SelectedProvider) (eq .CompanySlug $.SelectedCompany) (eq .JobKey $.SelectedJobKey)}}aria-current="true"{{end}}>
				<strong class="job-row-title">{{if .Title}}{{.Title}}{{else}}Untitled role{{end}}</strong>
				<span class="job-row-company">{{if .CompanyName}}{{.CompanyName}}{{else}}{{.CompanySlug}}{{end}}</span>
				<span class="job-row-meta">{{if .LocationName}}{{.LocationName}}{{else}}Location not listed{{end}}{{if .FirstPublished}} · {{date .FirstPublished}}{{end}}</span>
				{{if not .IsAvailable}}<span class="job-row-status">No longer listed</span>{{end}}
			</a>
			{{end}}
		</div>
		<nav class="pagination" aria-label="Job result pages">
			{{if gt .Page 1}}<a class="button" href="{{pageURL $ (subtract .Page 1)}}" hx-get="{{pageURL $ (subtract .Page 1)}}" hx-target="#results" hx-swap="innerHTML" hx-push-url="true">← Prev</a>{{else}}<span></span>{{end}}
			<span class="pagination-label">{{.Total}} roles</span>
			{{if lt .Page .TotalPages}}<a class="button" href="{{pageURL $ (add .Page 1)}}" hx-get="{{pageURL $ (add .Page 1)}}" hx-target="#results" hx-swap="innerHTML" hx-push-url="true">Next →</a>{{else}}<span></span>{{end}}
		</nav>
	</div>
	<section class="job job-detail-pane" aria-label="Selected job">
		<div class="detail-kicker"><span class="detail-dot"></span>{{providerName .SelectedJob.Provider}}</div>
		<div class="detail-heading"><h2>{{if .SelectedJob.Title}}{{.SelectedJob.Title}}{{else}}Untitled role{{end}}</h2></div>
		<p class="detail-company">{{if .SelectedJob.CompanyName}}{{.SelectedJob.CompanyName}}{{else}}{{.SelectedJob.CompanySlug}}{{end}}{{if .SelectedJob.LocationName}} · {{.SelectedJob.LocationName}}{{end}}</p>
		<div class="detail-actions">
			{{bookmarkButton .SelectedJob.Provider .SelectedJob.CompanySlug .SelectedJob.JobKey .SelectedJob.IsBookmarked .SavedOnly}}
			{{if dashboardApplyURL .SelectedJob}}<a class="button primary" href="{{dashboardApplyURL .SelectedJob}}" target="_blank" rel="noopener noreferrer">Apply ↗</a>{{end}}
		</div>
		<div class="detail-section">
			<h3>Description</h3>
			{{if .SelectedJob.Description}}<div class="description">{{.SelectedJob.Description}}</div>{{else}}<p class="search-help">No description is available for this role.</p>{{end}}
		</div>
		{{if .SelectedJob.AttributesJSON}}<details class="detail-section"><summary>Additional listing data</summary><pre class="job-attributes">{{.SelectedJob.AttributesJSON}}</pre></details>{{end}}
	</section>
	<aside class="properties-pane" aria-label="Job properties">
		<h2 class="properties-heading">Properties</h2>
		<div class="property"><span class="property-label">Status</span><span class="property-value {{if not .SelectedJob.IsAvailable}}unavailable{{end}}">{{if .SelectedJob.IsAvailable}}Open{{else}}No longer listed{{end}}</span></div>
		<div class="property"><span class="property-label">Company</span><span class="property-value">{{if .SelectedJob.CompanyName}}{{.SelectedJob.CompanyName}}{{else}}{{.SelectedJob.CompanySlug}}{{end}}</span></div>
		<div class="property"><span class="property-label">Location</span><span class="property-value">{{if .SelectedJob.LocationName}}{{.SelectedJob.LocationName}}{{else}}Not listed{{end}}</span></div>
		<div class="property"><span class="property-label">Employment</span><span class="property-value">{{if .SelectedJob.EmploymentType}}{{.SelectedJob.EmploymentType}}{{else}}Not listed{{end}}</span></div>
		<div class="property"><span class="property-label">Workplace</span><span class="property-value">{{if .SelectedJob.WorkplaceType}}{{.SelectedJob.WorkplaceType}}{{else}}Not listed{{end}}</span></div>
		<div class="property"><span class="property-label">Posted</span><span class="property-value">{{if .SelectedJob.FirstPublished}}{{date .SelectedJob.FirstPublished}}{{else}}Not listed{{end}}</span></div>
		<div class="property"><span class="property-label">Source</span><span class="property-value">{{providerName .SelectedJob.Provider}}</span></div>
		{{if .SelectedJob.Department}}<div class="property"><span class="property-label">Department</span><span class="property-value">{{.SelectedJob.Department}}</span></div>{{end}}
		{{if .SelectedJob.Education}}<div class="property"><span class="property-label">Education</span><span class="property-value">{{.SelectedJob.Education}}</span></div>{{end}}
		{{if .SelectedJob.Experience}}<div class="property"><span class="property-label">Experience</span><span class="property-value">{{.SelectedJob.Experience}}</span></div>{{end}}
	</aside>
	<div id="selection-fields" hx-swap-oob="innerHTML">
		<input type="hidden" name="selected_provider" value="{{.SelectedProvider}}">
		<input type="hidden" name="selected_company" value="{{.SelectedCompany}}">
		<input type="hidden" name="selected_job" value="{{.SelectedJobKey}}">
	</div>
{{else}}
	<div class="job-list-pane">
		<div class="pane-heading"><div><h2>{{if .SavedOnly}}Saved jobs{{else}}All jobs{{end}}</h2><p>0 matching roles</p></div></div>
		<div class="empty"><strong>{{if .SavedOnly}}No saved jobs yet{{else}}No matching jobs{{end}}</strong><p>{{if .SavedOnly}}Save a role and it will appear here.{{else}}Try adjusting the search or filters.{{end}}</p></div>
	</div>
	<section class="job-detail-pane empty-main" aria-label="Selected job"><div class="empty"><strong>No role selected</strong><p>Matching roles will appear here when available.</p></div></section>
	<aside class="properties-pane" aria-label="Job properties"><h2 class="properties-heading">Properties</h2><p class="search-help">Select a role to view its details.</p></aside>
	<div id="selection-fields" hx-swap-oob="innerHTML">
		<input type="hidden" name="selected_provider" value="">
		<input type="hidden" name="selected_company" value="">
		<input type="hidden" name="selected_job" value="">
	</div>
{{end}}`))

func dashboardQueryValues(page dashboardPage) url.Values {
	values := url.Values{
		"q":             {page.Query},
		"location":      {page.Location},
		"posted_after":  {page.PostedAfter},
		"posted_before": {page.PostedBefore},
		"employment":    {page.EmploymentType},
		"workplace":     {page.WorkplaceType},
		"saved":         {strconv.FormatBool(page.SavedOnly)},
	}
	if page.IncludeDescriptions {
		values.Set("details", "true")
	}
	return values
}

func dashboardSelectionURL(page dashboardPage, job db.Job) string {
	values := dashboardQueryValues(page)
	values.Set("page", strconv.Itoa(page.Page))
	values.Set("selected_provider", job.Provider)
	values.Set("selected_company", job.CompanySlug)
	values.Set("selected_job", job.JobKey)
	return "/jobs?" + values.Encode()
}

func dashboardPageURL(page dashboardPage, pageNumber int) string {
	values := dashboardQueryValues(page)
	values.Set("page", strconv.Itoa(pageNumber))
	return "/jobs?" + values.Encode()
}

func dashboardApplyURL(job db.Job) string {
	rawURL := job.ApplyURL
	if rawURL == "" {
		rawURL = job.DetailsURL
	}
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	switch {
	case strings.HasSuffix(parsed.Path, "/application"):
		parsed.Path = strings.TrimSuffix(parsed.Path, "/application")
	case strings.HasSuffix(parsed.Path, "/apply"):
		parsed.Path = strings.TrimSuffix(parsed.Path, "/apply")
	}
	return parsed.String()
}

func selectDashboardJob(jobs []db.Job, query url.Values) (db.Job, bool) {
	if len(jobs) == 0 {
		return db.Job{}, false
	}
	provider := query.Get("selected_provider")
	company := query.Get("selected_company")
	jobKey := query.Get("selected_job")
	if provider != "" && company != "" && jobKey != "" {
		for _, job := range jobs {
			if job.Provider == provider && job.CompanySlug == company && job.JobKey == jobKey {
				return job, true
			}
		}
	}
	return jobs[0], true
}

func dashboardDataEnabled(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	return dashboardHostnameIsLoopback(host)
}

func dashboardHostnameIsLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func dashboardRequestHostIsLoopback(hostport string) bool {
	parsed, err := url.Parse("//" + hostport)
	return err == nil && parsed.Host == hostport && parsed.Path == "" &&
		dashboardHostnameIsLoopback(parsed.Hostname())
}

func dashboardPageNumber(raw string) int {
	page, err := strconv.Atoi(raw)
	if err != nil || page < 1 {
		return 1
	}
	if page > 1_000_000 {
		return 1_000_000
	}
	return page
}

func dashboardSameOrigin(r *http.Request) bool {
	if !dashboardRequestHostIsLoopback(r.Host) {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	return err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") &&
		dashboardRequestHostIsLoopback(parsed.Host) && strings.EqualFold(parsed.Host, r.Host)
}

func genericDataPage(database *db.DB, ctx context.Context, table, query string, pageNumber int) (dashboardTablePage, error) {
	tables := database.ManagedTableNames()
	if table == "" {
		table = "provider_companies"
	}
	rows, columns, total, err := database.ListTableRows(ctx, table, query, 50, (pageNumber-1)*50)
	if err != nil {
		return dashboardTablePage{}, err
	}
	totalPages := (total + 49) / 50
	if totalPages == 0 {
		totalPages = 1
	}
	if pageNumber > totalPages {
		pageNumber = totalPages
		rows, _, total, err = database.ListTableRows(ctx, table, query, 50, (pageNumber-1)*50)
		if err != nil {
			return dashboardTablePage{}, err
		}
	}
	return dashboardTablePage{
		Tables: tables, Table: table, Columns: columns, Rows: rows,
		Query: query, Page: pageNumber, TotalPages: totalPages, Total: total,
	}, nil
}

func dashboardDataView(database *db.DB, ctx context.Context, query url.Values) (dashboardTablePage, error) {
	page, err := genericDataPage(database, ctx, query.Get("table"), query.Get("q"), dashboardPageNumber(query.Get("page")))
	if err != nil {
		return dashboardTablePage{}, err
	}
	page.Notice = query.Get("notice")
	page.Creating = query.Get("new") == "true"
	return page, nil
}

func tableIdentityValues(table string, columns []db.TableColumn, row db.TableRow) url.Values {
	values := url.Values{"table": {table}}
	for _, column := range columns {
		if !column.PrimaryKey {
			continue
		}
		value, ok := row[column.Name]
		if !ok || value == nil {
			continue
		}
		values.Set(column.Name, fmt.Sprint(value))
	}
	return values
}

func dashboardTableIdentity(values url.Values, columns []db.TableColumn) map[string]string {
	identity := map[string]string{}
	for _, column := range columns {
		if !column.PrimaryKey {
			continue
		}
		if raw, ok := values[column.Name]; ok && len(raw) > 0 {
			identity[column.Name] = raw[0]
		}
	}
	return identity
}

func dashboardTableFormValues(form url.Values, columns []db.TableColumn) (values, identity map[string]string) {
	values = make(map[string]string, len(columns))
	identity = make(map[string]string, len(columns))
	for _, column := range columns {
		if raw, ok := form[column.Name]; ok && len(raw) > 0 {
			values[column.Name] = raw[0]
		}
		if !column.PrimaryKey {
			continue
		}
		if raw, ok := form["key_"+column.Name]; ok && len(raw) > 0 {
			identity[column.Name] = raw[0]
		}
	}
	return values, identity
}

func tableRowFromForm(identity, values map[string]string) db.TableRow {
	row := make(db.TableRow, len(identity)+len(values))
	for name, value := range identity {
		row[name] = value
	}
	for name, value := range values {
		row[name] = value
	}
	return row
}

func dashboardTableWriteError(err error) (int, string) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return http.StatusNotFound, "That row no longer exists."
	case errors.Is(err, db.ErrInvalidTableValue):
		return http.StatusBadRequest, strings.TrimPrefix(err.Error(), db.ErrInvalidTableValue.Error()+": ")
	}
	message := strings.ToLower(err.Error())
	if strings.Contains(message, "unique constraint") || strings.Contains(message, "constraint failed") {
		return http.StatusConflict, "A row with that key or unique value already exists."
	}
	return http.StatusInternalServerError, "Could not save the row."
}

func dashboardTableReadStatus(err error) int {
	if strings.Contains(err.Error(), "not managed") || errors.Is(err, db.ErrInvalidTableValue) {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

func renderDashboardTablePage(w http.ResponseWriter, ctx context.Context, database *db.DB, page dashboardTablePage, status int) {
	count, err := database.BookmarkCount(ctx)
	if err != nil {
		log.Printf("count bookmarks: %v", err)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if status != 0 {
		w.WriteHeader(status)
	}
	if err := dashboardPageTemplate.Execute(w, dashboardHome{
		BookmarkCount:         count,
		DataManagementEnabled: true,
		Tables:                database.ManagedTableNames(),
		DataView:              true,
		Data:                  page,
	}); err != nil {
		log.Printf("render database data page: %v", err)
	}
}

func dashboardTableHandler(database *db.DB) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/data", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			page, err := dashboardDataView(database, r.Context(), r.URL.Query())
			if err != nil {
				http.Error(w, err.Error(), dashboardTableReadStatus(err))
				return
			}
			renderDashboardTablePage(w, r.Context(), database, page, 0)
		case http.MethodPost:
			handleDashboardTablePost(w, r, database)
		default:
			w.Header().Set("Allow", "GET, POST")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/data/edit", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		table := r.URL.Query().Get("table")
		columns, err := database.TableColumns(r.Context(), table)
		if err != nil {
			http.Error(w, err.Error(), dashboardTableReadStatus(err))
			return
		}
		identity := dashboardTableIdentity(r.URL.Query(), columns)
		row, columns, err := database.GetTableRow(r.Context(), table, identity)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), dashboardTableReadStatus(err))
			return
		}
		page, err := genericDataPage(database, r.Context(), table, "", 1)
		if err != nil {
			http.Error(w, err.Error(), dashboardTableReadStatus(err))
			return
		}
		page.Columns = columns
		page.Row = row
		page.Editing = true
		renderDashboardTablePage(w, r.Context(), database, page, 0)
	})
	mux.HandleFunc("/data/delete/confirm", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		table := r.URL.Query().Get("table")
		columns, err := database.TableColumns(r.Context(), table)
		if err != nil {
			http.Error(w, err.Error(), dashboardTableReadStatus(err))
			return
		}
		identity := dashboardTableIdentity(r.URL.Query(), columns)
		row, columns, err := database.GetTableRow(r.Context(), table, identity)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), dashboardTableReadStatus(err))
			return
		}
		page, err := genericDataPage(database, r.Context(), table, "", 1)
		if err != nil {
			http.Error(w, err.Error(), dashboardTableReadStatus(err))
			return
		}
		page.Columns = columns
		page.Row = row
		page.DeleteConfirm = true
		renderDashboardTablePage(w, r.Context(), database, page, 0)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !dashboardRequestHostIsLoopback(r.Host) {
			http.Error(w, "data management is available only through a loopback host", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func handleDashboardTablePost(w http.ResponseWriter, r *http.Request, database *db.DB) {
	if !dashboardSameOrigin(r) {
		http.Error(w, "cross-origin data changes are not allowed", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form submission", http.StatusBadRequest)
		return
	}
	table := r.Form.Get("table")
	action := r.Form.Get("action")
	if action != "create" && action != "update" && action != "delete" {
		http.Error(w, "unsupported data action", http.StatusBadRequest)
		return
	}
	columns, err := database.TableColumns(r.Context(), table)
	if err != nil {
		http.Error(w, err.Error(), dashboardTableReadStatus(err))
		return
	}
	values, identity := dashboardTableFormValues(r.Form, columns)
	switch action {
	case "create":
		err = database.CreateTableRow(r.Context(), table, values)
	case "update":
		err = database.UpdateTableRow(r.Context(), table, identity, values)
	case "delete":
		err = database.DeleteTableRow(r.Context(), table, identity)
	}
	if err != nil {
		status, message := dashboardTableWriteError(err)
		if status >= http.StatusInternalServerError {
			log.Printf("%s row in %s: %v", action, table, err)
		}
		page, pageErr := genericDataPage(database, r.Context(), table, "", 1)
		if pageErr != nil {
			http.Error(w, message, status)
			return
		}
		page.Error = message
		if action != "delete" {
			page.Creating = action == "create"
			page.Editing = action == "update"
			page.Row = tableRowFromForm(identity, values)
		}
		renderDashboardTablePage(w, r.Context(), database, page, status)
		return
	}
	message := "Row updated."
	if action == "create" {
		message = "Row added."
	} else if action == "delete" {
		message = "Row deleted."
	}
	http.Redirect(w, r, "/?"+url.Values{"table": {table}, "notice": {message}}.Encode(), http.StatusSeeOther)
}

func serveDashboard(ctx context.Context, database *db.DB, opts *cliOptions) error {
	address := opts.dashboardAddress
	mux := http.NewServeMux()
	dataManagementEnabled := dashboardDataEnabled(address)
	runsEnabled := dataManagementEnabled
	runs := newDashboardRuns(ctx, database)
	if dataManagementEnabled {
		dataHandler := dashboardTableHandler(database)
		mux.Handle("/data", dataHandler)
		mux.Handle("/data/", dataHandler)
	}
	if runsEnabled {
		runsHandler := dashboardRunsHandler(runs, opts)
		mux.Handle("/runs", runsHandler)
		mux.Handle("/runs/", runsHandler)
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		count, err := database.BookmarkCount(r.Context())
		if err != nil {
			http.Error(w, "could not load bookmarks", http.StatusInternalServerError)
			log.Printf("count bookmarks: %v", err)
			return
		}
		home := dashboardHome{
			SavedOnly:             r.URL.Query().Get("saved") == "true",
			BookmarkCount:         count,
			DataManagementEnabled: dataManagementEnabled,
			RunsEnabled:           runsEnabled,
			Query:                 r.URL.Query().Get("q"),
			Location:              r.URL.Query().Get("location"),
			PostedAfter:           r.URL.Query().Get("posted_after"),
			PostedBefore:          r.URL.Query().Get("posted_before"),
			EmploymentType:        r.URL.Query().Get("employment"),
			WorkplaceType:         r.URL.Query().Get("workplace"),
			IncludeDescriptions:   r.URL.Query().Get("details") == "true",
			SelectedProvider:      r.URL.Query().Get("selected_provider"),
			SelectedCompany:       r.URL.Query().Get("selected_company"),
			SelectedJobKey:        r.URL.Query().Get("selected_job"),
		}
		if dataManagementEnabled {
			home.Tables = database.ManagedTableNames()
			if table := r.URL.Query().Get("table"); table != "" {
				if !dashboardRequestHostIsLoopback(r.Host) {
					http.Error(w, "data management is available only through a loopback host", http.StatusForbidden)
					return
				}
				page, pageErr := dashboardDataView(database, r.Context(), r.URL.Query())
				if pageErr != nil {
					http.Error(w, pageErr.Error(), dashboardTableReadStatus(pageErr))
					return
				}
				home.DataView = true
				home.Data = page
			}
		}
		if err := dashboardPageTemplate.Execute(w, home); err != nil {
			log.Printf("render dashboard page: %v", err)
		}
	})
	mux.HandleFunc("/jobs", func(w http.ResponseWriter, r *http.Request) {
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		includeDescriptions := r.URL.Query().Get("details") == "true"
		savedOnly := r.URL.Query().Get("saved") == "true"
		filters := db.JobFilters{
			Query: query, Location: strings.TrimSpace(r.URL.Query().Get("location")),
			PostedAfter: r.URL.Query().Get("posted_after"), PostedBefore: r.URL.Query().Get("posted_before"),
			EmploymentType:      strings.TrimSpace(r.URL.Query().Get("employment")),
			WorkplaceType:       strings.TrimSpace(r.URL.Query().Get("workplace")),
			IncludeDescriptions: includeDescriptions,
		}
		if r.Header.Get("HX-Request") != "true" {
			count, err := database.BookmarkCount(r.Context())
			if err != nil {
				http.Error(w, "could not load bookmarks", http.StatusInternalServerError)
				log.Printf("count bookmarks: %v", err)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if err := dashboardPageTemplate.Execute(w, dashboardHome{
				SavedOnly: savedOnly, BookmarkCount: count, Query: query,
				DataManagementEnabled: dataManagementEnabled,
				RunsEnabled:           runsEnabled,
				Tables:                database.ManagedTableNames(),
				Location:              filters.Location, PostedAfter: filters.PostedAfter,
				PostedBefore: filters.PostedBefore, EmploymentType: filters.EmploymentType,
				WorkplaceType: filters.WorkplaceType, IncludeDescriptions: includeDescriptions,
				SelectedProvider: r.URL.Query().Get("selected_provider"),
				SelectedCompany:  r.URL.Query().Get("selected_company"),
				SelectedJobKey:   r.URL.Query().Get("selected_job"),
			}); err != nil {
				log.Printf("render dashboard page: %v", err)
			}
			return
		}
		page, err := strconv.Atoi(r.URL.Query().Get("page"))
		if err != nil || page < 1 {
			page = 1
		}
		if page > 1_000_000 {
			page = 1_000_000
		}
		jobs, total, err := database.ListJobs(r.Context(), filters, savedOnly, jobPageSize, (page-1)*jobPageSize)
		if err != nil {
			http.Error(w, "could not load jobs", http.StatusInternalServerError)
			log.Printf("load jobs: %v", err)
			return
		}
		totalPages := (total + jobPageSize - 1) / jobPageSize
		if totalPages == 0 {
			totalPages = 1
		}
		if page > totalPages {
			page = totalPages
			jobs, _, err = database.ListJobs(r.Context(), filters, savedOnly, jobPageSize, (page-1)*jobPageSize)
			if err != nil {
				http.Error(w, "could not load jobs", http.StatusInternalServerError)
				log.Printf("load jobs page: %v", err)
				return
			}
		}
		for i := range jobs {
			jobs[i].Description = plainText(jobs[i].Description)
		}
		selectedJob, hasSelectedJob := selectDashboardJob(jobs, r.URL.Query())
		selectedProvider, selectedCompany, selectedJobKey := "", "", ""
		if hasSelectedJob {
			selectedProvider = selectedJob.Provider
			selectedCompany = selectedJob.CompanySlug
			selectedJobKey = selectedJob.JobKey
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := dashboardResultsTemplate.Execute(w, dashboardPage{
			Query: query, Location: filters.Location, PostedAfter: filters.PostedAfter, PostedBefore: filters.PostedBefore,
			EmploymentType: filters.EmploymentType, WorkplaceType: filters.WorkplaceType,
			IncludeDescriptions: includeDescriptions, SavedOnly: savedOnly,
			Page: page, TotalPages: totalPages, Total: total, Jobs: jobs,
			SelectedJob: selectedJob, HasSelectedJob: hasSelectedJob,
			SelectedProvider: selectedProvider, SelectedCompany: selectedCompany, SelectedJobKey: selectedJobKey,
		}); err != nil {
			log.Printf("render dashboard jobs: %v", err)
		}
	})
	mux.HandleFunc("/bookmarks/toggle", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		company := strings.TrimSpace(r.URL.Query().Get("company"))
		jobID := strings.TrimSpace(r.URL.Query().Get("id"))
		provider := strings.TrimSpace(r.URL.Query().Get("provider"))
		if company == "" || jobID == "" || !supportedProvider(provider) {
			http.Error(w, "invalid bookmark request", http.StatusBadRequest)
			return
		}
		saved, err := database.ToggleProviderBookmark(r.Context(), provider, company, jobID)
		if err != nil {
			http.Error(w, "could not update bookmark", http.StatusInternalServerError)
			log.Printf("toggle bookmark: %v", err)
			return
		}
		w.Header().Set("HX-Trigger", "bookmarksChanged")
		if r.URL.Query().Get("saved") == "true" && !saved {
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		action, label := "Save job", "♡ Save job"
		if saved {
			action, label = "Remove bookmark", "♥ Saved"
		}
		target := "closest .bookmark-toggle"
		savedQuery := "false"
		if r.URL.Query().Get("saved") == "true" {
			target, savedQuery = "closest .job", "true"
		}
		if _, err := fmt.Fprintf(w, `<button class="bookmark-toggle" type="button" aria-label="%s" title="%s"
			hx-post="/bookmarks/toggle?provider=%s&amp;company=%s&amp;id=%s&amp;saved=%s" hx-target="%s" hx-swap="outerHTML">%s</button>`,
			template.HTMLEscapeString(action), template.HTMLEscapeString(action),
			url.QueryEscape(provider), url.QueryEscape(company), url.QueryEscape(jobID), savedQuery, target, template.HTMLEscapeString(label)); err != nil {
			log.Printf("write bookmark response: %v", err)
		}

	})
	mux.HandleFunc("/bookmarks/count", func(w http.ResponseWriter, r *http.Request) {
		count, err := database.BookmarkCount(r.Context())
		if err != nil {
			http.Error(w, "could not load bookmark count", http.StatusInternalServerError)
			log.Printf("count bookmarks: %v", err)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, count)
	})

	server := &http.Server{Addr: address, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("stop dashboard: %v", err)
		}
	}()

	log.Printf("Job dashboard listening at http://%s", address)
	err := server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		<-shutdownDone
		return nil
	}
	return err
}
