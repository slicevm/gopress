package parity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gopress/gopress/internal/config"
	"github.com/gopress/gopress/internal/db"
	"github.com/gopress/gopress/internal/lifecycle"
	"github.com/gopress/gopress/internal/query"
	gpruntime "github.com/gopress/gopress/internal/runtime"
)

func TestWooCommercePhaseBEmpirical(t *testing.T) {
	if os.Getenv("GOPRESS_WC_EMPIRICAL") != "1" {
		t.Skip("set GOPRESS_WC_EMPIRICAL=1 to run live WooCommerce 11.3.1 MariaDB + SliceVM empirical suite")
	}
	ctx := context.Background()
	dsn := "wordpress:wordpress_dev_pass@tcp(127.0.0.1:3307)/wc_phaseb_test?parseTime=false"
	wpdb, err := db.Open("mysql", dsn, "wp_")
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}
	defer wpdb.Close()

	// Clone core WordPress table structures from `wordpress` DB into `wc_phaseb_test` and reset test rows for determinism
	for _, tbl := range []string{
		"wp_options", "wp_posts", "wp_postmeta", "wp_users", "wp_usermeta",
		"wp_terms", "wp_term_taxonomy", "wp_term_relationships", "wp_termmeta",
		"wp_comments", "wp_commentmeta", "wp_links",
	} {
		if _, err := wpdb.Exec(ctx, fmt.Sprintf("CREATE TABLE IF NOT EXISTS wc_phaseb_test.%s LIKE wordpress.%s", tbl, tbl)); err != nil {
			t.Fatalf("clone %s: %v", tbl, err)
		}
	}
	for _, tbl := range []string{
		"wp_posts", "wp_postmeta", "wp_term_relationships", "wp_comments", "wp_commentmeta",
		"wp_wc_product_meta_lookup", "wp_woocommerce_sessions", "wp_wc_orders",
		"wp_wc_order_addresses", "wp_wc_order_operational_data", "wp_wc_orders_meta",
		"wp_woocommerce_order_items", "wp_woocommerce_order_itemmeta",
	} {
		_, _ = wpdb.Exec(ctx, fmt.Sprintf("TRUNCATE TABLE wc_phaseb_test.%s", tbl))
	}

	cfg := config.FromEnv()
	cfg.DBDriver = "mysql"
	cfg.DBDSN = dsn
	cfg.MailHost = ""
	cfg.SiteURL = "http://localhost:8080"
	cfg.HomeURL = "http://localhost:8080"

	eng, err := lifecycle.NewEngine(ctx, cfg, wpdb)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	_ = eng.Options.Update(ctx, "siteurl", "http://localhost:8080")
	_ = eng.Options.Update(ctx, "home", "http://localhost:8080")
	_ = eng.Options.Update(ctx, "blogname", "GoPress Woo Store")
	_ = eng.Options.Update(ctx, "permalink_structure", "/%postname%/")
	_ = eng.Options.Update(ctx, "woocommerce_currency", "USD")
	_ = eng.Options.Update(ctx, "woocommerce_default_country", "US:CA")

	rpcCalls := 0
	rpcSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req lifecycle.HostCallRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, `{"ok":false,"error":"bad json"}`, 400)
			return
		}
		rpcCalls++
		resp := eng.HandleHostCall(r.Context(), req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer rpcSrv.Close()

	tsDir := os.Getenv("GOPRESS_WC_TS_DIR")
	if tsDir == "" {
		tsDir = `C:\Users\shlom\.gemini\antigravity\brain\66c59948-2ec5-4e15-9046-b549b0122f68\scratch\wc_bundle\plugins\woocommerce\ts`
	}
	entryPath := filepath.Join(tsDir, "index.ts")
	if _, err := os.Stat(entryPath); err != nil {
		entryPath = filepath.Join(tsDir, "diag_boot.ts")
	}
	diagSrc, err := os.ReadFile(entryPath)
	if err != nil {
		t.Fatalf("read %s: %v", entryPath, err)
	}
	lines := strings.Split(string(diagSrc), "\n")
	var imports, regs []string
	for _, l := range lines {
		trim := strings.TrimSpace(l)
		if strings.HasPrefix(trim, `import { register as reg_`) {
			imports = append(imports, trim)
		} else if strings.HasPrefix(trim, "reg_") && strings.HasSuffix(trim, "(ctx);") {
			regs = append(regs, "  "+trim)
		}
	}

	var b strings.Builder
	b.WriteString(`import { PhpContext } from "./runtime/php-rt/context.ts";` + "\n")
	b.WriteString(`import { HostBridge } from "./runtime/wp-sdk/bridge.ts";` + "\n")
	b.WriteString(`import { installWordPressAPI } from "./runtime/wp-sdk/wp_api.ts";` + "\n")
	for _, imp := range imports {
		b.WriteString(imp + "\n")
	}
	fmt.Fprintf(&b, `
const t0 = Date.now();
const ctx = new PhpContext();
const bridge = new HostBridge({ rpcUrl: %q, token: "", homeUrl: "http://localhost:8080", siteUrl: "http://localhost:8080", themeSlug: "twentytwentyone" });
bridge.reqId = "wc_phasec_req_1";
bridge.seedOptions({
  blogname: "GoPress Woo Store",
  siteurl: "http://localhost:8080",
  home: "http://localhost:8080",
  permalink_structure: "/%%postname%%/",
  woocommerce_currency: "USD",
  woocommerce_default_country: "US:CA",
});
const state = { query: null, posts: [], postIdx: -1, currentPost: null, user: null, themeSlug: "twentytwentyone", parentThemeSlug: "", isAdmin: false };
installWordPressAPI(ctx, bridge, state);
`, rpcSrv.URL)
	for _, r := range regs {
		b.WriteString(r + "\n")
	}
	b.WriteString(`
ctx.requireFile("plugins/woocommerce/woocommerce.php", true, false);
ctx.callFn("do_action", ["plugins_loaded"]);
ctx.callFn("do_action", ["setup_theme"]);
ctx.callFn("do_action", ["after_setup_theme"]);
ctx.callFn("do_action", ["init"]);
ctx.callFn("do_action", ["wp_loaded"]);
ctx.callFn("do_action", ["rest_api_init"]);
console.log("[1] Booted WooCommerce in", Date.now() - t0, "ms");

// Step 2: Run REAL WC_Install::create_tables() + create_terms() via dbDelta()!
try {
  const tInst = Date.now();
  const WC_Install = ctx.getClass("WC_Install", true);
  if (WC_Install && typeof WC_Install.__m_create_tables === "function") {
    const res = WC_Install.__m_create_tables();
    if (typeof WC_Install.__m_create_terms === "function") WC_Install.__m_create_terms();
    console.log("[2] WC_Install::create_tables() OK in", Date.now() - tInst, "ms | result:", res instanceof Object && typeof res.toPlain === "function" ? JSON.stringify(res.toPlain()) : res);
  } else {
    console.log("[2] WC_Install class:", Boolean(WC_Install));
  }
} catch (e: any) {
  console.log("[2] WC_Install ERROR:", e && e.stack ? e.stack : e);
}

// Step 3: Create a REAL WC_Product_Simple and save to MariaDB!
let prodId = 0;
try {
  const tProd = Date.now();
  const ProdCls = ctx.getClass("WC_Product_Simple", true);
  if (ProdCls) {
    const p = new ProdCls();
    p.__m_set_name("GoPress Mechanical Keyboard");
    p.__m_set_status("publish");
    p.__m_set_catalog_visibility("visible");
    p.__m_set_regular_price("149.99");
    p.__m_set_price("149.99");
    p.__m_set_sku("GP-KB-01");
    p.__m_set_description("Ultra-fast GoPress keyboard.");
    prodId = Number(p.__m_save()) || 0;
    console.log("[3] WC_Product_Simple->save() -> ID:", prodId, "in", Date.now() - tProd, "ms");
    const loaded = ctx.callFn("wc_get_product", [prodId]);
    if (loaded) {
      console.log("[3] wc_get_product() -> name:", loaded.__m_get_name(), "| sku:", loaded.__m_get_sku(), "| price:", loaded.__m_get_price(), "| html:", loaded.__m_get_price_html());
    } else {
      console.log("[3] wc_get_product() returned:", loaded);
    }
  }
} catch (e: any) {
  console.log("[3] Product ERROR:", e && e.stack ? e.stack : e);
}

// Step 4: Render [products cache="false"] shortcode!
try {
  const html = ctx.callFn("do_shortcode", ['[products cache="false"]']);
  console.log("[4] [products] shortcode len:", String(html).length, "| preview:", String(html).slice(0, 600).replace(/\s+/g, " "));
} catch (e: any) {
  console.log("[4] [products] ERROR:", e && e.stack ? e.stack : e);
}

// Step 5: Initialize guest session + cart, add product to cart, verify subtotal, grand total & Set-Cookie!
try {
  const wc = ctx.callFn("WC", []);
  if (wc) {
    if (typeof wc.__m_initialize_session === "function") wc.__m_initialize_session();
    if (typeof wc.__m_initialize_cart === "function") wc.__m_initialize_cart();
    if (wc.session && typeof wc.session.__m_set_customer_session_cookie === "function") {
      wc.session.__m_set_customer_session_cookie(true);
    }
    if (wc.cart && prodId > 0) {
      const key = wc.cart.__m_add_to_cart(prodId, 2);
      wc.cart.__m_calculate_totals();
      console.log("[5] add_to_cart key:", key, "| count:", wc.cart.__m_get_cart_contents_count(), "| subtotal:", wc.cart.__m_get_subtotal(), "| total:", wc.cart.__m_get_total("edit"));
    }
    if (wc.session && typeof wc.session.__m_save_data === "function") {
      wc.session.__m_save_data();
    }
    console.log("[5] Set-Cookie headers emitted:", ctx.responseHeaders.filter((h: any) => h.name.toLowerCase() === "set-cookie"));
  }
} catch (e: any) {
  console.log("[5] Cart/Session ERROR:", e && e.stack ? e.stack : e);
}

// Step 6: Create and persist a REAL WC_Order, then reload via wc_get_order()!
try {
  const order = ctx.callFn("wc_create_order", []);
  if (order && prodId > 0) {
    const prod = ctx.callFn("wc_get_product", [prodId]);
    order.__m_add_product(prod, 2);
    order.__m_set_billing_first_name("Ada");
    order.__m_set_billing_last_name("Lovelace");
    order.__m_set_billing_email("ada@gopress.dev");
    order.__m_set_billing_city("San Francisco");
    order.__m_set_billing_country("US");
    order.__m_calculate_totals();
    const oid = order.__m_save();
    const reloaded = ctx.callFn("wc_get_order", [oid]);
    console.log("[6] WC_Order saved ID:", oid, "| liveTotal:", order.__m_get_total(), "| reloaded:", Boolean(reloaded), "| total:", reloaded?.__m_get_total?.(), "| email:", reloaded?.__m_get_billing_email?.(), "| name:", reloaded?.__m_get_formatted_billing_full_name?.(), "| items:", reloaded?.__m_get_items?.()?.length, "| status:", reloaded?.__m_get_status?.());
    if (!reloaded) {
      const dsCls = ctx.getClass("WC_Data_Store", true);
      const ds = dsCls.__m_load("order");
      console.log("[6] debug ds:", ds?.__m_get_current_class_name?.(), "order_type:", ds?.__m_get_order_type?.(oid), "post:", JSON.stringify(ctx.callFn("get_post", [oid])));
    }
  }
} catch (e: any) {
  console.log("[6] Order ERROR:", e && e.stack ? e.stack : e);
}

// Step 7: Inspect & invoke a registered WooCommerce REST route (/wc/store/v1/products or /wc/v3/products)!
try {
  let matchedRoute: any = null;
  const wcRoutes: string[] = [];
  for (const r of bridge.restRoutes.values()) {
    const full = "/" + r.namespace.replace(/^\/+|\/+$/g, "") + "/" + r.route.replace(/^\/+/, "");
    wcRoutes.push(full);
    if (!matchedRoute && (full === "/wc/store/v1/products" || full === "/wc/v3/products") && r.methods.includes("GET")) {
      matchedRoute = { full, r };
    }
  }
  console.log("[7] REST routes registered:", wcRoutes.length, "| sample:", wcRoutes.slice(0, 8).join(", "));
  if (matchedRoute) {
    const ReqCls = ctx.getClass("WP_REST_Request", false);
    const req = new ReqCls("GET", matchedRoute.full);
    const resp = ctx.callCallable(matchedRoute.r.cb, [req]);
    const data = resp && typeof resp.get_data === "function" ? resp.get_data() : resp;
    const plain = data && typeof data.toPlain === "function" ? data.toPlain() : data;
    console.log("[7] REST", matchedRoute.full, "respType:", resp?.constructor?.name, "preview:", JSON.stringify(plain).slice(0, 400));
  }
} catch (e: any) {
  console.log("[7] REST ERROR:", e && e.stack ? e.stack : e);
}
`)

	testScript := filepath.Join(tsDir, "phaseb_wc_test.ts")
	_ = os.WriteFile(testScript, []byte(b.String()), 0o644)

	tStart := time.Now()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "npx.cmd", "--yes", "@slicevm/cli", "run", testScript,
			"--allow-net=127.0.0.1", "--allow-private-networks", "--memory=268435456", "--fuel=1000000000")
	} else {
		cmd = exec.CommandContext(ctx, "npx", "--yes", "@slicevm/cli", "run", testScript,
			"--allow-net=127.0.0.1", "--allow-private-networks", "--memory=268435456", "--fuel=1000000000")
	}
	outBytes, runErr := cmd.CombinedOutput()
	outStr := string(outBytes)
	t.Logf("\n--- SliceVM Output (%v, host RPC calls: %d) ---\n%s", time.Since(tStart), rpcCalls, outStr)

	tables, _ := wpdb.GetCol(ctx, "SHOW TABLES")
	var wcTables []string
	for _, tbl := range tables {
		s := fmt.Sprint(tbl)
		if strings.Contains(s, "wc_") || strings.Contains(s, "woocommerce") {
			wcTables = append(wcTables, s)
		}
	}
	t.Logf("Total MariaDB tables: %d | WooCommerce custom tables (%d): %v", len(tables), len(wcTables), wcTables)
	sessCnt, _ := wpdb.GetVar(ctx, "SELECT COUNT(*) FROM wp_woocommerce_sessions")
	t.Logf("Rows in wp_woocommerce_sessions: %v", sessCnt)
	if runErr != nil {
		t.Fatalf("SliceVM run failed: %v", runErr)
	}
	if len(wcTables) < 36 {
		t.Fatalf("expected >= 36 WooCommerce custom tables (including HPOS), got %d", len(wcTables))
	}
	for _, want := range []string{
		"name: GoPress Mechanical Keyboard | sku: GP-KB-01 | price: 149.99",
		`<h2 class="woocommerce-loop-product__title">GoPress Mechanical Keyboard</h2>`,
		`href="http://localhost:8080/product/gopress-mechanical-keyboard/"`,
		"count: 2 | subtotal: 299.98 | total: 299.98",
		"wp_woocommerce_session_",
		"woocommerce_items_in_cart=1",
		"reloaded: true | total: 299.98 | email: ada@gopress.dev | name: Ada Lovelace | items: 1 | status: pending",
		`REST /wc/store/v1/products respType: WP_REST_Response_RT preview: [{"id":1,"name":"GoPress Mechanical Keyboard"`,
	} {
		if !strings.Contains(outStr, want) {
			t.Errorf("missing expected WooCommerce empirical output %q", want)
		}
	}
}

// TestWooCommercePhaseDHTTPStorefrontAndCheckout boots a REAL warm WooCommerce 11.3.1 SliceVM
// sandbox behind GoPress's live Engine + SandboxManager + MariaDB 11.4 and exercises full
// multi-request HTTP storefront, Store API, AJAX cart, session cookie persistence, and checkout!
func TestWooCommercePhaseDHTTPStorefrontAndCheckout(t *testing.T) {
	if os.Getenv("GOPRESS_WC_EMPIRICAL") != "1" {
		t.Skip("set GOPRESS_WC_EMPIRICAL=1 to run live WooCommerce 11.3.1 HTTP storefront + checkout suite")
	}
	bundleDir := os.Getenv("GOPRESS_WC_BUNDLE_DIR")
	if bundleDir == "" {
		bundleDir = `C:\Users\shlom\.gemini\antigravity\brain\66c59948-2ec5-4e15-9046-b549b0122f68\scratch\wc_bundle`
	}
	if _, err := os.Stat(filepath.Join(bundleDir, "plugins", "woocommerce", "plugin.cas")); err != nil {
		t.Skipf("woocommerce plugin.cas not found in %s: %v", bundleDir, err)
	}

	ctx := context.Background()
	dsn := "wordpress:wordpress_dev_pass@tcp(127.0.0.1:3307)/wc_phaseb_test?parseTime=false"
	wpdb, err := db.Open("mysql", dsn, "wp_")
	if err != nil {
		t.Fatalf("open mysql: %v", err)
	}
	defer wpdb.Close()

	cfg := config.FromEnv()
	cfg.DBDriver = "mysql"
	cfg.DBDSN = dsn
	cfg.MailHost = ""

	eng, err := lifecycle.NewEngine(ctx, cfg, wpdb)
	if err != nil {
		t.Fatalf("new engine: %v", err)
	}
	// Enable WooCommerce plugin + COD gateway for end-to-end checkout verification
	_ = eng.Options.Update(ctx, "active_plugins", []any{"woocommerce/woocommerce.php"})
	_ = eng.Options.Update(ctx, "permalink_structure", "/%postname%/")
	_ = eng.Options.Update(ctx, "woocommerce_cod_settings", map[string]any{
		"enabled":      "yes",
		"title":        "Cash on delivery",
		"description":  "Pay with cash upon delivery.",
		"instructions": "Pay with cash upon delivery.",
	})
	eng.ReloadSiteState(ctx)

	// Ensure Shop, Cart, and Checkout pages exist and wire WooCommerce's page ID options to them
	// (preventing stale IDs from earlier test runs from colliding with products or orders).
	ensurePage := func(slug, title, content string) int64 {
		if existing, _ := eng.Repo.GetPostByPath(ctx, slug, "page"); existing != nil {
			return existing.ID
		}
		id, _ := eng.Repo.InsertPost(ctx, query.Post{
			PostAuthor:  1,
			PostTitle:   title,
			PostName:    slug,
			PostContent: content,
			PostStatus:  "publish",
			PostType:    "page",
		})
		return id
	}
	shopPageID := ensurePage("shop", "Shop", `[products cache="false"]`)
	cartPageID := ensurePage("cart", "Cart", `[woocommerce_cart]`)
	checkoutPageID := ensurePage("checkout", "Checkout", `[woocommerce_checkout]`)
	_ = eng.Options.Update(ctx, "woocommerce_shop_page_id", shopPageID)
	_ = eng.Options.Update(ctx, "woocommerce_cart_page_id", cartPageID)
	_ = eng.Options.Update(ctx, "woocommerce_checkout_page_id", checkoutPageID)
	_ = eng.Options.Update(ctx, "woocommerce_myaccount_page_id", 0)

	srv := httptest.NewServer(eng)
	defer srv.Close()
	cfg.SiteURL = srv.URL
	cfg.HomeURL = srv.URL
	_ = eng.Options.Update(ctx, "siteurl", srv.URL)
	_ = eng.Options.Update(ctx, "home", srv.URL)

	tBoot := time.Now()
	mgr, err := gpruntime.StartSandboxManager(ctx, eng, bundleDir, "", cfg.SecretList())
	if err != nil {
		t.Fatalf("StartSandboxManager: %v", err)
	}
	defer mgr.Close()
	t.Logf("[D0] Warm WooCommerce SandboxManager online in %v", time.Since(tBoot))

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second}

	// 1. Live HTTP Storefront Page: GET /shop/ (renders [products cache="false"] via warm sandbox)
	resp1, err := client.Get(srv.URL + "/shop/")
	if err != nil {
		t.Fatalf("GET /shop/: %v", err)
	}
	body1, _ := io.ReadAll(resp1.Body)
	resp1.Body.Close()
	t.Logf("[D1] GET /shop/ -> status=%d len=%d", resp1.StatusCode, len(body1))
	if resp1.StatusCode != 200 || !strings.Contains(string(body1), "GoPress Mechanical Keyboard") {
		t.Fatalf("GET /shop/ expected 200 with product HTML, got status=%d preview=%q", resp1.StatusCode, string(body1[:minInt(len(body1), 400)]))
	}

	// 2. Live HTTP Store API: GET /wp-json/wc/store/v1/products
	resp2, err := client.Get(srv.URL + "/wp-json/wc/store/v1/products")
	if err != nil {
		t.Fatalf("GET /wp-json/wc/store/v1/products: %v", err)
	}
	body2, _ := io.ReadAll(resp2.Body)
	resp2.Body.Close()
	t.Logf("[D2] GET /wp-json/wc/store/v1/products -> status=%d ct=%q", resp2.StatusCode, resp2.Header.Get("Content-Type"))
	if resp2.StatusCode != 200 || !strings.Contains(string(body2), "GoPress Mechanical Keyboard") {
		t.Fatalf("GET /wp-json/wc/store/v1/products failed: status=%d body=%s", resp2.StatusCode, string(body2))
	}

	// 3. Live HTTP Store API Cart: GET /wp-json/wc/store/v1/cart (obtains Nonce + Cart-Token)
	resp3, err := client.Get(srv.URL + "/wp-json/wc/store/v1/cart")
	if err != nil {
		t.Fatalf("GET /wp-json/wc/store/v1/cart: %v", err)
	}
	body3, _ := io.ReadAll(resp3.Body)
	resp3.Body.Close()
	nonce := resp3.Header.Get("Nonce")
	cartToken := resp3.Header.Get("Cart-Token")
	t.Logf("[D3] GET /wp-json/wc/store/v1/cart -> status=%d Nonce=%q Cart-Token-len=%d", resp3.StatusCode, nonce, len(cartToken))
	if resp3.StatusCode != 200 || nonce == "" || len(cartToken) < 50 {
		t.Fatalf("GET /wp-json/wc/store/v1/cart failed: status=%d nonce=%q tokenLen=%d body=%s", resp3.StatusCode, nonce, len(cartToken), string(body3))
	}

	// 4. Live HTTP AJAX Add-to-Cart: POST /?wc-ajax=add_to_cart (form body + real Set-Cookie!)
	form := url.Values{"product_id": {"1"}, "quantity": {"2"}}
	req4, _ := http.NewRequest(http.MethodPost, srv.URL+"/?wc-ajax=add_to_cart", strings.NewReader(form.Encode()))
	req4.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req4.Header.Set("X-Requested-With", "XMLHttpRequest")
	resp4, err := client.Do(req4)
	if err != nil {
		t.Fatalf("POST /?wc-ajax=add_to_cart: %v", err)
	}
	body4, _ := io.ReadAll(resp4.Body)
	resp4.Body.Close()
	cookies4 := strings.Join(resp4.Header.Values("Set-Cookie"), "; ")
	t.Logf("[D4] POST /?wc-ajax=add_to_cart -> status=%d ct=%q cookies=%d", resp4.StatusCode, resp4.Header.Get("Content-Type"), len(resp4.Header.Values("Set-Cookie")))
	if resp4.StatusCode != 200 || !strings.Contains(resp4.Header.Get("Content-Type"), "application/json") ||
		!strings.Contains(string(body4), `"fragments"`) || !strings.Contains(cookies4, "wp_woocommerce_session_") {
		t.Fatalf("POST /?wc-ajax=add_to_cart failed: status=%d ct=%q cookies=%q body=%s",
			resp4.StatusCode, resp4.Header.Get("Content-Type"), cookies4, string(body4[:minInt(len(body4), 400)]))
	}

	// 5. Live HTTP Store API Cart Add Item (JSON POST with Nonce + Cart-Token -> persists wp_woocommerce_sessions on shutdown)
	addPayload := `{"id":1,"quantity":2}`
	req5, _ := http.NewRequest(http.MethodPost, srv.URL+"/wp-json/wc/store/v1/cart/add-item", bytes.NewBufferString(addPayload))
	req5.Header.Set("Content-Type", "application/json")
	req5.Header.Set("Nonce", nonce)
	req5.Header.Set("Cart-Token", cartToken)
	resp5, err := client.Do(req5)
	if err != nil {
		t.Fatalf("POST /wp-json/wc/store/v1/cart/add-item: %v", err)
	}
	body5, _ := io.ReadAll(resp5.Body)
	resp5.Body.Close()
	if ct2 := resp5.Header.Get("Cart-Token"); ct2 != "" {
		cartToken = ct2
	}
	if n2 := resp5.Header.Get("Nonce"); n2 != "" {
		nonce = n2
	}
	t.Logf("[D5] POST /wp-json/wc/store/v1/cart/add-item -> status=%d", resp5.StatusCode)
	if resp5.StatusCode != 201 || !strings.Contains(string(body5), `"items_count":2`) || !strings.Contains(string(body5), `"29998"`) {
		t.Fatalf("POST /wp-json/wc/store/v1/cart/add-item failed: status=%d body=%s", resp5.StatusCode, string(body5[:minInt(len(body5), 500)]))
	}

	// 6. Brand-new HTTP GET /wp-json/wc/store/v1/cart carrying ONLY Cookie Jar + Cart-Token -> verify cross-request DB session persistence!
	req6, _ := http.NewRequest(http.MethodGet, srv.URL+"/wp-json/wc/store/v1/cart", nil)
	req6.Header.Set("Cart-Token", cartToken)
	resp6, err := client.Do(req6)
	if err != nil {
		t.Fatalf("GET /wp-json/wc/store/v1/cart (verify): %v", err)
	}
	body6, _ := io.ReadAll(resp6.Body)
	resp6.Body.Close()
	t.Logf("[D6] GET /wp-json/wc/store/v1/cart (cross-request) -> status=%d", resp6.StatusCode)
	if resp6.StatusCode != 200 || !strings.Contains(string(body6), `"items_count":2`) || !strings.Contains(string(body6), `"29998"`) {
		t.Fatalf("cross-request cart reload failed: status=%d body=%s", resp6.StatusCode, string(body6[:minInt(len(body6), 500)]))
	}

	// 7. Live HTTP Store API Checkout: POST /wp-json/wc/store/v1/checkout (COD payment gateway -> persisted order in MariaDB!)
	checkoutBody := `{"billing_address":{"first_name":"Grace","last_name":"Hopper","address_1":"101 Compiler Way","city":"Arlington","state":"VA","postcode":"22201","country":"US","email":"grace@gopress.dev","phone":"555-0100"},"shipping_address":{"first_name":"Grace","last_name":"Hopper","address_1":"101 Compiler Way","city":"Arlington","state":"VA","postcode":"22201","country":"US"},"payment_method":"cod"}`
	req7, _ := http.NewRequest(http.MethodPost, srv.URL+"/wp-json/wc/store/v1/checkout", bytes.NewBufferString(checkoutBody))
	req7.Header.Set("Content-Type", "application/json")
	req7.Header.Set("Nonce", nonce)
	req7.Header.Set("Cart-Token", cartToken)
	resp7, err := client.Do(req7)
	if err != nil {
		t.Fatalf("POST /wp-json/wc/store/v1/checkout: %v", err)
	}
	body7, _ := io.ReadAll(resp7.Body)
	resp7.Body.Close()
	var chkResp struct {
		OrderID       int64  `json:"order_id"`
		PaymentMethod string `json:"payment_method"`
	}
	_ = json.Unmarshal(body7, &chkResp)
	t.Logf("[D7] POST /wp-json/wc/store/v1/checkout -> status=%d order_id=%d payment_method=%q", resp7.StatusCode, chkResp.OrderID, chkResp.PaymentMethod)
	if resp7.StatusCode != 200 || chkResp.OrderID <= 0 || chkResp.PaymentMethod != "cod" {
		t.Fatalf("checkout failed: status=%d body=%s", resp7.StatusCode, string(body7[:minInt(len(body7), 500)]))
	}
	// Verify order persisted directly in MariaDB
	rawEmail, _ := wpdb.GetVar(ctx, "SELECT meta_value FROM wp_postmeta WHERE post_id = ? AND meta_key = '_billing_email' LIMIT 1", chkResp.OrderID)
	rawTotal, _ := wpdb.GetVar(ctx, "SELECT meta_value FROM wp_postmeta WHERE post_id = ? AND meta_key = '_order_total' LIMIT 1", chkResp.OrderID)
	orderEmail, orderTotal := fmt.Sprint(rawEmail), fmt.Sprint(rawTotal)
	t.Logf("[D7-DB] MariaDB order #%d verified: email=%q total=%q", chkResp.OrderID, orderEmail, orderTotal)
	if orderEmail != "grace@gopress.dev" || orderTotal != "299.98" {
		t.Fatalf("MariaDB order #%d mismatch: email=%q total=%q", chkResp.OrderID, orderEmail, orderTotal)
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
