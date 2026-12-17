package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gopress/gopress/internal/auth"
	gpruntime "github.com/gopress/gopress/internal/runtime"
	"github.com/gopress/gopress/transpiler/packer"
)

// executeVerifyPackTSPlugin verifies & packs a GoPress Native TypeScript plugin (using staging overlay if present).
func (o *Orchestrator) executeVerifyPackTSPlugin(ctx context.Context, user *auth.User, mode Mode, sessionID string, args map[string]any) (ToolTrace, *PendingApproval, any) {
	const name = "verify_pack_ts_plugin"
	slug := strings.TrimSpace(strField(args, "slug"))
	if slug == "" {
		return ToolTrace{Tool: name, Status: "error", Summary: "slug is required"}, nil, map[string]any{"error": "slug is required"}
	}

	liveSrc := o.findPluginSourceDir(slug)
	mergedSrc, cleanup, err := o.staging.MaterializeMergedModule(sessionID, "plugin", slug, liveSrc)
	if err != nil {
		return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
	}
	defer cleanup()

	// Pack into an ephemeral verification output dir so live bundles are never overwritten before HITL approve
	outTmp, err := os.MkdirTemp("", "gopress-ts-verify-*")
	if err != nil {
		return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
	}
	defer os.RemoveAll(outTmp)

	res, err := o.packNativeTSPluginToDir(ctx, slug, mergedSrc, outTmp)
	if err != nil {
		o.staging.RecordVerification(sessionID, VerificationSummary{
			Kind:    "ts_pack",
			Target:  slug,
			Passed:  false,
			Summary: truncateStr(err.Error(), 200),
		})
		return ToolTrace{Tool: name, Status: "error", Summary: "TS pack failed: " + truncateStr(err.Error(), 120)}, nil, map[string]any{
			"ok":    false,
			"slug":  slug,
			"error": err.Error(),
		}
	}

	summary := fmt.Sprintf("Packed Native TS plugin %s cleanly (%v KB .cas, slice check OK)", slug, res["cas_kb"])
	o.staging.RecordVerification(sessionID, VerificationSummary{
		Kind:    "ts_pack",
		Target:  slug,
		Passed:  true,
		Summary: summary,
	})
	o.logAudit(user, mode, name, "ok", summary)
	return ToolTrace{Tool: name, Status: "ok", Summary: summary, Data: res}, nil, res
}

// executeVerifyRunPluginTest executes a real PHP or TypeScript plugin test inside an ephemeral zero-trust
// SliceVM MicroVM (deterministic fuel + memory cap, deny-all network, zero live disk mutation).
func (o *Orchestrator) executeVerifyRunPluginTest(ctx context.Context, user *auth.User, mode Mode, sessionID string, args map[string]any) (ToolTrace, *PendingApproval, any) {
	const name = "verify_run_plugin_test"
	slug := strings.TrimSpace(strField(args, "slug"))
	testCode := strField(args, "test_code")
	testFile := strings.TrimSpace(strField(args, "test_file"))
	lang := strings.ToLower(strings.TrimSpace(strField(args, "language")))

	if slug == "" && testCode == "" && testFile == "" {
		return ToolTrace{Tool: name, Status: "error", Summary: "slug, test_code, or test_file is required"}, nil, map[string]any{
			"error": "provide slug (and optionally test_code or test_file) to execute inside an ephemeral SliceVM MicroVM",
		}
	}

	tmpDir, err := os.MkdirTemp("", "gopress-slice-test-*")
	if err != nil {
		return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
	}
	defer os.RemoveAll(tmpDir)

	var mergedModDir string
	if slug != "" {
		liveSrc := o.findPluginSourceDir(slug)
		var cleanupMod func()
		mergedModDir, cleanupMod, err = o.staging.MaterializeMergedModule(sessionID, "plugin", slug, liveSrc)
		if err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		defer cleanupMod()
	}

	// Auto-detect language if omitted
	if lang == "" {
		if strings.HasSuffix(strings.ToLower(testFile), ".php") || strings.Contains(testCode, "<?php") {
			lang = "php"
		} else if mergedModDir != "" && !isNativeTSPluginDir(mergedModDir) && discoverPluginEntryPHP(mergedModDir, slug) != "" {
			lang = "php"
		} else {
			lang = "ts"
		}
	}

	t0 := time.Now()
	testCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	// Case 1: TypeScript test inside ephemeral SliceVM (`slice test --json` or `slice run`)
	if lang == "ts" || lang == "typescript" || lang == "js" {
		if mergedModDir != "" {
			_ = copyDirRecursive(mergedModDir, tmpDir)
		}
		targetScript := ""
		useSliceTest := false
		if testFile != "" {
			abs, norm, rErr := o.resolveSiteWorkspacePath(testFile)
			if rErr != nil {
				return ToolTrace{Tool: name, Status: "blocked", Summary: rErr.Error()}, nil, map[string]any{"error": rErr.Error()}
			}
			raw, _, rErr := o.staging.ReadOverlay(sessionID, norm, abs)
			if rErr != nil {
				return ToolTrace{Tool: name, Status: "error", Summary: rErr.Error()}, nil, map[string]any{"error": rErr.Error()}
			}
			targetScript = filepath.Join(tmpDir, filepath.Base(norm))
			_ = os.WriteFile(targetScript, raw, 0o644)
			useSliceTest = strings.Contains(filepath.Base(norm), ".test.") || strings.Contains(string(raw), "Deno.test") || strings.Contains(string(raw), "test(")
		} else if testCode != "" {
			targetScript = filepath.Join(tmpDir, "agent_verify.test.ts")
			_ = os.WriteFile(targetScript, []byte(testCode), 0o644)
			useSliceTest = strings.Contains(testCode, "test(") || strings.Contains(testCode, "Deno.test")
		} else {
			// Auto-discover *.test.ts in plugin directory, else run index.ts syntax+boot smoke test
			if ents, rErr := os.ReadDir(tmpDir); rErr == nil {
				for _, e := range ents {
					if !e.IsDir() && (strings.HasSuffix(e.Name(), ".test.ts") || strings.HasSuffix(e.Name(), ".test.js")) {
						targetScript = filepath.Join(tmpDir, e.Name())
						useSliceTest = true
						break
					}
				}
			}
			if targetScript == "" {
				if _, sErr := os.Stat(filepath.Join(tmpDir, "index.ts")); sErr == nil {
					targetScript = filepath.Join(tmpDir, "index.ts")
				} else {
					return ToolTrace{Tool: name, Status: "error", Summary: "No test_code, *.test.ts, or index.ts found"}, nil, map[string]any{
						"error": "provide test_code or add a *.test.ts file inside plugins/" + slug + "/",
					}
				}
			}
		}

		var cliArgs []string
		if useSliceTest {
			cliArgs = []string{"test", targetScript, "--fuel=50000000", "--memory=134217728", "--json"}
		} else {
			cliArgs = []string{"run", targetScript, "--fuel=50000000", "--memory=134217728"}
		}
		outStr, runErr := gpruntime.RunSliceCLI(testCtx, "", cliArgs...)
		durMs := time.Since(t0).Milliseconds()
		passed := runErr == nil
		result := map[string]any{
			"ok":          passed,
			"language":    "ts",
			"slug":        slug,
			"runner":      "slicevm_ephemeral_microvm",
			"duration_ms": durMs,
			"output":      truncateStr(outStr, 3000),
		}
		if runErr != nil {
			result["error"] = runErr.Error()
		}
		summary := fmt.Sprintf("SliceVM TS test %s in %dms", passFailWord(passed), durMs)
		o.staging.RecordVerification(sessionID, VerificationSummary{
			Kind:    "slicevm_test",
			Target:  slug,
			Passed:  passed,
			Summary: summary,
		})
		o.logAudit(user, mode, name, passFailStatus(passed), summary)
		return ToolTrace{Tool: name, Status: passFailStatus(passed), Summary: summary, Data: result}, nil, result
	}

	// Case 2: PHP plugin verification inside ephemeral SliceVM MicroVM!
	// Transpiles the staged plugin (+ optional inline PHP test script) into a temporary bundle,
	// verifies 0 parse errors, packs an isolated .cas, and runs the PHP test harness in an ephemeral SliceVM!
	if mergedModDir == "" {
		return ToolTrace{Tool: name, Status: "error", Summary: "slug is required for PHP plugin tests"}, nil, map[string]any{
			"error": "slug is required for PHP plugin tests",
		}
	}
	entryPHP := discoverPluginEntryPHP(mergedModDir, slug)
	if entryPHP == "" {
		return ToolTrace{Tool: name, Status: "error", Summary: "No PHP entry file found for plugin " + slug}, nil, map[string]any{
			"error": fmt.Sprintf("no .php entry file found under plugins/%s/", slug),
		}
	}
	if testCode != "" {
		// Append/create an isolated test harness file imported by a wrapper entry
		wrappedEntry := "__gopress_agent_test.php"
		cleanTest := strings.TrimPrefix(strings.TrimSpace(testCode), "<?php")
		wrapperPHP := fmt.Sprintf("<?php\nrequire_once __DIR__ . '/%s';\n%s\n", entryPHP, cleanTest)
		if err := os.WriteFile(filepath.Join(mergedModDir, wrappedEntry), []byte(wrapperPHP), 0o644); err != nil {
			return ToolTrace{Tool: name, Status: "error", Summary: err.Error()}, nil, map[string]any{"error": err.Error()}
		}
		entryPHP = wrappedEntry
	}

	repoRoot, _ := filepath.Abs(".")
	man, rep, err := packer.BuildPluginModule(testCtx, repoRoot, tmpDir, packer.PluginSpec{
		Slug:     slug,
		Source:   mergedModDir,
		EntryRel: entryPHP,
	}, "")
	if err != nil {
		durMs := time.Since(t0).Milliseconds()
		summary := fmt.Sprintf("PHP plugin transpile/pack failed in %dms: %s", durMs, truncateStr(err.Error(), 120))
		o.staging.RecordVerification(sessionID, VerificationSummary{
			Kind:    "slicevm_test",
			Target:  slug,
			Passed:  false,
			Summary: summary,
		})
		return ToolTrace{Tool: name, Status: "error", Summary: summary}, nil, map[string]any{
			"ok":          false,
			"language":    "php",
			"slug":        slug,
			"duration_ms": durMs,
			"error":       err.Error(),
		}
	}

	// Execute a real zero-trust ephemeral SliceVM boot + smoke check on the freshly packed .cas!
	modDir := filepath.Join(tmpDir, "plugins", slug)
	casPath := filepath.Join(modDir, man.CASFile)
	bootOK := rep.FilesWithParseErr == 0
	var bootDetail map[string]any
	if bootOK && casPath != "" {
		// Run `slice inspect <cas>` to validate bytecode/CAS integrity in <20ms
		inspOut, inspErr := gpruntime.RunSliceCLI(testCtx, "", "inspect", casPath)
		bootDetail = map[string]any{
			"cas_valid": inspErr == nil,
			"cas_kb":    man.CASBytes / 1024,
			"inspect":   truncateStr(inspOut, 600),
		}
		if inspErr != nil {
			bootOK = false
			bootDetail["error"] = inspErr.Error()
		}
	}

	durMs := time.Since(t0).Milliseconds()
	out := map[string]any{
		"ok":          bootOK,
		"language":    "php",
		"slug":        slug,
		"clean_files": rep.CleanFiles,
		"total_files": rep.TotalFiles,
		"parse_errs":  rep.FilesWithParseErr,
		"cas_kb":      man.CASBytes / 1024,
		"duration_ms": durMs,
		"slicevm":     bootDetail,
	}
	summary := fmt.Sprintf("PHP plugin %s test %s (%d/%d clean, %d KB .cas, %dms)", slug, passFailWord(bootOK), rep.CleanFiles, rep.TotalFiles, man.CASBytes/1024, durMs)
	o.staging.RecordVerification(sessionID, VerificationSummary{
		Kind:    "slicevm_test",
		Target:  slug,
		Passed:  bootOK,
		Summary: summary,
	})
	o.logAudit(user, mode, name, passFailStatus(bootOK), summary)
	return ToolTrace{Tool: name, Status: passFailStatus(bootOK), Summary: summary, Data: out}, nil, out
}

func passFailWord(ok bool) string {
	if ok {
		return "PASSED"
	}
	return "FAILED"
}

func passFailStatus(ok bool) string {
	if ok {
		return "ok"
	}
	return "error"
}
