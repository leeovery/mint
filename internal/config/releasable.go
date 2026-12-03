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
// own, and one that opens with the releasable's own folder, written from the repo root,
// is refused rather than read from a folder of that name inside the releasable, which the
// release would find missing only once the pre_tag hook had run; and its tag prefix must
// form a tag name, so a folder git can't name a tag after fails here, not at git tag
// after the hooks have run. root is the repo's root, which [release].context's file form
// is looked for from.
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
		if err := refuseRootSpelling(name, dir, p); err != nil {
			return err
		}
	}
	if context := shape.Release.Context; namesFileFromRoot(root, context) {
		if err := refuseRootSpelling(name, dir, keyedPath{"release.context", context}); err != nil {
			return err
		}
	}
	return validateTagPrefix(name, dir, shape.Release.TagPrefix)
}

// refuseRootSpelling refuses p where it opens with dir, the releasable's folder, naming the
// spelling relative to the folder it means.
func refuseRootSpelling(name, dir string, p keyedPath) error {
	if rel, found := strings.CutPrefix(p.value, dir+"/"); found {
		return fmt.Errorf(
			"invalid %s: %s %q starts with the releasable's own folder; paths here are relative to %s (did you mean %q?)",
			name, p.key, p.value, dir, rel,
		)
	}
	return nil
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
