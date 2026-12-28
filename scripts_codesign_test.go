package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func writeExecutableScript(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
		t.Fatalf("write script %s: %v", p, err)
	}
	return p
}

func fileSHA256Hex(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func runCodesignLib(t *testing.T, env map[string]string, args ...string) (string, error) {
	t.Helper()
	cmdArgs := append([]string{"scripts/codesign-lib.sh"}, args...)
	// Explicitly use /bin/bash to verify compatibility with macOS system Bash 3.2.
	cmd := exec.Command("/bin/bash", cmdArgs...)
	baseEnv := []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
	}
	for k, v := range env {
		baseEnv = append(baseEnv, k+"="+v)
	}
	cmd.Env = baseEnv
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func parseKeyValueOutput(out string) map[string]string {
	m := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			m[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return m
}

func TestCodesignResolveIdentity(t *testing.T) {
	const (
		devIDSHA    = "1111111111111111111111111111111111111111"
		appleDevSHA = "2222222222222222222222222222222222222222"
		appleDev2   = "3333333333333333333333333333333333333333"
		revokedSHA  = "4444444444444444444444444444444444444444"
		iosDistSHA  = "5555555555555555555555555555555555555555"
	)

	makeMockSecurity := func(t *testing.T, stdout string, exitCode int) string {
		t.Helper()
		dir := t.TempDir()
		body := fmt.Sprintf("#!/bin/sh\ncat <<'EOF'\n%s\nEOF\nexit %d\n", stdout, exitCode)
		return writeExecutableScript(t, dir, "mock-security", body)
	}

	bothValidOutput := strings.Join([]string{
		fmt.Sprintf(`  1) %s "Apple Development: Example Dev (TEAM000001)"`, appleDevSHA),
		fmt.Sprintf(`  2) %s "Developer ID Application: Example Org (TEAM000002)"`, devIDSHA),
		`     2 valid identities found`,
	}, "\n")

	cases := []struct {
		name           string
		tuckEnv        string
		codesignEnv    string
		securityOutput string
		securityExit   int
		wantIdentity   string
		wantSource     string
	}{
		{
			name:           "tuck_env_overrides_codesign_env_and_keychain",
			tuckEnv:        "Custom Tuck Cert",
			codesignEnv:    "Other Cert",
			securityOutput: bothValidOutput,
			wantIdentity:   "Custom Tuck Cert",
			wantSource:     "env:TUCK_CODESIGN_IDENTITY",
		},
		{
			name:           "codesign_env_overrides_keychain",
			codesignEnv:    "Custom Std Cert",
			securityOutput: bothValidOutput,
			wantIdentity:   "Custom Std Cert",
			wantSource:     "env:CODESIGN_IDENTITY",
		},
		{
			name:           "explicit_adhoc_tuck_env_bypasses_keychain",
			tuckEnv:        "-",
			securityOutput: bothValidOutput,
			wantIdentity:   "-",
			wantSource:     "env:TUCK_CODESIGN_IDENTITY",
		},
		{
			name:           "explicit_adhoc_codesign_env_bypasses_keychain",
			codesignEnv:    "-",
			securityOutput: bothValidOutput,
			wantIdentity:   "-",
			wantSource:     "env:CODESIGN_IDENTITY",
		},
		{
			name:           "keychain_prefers_developer_id_over_apple_development",
			securityOutput: bothValidOutput,
			wantIdentity:   devIDSHA,
			wantSource:     "keychain:Developer ID Application",
		},
		{
			name: "keychain_selects_first_valid_apple_development_sha1",
			securityOutput: strings.Join([]string{
				fmt.Sprintf(`  1) %s "Apple Development: Duplicate Name (TEAM000001)"`, appleDevSHA),
				fmt.Sprintf(`  2) %s "Apple Development: Duplicate Name (TEAM000001)"`, appleDev2),
				`     2 valid identities found`,
			}, "\n"),
			wantIdentity: appleDevSHA,
			wantSource:   "keychain:Apple Development",
		},
		{
			name: "keychain_skips_revoked_and_non_mac_certs",
			securityOutput: strings.Join([]string{
				fmt.Sprintf(`  1) %s "Developer ID Application: Revoked Org (TEAM999999)" (CSSMERR_TP_CERT_REVOKED)`, revokedSHA),
				fmt.Sprintf(`  2) %s "iPhone Distribution: Example Org (TEAM888888)"`, iosDistSHA),
				fmt.Sprintf(`  3) %s "Apple Development: Active Dev (TEAM000001)"`, appleDevSHA),
				`     2 valid identities found`,
			}, "\n"),
			wantIdentity: appleDevSHA,
			wantSource:   "keychain:Apple Development",
		},
		{
			name:           "keychain_empty_falls_back_to_adhoc",
			securityOutput: `     0 valid identities found`,
			wantIdentity:   "-",
			wantSource:     "fallback:ad-hoc",
		},
		{
			name:           "security_command_error_falls_back_to_adhoc",
			securityOutput: `security: SecKeychainSearchCopyNext: The specified item could not be found`,
			securityExit:   44,
			wantIdentity:   "-",
			wantSource:     "fallback:ad-hoc",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mockSec := makeMockSecurity(t, tc.securityOutput, tc.securityExit)
			env := map[string]string{
				"TUCK_SECURITY_BIN": mockSec,
			}
			if tc.tuckEnv != "" {
				env["TUCK_CODESIGN_IDENTITY"] = tc.tuckEnv
			}
			if tc.codesignEnv != "" {
				env["CODESIGN_IDENTITY"] = tc.codesignEnv
			}
			out, err := runCodesignLib(t, env, "resolve")
			if err != nil {
				t.Fatalf("resolve failed: %v\noutput:\n%s", err, out)
			}
			got := parseKeyValueOutput(out)
			if got["identity"] != tc.wantIdentity {
				t.Errorf("identity = %q, want %q (output:\n%s)", got["identity"], tc.wantIdentity, out)
			}
			if got["source"] != tc.wantSource {
				t.Errorf("source = %q, want %q (output:\n%s)", got["source"], tc.wantSource, out)
			}
		})
	}
}

func createMockAppBundle(t *testing.T, root string) (appPath, sideManifest, dpiManifest, sideDylib, dpiDylib, sysDylib, mainBin string) {
	t.Helper()
	appPath = filepath.Join(root, "Tuck.app")
	contents := filepath.Join(appPath, "Contents")
	macosDir := filepath.Join(contents, "MacOS")
	sideDir := filepath.Join(contents, "Resources", "plugins", "side-chord")
	dpiDir := filepath.Join(contents, "Resources", "plugins", "mouse-dpi")
	sysDir := filepath.Join(contents, "Resources", "plugins", "tuck-sys")

	for _, d := range []string{
		macosDir,
		filepath.Join(sideDir, "lib", "macos-arm64"),
		filepath.Join(dpiDir, "lib", "macos-arm64"),
		filepath.Join(sysDir, "lib", "macos-arm64"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key>
  <string>dev.pocketlake.tuck</string>
  <key>CFBundleExecutable</key>
  <string>Tuck</string>
</dict>
</plist>
`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatalf("write Info.plist: %v", err)
	}

	mainBin = filepath.Join(macosDir, "Tuck")
	if err := os.WriteFile(mainBin, []byte("#!/bin/sh\necho tuck\n"), 0o755); err != nil {
		t.Fatalf("write main binary: %v", err)
	}

	sideDylib = filepath.Join(sideDir, "lib", "macos-arm64", "libside_chord.dylib")
	dpiDylib = filepath.Join(dpiDir, "lib", "macos-arm64", "libmouse_dpi.dylib")
	sysDylib = filepath.Join(sysDir, "lib", "macos-arm64", "libtuck_sys.dylib")
	for p, body := range map[string]string{
		sideDylib: "unsigned-side-chord-bytes",
		dpiDylib:  "unsigned-mouse-dpi-bytes",
		sysDylib:  "unsigned-tuck-sys-bytes",
	} {
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatalf("write dylib %s: %v", p, err)
		}
	}

	sideManifest = filepath.Join(sideDir, "nsgo-extension.yaml")
	dpiManifest = filepath.Join(dpiDir, "nsgo-extension.yaml")
	writeManifest := func(path, id, rel, sha string) {
		body := fmt.Sprintf("schema_version: 1\nid: %s\ntargets:\n  macos_arm64:\n    path: %s\n    format: dylib\n    sha256: \"%s\"\n", id, rel, sha)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatalf("write manifest %s: %v", path, err)
		}
	}
	writeManifest(sideManifest, "dev.pocketlake.tuck.side-chord", "lib/macos-arm64/libside_chord.dylib", fileSHA256Hex(t, sideDylib))
	writeManifest(dpiManifest, "dev.pocketlake.tuck.mouse-dpi", "lib/macos-arm64/libmouse_dpi.dylib", fileSHA256Hex(t, dpiDylib))
	return appPath, sideManifest, dpiManifest, sideDylib, dpiDylib, sysDylib, mainBin
}

func TestCodesignInsideOutOrderAndManifestRefresh(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("requires macOS PlistBuddy")
	}
	tmp := t.TempDir()
	appPath, sideManifest, dpiManifest, sideDylib, dpiDylib, sysDylib, mainBin := createMockAppBundle(t, tmp)

	logPath := filepath.Join(tmp, "codesign.log")
	snapshotPath := filepath.Join(tmp, "manifest-at-app-sign.txt")

	mockCodesign := writeExecutableScript(t, tmp, "mock-codesign", fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
printf '%%s\n' "$*" >> %q
if [[ "${1:-}" == "--force" ]]; then
  target="${@: -1}"
  case "$target" in
    *.dylib)
      # Simulate codesign mutating the dylib Mach-O signature payload.
      printf '::SIGNED::' >> "$target"
      ;;
    *.app)
      # Snapshot manifests at the exact moment the outer .app bundle is sealed.
      cat %q %q > %q
      ;;
  esac
fi
`, logPath, sideManifest, dpiManifest, snapshotPath))

	const fakeAppleDevSHA = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	mockSec := writeExecutableScript(t, tmp, "mock-security", fmt.Sprintf(`#!/bin/sh
echo '  1) %s "Apple Development: Test User (TEAM123456)"'
echo '     1 valid identities found'
`, fakeAppleDevSHA))

	env := map[string]string{
		"TUCK_SECURITY_BIN": mockSec,
		"TUCK_CODESIGN_BIN": mockCodesign,
	}

	if out, err := runCodesignLib(t, env, "sign", appPath); err != nil {
		t.Fatalf("sign failed: %v\noutput:\n%s", err, out)
	}
	if out, err := runCodesignLib(t, env, "verify", appPath, "dev.pocketlake.tuck"); err != nil {
		t.Fatalf("verify failed: %v\noutput:\n%s", err, out)
	}

	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read codesign log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(logBytes)), "\n")

	wantCalls := []string{
		fmt.Sprintf("--force --sign %s %s", fakeAppleDevSHA, dpiDylib),
		fmt.Sprintf("--force --sign %s %s", fakeAppleDevSHA, sideDylib),
		fmt.Sprintf("--force --sign %s %s", fakeAppleDevSHA, sysDylib),
		fmt.Sprintf("--force --sign %s %s", fakeAppleDevSHA, mainBin),
		fmt.Sprintf("--force --sign %s %s", fakeAppleDevSHA, appPath),
		fmt.Sprintf("--verify --strict %s", dpiDylib),
		fmt.Sprintf("--verify --strict %s", sideDylib),
		fmt.Sprintf("--verify --strict %s", sysDylib),
		fmt.Sprintf("--verify --deep --strict %s", appPath),
	}
	if !slices.Equal(lines, wantCalls) {
		t.Fatalf("codesign call sequence mismatch:\ngot:\n  %s\nwant:\n  %s",
			strings.Join(lines, "\n  "),
			strings.Join(wantCalls, "\n  "))
	}

	// Verify manifests already carried the post-sign .dylib SHA-256 BEFORE the outer .app was signed.
	snapBytes, err := os.ReadFile(snapshotPath)
	if err != nil {
		t.Fatalf("read manifest snapshot: %v", err)
	}
	snapText := string(snapBytes)
	wantSideSHA := fileSHA256Hex(t, sideDylib)
	wantDPISHA := fileSHA256Hex(t, dpiDylib)
	if !strings.Contains(snapText, `sha256: "`+wantSideSHA+`"`) {
		t.Errorf("side-chord manifest was not refreshed before .app signing; want %s in:\n%s", wantSideSHA, snapText)
	}
	if !strings.Contains(snapText, `sha256: "`+wantDPISHA+`"`) {
		t.Errorf("mouse-dpi manifest was not refreshed before .app signing; want %s in:\n%s", wantDPISHA, snapText)
	}

	// Tampering with a signed dylib must cause verify_app_bundle to fail manifest SHA-256 verification.
	if err := os.WriteFile(sideDylib, []byte("tampered"), 0o755); err != nil {
		t.Fatalf("tamper sideDylib: %v", err)
	}
	if out, err := runCodesignLib(t, env, "verify", appPath, "dev.pocketlake.tuck"); err == nil {
		t.Fatalf("expected verify to fail after dylib tamper, but succeeded:\n%s", out)
	} else if !strings.Contains(out, "manifest sha256 mismatch") {
		t.Errorf("expected manifest sha256 mismatch error, got:\n%s", out)
	}
}

func TestCodesignRealMachOAdHocSignAndVerify(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	if _, err := exec.LookPath("clang"); err != nil {
		t.Skip("clang not available")
	}

	tmp := t.TempDir()
	appPath := filepath.Join(tmp, "Tuck.app")
	contents := filepath.Join(appPath, "Contents")
	macosDir := filepath.Join(contents, "MacOS")
	pluginDir := filepath.Join(contents, "Resources", "plugins", "side-chord")
	libDir := filepath.Join(pluginDir, "lib", "macos-arm64")
	for _, d := range []string{macosDir, libDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	mainSrc := filepath.Join(tmp, "main.c")
	dylibSrc := filepath.Join(tmp, "plugin.c")
	if err := os.WriteFile(mainSrc, []byte("int main(void) { return 0; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dylibSrc, []byte("int tuck_ping(void) { return 42; }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mainBin := filepath.Join(macosDir, "Tuck")
	dylibPath := filepath.Join(libDir, "libside_chord.dylib")
	if out, err := exec.Command("clang", "-O0", "-o", mainBin, mainSrc).CombinedOutput(); err != nil {
		t.Fatalf("compile main: %v\n%s", err, out)
	}
	if out, err := exec.Command("clang", "-shared", "-fPIC", "-O0", "-o", dylibPath, dylibSrc).CombinedOutput(); err != nil {
		t.Fatalf("compile dylib: %v\n%s", err, out)
	}

	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key>
  <string>dev.pocketlake.tuck</string>
  <key>CFBundleExecutable</key>
  <string>Tuck</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
</dict>
</plist>
`
	if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}

	manifestPath := filepath.Join(pluginDir, "nsgo-extension.yaml")
	staleManifest := "schema_version: 1\nid: dev.pocketlake.tuck.side-chord\ntargets:\n  macos_arm64:\n    path: lib/macos-arm64/libside_chord.dylib\n    format: dylib\n    sha256: \"0000000000000000000000000000000000000000000000000000000000000000\"\n"
	if err := os.WriteFile(manifestPath, []byte(staleManifest), 0o644); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{
		"TUCK_CODESIGN_IDENTITY": "-",
	}
	if out, err := runCodesignLib(t, env, "sign", appPath); err != nil {
		t.Fatalf("real ad-hoc sign failed: %v\n%s", err, out)
	}
	if out, err := runCodesignLib(t, env, "verify", appPath, "dev.pocketlake.tuck"); err != nil {
		t.Fatalf("real ad-hoc verify failed: %v\n%s", err, out)
	}

	// Confirm real codesign --verify --deep --strict passes directly.
	if out, err := exec.Command("codesign", "--verify", "--deep", "--strict", appPath).CombinedOutput(); err != nil {
		t.Fatalf("direct codesign --verify --deep --strict failed: %v\n%s", err, out)
	}
	// Confirm manifest digest matches the final signed dylib.
	manifestRaw, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}
	actualSHA := fileSHA256Hex(t, dylibPath)
	if !strings.Contains(string(manifestRaw), `sha256: "`+actualSHA+`"`) {
		t.Errorf("manifest sha256 not updated to signed dylib digest %s:\n%s", actualSHA, string(manifestRaw))
	}
}

func TestNoHardcodedPersonalCertInRepoScripts(t *testing.T) {
	sha1Re := regexp.MustCompile(`\b[0-9A-Fa-f]{40}\b`)
	matches, err := filepath.Glob("scripts/*.sh")
	if err != nil {
		t.Fatalf("glob scripts/*.sh: %v", err)
	}
	for _, p := range matches {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if found := sha1Re.FindString(string(raw)); found != "" {
			t.Errorf("%s contains hardcoded 40-hex certificate hash %q", p, found)
		}
	}
}
