package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"fmt"
	_ "github.com/jackc/pgx/v5/stdlib"
	"io/fs"
	"time"
	_ "time/tzdata"
)

//go:embed migrations/*.sql
var migrations embed.FS

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func sum(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(625304192); CREATE TABLE IF NOT EXISTS schema_versions(filename text primary key,hash text not null,applied_at timestamptz default now())`); err != nil {
		return err
	}
	names, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		return err
	}
	for _, name := range names {
		b, e := migrations.ReadFile(name)
		if e != nil {
			return e
		}
		hash := sum(string(b))
		var old string
		e = tx.QueryRowContext(ctx, "SELECT hash FROM schema_versions WHERE filename=$1", name).Scan(&old)
		if e == nil {
			if old != hash {
				return fmt.Errorf("applied migration changed: %s", name)
			}
			continue
		}
		if e != sql.ErrNoRows {
			return e
		}
		if _, e = tx.ExecContext(ctx, string(b)); e != nil {
			return fmt.Errorf("%s: %w", name, e)
		}
		if _, e = tx.ExecContext(ctx, "INSERT INTO schema_versions(filename,hash) VALUES ($1,$2)", name, hash); e != nil {
			return e
		}
	}
	return tx.Commit()
}

func connect(url string) (*sql.DB, error) {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(18)
	db.SetMaxIdleConns(6)
	db.SetConnMaxLifetime(20 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = migrate(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func signal(tx *sql.Tx, project string) error {
	_, err := tx.Exec("INSERT INTO changes(project_id) VALUES ($1)", project)
	return err
}
func record(tx *sql.Tx, s Scope, action, detail string) error {
	_, err := tx.Exec("INSERT INTO audit(project_id,actor_id,action,detail) VALUES($1,$2,$3,$4)", s.Project, s.User, action, detail)
	if err != nil {
		return err
	}
	return signal(tx, s.Project)
}
