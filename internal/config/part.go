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
// [release].tag_prefix: "v" at the root, and the part's folder plus "/v" in a part
// (apps/v1/v0.3.4), so parts beside each other never share a tag namespace by default.
func DefaultTagPrefix(dir string) string {
	if dir == "" {
		return defaultTagPrefix
	}
	return dir + "/" + defaultTagPrefix
}

// PartTagPrefix is the tag prefix the part at dir releases under, read leniently: only
// [release].tag_prefix is decoded, and nothing else in the file is checked. It reports
// false where the file is missing or does not parse, so a release that compares its prefix
// with its neighbours' never fails on another part's broken config: that part's own
// release fails loud on it instead.
func PartTagPrefix(root, dir string) (string, bool) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(dir), FileName))
	if err != nil {
		return "", false
	}
	prefix, err := explicitTagPrefix(data)
	if err != nil {
		return "", false
	}
	if prefix == nil {
		return DefaultTagPrefix(dir), true
	}
	return *prefix, true
}

// tagPrefixShape is the one key PartTagPrefix reads from a file, nil where it is unset.
type tagPrefixShape struct {
	Release struct {
		TagPrefix *string `toml:"tag_prefix"`
	} `toml:"release"`
}

// explicitTagPrefix is the [release].tag_prefix data sets, nil where it sets none. Unset
// is read from the document, never by comparing with "v", so an explicit "v" in a part
// stays "v".
func explicitTagPrefix(data []byte) (*string, error) {
	var shape tagPrefixShape
	if err := toml.Unmarshal(data, &shape); err != nil {
		return nil, err
	}
	return shape.Release.TagPrefix, nil
}

// partFileName is how errors name the part's file: .mint.toml at the root, and its path
// from the root in a part, so a monorepo's error says which file to fix.
func partFileName(dir string) string {
	if dir == "" {
		return FileName
	}
	return path.Join(dir, FileName)
}

// validatePart holds a part's file to what a part may say. Commits cover the whole repo,
// so a [commit] table belongs to the root's file alone; and every path a part names is
// relative to its folder, so one that is absolute or climbs out with a .. segment is
// refused rather than read from somewhere the part does not own.
func validatePart(name string, data []byte, shape fileShape) error {
	if definesCommit(data) {
		return fmt.Errorf(
			"invalid %s: [commit] is not valid in a part — commits cover the whole repo and read only the root's %s",
			name, FileName,
		)
	}
	for _, p := range partPaths(shape) {
		if !staysInPart(p.value) {
			return fmt.Errorf(
				"invalid %s: %s %q must be relative to the part's folder and stay inside it",
				name, p.key, p.value,
			)
		}
	}
	return nil
}

// definesCommit reports whether data defines a [commit] table, empty or not, in any TOML
// spelling. data has already decoded strictly, so it parses.
func definesCommit(data []byte) bool {
	var doc map[string]any
	if err := toml.Unmarshal(data, &doc); err != nil {
		return false
	}
	_, ok := doc["commit"]
	return ok
}

type keyedPath struct {
	key   string
	value string
}

// partPaths is every path or glob a part's file names, each with the key it came from.
// [release].context is not among them: it is read as a file only where its path stays
// inside the part, and as a literal otherwise.
func partPaths(shape fileShape) []keyedPath {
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

// staysInPart reports whether p, a path or glob relative to a part's folder, names nothing
// outside it. The empty path, an unset key, passes.
func staysInPart(p string) bool {
	if path.IsAbs(p) || filepath.IsAbs(p) {
		return false
	}
	return !slices.Contains(strings.Split(p, "/"), "..")
}
