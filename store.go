package main

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"
)

type Store struct {
	db *sql.DB
}

func OpenStore(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	store := &Store{db: db}
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL)`); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema version: %w", err)
	}
	var version int
	err = db.QueryRow("SELECT version FROM schema_version LIMIT 1").Scan(&version)
	if err == sql.ErrNoRows {
		_, err = db.Exec("INSERT INTO schema_version (version) VALUES (0)")
		version = 0
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("read schema version: %w", err)
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS articles (
			dedupe_key TEXT PRIMARY KEY,
			title TEXT NOT NULL,
			url TEXT NOT NULL,
			source TEXT NOT NULL,
			feed_url TEXT NOT NULL,
			published INTEGER NOT NULL,
			description TEXT NOT NULL,
			category TEXT NOT NULL
		);
		CREATE TABLE IF NOT EXISTS source_health (
			url TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			checked INTEGER NOT NULL,
			error TEXT NOT NULL,
			duration_millis INTEGER NOT NULL DEFAULT 0,
			consecutive_failures INTEGER NOT NULL DEFAULT 0,
			http_status INTEGER NOT NULL DEFAULT 0,
			last_success INTEGER NOT NULL DEFAULT 0
		);
		CREATE TABLE IF NOT EXISTS http_validators (
			url TEXT PRIMARY KEY,
			etag TEXT NOT NULL,
			last_modified TEXT NOT NULL
		);`); err != nil {
		db.Close()
		return nil, fmt.Errorf("create store schema: %w", err)
	}
	if version < 1 {
		for column, definition := range map[string]string{
			"duration_millis":      "INTEGER NOT NULL DEFAULT 0",
			"consecutive_failures": "INTEGER NOT NULL DEFAULT 0",
			"http_status":          "INTEGER NOT NULL DEFAULT 0",
			"last_success":         "INTEGER NOT NULL DEFAULT 0",
		} {
			exists, err := tableHasColumn(db, "source_health", column)
			if err != nil {
				db.Close()
				return nil, fmt.Errorf("migrate schema: %w", err)
			}
			if !exists {
				if _, err := db.Exec("ALTER TABLE source_health ADD COLUMN " + column + " " + definition); err != nil {
					db.Close()
					return nil, fmt.Errorf("migrate schema: %w", err)
				}
			}
		}
		if _, err := db.Exec("UPDATE schema_version SET version = 1"); err != nil {
			db.Close()
			return nil, fmt.Errorf("save schema version: %w", err)
		}
	}
	return store, nil
}

func tableHasColumn(db *sql.DB, table, column string) (bool, error) {
	rows, err := db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, dataType string
		var notNull, primaryKey int
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &dataType, &notNull, &defaultValue, &primaryKey); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) LoadArticles() ([]Article, error) {
	rows, err := s.db.Query(`SELECT title, url, source, feed_url, published, description, category FROM articles ORDER BY published DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var articles []Article
	for rows.Next() {
		var article Article
		var published int64
		if err := rows.Scan(&article.Title, &article.URL, &article.Source, &article.FeedURL, &published, &article.Description, &article.Category); err != nil {
			return nil, err
		}
		article.Published = time.Unix(published, 0)
		articles = append(articles, article)
	}
	return articles, rows.Err()
}

func (s *Store) ReplaceArticles(articles []Article) error {
	transaction, err := s.db.Begin()
	if err != nil {
		return err
	}
	currentKeys := make(map[string]bool, len(articles))
	for _, article := range articles {
		key := canonicalURL(article.URL)
		if key == "" {
			key = article.Source + "\x00" + clean(article.Title)
		}
		currentKeys[key] = true
	}
	existingRows, err := transaction.Query("SELECT dedupe_key FROM articles")
	if err != nil {
		transaction.Rollback()
		return err
	}
	var staleKeys []string
	for existingRows.Next() {
		var key string
		if err := existingRows.Scan(&key); err != nil {
			existingRows.Close()
			transaction.Rollback()
			return err
		}
		if !currentKeys[key] {
			staleKeys = append(staleKeys, key)
		}
	}
	if err := existingRows.Err(); err != nil {
		existingRows.Close()
		transaction.Rollback()
		return err
	}
	existingRows.Close()
	deleteStatement, err := transaction.Prepare("DELETE FROM articles WHERE dedupe_key = ?")
	if err != nil {
		transaction.Rollback()
		return err
	}
	for _, key := range staleKeys {
		if _, err := deleteStatement.Exec(key); err != nil {
			deleteStatement.Close()
			transaction.Rollback()
			return err
		}
	}
	deleteStatement.Close()
	statement, err := transaction.Prepare(`INSERT INTO articles (dedupe_key, title, url, source, feed_url, published, description, category) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(dedupe_key) DO UPDATE SET title=excluded.title, url=excluded.url, source=excluded.source, feed_url=excluded.feed_url, published=excluded.published, description=excluded.description, category=excluded.category`)
	if err != nil {
		transaction.Rollback()
		return err
	}
	defer statement.Close()
	for _, article := range articles {
		key := canonicalURL(article.URL)
		if key == "" {
			key = article.Source + "\x00" + clean(article.Title)
		}
		if _, err := statement.Exec(key, article.Title, article.URL, article.Source, article.FeedURL, article.Published.Unix(), article.Description, article.Category); err != nil {
			transaction.Rollback()
			return err
		}
	}
	return transaction.Commit()
}

func (s *Store) LoadHealth() (map[string]SourceHealth, error) {
	rows, err := s.db.Query(`SELECT url, name, checked, error, duration_millis, consecutive_failures, http_status, last_success FROM source_health`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	health := make(map[string]SourceHealth)
	for rows.Next() {
		var source SourceHealth
		var checked int64
		var lastSuccess int64
		if err := rows.Scan(&source.URL, &source.Name, &checked, &source.Error, &source.DurationMillis, &source.ConsecutiveFailures, &source.HTTPStatus, &lastSuccess); err != nil {
			return nil, err
		}
		source.Checked = time.Unix(checked, 0)
		if lastSuccess != 0 {
			source.LastSuccess = time.Unix(lastSuccess, 0)
		}
		health[source.URL] = source
	}
	return health, rows.Err()
}

func (s *Store) ReplaceHealth(health map[string]SourceHealth) error {
	transaction, err := s.db.Begin()
	if err != nil {
		return err
	}
	statement, err := transaction.Prepare(`INSERT INTO source_health (url, name, checked, error, duration_millis, consecutive_failures, http_status, last_success) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(url) DO UPDATE SET name=excluded.name, checked=excluded.checked, error=excluded.error, duration_millis=excluded.duration_millis, consecutive_failures=excluded.consecutive_failures, http_status=excluded.http_status, last_success=excluded.last_success`)
	if err != nil {
		transaction.Rollback()
		return err
	}
	defer statement.Close()
	for _, source := range health {
		if _, err := statement.Exec(source.URL, source.Name, source.Checked.Unix(), source.Error, source.DurationMillis, source.ConsecutiveFailures, source.HTTPStatus, source.LastSuccess.Unix()); err != nil {
			transaction.Rollback()
			return err
		}
	}
	return transaction.Commit()
}

func (s *Store) LoadValidators() (map[string]httpValidator, error) {
	rows, err := s.db.Query(`SELECT url, etag, last_modified FROM http_validators`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	validators := make(map[string]httpValidator)
	for rows.Next() {
		var url, etag, lastModified string
		if err := rows.Scan(&url, &etag, &lastModified); err != nil {
			return nil, err
		}
		validators[url] = httpValidator{etag: etag, lastModified: lastModified}
	}
	return validators, rows.Err()
}

func (s *Store) ReplaceValidators(validators map[string]httpValidator) error {
	transaction, err := s.db.Begin()
	if err != nil {
		return err
	}
	statement, err := transaction.Prepare(`INSERT INTO http_validators (url, etag, last_modified) VALUES (?, ?, ?) ON CONFLICT(url) DO UPDATE SET etag=excluded.etag, last_modified=excluded.last_modified`)
	if err != nil {
		transaction.Rollback()
		return err
	}
	defer statement.Close()
	for url, validator := range validators {
		if _, err := statement.Exec(url, validator.etag, validator.lastModified); err != nil {
			transaction.Rollback()
			return err
		}
	}
	return transaction.Commit()
}

func (s *Store) PruneSources(allowed map[string]bool) error {
	for _, table := range []string{"source_health", "http_validators"} {
		rows, err := s.db.Query("SELECT url FROM " + table)
		if err != nil {
			return err
		}
		var stale []string
		for rows.Next() {
			var url string
			if err := rows.Scan(&url); err != nil {
				rows.Close()
				return err
			}
			if !allowed[url] {
				stale = append(stale, url)
			}
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		statement, err := s.db.Prepare("DELETE FROM " + table + " WHERE url = ?")
		if err != nil {
			return err
		}
		for _, url := range stale {
			if _, err := statement.Exec(url); err != nil {
				statement.Close()
				return err
			}
		}
		statement.Close()
	}
	return nil
}
