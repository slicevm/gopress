package sitetemplates

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gopress/gopress/internal/phpser"
)

// RepoSource describes an upstream public GitHub WordPress theme or plugin repository or release ZIP.
type RepoSource struct {
	Slug       string // Local folder name inside upstream/ and wp-content/{themes,plugins}/
	RepoURL    string // Public GitHub git URL
	ZipURL     string // Optional production release ZIP URL (GitHub Release or WordPress.org mirror)
	Subdir     string // Optional subdirectory inside cloned repo (e.g. "src" for bbPress or "plugin/south-listings")
	FromTheme  string // Optional: copy from another cloned repo's slug instead of cloning separately
	EntryRel   string // Plugin entry PHP file relative to plugin dir (unused for themes)
	ExcludeDir []string
}

// RouteSpec defines a route to verify and compare between GoPress and PHP 8.4 WordPress Oracle.
type RouteSpec struct {
	Path        string
	Label       string
	MustContain []string
}

// TemplateSpec fully describes a real-world WordPress website template for E2E testing,
// local development, and side-by-side GoPress vs. Stock PHP 8.4 WordPress comparison.
type TemplateSpec struct {
	ID            string
	Name          string
	Category      string
	Description   string
	GoPressPort   int
	OraclePort    int
	OldSiteURL    string
	Theme         RepoSource
	Plugins       []RepoSource
	Routes        []RouteSpec
	SeedSQL       func(oldURL, adminHash string) string
	CopyDemoMedia func(upstreamDir, uploadsDir string) error
}

// DefaultAdminHash is the WordPress 6.8+ bcrypt hash for `gopress_admin_pass`.
const DefaultAdminHash = `$wp$2y$12$PEFQAbe/ocxcDIKQZU9X8u46f/Wv9zRbke6GJnk/mi4ht/q4gpZqW`

var registry = map[string]*TemplateSpec{}

func init() {
	registerRealEstate()
	registerCommunity()
	registerCommerceElementor()
}

// All returns all registered website templates sorted by ID.
func All() []*TemplateSpec {
	out := make([]*TemplateSpec, 0, len(registry))
	for _, s := range registry {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Get returns a registered website template by ID.
func Get(id string) (*TemplateSpec, bool) {
	s, ok := registry[strings.ToLower(strings.TrimSpace(id))]
	return s, ok
}

// GoPressURL returns the local GoPress base URL for this template.
func (s *TemplateSpec) GoPressURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.GoPressPort)
}

// OracleURL returns the local PHP 8.4 WordPress Oracle base URL for this template.
func (s *TemplateSpec) OracleURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.OraclePort)
}

// OracleContainerName returns the Docker container name for this template's PHP WP Oracle.
func (s *TemplateSpec) OracleContainerName() string {
	return "gopress-site-" + s.ID + "-oracle"
}

// OracleDBName returns the isolated MariaDB database name inside gopress-db.
func (s *TemplateSpec) OracleDBName() string {
	return "site_" + strings.ReplaceAll(s.ID, "-", "_") + "_oracle"
}

func copyFilesInDir(srcDir, dstDir string) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return nil // optional
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(srcDir, ent.Name()))
		if err != nil {
			continue
		}
		_ = os.WriteFile(filepath.Join(dstDir, ent.Name()), raw, 0o644)
	}
	return nil
}

func registerRealEstate() {
	registry["realestate"] = &TemplateSpec{
		ID:          "realestate",
		Name:        "South Coast Realty (Real Estate Portal)",
		Category:    "Real Estate · FSE Block Theme + Listings",
		Description: "ColorlibHQ/south-wp FSE Block Theme + south-listings + WPCasa v1.4.3 (229 PHP files, CPTs, WP 6.5 Block Bindings, property search, agent cards).",
		GoPressPort: 8095,
		OraclePort:  8096,
		OldSiteURL:  "https://old-south-realty.example.com",
		Theme: RepoSource{
			Slug:       "south-wp",
			RepoURL:    "https://github.com/ColorlibHQ/south-wp.git",
			ExcludeDir: []string{".git", ".dev", "plugin"},
		},
		Plugins: []RepoSource{
			{
				Slug:      "south-listings",
				FromTheme: "south-wp",
				Subdir:    "plugin/south-listings",
				EntryRel:  "south-listings.php",
			},
			{
				Slug:     "wpcasa",
				RepoURL:  "https://github.com/wpsight/wpcasa.git",
				EntryRel: "wpcasa.php",
			},
		},
		Routes: []RouteSpec{
			{Path: "/", Label: "Homepage (FSE Hero + Search + Featured Grid)", MustContain: []string{"South Coast Realty", "Mediterranean Villa with Pool"}},
			{Path: "/properties/", Label: "Properties Directory (South + WPCasa)", MustContain: []string{"Mediterranean Villa with Pool", "Point Dume Bluff Villa"}},
			{Path: "/property/mediterranean-villa/", Label: "Single Property (Specs + Agent Card)", MustContain: []string{"Mediterranean Villa with Pool", "SO-1041", "Maria Williams"}},
			{Path: "/listing/point-dume-bluff-villa/", Label: "Single WPCasa Listing", MustContain: []string{"Point Dume Bluff Villa"}},
			{Path: "/wp-json/wp/v2/pages", Label: "WP Core REST API (/pages)", MustContain: []string{"Properties"}},
		},
		CopyDemoMedia: func(upstreamDir, uploadsDir string) error {
			return copyFilesInDir(
				filepath.Join(upstreamDir, "south-wp", "plugin", "south-listings", "demo", "images"),
				filepath.Join(uploadsDir, "2026", "12"),
			)
		},
		SeedSQL: func(oldURL, adminHash string) string {
			return fmt.Sprintf(`
DELETE FROM wp_users WHERE ID = 1;
INSERT INTO wp_users (ID, user_login, user_pass, user_nicename, user_email, user_url, user_registered, user_status, display_name) VALUES
(1, 'admin', '%s', 'admin', 'office@southcoastrealty.example', '%s', '2026-01-10 09:00:00', 0, 'Maria Williams (Admin)');

DELETE FROM wp_usermeta WHERE user_id = 1;
INSERT INTO wp_usermeta (user_id, meta_key, meta_value) VALUES
(1, 'wp_capabilities', 'a:1:{s:13:"administrator";b:1;}'),
(1, 'wp_user_level', '10');

DELETE FROM wp_options WHERE option_name IN ('siteurl','home','blogname','blogdescription','stylesheet','template','active_plugins','south_agency_profile','permalink_structure','show_on_front','page_on_front');
INSERT INTO wp_options (option_name, option_value, autoload) VALUES
('siteurl', '%s', 'yes'),
('home', '%s', 'yes'),
('blogname', 'South Coast Realty', 'yes'),
('blogdescription', 'Architectural Homes & Coastal Estates across Los Angeles', 'yes'),
('stylesheet', 'south-wp', 'yes'),
('template', 'south-wp', 'yes'),
('permalink_structure', '/%%postname%%/', 'yes'),
('show_on_front', 'page', 'yes'),
('page_on_front', '100', 'yes'),
('active_plugins', 'a:2:{i:0;s:33:"south-listings/south-listings.php";i:1;s:17:"wpcasa/wpcasa.php";}', 'yes'),
('south_agency_profile', 'a:3:{s:11:"agency_name";s:18:"South Coast Realty";s:10:"hero_image";s:%d:"%s/wp-content/uploads/2026/12/photo-mediterranean-villa.jpg";s:11:"contact_url";s:%d:"%s/contact/";}', 'yes');

INSERT INTO wp_posts (ID, post_author, post_date, post_date_gmt, post_content, post_title, post_excerpt, post_status, comment_status, ping_status, post_name, post_modified, post_modified_gmt, post_type, menu_order) VALUES
(100, 1, '2026-12-01 09:00:00', '2026-12-01 09:00:00', '<!-- wp:pattern {"slug":"south/page-home"} /-->', 'Home', 'Architectural coastal homes and estates in Southern California.', 'publish', 'closed', 'closed', 'home', '2026-12-01 09:00:00', '2026-12-01 09:00:00', 'page', 1),
(101, 1, '2026-12-01 09:05:00', '2026-12-01 09:05:00', '<!-- wp:pattern {"slug":"south/property-search"} /--><!-- wp:pattern {"slug":"south/featured-properties"} /--><!-- wp:heading {"level":2} --><h2>WPCasa Exclusive Listings</h2><!-- /wp:heading --><!-- wp:shortcode -->[wpsight_listings nr="4"]<!-- /wp:shortcode -->', 'Properties', 'Browse luxury homes for sale and rent across Malibu, Beverly Hills, and Santa Monica.', 'publish', 'closed', 'closed', 'properties', '2026-12-01 09:05:00', '2026-12-01 09:05:00', 'page', 2),
(102, 1, '2026-12-01 09:10:00', '2026-12-01 09:10:00', '<!-- wp:pattern {"slug":"south/page-about"} /-->', 'About Us', 'Boutique coastal real estate brokerage powered by GoPress.', 'publish', 'closed', 'closed', 'about', '2026-12-01 09:10:00', '2026-12-01 09:10:00', 'page', 3),
(103, 1, '2026-12-01 09:15:00', '2026-12-01 09:15:00', '<!-- wp:pattern {"slug":"south/page-contact"} /-->', 'Contact', 'Speak with our Malibu and Beverly Hills advisors.', 'publish', 'closed', 'closed', 'contact', '2026-12-01 09:15:00', '2026-12-01 09:15:00', 'page', 4);

INSERT INTO wp_posts (ID, post_author, post_date, post_date_gmt, post_content, post_title, post_excerpt, post_status, comment_status, ping_status, post_name, post_modified, post_modified_gmt, post_type, post_mime_type, guid) VALUES
(201, 1, '2026-12-01 10:00:00', '2026-12-01 10:00:00', '', 'Mediterranean Villa', 'White Mediterranean villa with arched loggias', 'inherit', 'closed', 'closed', 'card-feature1', '2026-12-01 10:00:00', '2026-12-01 10:00:00', 'attachment', 'image/jpeg', '%s/wp-content/uploads/2026/12/card-feature1.jpg'),
(202, 1, '2026-12-01 10:00:00', '2026-12-01 10:00:00', '', 'Tudor Family House', 'Classic Tudor estate', 'inherit', 'closed', 'closed', 'card-feature2', '2026-12-01 10:00:00', '2026-12-01 10:00:00', 'attachment', 'image/jpeg', '%s/wp-content/uploads/2026/12/card-feature2.jpg'),
(203, 1, '2026-12-01 10:00:00', '2026-12-01 10:00:00', '', 'Sunset Penthouse', 'Oceanfront glass penthouse', 'inherit', 'closed', 'closed', 'card-feature3', '2026-12-01 10:00:00', '2026-12-01 10:00:00', 'attachment', 'image/jpeg', '%s/wp-content/uploads/2026/12/card-feature3.jpg'),
(204, 1, '2026-12-01 10:00:00', '2026-12-01 10:00:00', '', 'Modern Townhouse', 'Cedar and concrete townhouse', 'inherit', 'closed', 'closed', 'card-feature4', '2026-12-01 10:00:00', '2026-12-01 10:00:00', 'attachment', 'image/jpeg', '%s/wp-content/uploads/2026/12/card-feature4.jpg'),
(205, 1, '2026-12-01 10:00:00', '2026-12-01 10:00:00', '', 'Fireplace Loft', 'Double-height industrial loft', 'inherit', 'closed', 'closed', 'card-feature5', '2026-12-01 10:00:00', '2026-12-01 10:00:00', 'attachment', 'image/jpeg', '%s/wp-content/uploads/2026/12/card-feature5.jpg'),
(206, 1, '2026-12-01 10:00:00', '2026-12-01 10:00:00', '', 'Garden Apartment', 'Sunlit Pasadena garden residence', 'inherit', 'closed', 'closed', 'card-feature6', '2026-12-01 10:00:00', '2026-12-01 10:00:00', 'attachment', 'image/jpeg', '%s/wp-content/uploads/2026/12/card-feature6.jpg'),
(207, 1, '2026-12-01 10:00:00', '2026-12-01 10:00:00', '', 'Maria Williams', 'Senior Coastal Advisor', 'inherit', 'closed', 'closed', 'agent-maria-williams', '2026-12-01 10:00:00', '2026-12-01 10:00:00', 'attachment', 'image/jpeg', '%s/wp-content/uploads/2026/12/agent-maria-williams.jpg');

INSERT INTO wp_postmeta (post_id, meta_key, meta_value) VALUES
(201, '_wp_attached_file', '2026/12/card-feature1.jpg'),
(202, '_wp_attached_file', '2026/12/card-feature2.jpg'),
(203, '_wp_attached_file', '2026/12/card-feature3.jpg'),
(204, '_wp_attached_file', '2026/12/card-feature4.jpg'),
(205, '_wp_attached_file', '2026/12/card-feature5.jpg'),
(206, '_wp_attached_file', '2026/12/card-feature6.jpg'),
(207, '_wp_attached_file', '2026/12/agent-maria-williams.jpg');

INSERT INTO wp_posts (ID, post_author, post_date, post_date_gmt, post_content, post_title, post_excerpt, post_status, comment_status, ping_status, post_name, post_modified, post_modified_gmt, post_type) VALUES
(301, 1, '2026-12-01 10:00:00', '2026-12-01 10:00:00', '<p>Specializing in Malibu and Point Dume coastal villas.</p>', 'Maria Williams', 'Senior Coastal Advisor', 'publish', 'closed', 'closed', 'maria-williams', '2026-12-01 10:00:00', '2026-12-01 10:00:00', 'south_agent'),
(401, 1, '2026-12-10 09:00:00', '2026-12-10 09:00:00', '<!-- wp:paragraph --><p>A whitewashed Mediterranean villa set around a heated infinity pool, with arched loggias that keep the terrace shaded through the afternoon.</p><!-- /wp:paragraph -->', 'Mediterranean Villa with Pool', 'Five bedrooms, arched loggias and a heated pool on a quiet Malibu street.', 'publish', 'closed', 'closed', 'mediterranean-villa', '2026-12-10 09:00:00', '2026-12-10 09:00:00', 'property'),
(402, 1, '2026-12-09 09:00:00', '2026-12-09 09:00:00', '<!-- wp:paragraph --><p>Timeless Tudor-style family estate nestled behind mature cypress hedges in Beverly Hills.</p><!-- /wp:paragraph -->', 'Tudor-Style Family House', 'Six bedrooms, landscaped gardens, wine cellar, and private screening room.', 'publish', 'closed', 'closed', 'tudor-family-house', '2026-12-09 09:00:00', '2026-12-09 09:00:00', 'property'),
(403, 1, '2026-12-08 09:00:00', '2026-12-08 09:00:00', '<!-- wp:paragraph --><p>Full-floor oceanfront glass penthouse above Santa Monica Bay with wrap-around travertine terrace.</p><!-- /wp:paragraph -->', 'Sunset Oceanfront Penthouse', 'Three bedrooms, 270-degree Pacific views, and 1,600 sq ft rooftop terrace.', 'publish', 'closed', 'closed', 'sunset-penthouse', '2026-12-08 09:00:00', '2026-12-08 09:00:00', 'property'),
(501, 1, '2026-12-08 12:00:00', '2026-12-08 12:00:00', '<p>WPCasa curated beachfront villa in Point Dume with private stairs to the sand.</p>', 'Point Dume Bluff Villa (WPCasa)', '4 bed, 4 bath oceanfront estate.', 'publish', 'closed', 'closed', 'point-dume-bluff-villa', '2026-12-08 12:00:00', '2026-12-08 12:00:00', 'listing');

INSERT INTO wp_postmeta (post_id, meta_key, meta_value) VALUES
(301, '_thumbnail_id', '207'), (301, 'south_agent_role', 'Senior Coastal Advisor'), (301, 'south_agent_phone', '+1 (310) 555-0157'), (301, 'south_agent_email', 'maria@southcoastrealty.example'),
(401, '_thumbnail_id', '201'), (401, 'south_price', '2450000'), (401, 'south_featured', '1'), (401, 'south_new', '1'), (401, 'south_beds', '5'), (401, 'south_baths', '4'), (401, 'south_garages', '2'), (401, 'south_area', '4200'), (401, 'south_year', '2021'), (401, 'south_address', 'Calle Serena 24, Malibu, CA'), (401, 'south_reference', 'SO-1041'), (401, 'south_agent', '301'), (401, 'south_features', 'Heated pool
Covered loggia
Outdoor kitchen
Guest suite
EV charging point'),
(402, '_thumbnail_id', '202'), (402, 'south_price', '3850000'), (402, 'south_featured', '1'), (402, 'south_beds', '6'), (402, 'south_baths', '5'), (402, 'south_garages', '3'), (402, 'south_area', '5600'), (402, 'south_year', '2018'), (402, 'south_address', '712 Linden Drive, Beverly Hills, CA'), (402, 'south_reference', 'SO-1038'), (402, 'south_agent', '301'),
(403, '_thumbnail_id', '203'), (403, 'south_price', '4190000'), (403, 'south_featured', '1'), (403, 'south_new', '1'), (403, 'south_beds', '3'), (403, 'south_baths', '3'), (403, 'south_garages', '2'), (403, 'south_area', '3150'), (403, 'south_year', '2024'), (403, 'south_address', '1505 Ocean Ave PH, Santa Monica, CA'), (403, 'south_reference', 'SO-1044'), (403, 'south_agent', '301'),
(501, '_thumbnail_id', '201'), (501, '_price', '3250000'), (501, '_price_offer', 'sale'), (501, '_details_1', '4'), (501, '_details_2', '4');

INSERT INTO wp_terms (term_id, name, slug) VALUES
(10, 'For Sale', 'sale'), (11, 'For Rent', 'rent'), (12, 'Villa', 'villa'), (13, 'House', 'house'), (14, 'Penthouse', 'penthouse'), (18, 'Malibu', 'malibu'), (19, 'Beverly Hills', 'beverly-hills'), (20, 'Santa Monica', 'santa-monica');
INSERT INTO wp_term_taxonomy (term_taxonomy_id, term_id, taxonomy, description, parent, count) VALUES
(10, 10, 'property_status', '', 0, 3), (11, 11, 'property_status', '', 0, 0), (12, 12, 'property_type', '', 0, 1), (13, 13, 'property_type', '', 0, 1), (14, 14, 'property_type', '', 0, 1), (18, 18, 'property_city', '', 0, 1), (19, 19, 'property_city', '', 0, 1), (20, 20, 'property_city', '', 0, 1);
INSERT INTO wp_term_relationships (object_id, term_taxonomy_id, term_order) VALUES
(401, 10, 0), (401, 12, 0), (401, 18, 0),
(402, 10, 0), (402, 13, 0), (402, 19, 0),
(403, 10, 0), (403, 14, 0), (403, 20, 0);
`,
				adminHash, oldURL,
				oldURL, oldURL,
				len(oldURL+"/wp-content/uploads/2026/12/photo-mediterranean-villa.jpg"), oldURL,
				len(oldURL+"/contact/"), oldURL,
				oldURL, oldURL, oldURL, oldURL, oldURL, oldURL, oldURL,
			)
		},
	}
}

func registerCommunity() {
	registry["community"] = &TemplateSpec{
		ID:          "community",
		Name:        "DevHub Social & Forums (Ollie + bbPress + BuddyPress)",
		Category:    "Social Community & Forums · 1,047 PHP Files",
		Description: "OllieWP/ollie Flagship FSE Block Theme (118 PHP) + bbpress/bbPress (242 PHP, Forums/Topics/Replies) + buddypress/BuddyPress-build (687 PHP, Social Network, REST API, Activity/Members).",
		GoPressPort: 8097,
		OraclePort:  8098,
		OldSiteURL:  "https://old-devhub-community.example.com",
		Theme: RepoSource{
			Slug:       "ollie",
			RepoURL:    "https://github.com/OllieWP/ollie.git",
			ExcludeDir: []string{".git", ".github", "node_modules"},
		},
		Plugins: []RepoSource{
			{
				Slug:       "bbpress",
				RepoURL:    "https://github.com/bbpress/bbPress.git",
				Subdir:     "src",
				EntryRel:   "bbpress.php",
				ExcludeDir: []string{".git", "tests"},
			},
			{
				Slug:       "buddypress",
				RepoURL:    "https://github.com/buddypress/BuddyPress-build.git",
				EntryRel:   "bp-loader.php",
				ExcludeDir: []string{".git"},
			},
		},
		Routes: []RouteSpec{
			{Path: "/", Label: "Homepage (Ollie 9-Pattern FSE Landing)", MustContain: []string{"DevHub Community"}},
			{Path: "/forums/", Label: "bbPress Discussion Forums Index", MustContain: []string{"Community Forums", "GoPress Core"}},
			{Path: "/topics/", Label: "bbPress Active Topics Feed", MustContain: []string{"Recent Discussions", "Welcome to DevHub"}},
			{Path: "/pricing/", Label: "Ollie FSE Pricing & Membership Plans", MustContain: []string{"Pricing"}},
			{Path: "/about/", Label: "Ollie FSE About & Team Page", MustContain: []string{"About"}},
			{Path: "/forums/forum/gopress-core-runtime/", Label: "Single bbPress Forum CPT", MustContain: []string{"GoPress Core"}},
			{Path: "/forums/topic/welcome-to-devhub-community/", Label: "Single bbPress Topic CPT", MustContain: []string{"Welcome to DevHub"}},
			{Path: "/wp-json/wp/v2/posts", Label: "WP Core REST API (/posts)", MustContain: []string{"Launching DevHub"}},
		},
		CopyDemoMedia: func(upstreamDir, uploadsDir string) error {
			return copyFilesInDir(
				filepath.Join(upstreamDir, "ollie", "patterns", "images"),
				filepath.Join(uploadsDir, "2026", "12"),
			)
		},
		SeedSQL: func(oldURL, adminHash string) string {
			bpActiveComps := `a:5:{s:8:"xprofile";i:1;s:8:"settings";i:1;s:8:"activity";i:1;s:13:"notifications";i:1;s:7:"members";i:1;}`
			communityCfg := fmt.Sprintf(`a:3:{s:9:"site_name";s:16:"DevHub Community";s:10:"forums_url";s:%d:"%s/forums/";s:10:"avatar_url";s:%d:"%s/wp-content/uploads/2026/12/avatar-1.webp";}`,
				len(oldURL+"/forums/"), oldURL,
				len(oldURL+"/wp-content/uploads/2026/12/avatar-1.webp"), oldURL,
			)
			return fmt.Sprintf(`
DELETE FROM wp_users WHERE ID IN (1, 2, 3);
INSERT INTO wp_users (ID, user_login, user_pass, user_nicename, user_email, user_url, user_registered, user_status, display_name) VALUES
(1, 'admin', '%s', 'admin', 'admin@devhub.example', '%s', '2026-01-10 09:00:00', 0, 'Alex Rivera (Admin)'),
(2, 'priya', '%s', 'priya', 'priya@devhub.example', '%s', '2026-02-14 11:00:00', 0, 'Priya Nair'),
(3, 'marcus', '%s', 'marcus', 'marcus@devhub.example', '%s', '2026-03-20 14:00:00', 0, 'Marcus Chen');

DELETE FROM wp_usermeta WHERE user_id IN (1, 2, 3);
INSERT INTO wp_usermeta (user_id, meta_key, meta_value) VALUES
(1, 'wp_capabilities', 'a:2:{s:13:"administrator";b:1;s:13:"bbp_keymaster";b:1;}'),
(1, 'wp_user_level', '10'),
(2, 'wp_capabilities', 'a:2:{s:6:"author";b:1;s:15:"bbp_participant";b:1;}'),
(2, 'wp_user_level', '2'),
(3, 'wp_capabilities', 'a:2:{s:10:"subscriber";b:1;s:15:"bbp_participant";b:1;}'),
(3, 'wp_user_level', '0');

DELETE FROM wp_options WHERE option_name IN ('siteurl','home','blogname','blogdescription','stylesheet','template','active_plugins','permalink_structure','show_on_front','page_on_front','bp-active-components','devhub_community_config');
INSERT INTO wp_options (option_name, option_value, autoload) VALUES
('siteurl', '%s', 'yes'),
('home', '%s', 'yes'),
('blogname', 'DevHub Community', 'yes'),
('blogdescription', 'Open-Source Engineering Network, Forums & Knowledge Base', 'yes'),
('stylesheet', 'ollie', 'yes'),
('template', 'ollie', 'yes'),
('permalink_structure', '/%%postname%%/', 'yes'),
('show_on_front', 'page', 'yes'),
('page_on_front', '100', 'yes'),
('active_plugins', 'a:2:{i:0;s:19:"bbpress/bbpress.php";i:1;s:24:"buddypress/bp-loader.php";}', 'yes'),
('bp-active-components', '%s', 'yes'),
('devhub_community_config', '%s', 'yes');

-- Core Ollie FSE Pages + bbPress Forum & Topic Shortcode Pages
INSERT INTO wp_posts (ID, post_author, post_date, post_date_gmt, post_content, post_title, post_excerpt, post_status, comment_status, ping_status, post_name, post_modified, post_modified_gmt, post_type, menu_order) VALUES
(100, 1, '2026-12-01 09:00:00', '2026-12-01 09:00:00', '<!-- wp:pattern {"slug":"ollie/page-home"} /-->', 'Home', 'DevHub engineering community powered by Ollie, bbPress, and BuddyPress on GoPress.', 'publish', 'closed', 'closed', 'home', '2026-12-01 09:00:00', '2026-12-01 09:00:00', 'page', 1),
(101, 1, '2026-12-01 09:05:00', '2026-12-01 09:05:00', '<!-- wp:heading {"level":1} --><h1>Community Forums</h1><!-- /wp:heading --><!-- wp:paragraph --><p>Join discussions across GoPress architecture, plugin sandboxing, and FSE theming. Visit <a href="%s/topics/">Recent Discussions</a>.</p><!-- /wp:paragraph --><!-- wp:shortcode -->[bbp-forum-index]<!-- /wp:shortcode --><!-- wp:heading {"level":3} --><h3>Community Statistics</h3><!-- /wp:heading --><!-- wp:shortcode -->[bbp-stats]<!-- /wp:shortcode -->', 'Forums', 'Browse all bbPress discussion forums.', 'publish', 'closed', 'closed', 'forums', '2026-12-01 09:05:00', '2026-12-01 09:05:00', 'page', 2),
(102, 1, '2026-12-01 09:10:00', '2026-12-01 09:10:00', '<!-- wp:heading {"level":1} --><h1>Recent Discussions</h1><!-- /wp:heading --><!-- wp:shortcode -->[bbp-topic-index]<!-- /wp:shortcode -->', 'Topics', 'Latest community forum topics.', 'publish', 'closed', 'closed', 'topics', '2026-12-01 09:10:00', '2026-12-01 09:10:00', 'page', 3),
(103, 1, '2026-12-01 09:15:00', '2026-12-01 09:15:00', '<!-- wp:pattern {"slug":"ollie/page-pricing"} /-->', 'Pricing', 'Community supporter tiers and enterprise SLA.', 'publish', 'closed', 'closed', 'pricing', '2026-12-01 09:15:00', '2026-12-01 09:15:00', 'page', 4),
(104, 1, '2026-12-01 09:20:00', '2026-12-01 09:20:00', '<!-- wp:pattern {"slug":"ollie/page-about"} /-->', 'About', 'Meet the engineers building DevHub Community.', 'publish', 'closed', 'closed', 'about', '2026-12-01 09:20:00', '2026-12-01 09:20:00', 'page', 5);

-- Editorial Blog Posts (rendered inside Ollie's blog-post-columns pattern on Home)
INSERT INTO wp_posts (ID, post_author, post_date, post_date_gmt, post_content, post_title, post_excerpt, post_status, comment_status, ping_status, post_name, post_modified, post_modified_gmt, post_type) VALUES
(201, 1, '2026-12-10 10:00:00', '2026-12-10 10:00:00', '<!-- wp:paragraph --><p>DevHub now runs Ollie, bbPress, and BuddyPress inside isolated SliceVM MicroVMs with sub-millisecond edge caching.</p><!-- /wp:paragraph -->', 'Launching DevHub on GoPress + SliceVM', 'How we migrated 1,047 PHP files from legacy WordPress to isolated OCap MicroVMs.', 'publish', 'open', 'closed', 'launching-devhub-on-gopress', '2026-12-10 10:00:00', '2026-12-10 10:00:00', 'post'),
(202, 2, '2026-12-08 15:30:00', '2026-12-08 15:30:00', '<!-- wp:paragraph --><p>A practical guide to designing responsive block themes with theme.json v3 typography scales and color tokens.</p><!-- /wp:paragraph -->', 'Mastering FSE Block Patterns with Ollie', 'Design systems, Global Styles, and zero-CSS-bloat layouts in modern WordPress.', 'publish', 'open', 'closed', 'mastering-fse-block-patterns', '2026-12-08 15:30:00', '2026-12-08 15:30:00', 'post'),
(203, 3, '2026-12-05 12:15:00', '2026-12-05 12:15:00', '<!-- wp:paragraph --><p>Capability-based sandboxing eliminates plugin RCE blast radius while preserving 100%% WordPress hook compatibility.</p><!-- /wp:paragraph -->', 'Zero-Trust Plugin Isolation Explained', 'Why per-plugin fuel, memory, and network cages change WordPress security forever.', 'publish', 'open', 'closed', 'zero-trust-plugin-isolation', '2026-12-05 12:15:00', '2026-12-05 12:15:00', 'post');

-- bbPress Forums (forum CPT)
INSERT INTO wp_posts (ID, post_author, post_date, post_date_gmt, post_content, post_title, post_excerpt, post_status, comment_status, ping_status, post_name, post_modified, post_modified_gmt, post_type, menu_order) VALUES
(301, 1, '2026-12-01 10:00:00', '2026-12-01 10:00:00', 'Discussions on the Go core engine, SliceVM isolation, Valkey caching, and PHP-to-ES2022 transpilation.', 'GoPress Core & Runtime', 'Core engine & MicroVM sandboxing.', 'publish', 'closed', 'closed', 'gopress-core-runtime', '2026-12-10 12:00:00', '2026-12-10 12:00:00', 'forum', 1),
(302, 1, '2026-12-01 10:05:00', '2026-12-01 10:05:00', 'Share patterns, theme.json design systems, WooCommerce tips, and BuddyPress/bbPress extensions.', 'Themes, FSE & Plugins', 'Block themes and plugin ecosystem.', 'publish', 'closed', 'closed', 'themes-fse-plugins', '2026-12-09 16:00:00', '2026-12-09 16:00:00', 'forum', 2),
(303, 2, '2026-12-01 10:10:00', '2026-12-01 10:10:00', 'Show off migrated production sites, benchmarks, and custom AI MCP workflows.', 'Community Showcase', 'Production sites and benchmarks.', 'publish', 'closed', 'closed', 'community-showcase', '2026-12-08 14:00:00', '2026-12-08 14:00:00', 'forum', 3);

-- bbPress Topics (topic CPT, post_parent = forum ID)
INSERT INTO wp_posts (ID, post_author, post_date, post_date_gmt, post_content, post_title, post_excerpt, post_status, comment_status, ping_status, post_name, post_modified, post_modified_gmt, post_parent, post_type) VALUES
(401, 1, '2026-12-10 11:00:00', '2026-12-10 11:00:00', '<p>Welcome to DevHub! Introduce yourself and share which WordPress themes or plugins you are running on GoPress.</p>', 'Welcome to DevHub Community — Introduce Yourself!', '', 'publish', 'closed', 'closed', 'welcome-to-devhub-community', '2026-12-10 12:00:00', '2026-12-10 12:00:00', 301, 'topic'),
(402, 2, '2026-12-09 14:00:00', '2026-12-09 14:00:00', '<p>We migrated our Ollie + bbPress + BuddyPress stack (1,047 PHP files) cleanly using gopress-migrate and saw sub-millisecond cached throughput.</p>', 'Migrating Large BuddyPress & bbPress Sites to GoPress', '', 'publish', 'closed', 'closed', 'migrating-buddypress-bbpress', '2026-12-09 16:00:00', '2026-12-09 16:00:00', 302, 'topic'),
(403, 3, '2026-12-08 13:00:00', '2026-12-08 13:00:00', '<p>Anyone connecting Claude Code or Cursor to GoPress via POST /wp-json/gopress/v1/mcp? Share your favorite skills!</p>', 'Using the Native MCP Server for Site Extensions', '', 'publish', 'closed', 'closed', 'native-mcp-server-workflows', '2026-12-08 14:00:00', '2026-12-08 14:00:00', 303, 'topic');

-- bbPress Replies (reply CPT, post_parent = topic ID)
INSERT INTO wp_posts (ID, post_author, post_date, post_date_gmt, post_content, post_title, post_excerpt, post_status, comment_status, ping_status, post_name, post_modified, post_modified_gmt, post_parent, post_type) VALUES
(501, 2, '2026-12-10 11:30:00', '2026-12-10 11:30:00', '<p>Excited to be here! Running Ollie FSE with BuddyPress + bbPress on MariaDB + Valkey.</p>', 'Reply To: Welcome to DevHub Community', '', 'publish', 'closed', 'closed', 'reply-501', '2026-12-10 11:30:00', '2026-12-10 11:30:00', 401, 'reply'),
(502, 3, '2026-12-10 12:00:00', '2026-12-10 12:00:00', '<p>The per-plugin .cas sandbox telemetry in the React Admin SPA is super helpful when profiling hooks.</p>', 'Reply To: Welcome to DevHub Community', '', 'publish', 'closed', 'closed', 'reply-502', '2026-12-10 12:00:00', '2026-12-10 12:00:00', 401, 'reply');

-- bbPress Meta (counts & hierarchy)
INSERT INTO wp_postmeta (post_id, meta_key, meta_value) VALUES
(301, '_bbp_forum_id', '301'), (301, '_bbp_topic_count', '1'), (301, '_bbp_total_topic_count', '1'), (301, '_bbp_reply_count', '2'), (301, '_bbp_total_reply_count', '2'), (301, '_bbp_last_active_time', '2026-12-10 12:00:00'), (301, '_bbp_last_active_id', '502'), (301, '_bbp_last_topic_id', '401'), (301, '_bbp_last_reply_id', '502'),
(302, '_bbp_forum_id', '302'), (302, '_bbp_topic_count', '1'), (302, '_bbp_total_topic_count', '1'), (302, '_bbp_reply_count', '0'), (302, '_bbp_total_reply_count', '0'), (302, '_bbp_last_active_time', '2026-12-09 16:00:00'), (302, '_bbp_last_active_id', '402'), (302, '_bbp_last_topic_id', '402'),
(303, '_bbp_forum_id', '303'), (303, '_bbp_topic_count', '1'), (303, '_bbp_total_topic_count', '1'), (303, '_bbp_reply_count', '0'), (303, '_bbp_total_reply_count', '0'), (303, '_bbp_last_active_time', '2026-12-08 14:00:00'), (303, '_bbp_last_active_id', '403'), (303, '_bbp_last_topic_id', '403'),
(401, '_bbp_forum_id', '301'), (401, '_bbp_topic_id', '401'), (401, '_bbp_reply_count', '2'), (401, '_bbp_voice_count', '3'), (401, '_bbp_last_active_time', '2026-12-10 12:00:00'), (401, '_bbp_last_reply_id', '502'), (401, '_bbp_last_active_id', '502'),
(402, '_bbp_forum_id', '302'), (402, '_bbp_topic_id', '402'), (402, '_bbp_reply_count', '0'), (402, '_bbp_voice_count', '1'), (402, '_bbp_last_active_time', '2026-12-09 16:00:00'), (402, '_bbp_last_active_id', '402'),
(403, '_bbp_forum_id', '303'), (403, '_bbp_topic_id', '403'), (403, '_bbp_reply_count', '0'), (403, '_bbp_voice_count', '1'), (403, '_bbp_last_active_time', '2026-12-08 14:00:00'), (403, '_bbp_last_active_id', '403'),
(501, '_bbp_forum_id', '301'), (501, '_bbp_topic_id', '401'), (501, '_bbp_reply_to', '0'),
(502, '_bbp_forum_id', '301'), (502, '_bbp_topic_id', '401'), (502, '_bbp_reply_to', '0');

INSERT INTO wp_terms (term_id, name, slug) VALUES (1, 'Engineering', 'engineering'), (2, 'Design Systems', 'design-systems');
INSERT INTO wp_term_taxonomy (term_taxonomy_id, term_id, taxonomy, description, parent, count) VALUES
(1, 1, 'category', '', 0, 2), (2, 2, 'category', '', 0, 1);
INSERT INTO wp_term_relationships (object_id, term_taxonomy_id, term_order) VALUES
(201, 1, 0), (202, 2, 0), (203, 1, 0);
`,
				adminHash, oldURL, adminHash, oldURL, adminHash, oldURL,
				oldURL, oldURL, bpActiveComps, communityCfg,
				oldURL,
			)
		},
	}
}

func registerCommerceElementor() {
	// Rich Elementor Flexbox Container JSON layouts rendered live by Elementor's frontend engine!
	// Uses single quotes for HTML/shortcode attributes inside JSON strings so SQL dumps stay valid JSON across both MariaDB and SQLite.
	homeElementorData := `[{"id":"e1a0001","elType":"container","isInner":false,"settings":{"content_width":"boxed","flex_direction":"column","align_items":"center","background_background":"classic","background_color":"#0f172a","padding":{"unit":"px","top":"88","right":"24","bottom":"88","left":"24","isLinked":false}},"elements":[{"id":"e1a0002","elType":"widget","widgetType":"heading","settings":{"title":"Build, Sandbox & Ship Modern Commerce","header_size":"h1","align":"center","title_color":"#ffffff"}},{"id":"e1a0003","elType":"widget","widgetType":"text-editor","settings":{"editor":"<p style='text-align:center;color:#cbd5e1;font-size:18px;max-width:680px;margin:0 auto;'>Atelier Studio runs unmodified <strong>Hello Elementor</strong>, <strong>Elementor</strong>, <strong>WooCommerce</strong>, and <strong>WooCommerce Stripe Payment Gateway</strong> inside isolated GoPress SliceVM MicroVMs.</p>"}},{"id":"e1a0004","elType":"widget","widgetType":"button","settings":{"text":"Browse Hardware & Kits","link":{"url":"/shop/"},"align":"center","background_color":"#6366f1"}}]},{"id":"e1b0001","elType":"container","isInner":false,"settings":{"content_width":"boxed","flex_direction":"row","flex_gap":{"size":24,"unit":"px"},"padding":{"unit":"px","top":"56","right":"24","bottom":"56","left":"24","isLinked":false}},"elements":[{"id":"e1b0002","elType":"widget","widgetType":"icon-box","settings":{"title_text":"Elementor Flexbox Engine","description_text":"Full JSON widget tree rendered live through Elementor PHP inside an isolated OCap MicroVM."}},{"id":"e1b0003","elType":"widget","widgetType":"icon-box","settings":{"title_text":"WooCommerce 11 Storefront","description_text":"Complete product catalog, cart, checkout, and Store API backed by GoPress Core."}},{"id":"e1b0004","elType":"widget","widgetType":"icon-box","settings":{"title_text":"Stripe Gateway Ready","description_text":"Official WooCommerce Stripe Gateway loaded with per-plugin OCap network allowlist controls."}}]},{"id":"e1c0001","elType":"container","isInner":false,"settings":{"content_width":"boxed","flex_direction":"column","padding":{"unit":"px","top":"24","right":"24","bottom":"72","left":"24","isLinked":false}},"elements":[{"id":"e1c0002","elType":"widget","widgetType":"heading","settings":{"title":"Featured Studio Releases","header_size":"h2","align":"center"}},{"id":"e1c0003","elType":"widget","widgetType":"shortcode","settings":{"shortcode":"[products limit='3' columns='3']"}}]}]`

	servicesElementorData := `[{"id":"e2a0001","elType":"container","isInner":false,"settings":{"content_width":"boxed","flex_direction":"column","align_items":"center","background_background":"classic","background_color":"#1e1b4b","padding":{"unit":"px","top":"72","right":"24","bottom":"72","left":"24","isLinked":false}},"elements":[{"id":"e2a0002","elType":"widget","widgetType":"heading","settings":{"title":"Engineering Plans & Stripe Billing","header_size":"h1","align":"center","title_color":"#ffffff"}},{"id":"e2a0003","elType":"widget","widgetType":"text-editor","settings":{"editor":"<p style='text-align:center;color:#c7d2fe;'>Transparent tiers for high-throughput WordPress migrations on GoPress + SliceVM.</p>"}}]},{"id":"e2b0001","elType":"container","isInner":false,"settings":{"content_width":"boxed","flex_direction":"row","flex_gap":{"size":24,"unit":"px"},"padding":{"unit":"px","top":"56","right":"24","bottom":"72","left":"24","isLinked":false}},"elements":[{"id":"e2b0002","elType":"widget","widgetType":"icon-box","settings":{"title_text":"Starter — $49/mo","description_text":"Managed GoPress binary, SQLite or MariaDB, Valkey edge cache, and automatic .cas builds."}},{"id":"e2b0003","elType":"widget","widgetType":"icon-box","settings":{"title_text":"Scale — $199/mo","description_text":"Multi-replica WooCommerce + Elementor sandboxes, Stripe webhook audit trails, and 99.95% SLA."}},{"id":"e2b0004","elType":"widget","widgetType":"icon-box","settings":{"title_text":"Enterprise — Custom","description_text":"Dedicated OCap security policies, custom Go native extensions, and 24/7 engineering support."}}]}]`

	registry["commerce"] = &TemplateSpec{
		ID:          "commerce",
		Name:        "Atelier Studio Commerce (Hello Elementor + Elementor + WooCommerce + Stripe)",
		Category:    "Elementor + WooCommerce + Stripe · ~5,500+ PHP Files",
		Description: "elementor/hello-theme (Hello Elementor) + elementor/elementor (Elementor Page Builder) + WooCommerce 11.3 + woocommerce/woocommerce-gateway-stripe (Official Stripe Payment Gateway).",
		GoPressPort: 8099,
		OraclePort:  8100,
		OldSiteURL:  "https://old-atelier-commerce.example.com",
		Theme: RepoSource{
			Slug:       "hello-elementor",
			ZipURL:     "https://downloads.wordpress.org/theme/hello-elementor.latest-stable.zip",
			ExcludeDir: []string{".git", "tests"},
		},
		Plugins: []RepoSource{
			{
				Slug:       "elementor",
				ZipURL:     "https://downloads.wordpress.org/plugin/elementor.latest-stable.zip",
				EntryRel:   "elementor.php",
				ExcludeDir: []string{".git", "tests"},
			},
			{
				Slug:       "woocommerce",
				ZipURL:     "https://downloads.wordpress.org/plugin/woocommerce.latest-stable.zip",
				EntryRel:   "woocommerce.php",
				ExcludeDir: []string{".git", "tests"},
			},
			{
				Slug:       "woocommerce-gateway-stripe",
				ZipURL:     "https://github.com/woocommerce/woocommerce-gateway-stripe/releases/download/11.3.0/woocommerce-gateway-stripe.zip",
				EntryRel:   "woocommerce-gateway-stripe.php",
				ExcludeDir: []string{".git", "tests"},
			},
		},
		Routes: []RouteSpec{
			{Path: "/", Label: "Homepage (Elementor Flexbox + WooCommerce)", MustContain: []string{"Atelier Studio", "Build, Sandbox"}},
			{Path: "/services/", Label: "Elementor Services & Pricing Page", MustContain: []string{"Engineering Plans"}},
			{Path: "/shop/", Label: "WooCommerce Product Catalog", MustContain: []string{"SliceVM Edge Dev Kit"}},
			{Path: "/checkout/", Label: "WooCommerce + Stripe Checkout", MustContain: []string{"Checkout"}},
			{Path: "/wp-json/wp/v2/posts", Label: "WP Core REST API (/posts)", MustContain: []string{"Atelier Studio"}},
			{Path: "/wp-json/wc/store/v1/products", Label: "WooCommerce Store API (/products)", MustContain: []string{"SliceVM Edge Dev Kit"}},
		},
		SeedSQL: func(oldURL, adminHash string) string {
			mustSer := func(v any) string { s, _ := phpser.Serialize(v); return s }
			activePlugins := mustSer([]any{
				"elementor/elementor.php",
				"woocommerce/woocommerce.php",
				"woocommerce-gateway-stripe/woocommerce-gateway-stripe.php",
			})
			stripeSettings := mustSer(map[string]any{
				"enabled":                                   "yes",
				"title":                                     "Credit / Debit Card (Stripe)",
				"description":                               "Pay securely via Stripe Payment Intent.",
				"testmode":                                  "yes",
				"test_publishable_key":                      "pk_" + "test_demo_placeholder_only",
				"test_secret_key":                           "sk_" + "test_demo_placeholder_only",
				"capture":                                   "yes",
				"upe_checkout_experience_enabled":           "yes",
				"upe_checkout_experience_accepted_payments": []any{"card"},
				"payment_request":                           "no",
				"logging":                                   "no",
			})
			codSettings := mustSer(map[string]any{
				"enabled":            "yes",
				"title":              "Cash on delivery",
				"description":        "Pay with cash upon delivery.",
				"instructions":       "Pay with cash upon delivery.",
				"enable_for_methods": []any{},
				"enable_for_virtual": "yes",
			})
			bacsSettings := mustSer(map[string]any{
				"enabled":      "yes",
				"title":        "Direct bank transfer",
				"description":  "Make your payment directly into our bank account.",
				"instructions": "Include your Order ID as the payment reference.",
			})
			commerceCfg := mustSer(map[string]any{
				"shop_url":     oldURL + "/shop/",
				"checkout_url": oldURL + "/checkout/",
			})
			stripeAcctCache := mustSer(map[string]any{
				"data": map[string]any{
					"id":               "acct_gopress_test_demo",
					"country":          "US",
					"default_currency": "usd",
					"charges_enabled":  true,
					"payouts_enabled":  true,
				},
				"updated": 1893456000,
				"ttl":     86400 * 365,
			})
			escSQL := func(s string) string { return strings.ReplaceAll(s, "'", "''") }
			return fmt.Sprintf(`
DELETE FROM wp_users WHERE ID = 1;
INSERT INTO wp_users (ID, user_login, user_pass, user_nicename, user_email, user_url, user_registered, user_status, display_name) VALUES
(1, 'admin', '%s', 'admin', 'admin@atelier.example', '%s', '2026-01-15 09:00:00', 0, 'Atelier Admin');

DELETE FROM wp_usermeta WHERE user_id = 1;
INSERT INTO wp_usermeta (user_id, meta_key, meta_value) VALUES
(1, 'wp_capabilities', 'a:1:{s:13:"administrator";b:1;}'),
(1, 'wp_user_level', '10');

DELETE FROM wp_options WHERE option_name IN ('siteurl','home','blogname','blogdescription','stylesheet','template','active_plugins','permalink_structure','show_on_front','page_on_front','woocommerce_shop_page_id','woocommerce_cart_page_id','woocommerce_checkout_page_id','woocommerce_currency','woocommerce_stripe_settings','woocommerce_cod_settings','woocommerce_bacs_settings','wcstripe_cache_test_account_data','elementor_experiment-container','elementor_active_kit','atelier_commerce_config');
INSERT INTO wp_options (option_name, option_value, autoload) VALUES
('siteurl', '%s', 'yes'),
('home', '%s', 'yes'),
('blogname', 'Atelier Studio', 'yes'),
('blogdescription', 'Elementor + WooCommerce + Stripe Storefront on GoPress', 'yes'),
('stylesheet', 'hello-elementor', 'yes'),
('template', 'hello-elementor', 'yes'),
('active_plugins', '%s', 'yes'),
('permalink_structure', '/%%postname%%/', 'yes'),
('show_on_front', 'page', 'yes'),
('page_on_front', '100', 'yes'),
('woocommerce_shop_page_id', '102', 'yes'),
('woocommerce_cart_page_id', '103', 'yes'),
('woocommerce_checkout_page_id', '104', 'yes'),
('woocommerce_currency', 'USD', 'yes'),
('woocommerce_stripe_settings', '%s', 'yes'),
('woocommerce_cod_settings', '%s', 'yes'),
('woocommerce_bacs_settings', '%s', 'yes'),
('wcstripe_cache_test_account_data', '%s', 'yes'),
('elementor_experiment-container', 'active', 'yes'),
('elementor_active_kit', '99', 'yes'),
('atelier_commerce_config', '%s', 'yes');

DELETE FROM wp_posts WHERE ID BETWEEN 99 AND 310;
DELETE FROM wp_postmeta WHERE post_id BETWEEN 99 AND 310;

INSERT INTO wp_posts (ID, post_author, post_date, post_date_gmt, post_content, post_title, post_excerpt, post_status, comment_status, ping_status, post_name, post_modified, post_modified_gmt, post_type, menu_order) VALUES
(99, 1, '2026-12-01 08:55:00', '2026-12-01 08:55:00', '', 'Default Kit', '', 'publish', 'closed', 'closed', 'default-kit', '2026-12-01 08:55:00', '2026-12-01 08:55:00', 'elementor_library', 0),
(100, 1, '2026-12-01 09:00:00', '2026-12-01 09:00:00', '<h1>Build, Sandbox &amp; Ship Modern Commerce</h1><p>Atelier Studio powered by Elementor, WooCommerce &amp; Stripe.</p>', 'Home', 'Atelier Studio storefront built with Elementor, WooCommerce, and Stripe.', 'publish', 'closed', 'closed', 'home', '2026-12-01 09:00:00', '2026-12-01 09:00:00', 'page', 1),
(101, 1, '2026-12-01 09:05:00', '2026-12-01 09:05:00', '<h1>Engineering Plans &amp; Stripe Billing</h1><p>Managed GoPress + SliceVM tiers.</p>', 'Services', 'Elementor-designed services and pricing page.', 'publish', 'closed', 'closed', 'services', '2026-12-01 09:05:00', '2026-12-01 09:05:00', 'page', 2),
(102, 1, '2026-12-01 09:10:00', '2026-12-01 09:10:00', '<h1>Atelier Shop</h1>[products limit="4" columns="3"]', 'Shop', 'Browse Atelier hardware & developer kits.', 'publish', 'closed', 'closed', 'shop', '2026-12-01 09:10:00', '2026-12-01 09:10:00', 'page', 3),
(103, 1, '2026-12-01 09:15:00', '2026-12-01 09:15:00', '[woocommerce_cart]', 'Cart', 'Shopping cart.', 'publish', 'closed', 'closed', 'cart', '2026-12-01 09:15:00', '2026-12-01 09:15:00', 'page', 4),
(104, 1, '2026-12-01 09:20:00', '2026-12-01 09:20:00', '<h1>Checkout</h1>[woocommerce_checkout]', 'Checkout', 'Secure Stripe + WooCommerce Checkout.', 'publish', 'closed', 'closed', 'checkout', '2026-12-01 09:20:00', '2026-12-01 09:20:00', 'page', 5),
(201, 1, '2026-12-10 10:00:00', '2026-12-10 10:00:00', '<p>Atelier Studio now runs Elementor, WooCommerce 11, and the official Stripe Payment Gateway inside isolated SliceVM MicroVMs.</p>', 'Launching Atelier Studio on GoPress', 'How we sandboxed 5,500+ PHP files across Elementor, WooCommerce, and Stripe.', 'publish', 'open', 'closed', 'launching-atelier-studio', '2026-12-10 10:00:00', '2026-12-10 10:00:00', 'post', 0),
(301, 1, '2026-12-05 10:00:00', '2026-12-05 10:00:00', '<p>Turnkey edge appliance preloaded with GoPress Core, Valkey cache, and OCap sandbox telemetry.</p>', 'SliceVM Edge Dev Kit', 'Compact edge development workstation for GoPress.', 'publish', 'closed', 'closed', 'slice-edge-dev-kit', '2026-12-05 10:00:00', '2026-12-05 10:00:00', 'product', 1),
(302, 1, '2026-12-05 10:05:00', '2026-12-05 10:05:00', '<p>Full-day architecture review, custom OCap capability hardening, and WooCommerce HPOS tuning.</p>', 'Zero-Trust Audit Pack', 'Enterprise security hardening & load testing.', 'publish', 'closed', 'closed', 'zero-trust-audit-pack', '2026-12-05 10:05:00', '2026-12-05 10:05:00', 'product', 2),
(303, 1, '2026-12-05 10:10:00', '2026-12-05 10:10:00', '<p>Bespoke Elementor &amp; FSE design system kit with Stripe Checkout blocks and theme.json v3 tokens.</p>', 'Studio Design System Kit', 'Production-ready Elementor + FSE commerce kit.', 'publish', 'closed', 'closed', 'studio-design-system-kit', '2026-12-05 10:10:00', '2026-12-05 10:10:00', 'product', 3);

INSERT INTO wp_postmeta (post_id, meta_key, meta_value) VALUES
(99, '_elementor_edit_mode', 'builder'),
(99, '_elementor_template_type', 'kit'),
(99, '_elementor_page_settings', 'a:0:{}'),
(100, '_elementor_edit_mode', 'builder'),
(100, '_elementor_template_type', 'wp-page'),
(100, '_elementor_version', '3.34.0'),
(100, '_elementor_data', '%s'),
(101, '_elementor_edit_mode', 'builder'),
(101, '_elementor_template_type', 'wp-page'),
(101, '_elementor_version', '3.34.0'),
(101, '_elementor_data', '%s'),
(301, '_sku', 'GP-EDGE-01'), (301, '_regular_price', '299'), (301, '_price', '299'), (301, '_stock_status', 'instock'), (301, '_virtual', 'no'), (301, '_downloadable', 'no'), (301, '_visibility', 'visible'),
(302, '_sku', 'GP-AUDIT-02'), (302, '_regular_price', '499'), (302, '_price', '499'), (302, '_stock_status', 'instock'), (302, '_virtual', 'yes'), (302, '_downloadable', 'no'), (302, '_visibility', 'visible'),
(303, '_sku', 'GP-KIT-03'), (303, '_regular_price', '149'), (303, '_price', '149'), (303, '_stock_status', 'instock'), (303, '_virtual', 'yes'), (303, '_downloadable', 'yes'), (303, '_visibility', 'visible');
`,
				adminHash, oldURL,
				oldURL, oldURL, escSQL(activePlugins), escSQL(stripeSettings), escSQL(codSettings), escSQL(bacsSettings), escSQL(stripeAcctCache), escSQL(commerceCfg),
				escSQL(homeElementorData), escSQL(servicesElementorData),
			)
		},
	}
}
