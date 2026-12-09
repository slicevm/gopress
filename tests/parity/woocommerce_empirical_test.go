package parity

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

	// Clone core WordPress table structures from `wordpress` DB into `wc_phaseb_test`
	for _, tbl := range []string{
		"wp_options", "wp_posts", "wp_postmeta", "wp_users", "wp_usermeta",
		"wp_terms", "wp_term_taxonomy", "wp_term_relationships", "wp_termmeta",
		"wp_comments", "wp_commentmeta", "wp_links",
	} {
		if _, err := wpdb.Exec(ctx, fmt.Sprintf("CREATE TABLE IF NOT EXISTS wc_phaseb_test.%s LIKE wordpress.%s", tbl, tbl)); err != nil {
			t.Fatalf("clone %s: %v", tbl, err)
		}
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
	diagSrc, err := os.ReadFile(filepath.Join(tsDir, "diag_boot.ts"))
	if err != nil {
		t.Fatalf("read diag_boot.ts: %v", err)
	}
	lines := strings.Split(string(diagSrc), "\n")
	var imports, regs []string
	for _, l := range lines {
		if strings.HasPrefix(l, `import { register as reg_`) {
			imports = append(imports, l)
		} else if strings.HasPrefix(l, "  reg_") {
			regs = append(regs, l)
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
bridge.reqId = "wc_phaseb_req_1";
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
console.log("[1] Booted WooCommerce in", Date.now() - t0, "ms");

// Step 2: Run REAL WC_Install::create_tables() via dbDelta()!
try {
  const tInst = Date.now();
  const WC_Install = ctx.getClass("WC_Install", true);
  if (WC_Install && typeof WC_Install.__m_create_tables === "function") {
    const res = WC_Install.__m_create_tables();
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
      console.log("[3] wc_get_product() returned:", loaded, "get_post_type:", ctx.callFn("get_post_type", [prodId]), "get_post:", JSON.stringify(ctx.callFn("get_post", [prodId])));
      try {
        const p2 = new ProdCls(prodId);
        console.log("[3] direct new ProdCls(prodId) OK -> name:", p2.__m_get_name(), "| price:", p2.__m_get_price());
      } catch (e2: any) {
        console.log("[3] direct new ProdCls(prodId) THREW:", e2 && e2.stack ? e2.stack : e2);
      }
    }
  } else {
    console.log("[3] WC_Product_Simple class NOT FOUND");
  }
} catch (e: any) {
  console.log("[3] Product ERROR:", e && e.stack ? e.stack : e);
}

// Step 4: Render [products] shortcode!
try {
  const html = ctx.callFn("do_shortcode", ["[products]"]);
  console.log("[4] [products] shortcode len:", String(html).length, "| preview:", String(html).slice(0, 400).replace(/\s+/g, " "));
} catch (e: any) {
  console.log("[4] [products] ERROR:", e && e.stack ? e.stack : e);
}

// Step 5: Initialize guest session + cart, add product to cart, verify subtotal & Set-Cookie!
try {
  const wc = ctx.callFn("WC", []);
  if (wc) {
    console.log("[5a] initializing session...");
    if (typeof wc.__m_initialize_session === "function") wc.__m_initialize_session();
    console.log("[5b] session initialized:", Boolean(wc.session), "| initializing cart...");
    if (typeof wc.__m_initialize_cart === "function") wc.__m_initialize_cart();
    console.log("[5c] cart initialized:", Boolean(wc.cart), "| setting session cookie...");
    if (wc.session && typeof wc.session.__m_set_customer_session_cookie === "function") {
      wc.session.__m_set_customer_session_cookie(true);
    }
    console.log("[5d] adding to cart prodId=", prodId);
    if (wc.cart && prodId > 0) {
      const key = wc.cart.__m_add_to_cart(prodId, 2);
      wc.cart.__m_calculate_totals();
      console.log("[5] add_to_cart key:", key, "| count:", wc.cart.__m_get_cart_contents_count(), "| subtotal:", wc.cart.__m_get_subtotal(), "| total:", wc.cart.__m_get_total("edit"));
    } else {
      console.log("[5] wc.cart:", Boolean(wc.cart), "prodId:", prodId);
    }
    if (wc.session && typeof wc.session.__m_save_data === "function") {
      wc.session.__m_save_data();
    }
    console.log("[5] Set-Cookie headers emitted:", ctx.responseHeaders.filter((h: any) => h.name.toLowerCase() === "set-cookie"));
  }
} catch (e: any) {
  console.log("[5] Cart/Session ERROR:", e && e.stack ? e.stack : e);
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
	if len(wcTables) < 30 {
		t.Fatalf("expected >= 30 WooCommerce custom tables, got %d", len(wcTables))
	}
	for _, want := range []string{
		"name: GoPress Mechanical Keyboard | sku: GP-KB-01 | price: 149.99",
		"count: 2 | subtotal: 299.98",
		"wp_woocommerce_session_",
		"woocommerce_items_in_cart=1",
	} {
		if !strings.Contains(outStr, want) {
			t.Errorf("missing expected WooCommerce empirical output %q", want)
		}
	}
}
