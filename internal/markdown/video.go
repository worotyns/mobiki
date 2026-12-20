package markdown

import (
	"fmt"
	"regexp"
)

const (
	// YouTubeEmbedPrefix and VimeoEmbedPrefix are the only allowed embed URL
	// origins and paths for external video blocks.
	YouTubeEmbedPrefix = "https://www.youtube-nocookie.com/embed/"
	VimeoEmbedPrefix   = "https://player.vimeo.com/video/"

	// videoEmbedSandbox keeps embedded players functional without allowing
	// top-level navigation or arbitrary permissions.
	videoEmbedSandbox = "allow-scripts allow-same-origin allow-presentation allow-popups"
)

var (
	youTubeEmbedRe = regexp.MustCompile(`\Ahttps://www\.youtube-nocookie\.com/embed/([A-Za-z0-9_-]{6,64})\z`)
	vimeoEmbedRe   = regexp.MustCompile(`\Ahttps://player\.vimeo\.com/video/([0-9]{6,15})\z`)
)

// VideoSource describes a validated video block source. Provider is one of
// "asset", "youtube" or "vimeo"; Src is always the canonical representation.
type VideoSource struct {
	Provider string
	Src      string
	ID       string
}

// ParseVideoSource validates raw against the video allowlist: either a local
// /assets/asset-<id> reference or an exact canonical YouTube-nocookie/Vimeo
// embed URL. Query strings, fragments, credentials, ports, other hosts,
// http:// and non-allowlisted schemes are rejected.
func ParseVideoSource(raw string) (VideoSource, error) {
	if m := youTubeEmbedRe.FindStringSubmatch(raw); m != nil {
		return VideoSource{Provider: "youtube", Src: YouTubeEmbedPrefix + m[1], ID: m[1]}, nil
	}
	if m := vimeoEmbedRe.FindStringSubmatch(raw); m != nil {
		return VideoSource{Provider: "vimeo", Src: VimeoEmbedPrefix + m[1], ID: m[1]}, nil
	}
	if src, err := safeAssetSrc(raw); err == nil {
		id, _ := AssetIDFromURL(src)
		return VideoSource{Provider: "asset", Src: src, ID: id}, nil
	}
	return VideoSource{}, fmt.Errorf("invalid video source %q", raw)
}

// ValidateVideoSrc reports whether raw is an allowed video source.
func ValidateVideoSrc(raw string) bool {
	_, err := ParseVideoSource(raw)
	return err == nil
}
