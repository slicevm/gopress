package db

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"github.com/gopress/gopress/internal/security"
)

var (
	reCreateTable = regexp.MustCompile(`(?is)^\s*CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?` + "`?" + `([a-zA-Z0-9_]+)` + "`?" + `\s*\((.*)\)\s*(.*)$`)
	reColDef      = regexp.MustCompile(`(?is)^` + "`?" + `([a-zA-Z0-9_]+)` + "`?" + `\s+(.+)$`)
	reTableKey    = regexp.MustCompile(`(?is)^(PRIMARY\s+KEY|UNIQUE\s+(?:KEY|INDEX)|FULLTEXT\s+(?:KEY|INDEX)|SPATIAL\s+(?:KEY|INDEX)|KEY|INDEX|CONSTRAINT|FOREIGN\s+KEY)\b`)
	reSQLiteOpts  = regexp.MustCompile(`(?is)\b(?:UNSIGNED|AUTO_INCREMENT|ON\s+UPDATE\s+CURRENT_TIMESTAMP(?:\(\d*\))?|CHARACTER\s+SET\s+[a-zA-Z0-9_]+|COLLATE\s+[a-zA-Z0-9_]+|COMMENT\s+'(?:[^'\\]|\\.)*')`)
	reSQLiteInt   = regexp.MustCompile(`(?is)\b(?:TINYINT|SMALLINT|MEDIUMINT|INT|INTEGER|BIGINT)(?:\s*\(\d+\))?`)
	reSQLiteKey   = regexp.MustCompile(`(?is)^(UNIQUE\s+)?(?:KEY|INDEX)\s+` + "`?" + `([a-zA-Z0-9_]+)` + "`?" + `\s*\(([^)]+)\)`)
)

// DBDelta mirrors WordPress's wp-admin/includes/upgrade.php dbDelta() schema installer/migrator.
// It splits multi-statement DDL strings, creates missing tables, and adds missing columns to existing tables.
func (w *WPDB) DBDelta(ctx context.Context, queries []string, execute bool) (map[string]string, error) {
	messages := make(map[string]string)
	var stmts []string
	for _, raw := range queries {
		for _, s := range splitSQLStatements(raw) {
			s = strings.TrimSpace(s)
			if s != "" {
				stmts = append(stmts, s)
			}
		}
	}

	// Match WordPress wpdb::set_sql_mode() compatibility: pin a single MySQL/MariaDB conn with sql_mode=''
	// so legacy WordPress/plugin DDL (e.g. DEFAULT '0000-00-00 00:00:00') executes cleanly.
	var mysqlConn *sql.Conn
	if execute && w.driver == "mysql" {
		if c, err := w.db.Conn(ctx); err == nil {
			mysqlConn = c
			defer mysqlConn.Close()
			_, _ = mysqlConn.ExecContext(ctx, "SET SESSION sql_mode = ''")
		}
	}
	execDDL := func(q string) error {
		if mysqlConn != nil {
			_, err := mysqlConn.ExecContext(ctx, q)
			return err
		}
		_, err := w.Exec(ctx, q)
		return err
	}

	for _, stmt := range stmts {
		m := reCreateTable.FindStringSubmatch(stmt)
		if m == nil {
			// Non-CREATE TABLE statement (e.g., ALTER TABLE, CREATE INDEX, INSERT)
			if execute {
				if err := execDDL(stmt); err != nil {
					messages[stmt[:min(len(stmt), 40)]] = "error: " + err.Error()
				} else {
					messages[stmt[:min(len(stmt), 40)]] = "executed"
				}
			}
			continue
		}

		table := m[1]
		body := m[2]
		if err := security.ValidateSQLIdentifier(table); err != nil {
			messages[table] = "error: invalid table " + err.Error()
			continue
		}

		exists, err := w.tableExists(ctx, table)
		if err != nil {
			messages[table] = "error: check table " + err.Error()
			continue
		}

		if !exists {
			if execute {
				if w.driver == "sqlite" {
					if err := w.execCreateTableSQLite(ctx, table, body); err != nil {
						messages[table] = "error: " + err.Error()
						continue
					}
				} else {
					createSQL := stmt
					if !strings.Contains(strings.ToUpper(createSQL[:min(len(createSQL), 40)]), "IF NOT EXISTS") {
						createSQL = regexp.MustCompile(`(?i)^\s*CREATE\s+TABLE\s+`).ReplaceAllString(createSQL, "CREATE TABLE IF NOT EXISTS ")
					}
					if err := execDDL(createSQL); err != nil {
						messages[table] = "error: " + err.Error()
						continue
					}
				}
			}
			messages[table] = "Created table " + table
			continue
		}

		// Table exists: inspect live columns and ADD any missing columns
		existingCols, err := w.tableColumns(ctx, table)
		if err != nil {
			return messages, fmt.Errorf("dbDelta: describe %s: %w", table, err)
		}
		for _, part := range splitTopLevelCommas(body) {
			part = strings.TrimSpace(part)
			if part == "" || reTableKey.MatchString(part) {
				continue
			}
			cm := reColDef.FindStringSubmatch(part)
			if cm == nil {
				continue
			}
			colName := cm[1]
			if existingCols[strings.ToLower(colName)] {
				continue
			}
			if err := security.ValidateSQLIdentifier(colName); err != nil {
				continue
			}
			if execute {
				colDef := part
				if w.driver == "sqlite" {
					colDef = translateColumnForSQLite(colDef)
				}
				alterSQL := fmt.Sprintf("ALTER TABLE `%s` ADD COLUMN %s", table, colDef)
				if _, err := w.Exec(ctx, alterSQL); err != nil {
					messages[table+"."+colName] = "alter warning: " + err.Error()
					continue
				}
			}
			messages[table+"."+colName] = fmt.Sprintf("Added column %s.%s", table, colName)
		}
	}

	return messages, nil
}

func (w *WPDB) tableExists(ctx context.Context, table string) (bool, error) {
	if w.driver == "sqlite" {
		v, err := w.GetVar(ctx, "SELECT name FROM sqlite_master WHERE type='table' AND name = ?", table)
		return v != nil && fmt.Sprint(v) == table, err
	}
	v, err := w.GetVar(ctx, "SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?", table)
	return v != nil && strings.EqualFold(fmt.Sprint(v), table), err
}

func (w *WPDB) tableColumns(ctx context.Context, table string) (map[string]bool, error) {
	cols := make(map[string]bool)
	if w.driver == "sqlite" {
		rows, err := w.GetResults(ctx, fmt.Sprintf("PRAGMA table_info(`%s`)", table))
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if n, ok := r["name"]; ok {
				cols[strings.ToLower(fmt.Sprint(n))] = true
			}
		}
		return cols, nil
	}
	rows, err := w.GetResults(ctx, fmt.Sprintf("DESCRIBE `%s`", table))
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		if f, ok := r["Field"]; ok {
			cols[strings.ToLower(fmt.Sprint(f))] = true
		}
	}
	return cols, nil
}

func (w *WPDB) execCreateTableSQLite(ctx context.Context, table, body string) error {
	var colDefs []string
	var indexStmts []string
	var primaryKeyCols []string

	// First pass: find PRIMARY KEY (...) if declared as a separate table constraint
	parts := splitTopLevelCommas(body)
	for _, part := range parts {
		p := strings.TrimSpace(part)
		up := strings.ToUpper(p)
		if strings.HasPrefix(up, "PRIMARY KEY") {
			if l := strings.IndexByte(p, '('); l >= 0 {
				if r := strings.LastIndexByte(p, ')'); r > l {
					for _, c := range strings.Split(p[l+1:r], ",") {
						c = strings.Trim(strings.TrimSpace(c), "`")
						if idx := strings.IndexByte(c, '('); idx > 0 {
							c = c[:idx]
						}
						if c != "" {
							primaryKeyCols = append(primaryKeyCols, strings.ToLower(c))
						}
					}
				}
			}
		}
	}

	singleAutoIncPK := ""
	if len(primaryKeyCols) == 1 {
		singleAutoIncPK = primaryKeyCols[0]
	}

	for _, part := range parts {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		if reTableKey.MatchString(p) {
			up := strings.ToUpper(p)
			if strings.HasPrefix(up, "PRIMARY KEY") {
				if singleAutoIncPK != "" {
					// Check if we already inline-promoted it to INTEGER PRIMARY KEY AUTOINCREMENT
					alreadyInlined := false
					for _, cd := range colDefs {
						if strings.Contains(strings.ToUpper(cd), "PRIMARY KEY") {
							alreadyInlined = true
							break
						}
					}
					if alreadyInlined {
						continue
					}
				}
				// Strip MySQL prefix lengths like col(191) from PRIMARY KEY
				cleanPK := regexp.MustCompile(`(\w+)\(\d+\)`).ReplaceAllString(p, "$1")
				colDefs = append(colDefs, cleanPK)
				continue
			}
			if km := reSQLiteKey.FindStringSubmatch(p); km != nil {
				uniq := ""
				if strings.TrimSpace(km[1]) != "" {
					uniq = "UNIQUE "
				}
				idxName := table + "_" + km[2]
				idxCols := regexp.MustCompile(`(\w+)\(\d+\)`).ReplaceAllString(km[3], "$1")
				indexStmts = append(indexStmts, fmt.Sprintf("CREATE %sINDEX IF NOT EXISTS `%s` ON `%s` (%s)", uniq, idxName, table, idxCols))
			}
			continue
		}

		cm := reColDef.FindStringSubmatch(p)
		upP := strings.ToUpper(p)
		if cm != nil && strings.Contains(upP, "AUTO_INCREMENT") &&
			((singleAutoIncPK != "" && strings.EqualFold(cm[1], singleAutoIncPK)) || strings.Contains(upP, "PRIMARY KEY")) {
			colDefs = append(colDefs, fmt.Sprintf("`%s` INTEGER PRIMARY KEY AUTOINCREMENT", cm[1]))
			continue
		}
		colDefs = append(colDefs, translateColumnForSQLite(p))
	}

	createSQL := fmt.Sprintf("CREATE TABLE IF NOT EXISTS `%s` (%s)", table, strings.Join(colDefs, ", "))
	if _, err := w.Exec(ctx, createSQL); err != nil {
		return err
	}
	for _, idxSQL := range indexStmts {
		_, _ = w.Exec(ctx, idxSQL)
	}
	return nil
}

func translateColumnForSQLite(colDef string) string {
	s := reSQLiteOpts.ReplaceAllString(colDef, "")
	s = reSQLiteInt.ReplaceAllString(s, "INTEGER")
	s = regexp.MustCompile(`(?is)\b(?:LONGTEXT|MEDIUMTEXT|TINYTEXT|ENUM\([^)]+\)|SET\([^)]+\))`).ReplaceAllString(s, "TEXT")
	s = regexp.MustCompile(`(?is)\b(?:LONGBLOB|MEDIUMBLOB|TINYBLOB|VARBINARY\(\d+\)|BINARY\(\d+\))`).ReplaceAllString(s, "BLOB")
	s = regexp.MustCompile(`(?is)\bDOUBLE\b`).ReplaceAllString(s, "REAL")
	s = regexp.MustCompile(`\s+`).ReplaceAllString(strings.TrimSpace(s), " ")
	return s
}

func splitSQLStatements(sqlStr string) []string {
	var out []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	inBacktick := false
	escaped := false

	for i := 0; i < len(sqlStr); i++ {
		ch := sqlStr[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && (inSingle || inDouble) {
			cur.WriteByte(ch)
			escaped = true
			continue
		}
		switch ch {
		case '\'':
			if !inDouble && !inBacktick {
				inSingle = !inSingle
			}
			cur.WriteByte(ch)
		case '"':
			if !inSingle && !inBacktick {
				inDouble = !inDouble
			}
			cur.WriteByte(ch)
		case '`':
			if !inSingle && !inDouble {
				inBacktick = !inBacktick
			}
			cur.WriteByte(ch)
		case ';':
			if !inSingle && !inDouble && !inBacktick {
				if s := strings.TrimSpace(cur.String()); s != "" {
					out = append(out, s)
				}
				cur.Reset()
				continue
			}
			cur.WriteByte(ch)
		default:
			cur.WriteByte(ch)
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}

func splitTopLevelCommas(body string) []string {
	var out []string
	var cur strings.Builder
	depth := 0
	inSingle := false
	inDouble := false
	inBacktick := false
	escaped := false

	for i := 0; i < len(body); i++ {
		ch := body[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' && (inSingle || inDouble) {
			cur.WriteByte(ch)
			escaped = true
			continue
		}
		switch ch {
		case '\'':
			if !inDouble && !inBacktick {
				inSingle = !inSingle
			}
			cur.WriteByte(ch)
		case '"':
			if !inSingle && !inBacktick {
				inDouble = !inDouble
			}
			cur.WriteByte(ch)
		case '`':
			if !inSingle && !inDouble {
				inBacktick = !inBacktick
			}
			cur.WriteByte(ch)
		case '(':
			if !inSingle && !inDouble && !inBacktick {
				depth++
			}
			cur.WriteByte(ch)
		case ')':
			if !inSingle && !inDouble && !inBacktick && depth > 0 {
				depth--
			}
			cur.WriteByte(ch)
		case ',':
			if depth == 0 && !inSingle && !inDouble && !inBacktick {
				out = append(out, cur.String())
				cur.Reset()
				continue
			}
			cur.WriteByte(ch)
		default:
			cur.WriteByte(ch)
		}
	}
	if s := strings.TrimSpace(cur.String()); s != "" {
		out = append(out, s)
	}
	return out
}
