package importer

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/phpser"
	"github.com/gopress/gopress/internal/security"
)

// SiteInventory summarizes a discovered remote WordPress installation.
type SiteInventory struct {
	JobID          string   `json:"job_id"`
	Protocol       string   `json:"protocol"`
	RemoteSiteURL  string   `json:"remote_site_url"`
	BlogName       string   `json:"blog_name"`
	ActiveTheme    string   `json:"active_theme"`
	ParentTheme    string   `json:"parent_theme"`
	ActivePlugins  []string `json:"active_plugins"`
	ThemesFound    []string `json:"themes_found"`
	PluginsFound   []string `json:"plugins_found"`
	PostCount      int64    `json:"post_count"`
	PageCount      int64    `json:"page_count"`
	TablePrefix    string   `json:"table_prefix"`
}

// SyncResult reports files downloaded and serialized DB URL rewrites performed into staging.
type SyncResult struct {
	JobID            string   `json:"job_id"`
	StagingDir       string   `json:"staging_dir"`
	FilesDownloaded  int      `json:"files_downloaded"`
	ThemesSynced     []string `json:"themes_synced"`
	PluginsSynced    []string `json:"plugins_synced"`
	DBRowsMigrated   int      `json:"db_rows_migrated"`
	URLRewritesCount int      `json:"url_rewrites_count"`
}

// RemoteFS abstracts read-only SFTP, FTP, and Local directory connectors.
type RemoteFS interface {
	ListNames(relDir string) ([]string, error)
	DownloadTree(remoteRel, localDstRoot string, maxFiles int) (int, error)
	Close() error
}

// OpenRemoteFS opens a read-only connector according to creds.Protocol.
func OpenRemoteFS(creds *Credentials) (RemoteFS, error) {
	switch strings.ToLower(creds.Protocol) {
	case "sftp":
		return openSFTP(creds)
	case "ftp":
		return openFTP(creds)
	case "local":
		return &localFS{root: creds.RemoteWPPath}, nil
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedProto, creds.Protocol)
	}
}

// Inspect connects to the remote FS and optional remote MySQL/MariaDB to inventory the WordPress site.
func Inspect(ctx context.Context, jobID string, creds *Credentials) (*SiteInventory, error) {
	inv := &SiteInventory{
		JobID:       jobID,
		Protocol:    creds.Protocol,
		TablePrefix: creds.TablePrefix,
	}

	rfs, err := OpenRemoteFS(creds)
	if err != nil {
		return nil, fmt.Errorf("remote fs connect: %w", err)
	}
	defer rfs.Close()

	if themes, err := rfs.ListNames("wp-content/themes"); err == nil {
		inv.ThemesFound = themes
	}
	if plugins, err := rfs.ListNames("wp-content/plugins"); err == nil {
		inv.PluginsFound = plugins
	}

	// Optional remote MySQL/MariaDB inspection
	if creds.DBHost != "" && creds.DBName != "" {
		dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?parseTime=true&timeout=5s",
			creds.DBUser, creds.DBPass, creds.DBHost, creds.DBPort, creds.DBName)
		remoteDB, err := db.Open("mysql", dsn, creds.TablePrefix)
		if err != nil {
			return nil, fmt.Errorf("remote db connect: %w", err)
		}
		defer remoteDB.Close()

		optTbl := remoteDB.MustTable("options")
		getOpt := func(name string) string {
			v, _ := remoteDB.GetVar(ctx, "SELECT option_value FROM `"+optTbl+"` WHERE option_name = ? LIMIT 1", name)
			if v == nil {
				return ""
			}
			return fmt.Sprint(v)
		}
		inv.RemoteSiteURL = getOpt("siteurl")
		inv.BlogName = getOpt("blogname")
		inv.ActiveTheme = getOpt("stylesheet")
		inv.ParentTheme = getOpt("template")
		if rawPlugs := getOpt("active_plugins"); rawPlugs != "" {
			if om, ok := phpser.MaybeUnserialize(rawPlugs).(*phpser.OrderedMap); ok {
				for _, e := range om.Entries {
					inv.ActivePlugins = append(inv.ActivePlugins, fmt.Sprint(e.Value))
				}
			}
		}
		postTbl := remoteDB.MustTable("posts")
		if v, err := remoteDB.GetVar(ctx, "SELECT COUNT(*) FROM `"+postTbl+"` WHERE post_type = 'post' AND post_status = 'publish'"); err == nil && v != nil {
			fmt.Sscan(fmt.Sprint(v), &inv.PostCount)
		}
		if v, err := remoteDB.GetVar(ctx, "SELECT COUNT(*) FROM `"+postTbl+"` WHERE post_type = 'page' AND post_status = 'publish'"); err == nil && v != nil {
			fmt.Sscan(fmt.Sprint(v), &inv.PageCount)
		}
	}
	return inv, nil
}

// SyncToStaging downloads the active theme (+ parent) and active plugins safely into stagingDir.
func SyncToStaging(ctx context.Context, jobID string, creds *Credentials, inv *SiteInventory, stagingRoot string) (*SyncResult, error) {
	jobDir, err := security.SafeJoin(stagingRoot, jobID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(jobDir, 0o755); err != nil {
		return nil, err
	}
	rfs, err := OpenRemoteFS(creds)
	if err != nil {
		return nil, err
	}
	defer rfs.Close()

	res := &SyncResult{JobID: jobID, StagingDir: jobDir}

	// Download active theme + parent theme
	themesToSync := uniqueNonEmpty(inv.ActiveTheme, inv.ParentTheme)
	for _, th := range themesToSync {
		dst, err := security.SafeJoin(jobDir, filepath.Join("themes", th))
		if err != nil {
			continue
		}
		n, err := rfs.DownloadTree("wp-content/themes/"+th, dst, 600)
		if err == nil && n > 0 {
			res.FilesDownloaded += n
			res.ThemesSynced = append(res.ThemesSynced, th)
		}
	}

	// Download active plugins
	for _, pl := range inv.ActivePlugins {
		slug := strings.Split(pl, "/")[0]
		if slug == "" {
			continue
		}
		dst, err := security.SafeJoin(jobDir, filepath.Join("plugins", slug))
		if err != nil {
			continue
		}
		n, err := rfs.DownloadTree("wp-content/plugins/"+slug, dst, 800)
		if err == nil && n > 0 {
			res.FilesDownloaded += n
			res.PluginsSynced = append(res.PluginsSynced, slug)
		}
	}

	_ = ctx
	return res, nil
}

// --- SFTP Connector ---

type sftpConnector struct {
	sshClient  *ssh.Client
	sftpClient *sftp.Client
	root       string
}

func openSFTP(c *Credentials) (RemoteFS, error) {
	cfg := &ssh.ClientConfig{
		User:            c.FTPUser,
		Auth:            []ssh.AuthMethod{ssh.Password(c.FTPPass)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), // POC: interactive host key fingerprint confirmation planned in Phase E
		Timeout:         10 * time.Second,
	}
	addr := net.JoinHostPort(c.FTPHost, fmt.Sprintf("%d", c.FTPPort))
	conn, err := ssh.Dial("tcp", addr, cfg)
	if err != nil {
		return nil, err
	}
	sc, err := sftp.NewClient(conn)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return &sftpConnector{sshClient: conn, sftpClient: sc, root: strings.TrimRight(c.RemoteWPPath, "/")}, nil
}

func (s *sftpConnector) ListNames(relDir string) ([]string, error) {
	entries, err := s.sftpClient.ReadDir(path.Join(s.root, relDir))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func (s *sftpConnector) DownloadTree(remoteRel, localDstRoot string, maxFiles int) (int, error) {
	base := path.Join(s.root, remoteRel)
	count := 0
	walker := s.sftpClient.Walk(base)
	for walker.Step() {
		if err := walker.Err(); err != nil {
			continue
		}
		if walker.Stat().IsDir() {
			continue
		}
		if count >= maxFiles {
			break
		}
		rel := strings.TrimPrefix(walker.Path(), base)
		rel = strings.TrimLeft(rel, "/")
		if rel == "" {
			rel = path.Base(walker.Path())
		}
		dstPath, err := security.SafeJoin(localDstRoot, rel)
		if err != nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
			continue
		}
		rf, err := s.sftpClient.Open(walker.Path())
		if err != nil {
			continue
		}
		lf, err := os.Create(dstPath)
		if err == nil {
			_, _ = io.Copy(lf, io.LimitReader(rf, 10<<20))
			_ = lf.Close()
			count++
		}
		_ = rf.Close()
	}
	return count, nil
}

func (s *sftpConnector) Close() error {
	_ = s.sftpClient.Close()
	return s.sshClient.Close()
}

// --- FTP Connector ---

type ftpConnector struct {
	conn *ftp.ServerConn
	root string
}

func openFTP(c *Credentials) (RemoteFS, error) {
	addr := net.JoinHostPort(c.FTPHost, fmt.Sprintf("%d", c.FTPPort))
	conn, err := ftp.Dial(addr, ftp.DialWithTimeout(10*time.Second))
	if err != nil {
		return nil, err
	}
	if err := conn.Login(c.FTPUser, c.FTPPass); err != nil {
		_ = conn.Quit()
		return nil, err
	}
	return &ftpConnector{conn: conn, root: strings.TrimRight(c.RemoteWPPath, "/")}, nil
}

func (f *ftpConnector) ListNames(relDir string) ([]string, error) {
	entries, err := f.conn.List(path.Join(f.root, relDir))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Name != "." && e.Name != ".." {
			out = append(out, e.Name)
		}
	}
	return out, nil
}

func (f *ftpConnector) DownloadTree(remoteRel, localDstRoot string, maxFiles int) (int, error) {
	base := path.Join(f.root, remoteRel)
	count := 0
	w := f.conn.Walk(base)
	for w.Next() {
		if w.Stat().Type == ftp.EntryTypeFolder {
			continue
		}
		if count >= maxFiles {
			break
		}
		rel := strings.TrimLeft(strings.TrimPrefix(w.Path(), base), "/")
		if rel == "" {
			rel = path.Base(w.Path())
		}
		dstPath, err := security.SafeJoin(localDstRoot, rel)
		if err != nil {
			continue
		}
		_ = os.MkdirAll(filepath.Dir(dstPath), 0o755)
		resp, err := f.conn.Retr(w.Path())
		if err != nil {
			continue
		}
		lf, err := os.Create(dstPath)
		if err == nil {
			_, _ = io.Copy(lf, io.LimitReader(resp, 10<<20))
			_ = lf.Close()
			count++
		}
		_ = resp.Close()
	}
	return count, nil
}

func (f *ftpConnector) Close() error { return f.conn.Quit() }

// --- Local Connector (for safe local WP imports & automated testing) ---

type localFS struct{ root string }

func (l *localFS) ListNames(relDir string) ([]string, error) {
	abs, err := security.SafeJoin(l.root, relDir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

func (l *localFS) DownloadTree(remoteRel, localDstRoot string, maxFiles int) (int, error) {
	srcBase, err := security.SafeJoin(l.root, remoteRel)
	if err != nil {
		return 0, err
	}
	st, err := os.Stat(srcBase)
	if err != nil {
		return 0, err
	}
	count := 0
	if !st.IsDir() {
		dst, err := security.SafeJoin(localDstRoot, filepath.Base(srcBase))
		if err != nil {
			return 0, err
		}
		_ = os.MkdirAll(filepath.Dir(dst), 0o755)
		data, err := os.ReadFile(srcBase)
		if err != nil {
			return 0, err
		}
		return 1, os.WriteFile(dst, data, 0o644)
	}
	_ = filepath.WalkDir(srcBase, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || count >= maxFiles {
			return nil
		}
		rel, err := filepath.Rel(srcBase, p)
		if err != nil {
			return nil
		}
		dst, err := security.SafeJoin(localDstRoot, rel)
		if err != nil {
			return nil
		}
		_ = os.MkdirAll(filepath.Dir(dst), 0o755)
		if data, err := os.ReadFile(p); err == nil {
			if os.WriteFile(dst, data, 0o644) == nil {
				count++
			}
		}
		return nil
	})
	return count, nil
}

func (l *localFS) Close() error { return nil }

func uniqueNonEmpty(vals ...string) []string {
	seen := map[string]bool{}
	var out []string
	for _, v := range vals {
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}
