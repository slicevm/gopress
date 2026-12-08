package db

import (
	"context"
	"fmt"
	"strings"
)

// InitSQLiteSchema creates the 12 native WordPress tables inside SQLite for fast zero-Docker tests.
func (w *WPDB) InitSQLiteSchema(ctx context.Context) error {
	p := w.prefix
	stmts := []string{
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %soptions (
			option_id INTEGER PRIMARY KEY AUTOINCREMENT,
			option_name TEXT NOT NULL UNIQUE,
			option_value TEXT NOT NULL DEFAULT '',
			autoload TEXT NOT NULL DEFAULT 'yes'
		)`, p),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %susers (
			ID INTEGER PRIMARY KEY AUTOINCREMENT,
			user_login TEXT NOT NULL DEFAULT '',
			user_pass TEXT NOT NULL DEFAULT '',
			user_nicename TEXT NOT NULL DEFAULT '',
			user_email TEXT NOT NULL DEFAULT '',
			user_url TEXT NOT NULL DEFAULT '',
			user_registered TEXT NOT NULL DEFAULT '2026-01-01 00:00:00',
			user_activation_key TEXT NOT NULL DEFAULT '',
			user_status INTEGER NOT NULL DEFAULT 0,
			display_name TEXT NOT NULL DEFAULT ''
		)`, p),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %susermeta (
			umeta_id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL DEFAULT 0,
			meta_key TEXT DEFAULT NULL,
			meta_value TEXT DEFAULT NULL
		)`, p),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %sposts (
			ID INTEGER PRIMARY KEY AUTOINCREMENT,
			post_author INTEGER NOT NULL DEFAULT 0,
			post_date TEXT NOT NULL DEFAULT '2026-01-01 00:00:00',
			post_date_gmt TEXT NOT NULL DEFAULT '2026-01-01 00:00:00',
			post_content TEXT NOT NULL DEFAULT '',
			post_title TEXT NOT NULL DEFAULT '',
			post_excerpt TEXT NOT NULL DEFAULT '',
			post_status TEXT NOT NULL DEFAULT 'publish',
			comment_status TEXT NOT NULL DEFAULT 'open',
			ping_status TEXT NOT NULL DEFAULT 'open',
			post_password TEXT NOT NULL DEFAULT '',
			post_name TEXT NOT NULL DEFAULT '',
			to_ping TEXT NOT NULL DEFAULT '',
			pinged TEXT NOT NULL DEFAULT '',
			post_modified TEXT NOT NULL DEFAULT '2026-01-01 00:00:00',
			post_modified_gmt TEXT NOT NULL DEFAULT '2026-01-01 00:00:00',
			post_content_filtered TEXT NOT NULL DEFAULT '',
			post_parent INTEGER NOT NULL DEFAULT 0,
			guid TEXT NOT NULL DEFAULT '',
			menu_order INTEGER NOT NULL DEFAULT 0,
			post_type TEXT NOT NULL DEFAULT 'post',
			post_mime_type TEXT NOT NULL DEFAULT '',
			comment_count INTEGER NOT NULL DEFAULT 0
		)`, p),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %spostmeta (
			meta_id INTEGER PRIMARY KEY AUTOINCREMENT,
			post_id INTEGER NOT NULL DEFAULT 0,
			meta_key TEXT DEFAULT NULL,
			meta_value TEXT DEFAULT NULL
		)`, p),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %sterms (
			term_id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL DEFAULT '',
			slug TEXT NOT NULL DEFAULT '',
			term_group INTEGER NOT NULL DEFAULT 0
		)`, p),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %sterm_taxonomy (
			term_taxonomy_id INTEGER PRIMARY KEY AUTOINCREMENT,
			term_id INTEGER NOT NULL DEFAULT 0,
			taxonomy TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			parent INTEGER NOT NULL DEFAULT 0,
			count INTEGER NOT NULL DEFAULT 0
		)`, p),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %sterm_relationships (
			object_id INTEGER NOT NULL DEFAULT 0,
			term_taxonomy_id INTEGER NOT NULL DEFAULT 0,
			term_order INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (object_id, term_taxonomy_id)
		)`, p),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %stermmeta (
			meta_id INTEGER PRIMARY KEY AUTOINCREMENT,
			term_id INTEGER NOT NULL DEFAULT 0,
			meta_key TEXT DEFAULT NULL,
			meta_value TEXT DEFAULT NULL
		)`, p),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %scomments (
			comment_ID INTEGER PRIMARY KEY AUTOINCREMENT,
			comment_post_ID INTEGER NOT NULL DEFAULT 0,
			comment_author TEXT NOT NULL DEFAULT '',
			comment_author_email TEXT NOT NULL DEFAULT '',
			comment_author_url TEXT NOT NULL DEFAULT '',
			comment_author_IP TEXT NOT NULL DEFAULT '',
			comment_date TEXT NOT NULL DEFAULT '2026-01-01 00:00:00',
			comment_date_gmt TEXT NOT NULL DEFAULT '2026-01-01 00:00:00',
			comment_content TEXT NOT NULL DEFAULT '',
			comment_karma INTEGER NOT NULL DEFAULT 0,
			comment_approved TEXT NOT NULL DEFAULT '1',
			comment_agent TEXT NOT NULL DEFAULT '',
			comment_type TEXT NOT NULL DEFAULT 'comment',
			comment_parent INTEGER NOT NULL DEFAULT 0,
			user_id INTEGER NOT NULL DEFAULT 0
		)`, p),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %scommentmeta (
			meta_id INTEGER PRIMARY KEY AUTOINCREMENT,
			comment_id INTEGER NOT NULL DEFAULT 0,
			meta_key TEXT DEFAULT NULL,
			meta_value TEXT DEFAULT NULL
		)`, p),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %slinks (
			link_id INTEGER PRIMARY KEY AUTOINCREMENT,
			link_url TEXT NOT NULL DEFAULT '',
			link_name TEXT NOT NULL DEFAULT '',
			link_image TEXT NOT NULL DEFAULT '',
			link_target TEXT NOT NULL DEFAULT '',
			link_description TEXT NOT NULL DEFAULT '',
			link_visible TEXT NOT NULL DEFAULT 'Y',
			link_owner INTEGER NOT NULL DEFAULT 1,
			link_rating INTEGER NOT NULL DEFAULT 0,
			link_updated TEXT NOT NULL DEFAULT '2026-01-01 00:00:00',
			link_rel TEXT NOT NULL DEFAULT '',
			link_notes TEXT NOT NULL DEFAULT '',
			link_rss TEXT NOT NULL DEFAULT ''
		)`, p),
	}

	for _, stmt := range stmts {
		if _, err := w.Exec(ctx, strings.TrimSpace(stmt)); err != nil {
			return fmt.Errorf("db: init sqlite schema: %w", err)
		}
	}
	return nil
}
