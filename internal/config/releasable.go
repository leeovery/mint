package config

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	toml "github.com/pelletier/go-toml/v2"
)

// DefaultTagPrefix is the tag prefix a release takes when its .mint.toml sets no
// [release].tag_prefix: "v" at the root, and the releasable's folder plus "/v" in a
// releasable (apps/v1/v0.3.4), so releasables beside each other never share a tag
// namespace by default. dir is clean, slash-separated and relative to the repo root, with
// no trailing slash, "" for the root.
func DefaultTagPrefix(dir string) string {
	if dir == "" {
		return defaultTagPrefix
	}
	return dir + "/" + defaultTagPrefix
}

// ReleasableTagPrefix is the tag prefix the releasable at dir releases under, read
// leniently: only [release].tag_prefix is decoded, and nothing else in the file is
// checked. It reports false where the file is missing or does not parse, so a release
// that compares its prefix with its neighbours' never fails on another releasable's
// broken config: that releasable's own release fails loud on it instead.
func ReleasableTagPrefix(root, dir string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(dir), FileName))
	if err != nil {
		return "", false
	}
	var shape struct {
		Release struct {
			TagPrefix *string `toml:"tag_prefix"`
		} `toml:"release"`
	}
	if err := toml.Unmarshal(data, &shape); err != nil {
		return "", false
	}
	return stringOrDefault(shape.Release.TagPrefix, DefaultTagPrefix(dir)), true
}

// configDisplayName is how errors name the file: .mint.toml at the root, and its path from
// the root in a releasable, so a monorepo's error says which file to fix.
func configDisplayName(dir string) string {
	if dir == "" {
		return FileName
	}
	return path.Join(dir, FileName)
}

// absentConfig is the config where dir holds no .mint.toml: every default, with dir's own
// tag prefix, which in a releasable must still form a tag name.
func absentConfig(name, dir string) (Config, error) {
	if dir != "" {
		if err := validateTagPrefix(name, dir, nil); err != nil {
			return Config{}, err
		}
	}
	cfg := defaults()
	cfg.Release.TagPrefix = DefaultTagPrefix(dir)
	return cfg, nil
}

// validateReleasable holds a releasable's file to what a releasable may say. Commits
// cover the whole repo, so a [commit] table belongs to the root's file alone; every path
// a releasable names is relative to its folder, so one that is absolute or climbs out
// with a .. segment is refused rather than read from somewhere the releasable does not
// own, and one written from the repo root is refused (refuseRootSpelling) rather than
// read from a folder inside the releasable that isn't there, which the release would find
// missing only once the pre_tag hook had run; and its tag prefix must form a tag name, so
// a folder git can't name a tag after fails here, not at git tag after the hooks have
// run. root is the repo's root.
func validateReleasable(name, root, dir string, shape fileShape) error {
	if shape.Commit != nil {
		return fmt.Errorf(
			"invalid %s: [commit] is not valid in a releasable — commits cover the whole repo and read only the root's %s",
			name, FileName,
		)
	}
	for _, p := range releasablePaths(shape) {
		if !staysInReleasable(p.value) {
			return fmt.Errorf(
				"invalid %s: %s %q must be relative to the releasable's folder and stay inside it",
				name, p.key, p.value,
			)
		}
		if err := refuseRootSpelling(name, root, dir, p); err != nil {
			return err
		}
	}
	if context := shape.Release.Context; namesFileFromRoot(root, context) {
		if err := refuseRootSpelling(name, root, dir, keyedPath{"release.context", context}); err != nil {
			return err
		}
	}
	return validateTagPrefix(name, dir, shape.Release.TagPrefix)
}

// refuseRootSpelling refuses p, a path or glob relative to the releasable at dir, where it
// reads as written from the repo root: cleaned, it is dir or opens with dir and a slash,
// and read relative to the folder it names nothing there. A folder holding a folder of
// its own name, Xcode's Ferry/Ferry/ or Python's pkg/pkg/, means Ferry/… inside it, so
// its paths, and the globs the exclusion check writes from its listing, load as written;
// an entry that is no folder, such as the server binary a Go build writes in server/,
// holds no server/VERSION, so that spelling is still refused. p naming dir itself names
// any entry of that name inside it, a file included. The error names the spelling
// relative to the folder, or, where p names the folder itself, says so.
func refuseRootSpelling(name, root, dir string, p keyedPath) error {
	cleaned := cleanRelative(p.value)
	rel, inside := strings.CutPrefix(cleaned, dir+"/")
	folder := cleaned == dir || inside && rel == ""
	if !folder && !inside || holdsOwnName(root, dir, !folder) {
		return nil
	}
	if folder {
		return fmt.Errorf(
			"invalid %s: %s %q names the releasable's own folder from the repo root; paths here are relative to %s, so name what lies inside it",
			name, p.key, p.value, dir,
		)
	}
	return fmt.Errorf(
		"invalid %s: %s %q starts with the releasable's own folder; paths here are relative to %s (did you mean %q?)",
		name, p.key, p.value, dir, rel,
	)
}

// cleanRelative is p cleaned as a slash path, a leading ./ dropped, its trailing slash
// kept, as a glob ending in one covers a folder; "" stays "".
func cleanRelative(p string) string {
	if p == "" {
		return ""
	}
	cleaned := strings.TrimPrefix(path.Clean(p), "./")
	if strings.HasSuffix(p, "/") && cleaned != "." {
		cleaned += "/"
	}
	return cleaned
}

// holdsOwnName reports whether the releasable's folder at dir holds an entry named dir's
// first segment, as Ferry/ holding Ferry/ does: a folder, where folderOnly is set, else
// any entry. It is dir's first segment, not its last, because a path spelled from the
// root opens with that: apps/v1 holding apps/ reads apps/v1/VERSION as its own.
func holdsOwnName(root, dir string, folderOnly bool) bool {
	first, _, _ := strings.Cut(dir, "/")
	entry := filepath.Join(root, filepath.FromSlash(dir), first)
	if !folderOnly {
		_, err := os.Lstat(entry)
		return err == nil
	}
	info, err := os.Stat(entry)
	return err == nil && info.IsDir()
}

// namesFileFromRoot reports whether value, read as a path from root, names a file: a
// [release].context that does is a path written from the repo root, where one that
// doesn't is the literal text it has always been allowed to be.
func namesFileFromRoot(root, value string) bool {
	if value == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(value)))
	return err == nil && !info.IsDir()
}

// validateTagPrefix refuses a releasable's tag prefix that can't begin a tag name: explicit
// where set, else the releasable default, whose fix is to set one.
func validateTagPrefix(name, dir string, explicit *string) error {
	if explicit != nil {
		if !FormsTagName(*explicit) {
			return fmt.Errorf("invalid %s: release.tag_prefix %q can't form a git tag name", name, *explicit)
		}
		return nil
	}
	if prefix := DefaultTagPrefix(dir); !FormsTagName(prefix) {
		return fmt.Errorf(
			"invalid %s: the releasable's default tag prefix %q can't form a git tag name — set [release].tag_prefix",
			name, prefix,
		)
	}
	return nil
}

// tagNameForbidden is what git check-ref-format refuses anywhere in a ref name, beside
// control characters.
const tagNameForbidden = ` ~^:?*[\`

// FormsTagName reports whether prefix followed by a version makes a valid tag name, by git
// check-ref-format's rules applied to refs/tags/<prefix>0.0.0, with no subprocess.
func FormsTagName(prefix string) bool {
	ref := "refs/tags/" + prefix + "0.0.0"
	if strings.ContainsAny(ref, tagNameForbidden) || strings.ContainsFunc(ref, isControl) {
		return false
	}
	if strings.Contains(ref, "..") || strings.Contains(ref, "@{") ||
		strings.HasSuffix(ref, ".") || strings.HasSuffix(ref, "/") {
		return false
	}
	for _, component := range strings.Split(ref, "/") {
		if component == "" || strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return false
		}
	}
	return true
}

func isControl(r rune) bool {
	return r < 0x20 || r == 0x7f
}

type keyedPath struct {
	key   string
	value string
}

// releasablePaths is every path or glob a releasable's file names, each with the key it
// came from. [release].context is not among them: it is read as a file only where its
// path stays inside the releasable, and as a literal otherwise.
func releasablePaths(shape fileShape) []keyedPath {
	paths := []keyedPath{
		{"release.version_file", shape.Release.VersionFile},
		{"release.prompt", shape.Release.Prompt},
	}
	lists := []struct {
		key     string
		entries []string
	}{
		{"diff_exclude", shape.DiffExclude},
		{"release.diff_exclude", shape.Release.DiffExclude},
		{"release.diff_keep", shape.Release.DiffKeep},
	}
	for _, list := range lists {
		for _, entry := range list.entries {
			paths = append(paths, keyedPath{list.key, entry})
		}
	}
	return paths
}

// staysInReleasable reports whether p, a path or glob relative to a releasable's folder,
// names nothing outside it. The empty path, an unset key, passes. Both separators split
// it, so a Windows spelling can't climb out either.
func staysInReleasable(p string) bool {
	if path.IsAbs(p) || filepath.IsAbs(p) || filepath.VolumeName(p) != "" {
		return false
	}
	segments := strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
	return !slices.Contains(segments, "..")
}
