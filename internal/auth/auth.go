package auth

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/options"
	"github.com/gopress/gopress/internal/phpser"
	"github.com/gopress/gopress/internal/security"
)

const itoa64 = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// User mirrors WordPress's WP_User.
type User struct {
	ID           int64           `json:"id"`
	Login        string          `json:"login"`
	Nicename     string          `json:"nicename"`
	Email        string          `json:"email"`
	URL          string          `json:"url"`
	DisplayName  string          `json:"display_name"`
	PasswordHash string          `json:"-"`
	Roles        []string        `json:"roles"`
	Capabilities map[string]bool `json:"capabilities"`
}

// Can mimics WP_User::has_cap / current_user_can.
func (u *User) Can(cap string) bool {
	if u == nil || u.ID == 0 {
		return false
	}
	if u.Capabilities[cap] {
		return true
	}
	// Administrators hold all standard capabilities unless explicitly revoked.
	for _, r := range u.Roles {
		if r == "administrator" {
			if val, exists := u.Capabilities[cap]; exists {
				return val
			}
			return true
		}
	}
	return false
}

// Service handles WordPress password hashing, cookies, nonces, and user/role loading.
type Service struct {
	wpdb    *db.WPDB
	opts    *options.Store
	salts   config.Salts
	siteURL string
}

// NewService constructs an Auth service.
func NewService(wpdb *db.WPDB, opts *options.Store, cfg *config.Config) *Service {
	return &Service{
		wpdb:    wpdb,
		opts:    opts,
		salts:   cfg.Salts,
		siteURL: cfg.SiteURL,
	}
}

// CheckPassword verifies a plaintext password against WordPress 6.8+ ($wp$2y$) or legacy phpass ($P$ / $H$) hashes.
func CheckPassword(password, storedHash string) bool {
	if storedHash == "" {
		return false
	}
	// WordPress 6.8+ bcrypt format: "$wp$2y$10$..." with base64(hmac_sha384("wp-sha384", trim(password)))
	if strings.HasPrefix(storedHash, "$wp$") {
		mac := hmac.New(sha512.New384, []byte("wp-sha384"))
		mac.Write([]byte(strings.TrimSpace(password)))
		prehashed := base64.StdEncoding.EncodeToString(mac.Sum(nil))
		bcryptHash := "$" + strings.TrimPrefix(storedHash, "$wp$")
		return bcrypt.CompareHashAndPassword([]byte(bcryptHash), []byte(prehashed)) == nil
	}
	// Standard bcrypt ($2y$ / $2a$ / $2b$)
	if strings.HasPrefix(storedHash, "$2y$") || strings.HasPrefix(storedHash, "$2a$") || strings.HasPrefix(storedHash, "$2b$") {
		return bcrypt.CompareHashAndPassword([]byte(storedHash), []byte(password)) == nil
	}
	// Legacy WordPress phpass portable MD5 ($P$ / $H$)
	if (strings.HasPrefix(storedHash, "$P$") || strings.HasPrefix(storedHash, "$H$")) && len(storedHash) == 34 {
		computed := cryptPhpass(password, storedHash)
		return security.ConstantTimeEqual(computed, storedHash)
	}
	// Legacy raw MD5 fallback (very old WordPress DB imports)
	if len(storedHash) == 32 {
		sum := md5.Sum([]byte(password))
		return security.ConstantTimeEqual(hex.EncodeToString(sum[:]), strings.ToLower(storedHash))
	}
	return false
}

// HashPassword hashes a password using WordPress 6.8+ $wp$2y$ format.
func HashPassword(password string) (string, error) {
	mac := hmac.New(sha512.New384, []byte("wp-sha384"))
	mac.Write([]byte(strings.TrimSpace(password)))
	prehashed := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	h, err := bcrypt.GenerateFromPassword([]byte(prehashed), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	// Go outputs $2a$, convert prefix to $wp$2y$ for PHP parity
	s := string(h)
	if strings.HasPrefix(s, "$2a$") {
		s = "$2y$" + s[4:]
	}
	return "$wp" + s, nil
}

func cryptPhpass(password, setting string) string {
	countLog2 := strings.IndexByte(itoa64, setting[3])
	if countLog2 < 7 || countLog2 > 30 {
		return "*0"
	}
	count := 1 << countLog2
	salt := setting[4:12]
	h := md5.Sum([]byte(salt + password))
	digest := h[:]
	for i := 0; i < count; i++ {
		next := md5.Sum(append(digest, []byte(password)...))
		digest = next[:]
	}
	return setting[:12] + encode64(digest, 16)
}

func encode64(input []byte, count int) string {
	var out strings.Builder
	i := 0
	for i < count {
		val := int(input[i])
		i++
		out.WriteByte(itoa64[val&0x3f])
		if i < count {
			val |= int(input[i]) << 8
		}
		out.WriteByte(itoa64[(val>>6)&0x3f])
		if i >= count {
			break
		}
		i++
		if i < count {
			val |= int(input[i]) << 16
		}
		out.WriteByte(itoa64[(val>>12)&0x3f])
		if i >= count {
			break
		}
		i++
		out.WriteByte(itoa64[(val>>18)&0x3f])
	}
	return out.String()
}

// Salt returns the combined key+salt string for WordPress scheme ("auth", "secure_auth", "logged_in", "nonce").
func (s *Service) Salt(scheme string) string {
	switch scheme {
	case "auth":
		return s.salts.AuthKey + s.salts.AuthSalt
	case "secure_auth":
		return s.salts.SecureAuthKey + s.salts.SecureAuthSalt
	case "logged_in":
		return s.salts.LoggedInKey + s.salts.LoggedInSalt
	case "nonce":
		return s.salts.NonceKey + s.salts.NonceSalt
	default:
		return s.salts.AuthKey + s.salts.AuthSalt
	}
}

// WPHash mimics WordPress's wp_hash($data, $scheme) (HMAC-MD5).
func (s *Service) WPHash(data, scheme string) string {
	mac := hmac.New(md5.New, []byte(s.Salt(scheme)))
	mac.Write([]byte(data))
	return hex.EncodeToString(mac.Sum(nil))
}

// NonceTick returns WordPress's current 12-hour nonce tick (ceil(time / (DAY_IN_SECONDS / 2))).
func NonceTick(now time.Time) int64 {
	const halfDay = 43200
	return (now.Unix() + halfDay - 1) / halfDay
}

// CreateNonce mimics wp_create_nonce($action).
func (s *Service) CreateNonce(action string, uid int64, sessionToken string, now time.Time) string {
	tick := NonceTick(now)
	payload := fmt.Sprintf("%d|%s|%d|%s", tick, action, uid, sessionToken)
	h := s.WPHash(payload, "nonce")
	return h[len(h)-12 : len(h)-2]
}

// VerifyNonce mimics wp_verify_nonce($nonce, $action). Returns 1 (first 12h), 2 (12-24h), or 0 (invalid).
func (s *Service) VerifyNonce(nonce, action string, uid int64, sessionToken string, now time.Time) int {
	if len(nonce) != 10 {
		return 0
	}
	tick := NonceTick(now)
	for offset, code := range []int{0: 1, 1: 2} {
		payload := fmt.Sprintf("%d|%s|%d|%s", tick-int64(offset), action, uid, sessionToken)
		h := s.WPHash(payload, "nonce")
		expected := h[len(h)-12 : len(h)-2]
		if security.ConstantTimeEqual(expected, nonce) {
			return code
		}
	}
	return 0
}

// LoggedInCookieName returns the WordPress logged-in cookie name: wordpress_logged_in_<md5(siteurl)>.
func (s *Service) LoggedInCookieName() string {
	sum := md5.Sum([]byte(s.siteURL))
	return "wordpress_logged_in_" + hex.EncodeToString(sum[:])
}

// GenerateAuthCookie mimics wp_generate_auth_cookie for scheme "logged_in" or "auth".
func (s *Service) GenerateAuthCookie(user *User, expiration int64, token, scheme string) string {
	passFrag := ""
	if len(user.PasswordHash) >= 12 {
		passFrag = user.PasswordHash[8:12]
	}
	keyData := fmt.Sprintf("%s|%s|%d|%s", user.Login, passFrag, expiration, token)
	key := s.WPHash(keyData, scheme)

	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(fmt.Sprintf("%s|%d|%s", user.Login, expiration, token)))
	hash := hex.EncodeToString(mac.Sum(nil))

	return fmt.Sprintf("%s|%d|%s|%s", user.Login, expiration, token, hash)
}

// ValidateAuthCookie validates a WordPress cookie value and loads the authenticated User.
func (s *Service) ValidateAuthCookie(ctx context.Context, cookieVal, scheme string, now time.Time) (*User, string, bool) {
	parts := strings.Split(cookieVal, "|")
	if len(parts) != 4 {
		return nil, "", false
	}
	username, expStr, token, gotHMAC := parts[0], parts[1], parts[2], parts[3]
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || exp < now.Unix() {
		return nil, "", false
	}
	user, err := s.GetUserByLogin(ctx, username)
	if err != nil || user == nil {
		return nil, "", false
	}
	expectedCookie := s.GenerateAuthCookie(user, exp, token, scheme)
	expectedParts := strings.Split(expectedCookie, "|")
	if len(expectedParts) != 4 || !security.ConstantTimeEqual(expectedParts[3], gotHMAC) {
		return nil, "", false
	}
	return user, token, true
}

// GetUserByLogin loads a WordPress user and their roles/capabilities from wp_users + wp_usermeta.
func (s *Service) GetUserByLogin(ctx context.Context, login string) (*User, error) {
	usersTable := s.wpdb.MustTable("users")
	row, err := s.wpdb.GetRow(ctx,
		"SELECT ID, user_login, user_pass, user_nicename, user_email, user_url, display_name FROM `"+usersTable+"` WHERE user_login = ? LIMIT 1",
		login)
	if err != nil || row == nil {
		return nil, err
	}
	return s.hydrateUser(ctx, row)
}

// GetUserByID loads a WordPress user by ID.
func (s *Service) GetUserByID(ctx context.Context, id int64) (*User, error) {
	usersTable := s.wpdb.MustTable("users")
	row, err := s.wpdb.GetRow(ctx,
		"SELECT ID, user_login, user_pass, user_nicename, user_email, user_url, display_name FROM `"+usersTable+"` WHERE ID = ? LIMIT 1",
		id)
	if err != nil || row == nil {
		return nil, err
	}
	return s.hydrateUser(ctx, row)
}

func (s *Service) hydrateUser(ctx context.Context, row map[string]any) (*User, error) {
	id, _ := strconv.ParseInt(fmt.Sprint(row["ID"]), 10, 64)
	u := &User{
		ID:           id,
		Login:        fmt.Sprint(row["user_login"]),
		PasswordHash: fmt.Sprint(row["user_pass"]),
		Nicename:     fmt.Sprint(row["user_nicename"]),
		Email:        fmt.Sprint(row["user_email"]),
		URL:          fmt.Sprint(row["user_url"]),
		DisplayName:  fmt.Sprint(row["display_name"]),
		Capabilities: make(map[string]bool),
	}

	metaTable := s.wpdb.MustTable("usermeta")
	capKey := s.wpdb.Prefix() + "capabilities"
	rawCaps, err := s.wpdb.GetVar(ctx,
		"SELECT meta_value FROM `"+metaTable+"` WHERE user_id = ? AND meta_key = ? LIMIT 1",
		u.ID, capKey)
	if err == nil && rawCaps != nil {
		decoded := phpser.MaybeUnserialize(fmt.Sprint(rawCaps))
		if om, ok := decoded.(*phpser.OrderedMap); ok {
			for _, e := range om.Entries {
				k := fmt.Sprint(e.Key)
				if b, isBool := e.Value.(bool); isBool && b {
					u.Roles = append(u.Roles, k)
					u.Capabilities[k] = true
				}
			}
		}
	}
	// Expand role capabilities from wp_user_roles (canonical WP_User::get_role_caps)
	s.expandRoleCapabilities(ctx, u)
	return u, nil
}

var defaultAdminCaps = []string{
	"switch_themes", "edit_themes", "activate_plugins", "edit_plugins", "edit_users",
	"edit_files", "manage_options", "moderate_comments", "manage_categories", "manage_links",
	"upload_files", "import", "unfiltered_html", "edit_posts", "edit_others_posts",
	"edit_published_posts", "publish_posts", "edit_pages", "read", "edit_others_pages",
	"edit_published_pages", "publish_pages", "delete_pages", "delete_others_pages",
	"delete_published_pages", "delete_posts", "delete_others_posts", "delete_published_posts",
	"delete_private_posts", "edit_private_posts", "read_private_posts", "delete_private_pages",
	"edit_private_pages", "read_private_pages", "delete_users", "create_users",
	"unfiltered_upload", "edit_dashboard", "update_plugins", "delete_plugins",
	"install_plugins", "update_themes", "install_themes", "update_core", "list_users",
	"remove_users", "promote_users", "edit_theme_options", "delete_themes", "export",
}

func (s *Service) expandRoleCapabilities(ctx context.Context, u *User) {
	if u == nil || len(u.Roles) == 0 {
		return
	}
	for _, r := range u.Roles {
		if r == "administrator" {
			for _, c := range defaultAdminCaps {
				if _, exists := u.Capabilities[c]; !exists {
					u.Capabilities[c] = true
				}
			}
		}
	}
	if s.opts == nil {
		return
	}
	rawRoles, err := s.opts.Get(ctx, s.wpdb.Prefix()+"user_roles", nil)
	if err != nil || rawRoles == nil {
		return
	}
	mergeCapsFromOM := func(om *phpser.OrderedMap) {
		for _, e := range om.Entries {
			k := fmt.Sprint(e.Key)
			if b, ok := e.Value.(bool); ok && b {
				u.Capabilities[k] = true
			}
		}
	}
	mergeCapsFromMap := func(m map[string]any) {
		for k, v := range m {
			if b, ok := v.(bool); ok && b {
				u.Capabilities[k] = true
			}
		}
	}
	roleSet := make(map[string]bool, len(u.Roles))
	for _, r := range u.Roles {
		roleSet[r] = true
	}
	switch typed := rawRoles.(type) {
	case *phpser.OrderedMap:
		for _, e := range typed.Entries {
			if !roleSet[fmt.Sprint(e.Key)] {
				continue
			}
			if roleOM, ok := e.Value.(*phpser.OrderedMap); ok {
				for _, re := range roleOM.Entries {
					if fmt.Sprint(re.Key) == "capabilities" {
						if capsOM, ok2 := re.Value.(*phpser.OrderedMap); ok2 {
							mergeCapsFromOM(capsOM)
						}
					}
				}
			}
		}
	case map[string]any:
		for rName, rv := range typed {
			if !roleSet[rName] {
				continue
			}
			if rm, ok := rv.(map[string]any); ok {
				if cm, ok2 := rm["capabilities"].(map[string]any); ok2 {
					mergeCapsFromMap(cm)
				}
			}
		}
	}
}

// GetUserBy mimics WordPress's get_user_by($field, $value) for fields id/ID, slug, email, login.
func (s *Service) GetUserBy(ctx context.Context, field, value string) (*User, error) {
	usersTable := s.wpdb.MustTable("users")
	var col string
	switch strings.ToLower(strings.TrimSpace(field)) {
	case "id":
		id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
		if err != nil || id <= 0 {
			return nil, nil
		}
		return s.GetUserByID(ctx, id)
	case "slug":
		col = "user_nicename"
	case "email":
		col = "user_email"
	case "login":
		col = "user_login"
	default:
		return nil, nil
	}
	row, err := s.wpdb.GetRow(ctx,
		"SELECT ID, user_login, user_pass, user_nicename, user_email, user_url, display_name FROM `"+usersTable+"` WHERE "+col+" = ? LIMIT 1",
		value)
	if err != nil || row == nil {
		return nil, err
	}
	return s.hydrateUser(ctx, row)
}

// GetUserMeta mimics get_user_meta($user_id, $key, $single).
func (s *Service) GetUserMeta(ctx context.Context, userID int64, key string, single bool) (any, error) {
	tbl := s.wpdb.MustTable("usermeta")
	if key == "" {
		rows, err := s.wpdb.GetResults(ctx, "SELECT meta_key, meta_value FROM `"+tbl+"` WHERE user_id = ?", userID)
		if err != nil {
			return nil, err
		}
		all := make(map[string][]any)
		for _, row := range rows {
			k := fmt.Sprint(row["meta_key"])
			all[k] = append(all[k], phpser.MaybeUnserialize(fmt.Sprint(row["meta_value"])))
		}
		return all, nil
	}
	rows, err := s.wpdb.GetResults(ctx, "SELECT meta_value FROM `"+tbl+"` WHERE user_id = ? AND meta_key = ?", userID, key)
	if err != nil {
		return nil, err
	}
	if single {
		if len(rows) == 0 {
			return "", nil
		}
		return phpser.MaybeUnserialize(fmt.Sprint(rows[0]["meta_value"])), nil
	}
	vals := make([]any, 0, len(rows))
	for _, row := range rows {
		vals = append(vals, phpser.MaybeUnserialize(fmt.Sprint(row["meta_value"])))
	}
	return vals, nil
}

// UpdateUserMeta mimics update_user_meta($user_id, $key, $value).
func (s *Service) UpdateUserMeta(ctx context.Context, userID int64, key string, value any) error {
	raw, err := phpser.MaybeSerialize(value)
	if err != nil {
		return err
	}
	tbl := s.wpdb.MustTable("usermeta")
	existing, err := s.wpdb.GetVar(ctx, "SELECT umeta_id FROM `"+tbl+"` WHERE user_id = ? AND meta_key = ? LIMIT 1", userID, key)
	if err != nil {
		return err
	}
	if existing == nil {
		_, err = s.wpdb.Insert(ctx, tbl, map[string]any{"user_id": userID, "meta_key": key, "meta_value": raw})
		return err
	}
	_, err = s.wpdb.Update(ctx, tbl, map[string]any{"meta_value": raw}, map[string]any{"user_id": userID, "meta_key": key})
	return err
}

// AddUserMeta mimics add_user_meta($user_id, $key, $value, $unique).
func (s *Service) AddUserMeta(ctx context.Context, userID int64, key string, value any, unique bool) (int64, error) {
	tbl := s.wpdb.MustTable("usermeta")
	if unique {
		existing, err := s.wpdb.GetVar(ctx, "SELECT umeta_id FROM `"+tbl+"` WHERE user_id = ? AND meta_key = ? LIMIT 1", userID, key)
		if err != nil {
			return 0, err
		}
		if existing != nil {
			return 0, nil
		}
	}
	raw, err := phpser.MaybeSerialize(value)
	if err != nil {
		return 0, err
	}
	return s.wpdb.Insert(ctx, tbl, map[string]any{"user_id": userID, "meta_key": key, "meta_value": raw})
}

// DeleteUserMeta mimics delete_user_meta($user_id, $key, $value).
func (s *Service) DeleteUserMeta(ctx context.Context, userID int64, key string, value any) (bool, error) {
	tbl := s.wpdb.MustTable("usermeta")
	where := map[string]any{"user_id": userID, "meta_key": key}
	if value != nil && value != "" {
		if raw, err := phpser.MaybeSerialize(value); err == nil {
			where["meta_value"] = raw
		}
	}
	aff, err := s.wpdb.Delete(ctx, tbl, where)
	return aff > 0, err
}
