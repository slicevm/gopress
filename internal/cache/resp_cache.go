package cache

import (
	"bufio"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// RESPConfig configures a connection to any RESP-compatible server (Valkey, Redis, Dragonfly, KeyDB, Garnet).
type RESPConfig struct {
	URL         string // e.g. valkey://127.0.0.1:6379/0, redis://:pass@host:6379/0, valkeys://...
	KeyPrefix   string // e.g. "gopress:"
	PoolSize    int
	DialTimeout time.Duration
	IOTimeout   time.Duration
}

type respConn struct {
	netConn net.Conn
	r       *bufio.Reader
	w       *bufio.Writer
}

func (c *respConn) close() {
	if c != nil && c.netConn != nil {
		_ = c.netConn.Close()
	}
}

// RESPCache implements ObjectCache over standard RESP2, compatible with Valkey, Redis, Dragonfly, KeyDB, and Garnet.
type RESPCache struct {
	addr        string
	username    string
	password    string
	db          int
	useTLS      bool
	serverName  string
	prefix      string
	dialTimeout time.Duration
	ioTimeout   time.Duration
	backendName string

	pool chan *respConn
	mu   sync.RWMutex

	hits   atomic.Int64
	misses atomic.Int64
	sets   atomic.Int64
}

// NewRESPCache parses a valkey://, valkeys://, redis://, or rediss:// URL, connects, and PINGs the server.
func NewRESPCache(cfg RESPConfig) (*RESPCache, error) {
	rawURL := strings.TrimSpace(cfg.URL)
	if rawURL == "" {
		return nil, errors.New("cache: empty RESP server URL")
	}
	if !strings.Contains(rawURL, "://") {
		rawURL = "valkey://" + rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("cache: invalid URL %q: %w", cfg.URL, err)
	}
	scheme := strings.ToLower(u.Scheme)
	useTLS := scheme == "rediss" || scheme == "valkeys"
	if scheme != "redis" && scheme != "rediss" && scheme != "valkey" && scheme != "valkeys" {
		return nil, fmt.Errorf("cache: unsupported scheme %q (expected valkey://, valkeys://, redis://, or rediss://)", scheme)
	}

	host := u.Hostname()
	if host == "" {
		host = "127.0.0.1"
	}
	port := u.Port()
	if port == "" {
		port = "6379"
	}
	dbIdx := 0
	if p := strings.TrimPrefix(u.Path, "/"); p != "" {
		if n, err := strconv.Atoi(p); err == nil && n >= 0 {
			dbIdx = n
		}
	}
	var user, pass string
	if u.User != nil {
		user = u.User.Username()
		pass, _ = u.User.Password()
	}

	poolSize := cfg.PoolSize
	if poolSize <= 0 {
		poolSize = 16
	}
	dialTO := cfg.DialTimeout
	if dialTO <= 0 {
		dialTO = 3 * time.Second
	}
	ioTO := cfg.IOTimeout
	if ioTO <= 0 {
		ioTO = 2 * time.Second
	}
	prefix := cfg.KeyPrefix
	if prefix == "" {
		prefix = "gopress:"
	}

	backendLabel := "valkey-resp"
	if strings.HasPrefix(scheme, "redis") {
		backendLabel = "redis-resp"
	}

	rc := &RESPCache{
		addr:        net.JoinHostPort(host, port),
		username:    user,
		password:    pass,
		db:          dbIdx,
		useTLS:      useTLS,
		serverName:  host,
		prefix:      prefix,
		dialTimeout: dialTO,
		ioTimeout:   ioTO,
		backendName: backendLabel,
		pool:        make(chan *respConn, poolSize),
	}

	// Verify live connectivity with PING on startup
	if _, err := rc.do("PING"); err != nil {
		return nil, fmt.Errorf("cache: ping %s failed: %w", rc.addr, err)
	}
	return rc, nil
}

// Close closes all pooled connections cleanly.
func (c *RESPCache) Close() {
	for {
		select {
		case cn := <-c.pool:
			cn.close()
		default:
			return
		}
	}
}

func (c *RESPCache) fullKey(group, key string) string {
	if group == "" {
		group = "default"
	}
	return c.prefix + group + ":" + key
}

func (c *RESPCache) Get(key, group string) (any, bool) {
	res, err := c.do("GET", c.fullKey(group, key))
	if err != nil || res == nil {
		c.misses.Add(1)
		return nil, false
	}
	raw, ok := res.(string)
	if !ok {
		c.misses.Add(1)
		return nil, false
	}
	var val any
	if err := json.Unmarshal([]byte(raw), &val); err != nil {
		// Return raw string if stored directly
		c.hits.Add(1)
		return raw, true
	}
	c.hits.Add(1)
	return val, true
}

func (c *RESPCache) Set(key, group string, value any, ttlSeconds int64) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	args := []string{"SET", c.fullKey(group, key), string(encoded)}
	if ttlSeconds > 0 {
		args = append(args, "EX", strconv.FormatInt(ttlSeconds, 10))
	}
	res, err := c.do(args...)
	if err != nil || res == nil {
		return false
	}
	c.sets.Add(1)
	return true
}

func (c *RESPCache) Add(key, group string, value any, ttlSeconds int64) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	args := []string{"SET", c.fullKey(group, key), string(encoded)}
	if ttlSeconds > 0 {
		args = append(args, "EX", strconv.FormatInt(ttlSeconds, 10))
	}
	args = append(args, "NX")
	res, err := c.do(args...)
	if err != nil || res == nil {
		return false
	}
	c.sets.Add(1)
	return true
}

func (c *RESPCache) Replace(key, group string, value any, ttlSeconds int64) bool {
	encoded, err := json.Marshal(value)
	if err != nil {
		return false
	}
	args := []string{"SET", c.fullKey(group, key), string(encoded)}
	if ttlSeconds > 0 {
		args = append(args, "EX", strconv.FormatInt(ttlSeconds, 10))
	}
	args = append(args, "XX")
	res, err := c.do(args...)
	if err != nil || res == nil {
		return false
	}
	c.sets.Add(1)
	return true
}

func (c *RESPCache) Delete(key, group string) bool {
	res, err := c.do("DEL", c.fullKey(group, key))
	if err != nil {
		return false
	}
	if n, ok := res.(int64); ok {
		return n > 0
	}
	return false
}

func (c *RESPCache) Flush() bool {
	return c.scanDelete(c.prefix + "*")
}

func (c *RESPCache) FlushGroup(group string) bool {
	if group == "" {
		group = "default"
	}
	return c.scanDelete(c.prefix + group + ":*")
}

func (c *RESPCache) scanDelete(pattern string) bool {
	cursor := "0"
	for {
		res, err := c.do("SCAN", cursor, "MATCH", pattern, "COUNT", "200")
		if err != nil {
			return false
		}
		arr, ok := res.([]any)
		if !ok || len(arr) < 2 {
			return true
		}
		nextCursor, _ := arr[0].(string)
		if keysRaw, ok := arr[1].([]any); ok && len(keysRaw) > 0 {
			delArgs := make([]string, 0, len(keysRaw)+1)
			delArgs = append(delArgs, "DEL")
			for _, k := range keysRaw {
				if ks, ok := k.(string); ok {
					delArgs = append(delArgs, ks)
				}
			}
			if len(delArgs) > 1 {
				_, _ = c.do(delArgs...)
			}
		}
		if nextCursor == "" || nextCursor == "0" {
			return true
		}
		cursor = nextCursor
	}
}

func (c *RESPCache) Stats() Stats {
	h := c.hits.Load()
	m := c.misses.Load()
	ratio := 0.0
	if h+m > 0 {
		ratio = float64(h) / float64(h+m)
	}
	entries := 0
	if res, err := c.do("DBSIZE"); err == nil {
		if n, ok := res.(int64); ok {
			entries = int(n)
		}
	}
	return Stats{
		Backend:  c.backendName + " (" + c.addr + ")",
		Entries:  entries,
		MaxItems: 0, // Managed by Valkey/Redis maxmemory policy
		Hits:     h,
		Misses:   m,
		Sets:     c.sets.Load(),
		HitRatio: ratio,
	}
}

// --- Low-Level Pooled RESP2 Wire Protocol ---

func (c *RESPCache) acquire() (*respConn, error) {
	select {
	case cn := <-c.pool:
		return cn, nil
	default:
		return c.dial()
	}
}

func (c *RESPCache) release(cn *respConn) {
	if cn == nil {
		return
	}
	select {
	case c.pool <- cn:
	default:
		cn.close()
	}
}

func (c *RESPCache) dial() (*respConn, error) {
	d := &net.Dialer{Timeout: c.dialTimeout}
	var nc net.Conn
	var err error
	if c.useTLS {
		nc, err = tls.DialWithDialer(d, "tcp", c.addr, &tls.Config{ServerName: c.serverName, MinVersion: tls.VersionTLS12})
	} else {
		nc, err = d.Dial("tcp", c.addr)
	}
	if err != nil {
		return nil, err
	}
	cn := &respConn{
		netConn: nc,
		r:       bufio.NewReaderSize(nc, 16*1024),
		w:       bufio.NewWriterSize(nc, 16*1024),
	}
	if c.password != "" {
		var authErr error
		if c.username != "" {
			_, authErr = c.execOn(cn, "AUTH", c.username, c.password)
		} else {
			_, authErr = c.execOn(cn, "AUTH", c.password)
		}
		if authErr != nil {
			cn.close()
			return nil, authErr
		}
	}
	if c.db > 0 {
		if _, err := c.execOn(cn, "SELECT", strconv.Itoa(c.db)); err != nil {
			cn.close()
			return nil, err
		}
	}
	return cn, nil
}

func (c *RESPCache) do(args ...string) (any, error) {
	cn, err := c.acquire()
	if err != nil {
		return nil, err
	}
	res, err := c.execOn(cn, args...)
	if err != nil {
		cn.close()
		// One automatic reconnect retry on broken pooled socket
		cn2, err2 := c.dial()
		if err2 != nil {
			return nil, err
		}
		res, err = c.execOn(cn2, args...)
		if err != nil {
			cn2.close()
			return nil, err
		}
		c.release(cn2)
		return res, nil
	}
	c.release(cn)
	return res, nil
}

func (c *RESPCache) execOn(cn *respConn, args ...string) (any, error) {
	_ = cn.netConn.SetDeadline(time.Now().Add(c.ioTimeout))
	if err := writeRESPArray(cn.w, args); err != nil {
		return nil, err
	}
	if err := cn.w.Flush(); err != nil {
		return nil, err
	}
	return readRESPValue(cn.r)
}

func writeRESPArray(w *bufio.Writer, args []string) error {
	if _, err := fmt.Fprintf(w, "*%d\r\n", len(args)); err != nil {
		return err
	}
	for _, a := range args {
		if _, err := fmt.Fprintf(w, "$%d\r\n%s\r\n", len(a), a); err != nil {
			return err
		}
	}
	return nil
}

func readRESPValue(r *bufio.Reader) (any, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return nil, err
	}
	line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	if len(line) == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	prefix := line[0]
	payload := line[1:]
	switch prefix {
	case '+': // Simple String
		return payload, nil
	case '-': // Error
		return nil, errors.New("resp: " + payload)
	case ':': // Integer
		return strconv.ParseInt(payload, 10, 64)
	case '$': // Bulk String
		n, err := strconv.Atoi(payload)
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, nil // Nil bulk string
		}
		buf := make([]byte, n+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		return string(buf[:n]), nil
	case '*': // Array
		n, err := strconv.Atoi(payload)
		if err != nil {
			return nil, err
		}
		if n < 0 {
			return nil, nil
		}
		out := make([]any, n)
		for i := 0; i < n; i++ {
			v, err := readRESPValue(r)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	default:
		return nil, fmt.Errorf("resp: unexpected prefix %q", prefix)
	}
}
