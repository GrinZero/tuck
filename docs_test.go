package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pocketlake/tuck/internal/config"
)

var (
	mdLinkRe = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	htmlRefRe = regexp.MustCompile(`\b(?:src|srcset)="([^"]+)"`)
)

func TestDocsRelativeLinksAndAssetsExist(t *testing.T) {
	docFiles := []string{
		"README.md",
		"README.zh-CN.md",
		"CONTRIBUTING.md",
		"docs/ARCHITECTURE.md",
	}

	for _, doc := range docFiles {
		raw, err := os.ReadFile(doc)
		if err != nil {
			t.Fatalf("read %s: %v", doc, err)
		}
		text := string(raw)
		baseDir := filepath.Dir(doc)

		checkTarget := func(target string) {
			target = strings.TrimSpace(target)
			if target == "" ||
				strings.HasPrefix(target, "http://") ||
				strings.HasPrefix(target, "https://") ||
				strings.HasPrefix(target, "mailto:") ||
				strings.HasPrefix(target, "#") {
				return
			}
			// Strip optional in-file anchor fragment.
			if idx := strings.IndexByte(target, '#'); idx >= 0 {
				target = target[:idx]
			}
			if target == "" {
				return
			}
			resolved := filepath.Clean(filepath.Join(baseDir, target))
			if _, err := os.Stat(resolved); err != nil {
				t.Errorf("%s: broken relative target %q (resolved %q): %v", doc, target, resolved, err)
			}
		}

		for _, m := range mdLinkRe.FindAllStringSubmatch(text, -1) {
			checkTarget(m[1])
		}
		for _, m := range htmlRefRe.FindAllStringSubmatch(text, -1) {
			checkTarget(m[1])
		}
	}
}

func TestBilingualReadmeParityAndContracts(t *testing.T) {
	enRaw, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	zhRaw, err := os.ReadFile("README.zh-CN.md")
	if err != nil {
		t.Fatalf("read README.zh-CN.md: %v", err)
	}
	en := string(enRaw)
	zh := string(zhRaw)

	// 1. Cross-links between English and Chinese READMEs.
	if !strings.Contains(en, "(README.zh-CN.md)") {
		t.Errorf("README.md must link to README.zh-CN.md")
	}
	if !strings.Contains(zh, "(README.md)") {
		t.Errorf("README.zh-CN.md must link to README.md")
	}

	// 2. Non-permissive AGPL-3.0 license surfaced near the top of both READMEs.
	for name, content := range map[string]string{"README.md": en, "README.zh-CN.md": zh} {
		lines := strings.Split(content, "\n")
		topLimit := min(15, len(lines))
		top := strings.Join(lines[:topLimit], "\n")
		if !strings.Contains(top, "AGPL-3.0") || !strings.Contains(top, "(LICENSE)") {
			t.Errorf("%s must surface AGPL-3.0 license link near the top (first 15 lines)", name)
		}
		if !strings.Contains(content, "(CONTRIBUTING.md)") || !strings.Contains(content, "(docs/ARCHITECTURE.md)") {
			t.Errorf("%s must link to CONTRIBUTING.md and docs/ARCHITECTURE.md", name)
		}
	}

	// 3. Structural parity: identical heading hierarchy counts and identical image asset list.
	enH2, enH3 := countHeadings(en)
	zhH2, zhH3 := countHeadings(zh)
	if enH2 != zhH2 || enH3 != zhH3 {
		t.Errorf("heading structure mismatch: README.md has (%d H2, %d H3), README.zh-CN.md has (%d H2, %d H3)",
			enH2, enH3, zhH2, zhH3)
	}

	enImgs := extractHTMLRefs(en)
	zhImgs := extractHTMLRefs(zh)
	if !slices.Equal(enImgs, zhImgs) {
		t.Errorf("embedded image parity mismatch:\n  EN: %v\n  ZH: %v", enImgs, zhImgs)
	}

	// 4. Default hotkeys in READMEs stay synchronized with config defaults.
	capDef := config.DefaultCaptureConfig()
	expectedTokens := []string{
		strings.ToUpper(capDef.RegionHotkey), // F1
		strings.ToUpper(capDef.PinHotkey),    // F3
		"⌘⇧H",
		"~/.config/tuck/config.json",
	}
	for name, content := range map[string]string{"README.md": en, "README.zh-CN.md": zh} {
		for _, tok := range expectedTokens {
			if !strings.Contains(content, tok) {
				t.Errorf("%s missing expected default reference %q", name, tok)
			}
		}
	}

	// 5. Verify LICENSE remains GNU AGPL-3.0.
	licRaw, err := os.ReadFile("LICENSE")
	if err != nil {
		t.Fatalf("read LICENSE: %v", err)
	}
	if !strings.Contains(string(licRaw), "GNU AFFERO GENERAL PUBLIC LICENSE") {
		t.Fatalf("LICENSE must remain GNU Affero General Public License v3.0")
	}
}

func countHeadings(md string) (h2, h3 int) {
	inFence := false
	for _, line := range strings.Split(md, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		switch {
		case strings.HasPrefix(line, "## "):
			h2++
		case strings.HasPrefix(line, "### "):
			h3++
		}
	}
	return h2, h3
}

func extractHTMLRefs(md string) []string {
	var out []string
	for _, m := range htmlRefRe.FindAllStringSubmatch(md, -1) {
		out = append(out, m[1])
	}
	return out
}
