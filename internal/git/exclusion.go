package git

import "strings"

// Exclusion is one path, relative to the repo root and slash-separated, that a git
// step leaves out of what it inspects, stashes, stages or commits. The zero value
// excludes nothing.
type Exclusion string

// Pathspec returns the trailing `-- <pathspec>` arguments that leave the path out,
// or nil for the zero value so the command runs exactly as it would without one.
// The pathspec is root-anchored and literal, so it means the same file from any
// working directory and glob characters in the name match only themselves. With no
// other pathspec beside it, the command covers what it would with no pathspec at all,
// less the path.
func (e Exclusion) Pathspec() []string {
	if e == "" {
		return nil
	}
	return []string{"--", e.exclude()}
}

// exclude is the pathspec leaving the path out.
func (e Exclusion) exclude() string {
	return ":(top,literal,exclude)" + string(e)
}

// Scope is what the clean-tree check, the autostash and the pre_tag artifacts commit
// cover: the releasable's folder Dir, relative to the repo root and slash-separated, or the
// whole repo where Dir is empty, less KeepOut, the notes file.
type Scope struct {
	Dir     string
	KeepOut Exclusion
}

// Pathspec returns the trailing `-- <pathspec>...` arguments that cover s, each
// root-anchored and literal. For the whole repo they are KeepOut's alone, so the
// command runs exactly as it does with no folder; for a releasable, the folder comes first,
// then KeepOut's exclusion where there is one.
func (s Scope) Pathspec() []string {
	if s.Dir == "" {
		return s.KeepOut.Pathspec()
	}
	return s.with(LiteralPathspec(s.Dir))
}

// Outside returns the trailing `-- <pathspec>...` arguments that cover the repo outside
// a releasable's folder, less KeepOut: exclusions alone, which git applies to the whole
// repo. The whole repo has no outside: nil.
func (s Scope) Outside() []string {
	if s.Dir == "" {
		return nil
	}
	return s.with(Exclusion(s.Dir).exclude())
}

// with is the trailing arguments of a pathspec opening with first, KeepOut's exclusion
// after it where there is one.
func (s Scope) with(first string) []string {
	spec := []string{"--", first}
	if s.KeepOut != "" {
		spec = append(spec, s.KeepOut.exclude())
	}
	return spec
}

// LiteralPathspec is the pathspec matching exactly path, relative to the repo root
// and slash-separated, from any working directory.
func LiteralPathspec(path string) string {
	return ":(top,literal)" + path
}

// ExactPathspec is the pathspec matching exactly path, relative to the repo root and
// slash-separated, for git run at the root: path as it is where git would read it so
// anyway, holding no glob character and not opening with the ":" of pathspec magic,
// else LiteralPathspec(path). A command mint prints keeps a plain path plain.
func ExactPathspec(path string) string {
	if strings.ContainsAny(path, `*?[\`) || strings.HasPrefix(path, ":") {
		return LiteralPathspec(path)
	}
	return path
}
