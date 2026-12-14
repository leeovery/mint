package record_test

import (
	"testing"

	"mint/internal/record"
)

// The subjects of the commits mint makes beside a release's bookkeeping commit, as git
// records them, and the predicates that recognise them for any tag and nothing else.
func TestMintsCommitSubjects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		subject string
		want    string
		is      func(string) bool
	}{
		{"answers", record.AnswersSubject("v1.3.0"), "chore(release): release-notes path answers for v1.3.0", record.IsAnswersSubject},
		{"pre_tag artifacts", record.PreTagArtifactsSubject("v1.3.0"), "chore(release): pre-tag artifacts for v1.3.0", record.IsPreTagArtifactsSubject},
		{"regenerate one version", record.RegenerateNotesSubject("v1.3.0"), "docs(changelog): regenerate notes for v1.3.0", record.IsRegenerateSubject},
		{"regenerate --all", record.RegenerateAllSubject, "docs(changelog): regenerate release notes", record.IsRegenerateSubject},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if tt.subject != tt.want {
				t.Errorf("subject = %q, want %q", tt.subject, tt.want)
			}
			if !tt.is(tt.subject) {
				t.Errorf("the predicate does not recognise %q", tt.subject)
			}
			for _, other := range []string{"revert: " + tt.want, "🌿 Release v1.3.0"} {
				if tt.is(other) {
					t.Errorf("the predicate recognises %q", other)
				}
			}
		})
	}
}
