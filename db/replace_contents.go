package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

var databaseContentTables = []string{
	"schema_migrations",
	"brute_checkpoints",
	"job_update_checkpoints",
	"provider_companies",
	"indexed_jobs",
	"indexed_bookmarks",
	"job_update_runs",
	"job_update_targets",
}

func replaceDatabaseContents(ctx context.Context, source, destination *sql.DB) error {
	if source == nil || destination == nil {
		return fmt.Errorf("source and destination databases are required")
	}
	if source == destination {
		return fmt.Errorf("source and destination databases must be different")
	}

	sourceTx, err := source.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin source database snapshot: %w", err)
	}
	defer sourceTx.Rollback()

	destinationTx, err := destination.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin destination database replacement: %w", err)
	}
	defer destinationTx.Rollback()

	for _, table := range []string{
		"job_update_targets",
		"job_update_runs",
		"indexed_bookmarks",
		"indexed_jobs",
		"provider_companies",
		"job_update_checkpoints",
		"brute_checkpoints",
		"schema_migrations",
	} {
		if _, err := destinationTx.ExecContext(ctx, "DELETE FROM "+quoteSQLiteIdentifier(table)); err != nil {
			return fmt.Errorf("clear destination table %q: %w", table, err)
		}
	}

	for _, table := range databaseContentTables {
		if err := copyDatabaseTable(ctx, sourceTx, destinationTx, table); err != nil {
			return err
		}
	}

	if err := destinationTx.Commit(); err != nil {
		return fmt.Errorf("commit destination database replacement: %w", err)
	}
	return nil
}

func copyDatabaseTable(ctx context.Context, source, destination *sql.Tx, table string) error {
	rows, err := source.QueryContext(ctx, "SELECT * FROM "+quoteSQLiteIdentifier(table))
	if err != nil {
		return fmt.Errorf("read source table %q: %w", table, err)
	}
	columns, err := rows.Columns()
	if err != nil {
		rows.Close()
		return fmt.Errorf("read source columns for table %q: %w", table, err)
	}
	if len(columns) == 0 {
		rows.Close()
		return fmt.Errorf("source table %q has no columns", table)
	}

	quotedColumns := make([]string, len(columns))
	for i, column := range columns {
		quotedColumns[i] = quoteSQLiteIdentifier(column)
	}
	const maxParameters = 900
	batchSize := max(1, maxParameters/len(columns))
	batch := make([][]any, 0, batchSize)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		rowPlaceholders := make([]string, len(batch))
		args := make([]any, 0, len(batch)*len(columns))
		for i, values := range batch {
			placeholders := make([]string, len(columns))
			for j, value := range values {
				placeholders[j] = "?"
				args = append(args, value)
			}
			rowPlaceholders[i] = "(" + strings.Join(placeholders, ", ") + ")"
		}
		query := "INSERT INTO " + quoteSQLiteIdentifier(table) +
			" (" + strings.Join(quotedColumns, ", ") + ") VALUES " +
			strings.Join(rowPlaceholders, ", ")
		if _, err := destination.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("copy rows into destination table %q: %w", table, err)
		}
		batch = batch[:0]
		return nil
	}

	for rows.Next() {
		values := make([]any, len(columns))
		destinations := make([]any, len(columns))
		for i := range values {
			destinations[i] = &values[i]
		}
		if err := rows.Scan(destinations...); err != nil {
			rows.Close()
			return fmt.Errorf("scan source table %q: %w", table, err)
		}
		batch = append(batch, values)
		if len(batch) == batchSize {
			if err := flush(); err != nil {
				rows.Close()
				return err
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("iterate source table %q: %w", table, err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close source table %q: %w", table, err)
	}
	if err := flush(); err != nil {
		return err
	}
	return nil
}

func quoteSQLiteIdentifier(identifier string) string {
	return `"` + strings.ReplaceAll(identifier, `"`, `""`) + `"`
}
