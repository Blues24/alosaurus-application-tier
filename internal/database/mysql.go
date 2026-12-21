package database

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// DB wraps a pooled *sql.DB for MariaDB/MySQL.
type DB struct {
	*sql.DB
}

func Open(dsn string) (*DB, error) {
	d := &DB{}
	var err error
	d.DB, err = sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("sql.Open: %w", err)
	}
	d.SetMaxOpenConns(50)
	d.SetMaxIdleConns(10)
	d.SetConnMaxLifetime(5 * time.Minute)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := d.PingContext(ctx); err != nil {
		_ = d.DB.Close()
		return nil, fmt.Errorf("db ping: %w", err)
	}
	return d, nil
}

// WithTransaction runs fn inside a transaction. fn may commit or roll back
// itself by returning an error; on error the transaction is rolled back.
func (d *DB) WithTransaction(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := d.BeginTx(ctx, &sql.TxOptions{
		Isolation: sql.LevelRepeatableRead,
		ReadOnly:  false,
	})
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }() // no-op after successful commit
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}
