package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "modernc.org/sqlite"

	"github.com/gopress/gopress/internal/security"
)

// QueryTrace captures a single SQL query execution for diagnostics and waterfall visualization.
type QueryTrace struct {
	SQL        string        `json:"sql"`
	ArgCount   int           `json:"arg_count"`
	DurationMs float64       `json:"duration_ms"`
	Error      string        `json:"error,omitempty"`
}

// TraceFunc receives query trace notifications.
type TraceFunc func(QueryTrace)

// WPDB mirrors WordPress's $wpdb database abstraction with strict parameterized queries.
type WPDB struct {
	db      *sql.DB
	driver  string // "mysql" or "sqlite"
	prefix  string
	mu      sync.RWMutex
	onTrace TraceFunc
	txs     sync.Map // reqScopeID (string) -> *sql.Tx
}

type txScopeKey struct{}

// WithTxScope binds a request/transaction scope ID to ctx so $wpdb START TRANSACTION/COMMIT/ROLLBACK
// pin all queries in that scope to a single *sql.Tx.
func WithTxScope(ctx context.Context, scopeID string) context.Context {
	if scopeID == "" {
		return ctx
	}
	return context.WithValue(ctx, txScopeKey{}, scopeID)
}

func txScopeFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	s, _ := ctx.Value(txScopeKey{}).(string)
	return s
}

func (w *WPDB) activeTx(ctx context.Context) *sql.Tx {
	scope := txScopeFrom(ctx)
	if scope == "" {
		return nil
	}
	if v, ok := w.txs.Load(scope); ok {
		if tx, ok2 := v.(*sql.Tx); ok2 {
			return tx
		}
	}
	return nil
}

// BeginTxScope starts a real SQL transaction bound to scopeID (no-op if already active).
func (w *WPDB) BeginTxScope(ctx context.Context, scopeID string) error {
	if scopeID == "" {
		return nil
	}
	if _, loaded := w.txs.Load(scopeID); loaded {
		return nil
	}
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	w.txs.Store(scopeID, tx)
	return nil
}

// CommitTxScope commits the active SQL transaction bound to scopeID.
func (w *WPDB) CommitTxScope(scopeID string) error {
	if scopeID == "" {
		return nil
	}
	v, ok := w.txs.LoadAndDelete(scopeID)
	if !ok {
		return nil
	}
	if tx, ok2 := v.(*sql.Tx); ok2 {
		return tx.Commit()
	}
	return nil
}

// RollbackTxScope rolls back any active uncommitted SQL transaction bound to scopeID.
func (w *WPDB) RollbackTxScope(scopeID string) error {
	if scopeID == "" {
		return nil
	}
	v, ok := w.txs.LoadAndDelete(scopeID)
	if !ok {
		return nil
	}
	if tx, ok2 := v.(*sql.Tx); ok2 {
		return tx.Rollback()
	}
	return nil
}

// ServerVersion returns the live MariaDB/MySQL or SQLite version string.
func (w *WPDB) ServerVersion(ctx context.Context) string {
	q := "SELECT VERSION()"
	if w.driver == "sqlite" {
		q = "SELECT sqlite_version()"
	}
	v, err := w.GetVar(ctx, q)
	if err != nil || v == nil {
		return "11.4.0"
	}
	return fmt.Sprint(v)
}

// Open connects to MariaDB/MySQL or SQLite and validates table prefix safety.
func Open(driver, dsn, prefix string) (*WPDB, error) {
	if err := security.ValidateSQLIdentifier(prefix); err != nil {
		return nil, fmt.Errorf("db: invalid table prefix %q: %w", prefix, err)
	}
	sqlDriver := driver
	if driver == "sqlite3" {
		sqlDriver = "sqlite"
	}
	conn, err := sql.Open(sqlDriver, dsn)
	if err != nil {
		return nil, fmt.Errorf("db: open %s: %w", driver, err)
	}
	if sqlDriver == "mysql" {
		conn.SetMaxOpenConns(25)
		conn.SetMaxIdleConns(10)
		conn.SetConnMaxLifetime(5 * time.Minute)
	} else {
		// SQLite works best with serialized writes in-process.
		conn.SetMaxOpenConns(1)
	}
	if err := conn.Ping(); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("db: ping %s: %w", driver, err)
	}
	return &WPDB{db: conn, driver: sqlDriver, prefix: prefix}, nil
}

// Close closes the underlying connection pool.
func (w *WPDB) Close() error { return w.db.Close() }

// Driver returns "mysql" or "sqlite".
func (w *WPDB) Driver() string { return w.driver }

// Prefix returns the configured table prefix (e.g. "wp_").
func (w *WPDB) Prefix() string { return w.prefix }

// RawDB exposes the underlying *sql.DB for advanced migrations/tests.
func (w *WPDB) RawDB() *sql.DB { return w.db }

// SetTracer registers an optional query trace hook.
func (w *WPDB) SetTracer(fn TraceFunc) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onTrace = fn
}

func (w *WPDB) recordTrace(q string, argc int, start time.Time, err error) {
	w.mu.RLock()
	fn := w.onTrace
	w.mu.RUnlock()
	if fn == nil {
		return
	}
	t := QueryTrace{
		SQL:        q,
		ArgCount:   argc,
		DurationMs: float64(time.Since(start).Microseconds()) / 1000.0,
	}
	if err != nil {
		t.Error = err.Error()
	}
	fn(t)
}

// Table safely builds "<prefix><name>" after validating name as a strict SQL identifier.
func (w *WPDB) Table(name string) (string, error) {
	if err := security.ValidateSQLIdentifier(name); err != nil {
		return "", fmt.Errorf("db: invalid table name %q: %w", name, err)
	}
	return w.prefix + name, nil
}

// MustTable returns "<prefix><name>" for known static core table names.
func (w *WPDB) MustTable(name string) string {
	t, err := w.Table(name)
	if err != nil {
		panic(err)
	}
	return t
}

// Prepare safely converts a WordPress $wpdb->prepare() template (%s, %d, %f, %i, %%)
// into a parameterized SQL statement and bound args slice.
// Security: NEVER interpolates user values into SQL strings — always emits `?` placeholders.
func (w *WPDB) Prepare(format string, args ...any) (string, []any, error) {
	var b strings.Builder
	b.Grow(len(format))
	bound := make([]any, 0, len(args))
	argIdx := 0

	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			b.WriteByte(format[i])
			continue
		}
		if i+1 >= len(format) {
			return "", nil, errors.New("db: trailing '%' in prepare template")
		}
		i++
		spec := format[i]
		if spec == '%' {
			b.WriteByte('%')
			continue
		}
		if argIdx >= len(args) {
			return "", nil, fmt.Errorf("db: not enough arguments for placeholder %%%c at offset %d", spec, i)
		}
		val := args[argIdx]
		argIdx++

		switch spec {
		case 's':
			b.WriteByte('?')
			bound = append(bound, fmt.Sprint(val))
		case 'd':
			b.WriteByte('?')
			n, err := toInt64(val)
			if err != nil {
				return "", nil, fmt.Errorf("db: %%d expects integer: %w", err)
			}
			bound = append(bound, n)
		case 'f':
			b.WriteByte('?')
			f, err := toFloat64(val)
			if err != nil {
				return "", nil, fmt.Errorf("db: %%f expects float: %w", err)
			}
			bound = append(bound, f)
		case 'i':
			ident := fmt.Sprint(val)
			if err := security.ValidateSQLIdentifier(ident); err != nil {
				return "", nil, fmt.Errorf("db: %%i invalid identifier %q: %w", ident, err)
			}
			b.WriteByte('`')
			b.WriteString(ident)
			b.WriteByte('`')
		default:
			return "", nil, fmt.Errorf("db: unsupported placeholder %%%c", spec)
		}
	}
	return b.String(), bound, nil
}

var (
	reSQLiteLikeBackslash  = regexp.MustCompile(`(?i)(\bLIKE\s+'(?:[^']|'')*\\[_%\\](?:[^']|'')*')(\s+ESCAPE\b)?`)
	reSQLiteInsertIgnore   = regexp.MustCompile(`(?i)^\s*INSERT\s+IGNORE\s+INTO\b`)
	reSQLiteOnDupKey       = regexp.MustCompile(`(?is)\s+ON\s+DUPLICATE\s+KEY\s+UPDATE\s+.+$`)
	reSQLiteInsertIntoHead = regexp.MustCompile(`(?i)^\s*INSERT\s+INTO\b`)
	reSQLiteForUpdate      = regexp.MustCompile(`(?i)\s+FOR\s+UPDATE(?:\s+SKIP\s+LOCKED|\s+NOWAIT)?|\s+LOCK\s+IN\s+SHARE\s+MODE`)
	reSQLiteUpdateJoin       = regexp.MustCompile(`(?is)^\s*UPDATE\s+(` + "`?" + `[a-zA-Z0-9_]+` + "`?" + `)\s+(?:AS\s+)?([a-zA-Z0-9_]+)\s+(?:INNER\s+)?JOIN\s*\(\s*(SELECT\s+([a-zA-Z0-9_` + "`" + `]+)\s+FROM\s+.+)\s*\)\s+(?:AS\s+)?([a-zA-Z0-9_]+)\s+ON\s+([a-zA-Z0-9_.` + "`" + `]+)\s*=\s*([a-zA-Z0-9_.` + "`" + `]+)\s+SET\s+(.+?)\s*;?\s*$`)
	reSQLiteUpdateOrderLimit = regexp.MustCompile(`(?is)^\s*UPDATE\s+(` + "`?" + `[a-zA-Z0-9_]+` + "`?" + `)\s+SET\s+(.+?)\s+(?:WHERE\s+(.+?)\s+)?((?:ORDER\s+BY\s+.+?\s+)?LIMIT\s+\d+(?:\s*,\s*\d+|\s+OFFSET\s+\d+)?)\s*;?\s*$`)
	reSQLiteDeleteOrderLimit = regexp.MustCompile(`(?is)^\s*DELETE\s+FROM\s+(` + "`?" + `[a-zA-Z0-9_]+` + "`?" + `)\s+(?:WHERE\s+(.+?)\s+)?((?:ORDER\s+BY\s+.+?\s+)?LIMIT\s+\d+(?:\s*,\s*\d+|\s+OFFSET\s+\d+)?)\s*;?\s*$`)
	reSQLiteShowTablesLike = regexp.MustCompile(`(?is)^\s*SHOW\s+(?:FULL\s+)?TABLES\s+LIKE\s+(.+?)\s*;?\s*$`)
	reSQLiteAlterAddIndex  = regexp.MustCompile(`(?is)^\s*ALTER\s+TABLE\s+` + "`?" + `([a-zA-Z0-9_]+)` + "`?" + `\s+ADD\s+(?:(UNIQUE)\s+)?(?:INDEX|KEY)\s+(?:` + "`?" + `([a-zA-Z0-9_]+)` + "`?" + `\s*)?\((.+)\)\s*;?\s*$`)
	reSQLiteIdxPrefixLen   = regexp.MustCompile(`\(\s*\d+\s*\)`)
)

// normalizeSQLForDriver translates standard MySQL/WordPress plugin SQL constructs into ANSI SQLite
// equivalents when running on the embedded SQLite driver (no-op on MariaDB/MySQL).
func (w *WPDB) normalizeSQLForDriver(query string) string {
	if w.driver != "sqlite" {
		return query
	}
	q := query
	if strings.Contains(q, `\`) {
		q = reSQLiteLikeBackslash.ReplaceAllStringFunc(q, func(m string) string {
			if strings.Contains(strings.ToUpper(m), " ESCAPE") {
				return m
			}
			return m + ` ESCAPE '\'`
		})
	}
	up := strings.ToUpper(q)
	trimmedUp := strings.TrimSpace(up)
	if strings.HasPrefix(trimmedUp, "SHOW ") {
		if m := reSQLiteShowTablesLike.FindStringSubmatch(q); m != nil {
			expr := strings.TrimSpace(m[1])
			if !strings.Contains(strings.ToUpper(expr), " ESCAPE") {
				expr += ` ESCAPE '\'`
			}
			if strings.Contains(trimmedUp, "FULL TABLES") {
				return fmt.Sprintf("SELECT name, 'BASE TABLE' AS Table_type FROM sqlite_master WHERE type='table' AND name LIKE %s", expr)
			}
			return fmt.Sprintf("SELECT name FROM sqlite_master WHERE type='table' AND name LIKE %s", expr)
		}
	}
	if strings.HasPrefix(trimmedUp, "ALTER TABLE ") {
		if m := reSQLiteAlterAddIndex.FindStringSubmatch(q); m != nil {
			tbl, uniq, idxName, cols := m[1], strings.ToUpper(m[2]), m[3], m[4]
			cols = reSQLiteIdxPrefixLen.ReplaceAllString(cols, "")
			if idxName == "" {
				idxName = tbl + "_idx"
			}
			if uniq == "UNIQUE" {
				return fmt.Sprintf("CREATE UNIQUE INDEX IF NOT EXISTS `%s_%s` ON `%s` (%s)", tbl, idxName, tbl, cols)
			}
			return fmt.Sprintf("CREATE INDEX IF NOT EXISTS `%s_%s` ON `%s` (%s)", tbl, idxName, tbl, cols)
		}
	}
	if strings.Contains(up, "FOR UPDATE") || strings.Contains(up, "LOCK IN SHARE MODE") {
		q = reSQLiteForUpdate.ReplaceAllString(q, "")
		up = strings.ToUpper(q)
	}
	if strings.Contains(up, "INSERT") && strings.Contains(up, "IGNORE") {
		q = reSQLiteInsertIgnore.ReplaceAllString(q, "INSERT OR IGNORE INTO")
		up = strings.ToUpper(q)
	}
	if strings.Contains(up, "ON DUPLICATE KEY UPDATE") {
		q = reSQLiteOnDupKey.ReplaceAllString(q, "")
		q = reSQLiteInsertIntoHead.ReplaceAllString(q, "INSERT OR REPLACE INTO")
		up = strings.ToUpper(q)
	}
	if strings.HasPrefix(strings.TrimSpace(up), "UPDATE") && strings.Contains(up, " JOIN ") {
		if m := reSQLiteUpdateJoin.FindStringSubmatch(q); m != nil {
			table := m[1]
			alias1 := m[2]
			subquery := m[3]
			selCol := m[4]
			setClause := m[8]
			if alias1 != "" {
				setClause = strings.ReplaceAll(setClause, alias1+".", "")
				setClause = strings.ReplaceAll(setClause, "`"+alias1+"`.", "")
			}
			q = fmt.Sprintf("UPDATE %s SET %s WHERE %s IN (%s)", table, setClause, selCol, subquery)
			up = strings.ToUpper(q)
		}
	}
	// Translate MySQL `UPDATE tbl SET ... [WHERE ...] [ORDER BY ...] LIMIT N` into SQLite rowid subquery
	// (modernc/sqlite does not enable SQLITE_ENABLE_UPDATE_DELETE_LIMIT).
	if strings.HasPrefix(strings.TrimSpace(up), "UPDATE") && strings.Contains(up, " LIMIT ") && !strings.Contains(up, " IN (SELECT ") {
		if m := reSQLiteUpdateOrderLimit.FindStringSubmatch(q); m != nil {
			table, setClause, whereClause, tail := m[1], m[2], strings.TrimSpace(m[3]), m[4]
			if whereClause != "" {
				q = fmt.Sprintf("UPDATE %s SET %s WHERE rowid IN (SELECT rowid FROM %s WHERE %s %s)", table, setClause, table, whereClause, tail)
			} else {
				q = fmt.Sprintf("UPDATE %s SET %s WHERE rowid IN (SELECT rowid FROM %s %s)", table, setClause, table, tail)
			}
		}
	}
	// Translate MySQL `DELETE FROM tbl [WHERE ...] [ORDER BY ...] LIMIT N` into SQLite rowid subquery
	if strings.HasPrefix(strings.TrimSpace(up), "DELETE") && strings.Contains(up, " LIMIT ") && !strings.Contains(up, " IN (SELECT ") {
		if m := reSQLiteDeleteOrderLimit.FindStringSubmatch(q); m != nil {
			table, whereClause, tail := m[1], strings.TrimSpace(m[2]), m[3]
			if whereClause != "" {
				q = fmt.Sprintf("DELETE FROM %s WHERE rowid IN (SELECT rowid FROM %s WHERE %s %s)", table, table, whereClause, tail)
			} else {
				q = fmt.Sprintf("DELETE FROM %s WHERE rowid IN (SELECT rowid FROM %s %s)", table, table, tail)
			}
		}
	}
	return q
}

// GetResults executes a parameterized query and returns all rows as maps.
func (w *WPDB) GetResults(ctx context.Context, query string, args ...any) ([]map[string]any, error) {
	query = w.normalizeSQLForDriver(query)
	start := time.Now()
	var (
		rows *sql.Rows
		err  error
	)
	if tx := w.activeTx(ctx); tx != nil {
		rows, err = tx.QueryContext(ctx, query, args...)
	} else {
		rows, err = w.db.QueryContext(ctx, query, args...)
	}
	w.recordTrace(query, len(args), start, err)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var results []map[string]any
	for rows.Next() {
		raw := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range raw {
			ptrs[i] = &raw[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(cols))
		for i, col := range cols {
			row[col] = normalizeDriverValue(raw[i])
		}
		results = append(results, row)
	}
	return results, rows.Err()
}

// GetRow executes a query and returns the first row or nil if none.
func (w *WPDB) GetRow(ctx context.Context, query string, args ...any) (map[string]any, error) {
	rows, err := w.GetResults(ctx, query, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// GetVar executes a query and returns the first column of the first row.
func (w *WPDB) GetVar(ctx context.Context, query string, args ...any) (any, error) {
	query = w.normalizeSQLForDriver(query)
	start := time.Now()
	var (
		rows *sql.Rows
		err  error
	)
	if tx := w.activeTx(ctx); tx != nil {
		rows, err = tx.QueryContext(ctx, query, args...)
	} else {
		rows, err = w.db.QueryContext(ctx, query, args...)
	}
	w.recordTrace(query, len(args), start, err)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		return nil, rows.Err()
	}
	var val any
	if err := rows.Scan(&val); err != nil {
		return nil, err
	}
	return normalizeDriverValue(val), nil
}

// GetCol executes a query and returns the first column of every row.
func (w *WPDB) GetCol(ctx context.Context, query string, args ...any) ([]any, error) {
	query = w.normalizeSQLForDriver(query)
	start := time.Now()
	var (
		rows *sql.Rows
		err  error
	)
	if tx := w.activeTx(ctx); tx != nil {
		rows, err = tx.QueryContext(ctx, query, args...)
	} else {
		rows, err = w.db.QueryContext(ctx, query, args...)
	}
	w.recordTrace(query, len(args), start, err)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []any
	for rows.Next() {
		var val any
		if err := rows.Scan(&val); err != nil {
			return nil, err
		}
		out = append(out, normalizeDriverValue(val))
	}
	return out, rows.Err()
}

// Exec executes an INSERT/UPDATE/DELETE/DDL statement with bound parameters.
func (w *WPDB) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	query = w.normalizeSQLForDriver(query)
	start := time.Now()
	var (
		res sql.Result
		err error
	)
	if tx := w.activeTx(ctx); tx != nil {
		res, err = tx.ExecContext(ctx, query, args...)
	} else {
		res, err = w.db.ExecContext(ctx, query, args...)
	}
	w.recordTrace(query, len(args), start, err)
	return res, err
}

// Replace safely executes REPLACE INTO for a validated table and column map.
func (w *WPDB) Replace(ctx context.Context, table string, data map[string]any) (int64, int64, error) {
	if err := security.ValidateSQLIdentifier(table); err != nil {
		return 0, 0, err
	}
	if len(data) == 0 {
		return 0, 0, errors.New("db: replace requires at least one column")
	}
	cols := make([]string, 0, len(data))
	placeholders := make([]string, 0, len(data))
	args := make([]any, 0, len(data))
	for col, val := range data {
		if err := security.ValidateSQLIdentifier(col); err != nil {
			return 0, 0, err
		}
		cols = append(cols, "`"+col+"`")
		placeholders = append(placeholders, "?")
		args = append(args, val)
	}
	q := fmt.Sprintf("REPLACE INTO `%s` (%s) VALUES (%s)", table, strings.Join(cols, ", "), strings.Join(placeholders, ", "))
	res, err := w.Exec(ctx, q, args...)
	if err != nil {
		return 0, 0, err
	}
	aff, _ := res.RowsAffected()
	id, _ := res.LastInsertId()
	return aff, id, nil
}

// Insert safely inserts a map of column->value into a validated table name.
func (w *WPDB) Insert(ctx context.Context, table string, data map[string]any) (int64, error) {
	if err := security.ValidateSQLIdentifier(table); err != nil {
		return 0, err
	}
	if len(data) == 0 {
		return 0, errors.New("db: insert requires at least one column")
	}
	cols := make([]string, 0, len(data))
	placeholders := make([]string, 0, len(data))
	args := make([]any, 0, len(data))
	for col, val := range data {
		if err := security.ValidateSQLIdentifier(col); err != nil {
			return 0, err
		}
		cols = append(cols, "`"+col+"`")
		placeholders = append(placeholders, "?")
		args = append(args, val)
	}
	q := fmt.Sprintf("INSERT INTO `%s` (%s) VALUES (%s)", table, strings.Join(cols, ", "), strings.Join(placeholders, ", "))
	res, err := w.Exec(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// Update safely updates validated columns in table matching validated where clauses.
func (w *WPDB) Update(ctx context.Context, table string, data map[string]any, where map[string]any) (int64, error) {
	if err := security.ValidateSQLIdentifier(table); err != nil {
		return 0, err
	}
	if len(data) == 0 || len(where) == 0 {
		return 0, errors.New("db: update requires non-empty data and where clauses")
	}
	sets := make([]string, 0, len(data))
	args := make([]any, 0, len(data)+len(where))
	for col, val := range data {
		if err := security.ValidateSQLIdentifier(col); err != nil {
			return 0, err
		}
		sets = append(sets, "`"+col+"` = ?")
		args = append(args, val)
	}
	conds := make([]string, 0, len(where))
	for col, val := range where {
		if err := security.ValidateSQLIdentifier(col); err != nil {
			return 0, err
		}
		conds = append(conds, "`"+col+"` = ?")
		args = append(args, val)
	}
	q := fmt.Sprintf("UPDATE `%s` SET %s WHERE %s", table, strings.Join(sets, ", "), strings.Join(conds, " AND "))
	res, err := w.Exec(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Delete safely deletes rows matching validated where clauses.
func (w *WPDB) Delete(ctx context.Context, table string, where map[string]any) (int64, error) {
	if err := security.ValidateSQLIdentifier(table); err != nil {
		return 0, err
	}
	if len(where) == 0 {
		return 0, errors.New("db: delete requires non-empty where clause")
	}
	conds := make([]string, 0, len(where))
	args := make([]any, 0, len(where))
	for col, val := range where {
		if err := security.ValidateSQLIdentifier(col); err != nil {
			return 0, err
		}
		conds = append(conds, "`"+col+"` = ?")
		args = append(args, val)
	}
	q := fmt.Sprintf("DELETE FROM `%s` WHERE %s", table, strings.Join(conds, " AND "))
	res, err := w.Exec(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func normalizeDriverValue(v any) any {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case time.Time:
		return x.Format("2006-01-02 15:04:05")
	default:
		return x
	}
}

func toInt64(v any) (int64, error) {
	switch x := v.(type) {
	case int:
		return int64(x), nil
	case int64:
		return x, nil
	case int32:
		return int64(x), nil
	case uint64:
		return int64(x), nil
	case float64:
		return int64(x), nil
	case string:
		return strconv.ParseInt(strings.TrimSpace(x), 10, 64)
	case bool:
		if x {
			return 1, nil
		}
		return 0, nil
	default:
		return strconv.ParseInt(fmt.Sprint(v), 10, 64)
	}
}

func toFloat64(v any) (float64, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case float32:
		return float64(x), nil
	case int:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case string:
		return strconv.ParseFloat(strings.TrimSpace(x), 64)
	default:
		return strconv.ParseFloat(fmt.Sprint(v), 64)
	}
}
