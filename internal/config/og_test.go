package config

import (
	"strings"
	"testing"
)

func TestOGImageDefaultsAndNormalization(t *testing.T) {
	if got := Default().OGImage; got != DefaultOGImage {
		t.Fatalf("Default().OGImage = %q, want %q", got, DefaultOGImage)
	}

	cfg, err := writeConfig(t, `{"site_name":"Wiki"}`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OGImage != "" {
		t.Fatalf("missing og_image = %q, want empty (auto)", cfg.OGImage)
	}

	for _, raw := range []string{`""`, `"auto"`, `" AUTO "`, `"  Auto  "`} {
		cfg, err := writeConfig(t, `{"og_image":`+raw+`}`)
		if err != nil {
			t.Fatalf("og_image=%s: %v", raw, err)
		}
		if cfg.OGImage != "" {
			t.Errorf("og_image=%s normalized to %q, want empty", raw, cfg.OGImage)
		}
	}

	valid := []string{
		"/static/icons/icon-192.png",
		"/static/og/card.jpg",
		"/static/og/card.jpeg",
		"/static/og/card.gif",
		"/static/og/card.webp",
		"/static/og/card.svg",
		"/assets/asset-abcdef123456",
		"https://cdn.example.com/og.png",
		"http://wiki.local/static/og.png?v=2",
	}
	for _, raw := range valid {
		cfg, err := writeConfig(t, `{"og_image":"`+raw+`"}`)
		if err != nil {
			t.Errorf("Load og_image=%q: %v", raw, err)
			continue
		}
		if cfg.OGImage != raw {
			t.Errorf("og_image=%q normalized to %q", raw, cfg.OGImage)
		}
		if err := ValidateOGImage(raw); err != nil {
			t.Errorf("ValidateOGImage(%q) = %v, want nil", raw, err)
		}
	}

	// Surrounding whitespace on non-auto values is trimmed by normalization.
	cfg, err = writeConfig(t, `{"og_image":"  /static/og.png  "}`)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.OGImage != "/static/og.png" {
		t.Errorf("trimmed og_image = %q", cfg.OGImage)
	}
}

func TestOGImageInvalidRejected(t *testing.T) {
	invalid := []string{
		"javascript:alert(1)",
		"data:image/png;base64,AAAA",
		"ftp://example.com/og.png",
		"file:///etc/passwd",
		"//evil.example/og.png",
		"static/og.png",
		"/other/og.png",
		"/assets/",
		"/assets/not-an-asset-id",
		"/assets/asset-abc/def",
		"/static/",
		"/static/../og.png",
		"/static/og/./card.png",
		"/static/og//card.png",
		"/static/og/card.png/",
		`/static/og\card.png`,
		"/static/og/card.js",
		"/static/og/card.txt",
		"/static/og/card.png?x=1",
		"/static/og/card.png#frag",
		"/static/og/card%2epng",
		"/static/og/my card.png",
		"/static/og/card\n.png",
		"/static/og/card\x00.png",
		"/static/og/<script>.png",
		`/static/og/x" onerror="alert(1)`,
		"https://user:pass@example.com/og.png",
		"https://example.com/og.png#frag",
		"https://example.com/og.png with space",
		"https://example.com/" + strings.Repeat("a", MaxOGImageURLLength),
	}
	for _, raw := range invalid {
		if err := ValidateOGImage(raw); err == nil {
			t.Errorf("ValidateOGImage(%q) = nil, want error", raw)
		} else if !strings.Contains(err.Error(), "og_image") {
			t.Errorf("ValidateOGImage(%q) error %q does not mention og_image", raw, err)
		}
		cfg := Default()
		cfg.OGImage = raw
		if err := cfg.Validate(); err == nil {
			t.Errorf("Config.Validate accepted invalid og_image %q", raw)
		}
	}

	for _, raw := range invalid {
		quoted := strings.ReplaceAll(raw, `\`, `\\`)
		quoted = strings.ReplaceAll(quoted, `"`, `\"`)
		quoted = strings.ReplaceAll(quoted, "\n", `\n`)
		quoted = strings.ReplaceAll(quoted, "\x00", `\u0000`)
		if strings.Contains(raw, "with space") || strings.Contains(raw, "user:pass") || strings.Contains(raw, "card\n") || strings.Contains(raw, "card\x00") {
			continue // JSON-unsafe raw bytes covered by Config.Validate above.
		}
		if _, err := writeConfig(t, `{"og_image":"`+quoted+`"}`); err == nil {
			t.Errorf("Load accepted invalid og_image %q", raw)
		}
	}
}
