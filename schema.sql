CREATE TABLE IF NOT EXISTS brute_checkpoints (
    provider TEXT NOT NULL,
    min_length INTEGER NOT NULL,
    max_length INTEGER NOT NULL,
    alphabet TEXT NOT NULL,
    next_index INTEGER NOT NULL,
    total INTEGER NOT NULL,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (provider, min_length, max_length, alphabet)
);

CREATE TABLE IF NOT EXISTS job_update_checkpoints (
    provider TEXT NOT NULL,
    company_slug TEXT NOT NULL,
    completed_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (provider, company_slug)
);

CREATE TABLE IF NOT EXISTS provider_companies (
    provider TEXT NOT NULL,
    name TEXT NOT NULL,
    gone_at TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (provider, name)
);

CREATE TABLE IF NOT EXISTS schema_migrations (
    version INTEGER PRIMARY KEY,
    applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS job_update_runs (
    run_id TEXT PRIMARY KEY,
    active_slot INTEGER UNIQUE,
    status TEXT NOT NULL,
    target_count INTEGER NOT NULL,
    owner_token TEXT NOT NULL DEFAULT '',
    fencing_token INTEGER NOT NULL DEFAULT 0,
    lease_expires_at INTEGER NOT NULL DEFAULT 0,
    stop_provider TEXT NOT NULL DEFAULT '',
    stop_status INTEGER NOT NULL DEFAULT 0,
    stop_reason TEXT NOT NULL DEFAULT '',
    retry_after_at INTEGER NOT NULL DEFAULT 0,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS job_update_targets (
    run_id TEXT NOT NULL,
    ordinal INTEGER NOT NULL,
    provider TEXT NOT NULL,
    company_slug TEXT NOT NULL,
    status TEXT NOT NULL,
    last_error TEXT NOT NULL DEFAULT '',
    completed_at TEXT,
    PRIMARY KEY (run_id, provider, company_slug)
);

CREATE INDEX IF NOT EXISTS job_update_targets_pending_idx
    ON job_update_targets(run_id, status, ordinal);

CREATE TABLE IF NOT EXISTS indexed_jobs (
    provider TEXT NOT NULL,
    company_slug TEXT NOT NULL,
    job_id TEXT NOT NULL,
    title TEXT NOT NULL,
    company_name TEXT NOT NULL,
    location_name TEXT NOT NULL,
    location_json TEXT NOT NULL DEFAULT '',
    details_url TEXT NOT NULL DEFAULT '',
    apply_url TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT '',
    first_published TEXT NOT NULL DEFAULT '',
    employment_type TEXT NOT NULL DEFAULT '',
    workplace_type TEXT NOT NULL DEFAULT '',
    department TEXT NOT NULL DEFAULT '',
    education TEXT NOT NULL DEFAULT '',
    experience TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    attributes_json TEXT NOT NULL DEFAULT '{}',
    PRIMARY KEY (provider, company_slug, job_id)
);

CREATE INDEX IF NOT EXISTS indexed_jobs_title_idx
    ON indexed_jobs(title);
CREATE INDEX IF NOT EXISTS indexed_jobs_company_idx
    ON indexed_jobs(company_name);
CREATE INDEX IF NOT EXISTS indexed_jobs_location_idx
    ON indexed_jobs(location_name);
CREATE INDEX IF NOT EXISTS indexed_jobs_date_idx
    ON indexed_jobs(first_published);
CREATE INDEX IF NOT EXISTS indexed_jobs_employment_idx
    ON indexed_jobs(employment_type);
CREATE INDEX IF NOT EXISTS indexed_jobs_workplace_idx
    ON indexed_jobs(workplace_type);
CREATE INDEX IF NOT EXISTS idx_jobs_provider_page_order
    ON indexed_jobs(provider, first_published, title, company_slug, job_id);
CREATE INDEX IF NOT EXISTS idx_jobs_page_order
    ON indexed_jobs(first_published, title, provider, company_slug, job_id);

CREATE VIRTUAL TABLE IF NOT EXISTS indexed_jobs_fts
    USING fts5(title, company_name, location_name);

CREATE TRIGGER IF NOT EXISTS indexed_jobs_fts_insert
AFTER INSERT ON indexed_jobs BEGIN
    INSERT INTO indexed_jobs_fts(rowid, title, company_name, location_name)
    VALUES (new.rowid, new.title, new.company_name, new.location_name);
END;

CREATE TRIGGER IF NOT EXISTS indexed_jobs_fts_delete
AFTER DELETE ON indexed_jobs BEGIN
    INSERT INTO indexed_jobs_fts(indexed_jobs_fts, rowid, title, company_name, location_name)
    VALUES ('delete', old.rowid, old.title, old.company_name, old.location_name);
END;

CREATE TRIGGER IF NOT EXISTS indexed_jobs_fts_update
AFTER UPDATE ON indexed_jobs BEGIN
    INSERT INTO indexed_jobs_fts(indexed_jobs_fts, rowid, title, company_name, location_name)
    VALUES ('delete', old.rowid, old.title, old.company_name, old.location_name);
    INSERT INTO indexed_jobs_fts(rowid, title, company_name, location_name)
    VALUES (new.rowid, new.title, new.company_name, new.location_name);
END;

CREATE TABLE IF NOT EXISTS indexed_bookmarks (
    provider TEXT NOT NULL,
    company_slug TEXT NOT NULL,
    job_id TEXT NOT NULL,
    title TEXT NOT NULL,
    company_name TEXT NOT NULL,
    location_name TEXT NOT NULL,
    location_json TEXT NOT NULL DEFAULT '',
    details_url TEXT NOT NULL DEFAULT '',
    apply_url TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT '',
    first_published TEXT NOT NULL DEFAULT '',
    employment_type TEXT NOT NULL DEFAULT '',
    workplace_type TEXT NOT NULL DEFAULT '',
    department TEXT NOT NULL DEFAULT '',
    education TEXT NOT NULL DEFAULT '',
    experience TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    attributes_json TEXT NOT NULL DEFAULT '{}',
    is_available INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (provider, company_slug, job_id)
);
