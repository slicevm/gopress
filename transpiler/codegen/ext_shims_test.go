package codegen

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gopress/gopress/transpiler/astbridge"
)

func TestIntlAndMemoryLimitCompatShims(t *testing.T) {
	ctx := context.Background()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("abs repoRoot: %v", err)
	}
	p := astbridge.NewNikicParser(repoRoot)
	phpSrc := `<?php
$nf = new NumberFormatter('en_US', NumberFormatter::CURRENCY);
$col = new Collator('en_US');
$arr = ['b', 'a', 'c'];
$col->sort($arr);
echo json_encode([
  'ext_gd'      => extension_loaded('gd'),
  'ext_zip'     => extension_loaded('zip'),
  'ext_intl'    => extension_loaded('intl'),
  'hr_256m'     => wp_convert_hr_to_bytes('256M'),
  'hr_2g'       => wp_convert_hr_to_bytes('2G'),
  'currency'    => $nf->formatCurrency(1234.5, 'USD'),
  'sorted'      => $arr,
  'locale_lang' => Locale::getPrimaryLanguage('en_US'),
  'locale_reg'  => Locale::getRegion('en_US'),
  'idn_ascii'   => idn_to_ascii('münchen.de'),
  'idn_utf8'    => idn_to_utf8('xn--mnchen-3ya.de'),
  'norm_ok'     => Normalizer::isNormalized(Normalizer::normalize("e\u{0301}", Normalizer::FORM_C), Normalizer::FORM_C),
]);
`
	astFile, err := p.ParseSource(ctx, "ext_test.php", phpSrc)
	if err != nil {
		t.Fatalf("parse php: %v", err)
	}
	if len(astFile.Errors) > 0 {
		t.Fatalf("php parse errors: %v", astFile.Errors)
	}

	tmpDir := t.TempDir()
	for _, sub := range []string{"php-rt", "wp-sdk"} {
		srcDir := filepath.Join(repoRoot, "runtime", sub)
		dstDir := filepath.Join(tmpDir, sub)
		_ = os.MkdirAll(dstDir, 0o755)
		ents, err := os.ReadDir(srcDir)
		if err != nil {
			t.Fatalf("read %s: %v", sub, err)
		}
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".ts") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(srcDir, e.Name()))
			if err != nil {
				t.Fatalf("read %s/%s: %v", sub, e.Name(), err)
			}
			_ = os.WriteFile(filepath.Join(dstDir, e.Name()), b, 0o644)
		}
	}

	tsCode, rep := EmitFile(*astFile, "ext_test.php", "./php-rt/context.ts")
	if len(rep.UnsupportedNodes) > 0 {
		t.Fatalf("unexpected unsupported nodes: %v", rep.UnsupportedNodes)
	}
	_ = os.WriteFile(filepath.Join(tmpDir, "ext_test.ts"), []byte(tsCode), 0o644)

	runner := `
import { PhpContext } from "./php-rt/context.ts";
import { HostBridge } from "./wp-sdk/bridge.ts";
import { installWordPressAPI } from "./wp-sdk/wp_api.ts";
import { register } from "./ext_test.ts";

const ctx = new PhpContext();
const bridge = new HostBridge({ rpcUrl: "", token: "", homeUrl: "http://localhost:8080", siteUrl: "http://localhost:8080", themeSlug: "", parentThemeSlug: "" });
const state = { query: null, posts: [], postIdx: -1, currentPost: null, user: null, themeSlug: "", parentThemeSlug: "", isAdmin: false };
installWordPressAPI(ctx, bridge, state);
register(ctx);
ctx.requireFile("ext_test.php", true, false);
console.log(ctx.flushRootOutput());
`
	runnerPath := filepath.Join(tmpDir, "run.ts")
	_ = os.WriteFile(runnerPath, []byte(runner), 0o644)

	sliceBin := filepath.Join(repoRoot, "bin", "slice")
	if runtime.GOOS == "windows" {
		sliceBin += ".exe"
	}
	if _, statErr := os.Stat(sliceBin); statErr != nil {
		if p, lpErr := exec.LookPath("slice"); lpErr == nil {
			sliceBin = p
		}
	}
	cmd := exec.CommandContext(ctx, sliceBin, "run", runnerPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("slice run failed: %v\n%s", err, string(out))
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	var got map[string]any
	if err := json.Unmarshal([]byte(last), &got); err != nil {
		t.Fatalf("unmarshal %q: %v", last, err)
	}
	if got["ext_gd"] != true || got["ext_zip"] != true || got["ext_intl"] != true {
		t.Fatalf("expected gd/zip/intl loaded, got %+v", got)
	}
	if got["hr_256m"] != float64(268435456) || got["hr_2g"] != float64(2147483648) {
		t.Fatalf("unexpected wp_convert_hr_to_bytes: %+v", got)
	}
	if got["locale_lang"] != "en" || got["locale_reg"] != "US" {
		t.Fatalf("unexpected Locale output: %+v", got)
	}
	if got["idn_ascii"] != "xn--mnchen-3ya.de" || got["idn_utf8"] != "münchen.de" {
		t.Fatalf("unexpected IDNA output: %+v", got)
	}
	if got["norm_ok"] != true {
		t.Fatalf("expected Normalizer true, got %+v", got)
	}
	if !strings.Contains(got["currency"].(string), "1,234.50") {
		t.Fatalf("unexpected NumberFormatter currency: %v", got["currency"])
	}
}
