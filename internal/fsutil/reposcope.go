package fsutil

import (
	"path/filepath"
	"strings"
)

// RepoScope derives a per-project file or directory name from the repo's absolute
// path — a readable munge (path separators → dashes, like Claude's session-transcript
// directories) so a human browsing mint's cache can tell which project a name belongs
// to. e.g. /Users/lee/Code/mint → -Users-lee-Code-mint. gitrepo.Releasable.Scope, which
// every per-user cache files a repo or a releasable under, builds on it, so no two caches
// name a repo differently. (Two roots that differ only by a literal dash vs a
// separator would collide.)
func RepoScope(repoRoot string) string {
	return strings.ReplaceAll(filepath.Clean(repoRoot), string(filepath.Separator), "-")
}
