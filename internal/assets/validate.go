package assets

import (
	"bytes"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxFilenameBytes = 150

type typeSpec struct {
	kind       string
	defaultExt string
	exts       map[string]struct{}
}

func extensionSet(exts ...string) map[string]struct{} {
	m := make(map[string]struct{}, len(exts))
	for _, ext := range exts {
		m[ext] = struct{}{}
	}
	return m
}

// allowedTypes is the strict allowlist of accepted content types, grouped by
// asset kind and the filename extensions accepted for each type.
var allowedTypes = map[string]typeSpec{
	// Images.
	"image/png":  {kind: "images", defaultExt: ".png", exts: extensionSet(".png")},
	"image/jpeg": {kind: "images", defaultExt: ".jpg", exts: extensionSet(".jpg", ".jpeg")},
	"image/gif":  {kind: "images", defaultExt: ".gif", exts: extensionSet(".gif")},
	"image/webp": {kind: "images", defaultExt: ".webp", exts: extensionSet(".webp")},

	// Audio.
	"audio/mpeg": {kind: "audio", defaultExt: ".mp3", exts: extensionSet(".mp3")},
	"audio/ogg":  {kind: "audio", defaultExt: ".ogg", exts: extensionSet(".ogg", ".oga", ".opus")},
	"audio/wav":  {kind: "audio", defaultExt: ".wav", exts: extensionSet(".wav", ".wave")},
	"audio/mp4":  {kind: "audio", defaultExt: ".m4a", exts: extensionSet(".m4a")},

	// Video.
	"video/mp4":  {kind: "video", defaultExt: ".mp4", exts: extensionSet(".mp4", ".m4v")},
	"video/webm": {kind: "video", defaultExt: ".webm", exts: extensionSet(".webm")},
	"video/ogg":  {kind: "video", defaultExt: ".ogv", exts: extensionSet(".ogv")},

	// Attachments.
	"application/pdf": {kind: "attachments", defaultExt: ".pdf", exts: extensionSet(".pdf")},
	"text/plain":      {kind: "attachments", defaultExt: ".txt", exts: extensionSet(".txt", ".md", ".csv", ".log", ".json")},
	"application/zip": {kind: "attachments", defaultExt: ".zip", exts: extensionSet(".zip")},
}

// deniedMIMETypes are never accepted, even if they were ever added to the
// allowlist by mistake. The strict allowlist already rejects everything else.
var deniedMIMETypes = map[string]struct{}{
	"text/html":                                     {},
	"application/xhtml+xml":                         {},
	"image/svg+xml":                                 {},
	"text/xml":                                      {},
	"application/xml":                               {},
	"text/javascript":                               {},
	"application/javascript":                        {},
	"application/x-javascript":                      {},
	"text/ecmascript":                               {},
	"application/ecmascript":                        {},
	"application/x-sh":                              {},
	"application/x-executable":                      {},
	"application/x-elf":                             {},
	"application/x-mach-binary":                     {},
	"application/x-msdownload":                      {},
	"application/x-dosexec":                         {},
	"application/vnd.microsoft.portable-executable": {},
	"application/x-httpd-php":                       {},
	"application/x-php":                             {},
}

// deniedExtensions are rejected solely based on the (sanitized) filename,
// regardless of what the content sniffs as.
var deniedExtensions = map[string]struct{}{
	".html":     {},
	".htm":      {},
	".xhtml":    {},
	".xht":      {},
	".svg":      {},
	".svgz":     {},
	".js":       {},
	".mjs":      {},
	".cjs":      {},
	".css":      {},
	".xml":      {},
	".xsl":      {},
	".xslt":     {},
	".php":      {},
	".phtml":    {},
	".php3":     {},
	".php4":     {},
	".php5":     {},
	".sh":       {},
	".bash":     {},
	".zsh":      {},
	".csh":      {},
	".ksh":      {},
	".exe":      {},
	".bat":      {},
	".cmd":      {},
	".com":      {},
	".msi":      {},
	".dll":      {},
	".scr":      {},
	".ps1":      {},
	".psm1":     {},
	".vbs":      {},
	".vbe":      {},
	".jar":      {},
	".py":       {},
	".rb":       {},
	".pl":       {},
	".jsp":      {},
	".asp":      {},
	".aspx":     {},
	".cgi":      {},
	".htaccess": {},
	".swf":      {},
	".wasm":     {},
}

func isDeniedExtension(ext string) bool {
	_, ok := deniedExtensions[strings.ToLower(ext)]
	return ok
}

func isDeniedMIME(ct string) bool {
	_, ok := deniedMIMETypes[strings.ToLower(ct)]
	return ok
}

// sanitizeFilename reduces raw to a safe basename for display and
// Content-Disposition: path segments are stripped, control characters removed,
// whitespace/dots trimmed, and length bounded while keeping the extension.
func sanitizeFilename(raw string) string {
	if i := strings.LastIndexAny(raw, `/\`); i >= 0 {
		raw = raw[i+1:]
	}
	var b strings.Builder
	for _, r := range raw {
		if r == 0 || unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	s := strings.TrimSpace(b.String())
	s = strings.TrimRight(s, " .")
	if s == "" || s == "." || s == ".." {
		return ""
	}
	if len(s) > maxFilenameBytes {
		s = truncateFilename(s, maxFilenameBytes)
	}
	s = strings.TrimRight(s, " .")
	if s == "" || s == "." || s == ".." {
		return ""
	}
	return s
}

func truncateFilename(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	ext := filepath.Ext(s)
	if len(ext) > 20 || len(ext) >= limit {
		ext = ""
	}
	base := strings.TrimSuffix(s, ext)
	maxBase := limit - len(ext)
	var b strings.Builder
	for _, r := range base {
		runeLen := utf8.RuneLen(r)
		if runeLen < 0 {
			runeLen = 1
		}
		if b.Len()+runeLen > maxBase {
			break
		}
		b.WriteRune(r)
	}
	trimmed := strings.TrimRight(b.String(), " .")
	if trimmed == "" {
		trimmed = "file"
	}
	if len(trimmed) > maxBase {
		trimmed = trimmed[:maxBase]
	}
	out := trimmed + ext
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// detectContentType sniffs data and normalizes the result to the canonical
// allowed MIME types. ext (lowercase, with dot) is only used as a tie-breaker
// for containers that do not identify audio vs video in their header.
func detectContentType(data []byte, ext string) string {
	raw := http.DetectContentType(data)
	ct, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return ""
	}
	ct = strings.ToLower(strings.TrimSpace(ct))
	if ct == "" {
		return ""
	}
	switch ct {
	case "audio/wave", "audio/x-wav", "audio/wav":
		return "audio/wav"
	case "application/ogg":
		return detectOggType(data, ext)
	case "video/mp4":
		if audio := sniffMP4Brand(data); audio == "audio/mp4" {
			return audio
		}
		return "video/mp4"
	case "application/octet-stream":
		if mp4 := sniffMP4Brand(data); mp4 != "" {
			return mp4
		}
		if looksLikeMP3Frame(data) {
			return "audio/mpeg"
		}
		return "application/octet-stream"
	case "text/plain":
		// The standard sniffer only recognizes a handful of HTML tags and
		// <?xml. Reject other markup such as <svg> or bare XML elements even
		// when the upload claims to be plain text.
		if looksLikeMarkupText(data) {
			return "text/xml"
		}
		return "text/plain"
	}
	return ct
}

func looksLikeMarkupText(data []byte) bool {
	s := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	s = bytes.TrimSpace(s)
	if len(s) < 2 || s[0] != '<' {
		return false
	}
	switch c := s[1]; {
	case c == '?' || c == '!' || c == '/':
		return true
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		return true
	default:
		return false
	}
}

func detectOggType(data []byte, ext string) string {
	prefix := data
	const oggScanLimit = 64 * 1024
	if len(prefix) > oggScanLimit {
		prefix = prefix[:oggScanLimit]
	}
	if bytes.Contains(prefix, []byte("\x80theora")) {
		return "video/ogg"
	}
	for _, marker := range [][]byte{
		[]byte("\x01vorbis"),
		[]byte("OpusHead"),
		[]byte("Speex   "),
		[]byte("\x7fFLAC"),
	} {
		if bytes.Contains(prefix, marker) {
			return "audio/ogg"
		}
	}
	if strings.ToLower(ext) == ".ogv" {
		return "video/ogg"
	}
	return "audio/ogg"
}

// sniffMP4Brand inspects an ISO base media file (ftyp box). Go's standard
// sniffer only recognizes video MP4 brands, so audio-branded MP4 (M4A/M4B/M4P)
// and very small synthetic ftyp headers are recognized here as well.
func sniffMP4Brand(data []byte) string {
	if len(data) < 12 || string(data[4:8]) != "ftyp" {
		return ""
	}
	brand := string(data[8:12])
	switch brand {
	case "M4A ", "M4B ", "M4P ":
		return "audio/mp4"
	}
	if strings.HasPrefix(brand, "mp4") || brand == "isom" || brand == "iso2" ||
		brand == "avc1" || brand == "M4V " || brand == "f4v " ||
		brand == "3gp4" || brand == "3gp5" {
		return "video/mp4"
	}
	// Scan compatible brands in the ftyp box for small headers.
	for off := 16; off+4 <= len(data) && off < 64; off += 4 {
		b := string(data[off : off+4])
		if strings.HasPrefix(b, "mp4") || b == "avc1" || b == "M4V " {
			return "video/mp4"
		}
		if b == "M4A " || b == "M4B " || b == "M4P " {
			return "audio/mp4"
		}
	}
	return ""
}

// looksLikeMP3Frame recognizes an MPEG audio frame sync header (for files
// without an ID3 tag).
func looksLikeMP3Frame(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	b0, b1, b2 := data[0], data[1], data[2]
	if b0 != 0xFF || b1&0xE0 != 0xE0 {
		return false
	}
	// Version bits must not be the reserved value 01.
	if (b1>>3)&0x03 == 0x01 {
		return false
	}
	// Layer bits must not be reserved (00) and we only accept Layer III or II/I
	// with a valid bitrate index.
	if (b1>>1)&0x03 == 0 {
		return false
	}
	if b2>>4 == 0x0F {
		return false
	}
	return true
}
