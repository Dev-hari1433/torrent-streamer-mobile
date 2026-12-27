package session

import (
	"cmp"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/anacrolix/torrent/metainfo"
)

const (
	maxListedFiles   = 2000
	maxSubtitleBytes = 4 << 20
	maxSubtitleTotal = 16 << 20
)

// FileKind groups files for the picker.
type FileKind string

const (
	KindVideo    FileKind = "VIDEO"
	KindSubtitle FileKind = "SUBTITLE"
	KindOther    FileKind = "OTHER"
)

// FileInfo is one file as listed in METADATA_READY.
type FileInfo struct {
	Index   int      `json:"index"`
	Path    string   `json:"path"`
	Bytes   int64    `json:"bytes"`
	Kind    FileKind `json:"kind"`
	Season  int      `json:"season,omitempty"`
	Episode int      `json:"episode,omitempty"`
}

var videoExt = []string{".mkv", ".mp4", ".m4v", ".webm", ".ts", ".m2ts", ".avi", ".mov"}
var subtitleExt = []string{".srt", ".ass", ".ssa", ".vtt"}

var episodePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\bs(\d{1,2})[ ._-]*e(\d{1,3})`),
	regexp.MustCompile(`(?i)\b(\d{1,2})x(\d{2,3})\b`),
	regexp.MustCompile(`(?i)()\bepisode[ ._-]*(\d{1,3})\b`),
}

func kindOf(name string) FileKind {
	ext := strings.ToLower(path.Ext(name))
	switch {
	case slices.Contains(videoExt, ext):
		return KindVideo
	case slices.Contains(subtitleExt, ext):
		return KindSubtitle
	}
	return KindOther
}

func episodeOf(name string) (season, episode int) {
	for _, re := range episodePatterns {
		if m := re.FindStringSubmatch(strings.ReplaceAll(name, "_", " ")); m != nil {
			season, _ = strconv.Atoi(m[1])
			episode, _ = strconv.Atoi(m[2])
			return season, episode
		}
	}
	return 0, 0
}

// listFiles describes every file in torrent order.
func listFiles(info *metainfo.Info) []FileInfo {
	var out []FileInfo
	for i, f := range info.UpvertedFiles() {
		p := info.BestName()
		if parts := f.BestPath(); len(parts) > 0 {
			p = path.Join(append([]string{p}, parts...)...)
		}
		fi := FileInfo{Index: i, Path: strings.ToValidUTF8(p, "\uFFFD"), Bytes: f.Length, Kind: kindOf(p)}
		if strings.Contains(f.Attr, "p") {
			fi.Kind = KindOther // BEP 47 padding
		}
		if fi.Kind == KindVideo {
			fi.Season, fi.Episode = episodeOf(path.Base(p))
		}
		out = append(out, fi)
	}
	return out
}

// choose applies ARCHITECTURE section 9. It returns the suggested file, or -1 when
// nothing is playable, and whether the user should pick.
func choose(files []FileInfo) (suggested int, needsPicker bool) {
	var videos []FileInfo
	for _, f := range files {
		if f.Kind == KindVideo && f.Bytes > 0 {
			videos = append(videos, f)
		}
	}
	if len(videos) == 0 {
		return -1, false
	}
	largest := slices.MaxFunc(videos, func(a, b FileInfo) int { return cmp.Compare(a.Bytes, b.Bytes) })
	good := slices.DeleteFunc(slices.Clone(videos), func(f FileInfo) bool {
		return strings.Contains(strings.ToLower(f.Path), "sample") || f.Bytes < largest.Bytes/20
	})
	if len(good) == 0 {
		good = videos
	}
	episodes := 0
	for _, f := range good {
		if f.Episode > 0 {
			episodes++
		}
	}
	if episodes > 1 {
		slices.SortStableFunc(good, func(a, b FileInfo) int {
			return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.Episode, b.Episode), cmp.Compare(a.Path, b.Path))
		})
		i := slices.IndexFunc(good, func(f FileInfo) bool { return f.Episode > 0 })
		return good[i].Index, true
	}
	slices.SortStableFunc(good, func(a, b FileInfo) int { return cmp.Compare(b.Bytes, a.Bytes) })
	return good[0].Index, len(good) > 1 && good[0].Bytes < 3*good[1].Bytes
}

// listed trims the list for the event: videos first, then subtitles, then the rest.
func listed(files []FileInfo) (_ []FileInfo, truncated bool) {
	rank := map[FileKind]int{KindVideo: 0, KindSubtitle: 1, KindOther: 2}
	out := slices.Clone(files)
	slices.SortStableFunc(out, func(a, b FileInfo) int { return cmp.Compare(rank[a.Kind], rank[b.Kind]) })
	if len(out) > maxListedFiles {
		return out[:maxListedFiles], true
	}
	return out, false
}

var languageSuffix = regexp.MustCompile(`(?i)[._-]([a-z]{2,3})$`)

func stem(p string) string { return strings.TrimSuffix(path.Base(p), path.Ext(p)) }

// subtitlesFor returns the subtitle files that belong to a video: those named after
// it, or all of them when it is the only full-length video.
func subtitlesFor(video FileInfo, files []FileInfo) []FileInfo {
	others := 0
	for _, f := range files {
		if f.Kind == KindVideo && f.Index != video.Index && f.Bytes >= video.Bytes/20 {
			others++
		}
	}
	var out []FileInfo
	total := int64(0)
	name := strings.ToLower(stem(video.Path))
	for _, f := range files {
		if f.Kind != KindSubtitle || f.Bytes == 0 || f.Bytes > maxSubtitleBytes {
			continue
		}
		rest, matches := strings.CutPrefix(strings.ToLower(stem(f.Path)), name)
		// "Film 1" must not claim "Film 10.srt".
		matches = matches && (rest == "" || strings.ContainsAny(rest[:1], "._- (["))
		inFolder := strings.EqualFold(path.Base(path.Dir(f.Path)), stem(video.Path))
		if others > 0 && !matches && !inFolder {
			continue
		}
		if total+f.Bytes > maxSubtitleTotal {
			break
		}
		total += f.Bytes
		out = append(out, f)
	}
	return out
}

func languageOf(p string) string {
	if m := languageSuffix.FindStringSubmatch(stem(p)); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}
