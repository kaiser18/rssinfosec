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
			error TEXT NOT NULL
		);`); err != nil {
		db.Close()
		return nil, fmt.Errorf("create store schema: %w", err)
	}
	return store, nil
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
	if _, err := transaction.Exec("DELETE FROM articles"); err != nil {
		transaction.Rollback()
		return err
	}
	statement, err := transaction.Prepare(`INSERT INTO articles (dedupe_key, title, url, source, feed_url, published, description, category) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`)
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
	rows, err := s.db.Query(`SELECT url, name, checked, error FROM source_health`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	health := make(map[string]SourceHealth)
	for rows.Next() {
		var source SourceHealth
		var checked int64
		if err := rows.Scan(&source.URL, &source.Name, &checked, &source.Error); err != nil {
			return nil, err
		}
		source.Checked = time.Unix(checked, 0)
		health[source.URL] = source
	}
	return health, rows.Err()
}

func (s *Store) ReplaceHealth(health map[string]SourceHealth) error {
	transaction, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err := transaction.Exec("DELETE FROM source_health"); err != nil {
		transaction.Rollback()
		return err
	}
	statement, err := transaction.Prepare(`INSERT INTO source_health (url, name, checked, error) VALUES (?, ?, ?, ?)`)
	if err != nil {
		transaction.Rollback()
		return err
	}
	defer statement.Close()
	for _, source := range health {
		if _, err := statement.Exec(source.URL, source.Name, source.Checked.Unix(), source.Error); err != nil {
			transaction.Rollback()
			return err
		}
	}
	return transaction.Commit()
}
