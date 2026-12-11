package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/importer"
)

func main() {
	source := flag.String("source", "", "Path to WordPress wp-content .zip backup or directory")
	sqlPath := flag.String("sql", "", "Optional path to WordPress .sql dump")
	targetDir := flag.String("target", "./migrated-content", "Target staging directory for extracted wp-content")
	oldURL := flag.String("old-url", "", "Original WordPress site URL to rewrite")
	newURL := flag.String("new-url", "http://localhost:8080", "Target GoPress site URL")
	reportOut := flag.String("report", "./migration-report.md", "Output path for Markdown readiness & OCap risk report")
	jsonOut := flag.String("json", "", "Optional output path for JSON report")
	skipDB := flag.Bool("skip-db", false, "Skip connecting to database (file & risk inventory only)")
	flag.Parse()

	if *source == "" && *sqlPath == "" {
		log.Fatal("gopress-migrate: specify at least --source or --sql")
	}

	ctx := context.Background()
	cfg := config.FromEnv()
	var wpdb *db.WPDB
	if !*skipDB {
		var err error
		wpdb, err = db.Open(cfg.DBDriver, cfg.DBDSN, cfg.TablePrefix)
		if err != nil {
			log.Fatalf("gopress-migrate: db connect (%s): %v", cfg.DBDriver, err)
		}
		defer wpdb.Close()
		if cfg.DBDriver == "sqlite" {
			_ = wpdb.InitSQLiteSchema(ctx)
		}
	}

	rep, err := importer.MigrateLocalBackup(ctx, importer.LocalMigrationConfig{
		SourcePath:  *source,
		SQLDumpPath: *sqlPath,
		TargetDir:   *targetDir,
		OldSiteURL:  *oldURL,
		NewSiteURL:  *newURL,
		TablePrefix: cfg.TablePrefix,
		WPDB:        wpdb,
	})
	if err != nil {
		log.Fatalf("gopress-migrate failed: %v", err)
	}

	md := rep.RenderMarkdown()
	if *reportOut != "" {
		_ = os.MkdirAll(filepath.Dir(*reportOut), 0o755)
		if err := os.WriteFile(*reportOut, []byte(md), 0o644); err != nil {
			log.Fatalf("write report: %v", err)
		}
	}
	if *jsonOut != "" {
		raw, _ := rep.ToJSON()
		_ = os.MkdirAll(filepath.Dir(*jsonOut), 0o755)
		_ = os.WriteFile(*jsonOut, raw, 0o644)
	}

	fmt.Printf("GoPress Migration complete in %dms: %d files (%d uploads), %d SQL statements, %d URL rewrites, %d themes, %d plugins.\nReport written to %s\n",
		rep.DurationMs, rep.FilesExtracted, rep.MediaFiles, rep.SQLStatements, rep.URLRewrites, len(rep.Themes), len(rep.Plugins), *reportOut)
}
