package notes_test

import (
	"strings"
	"testing"

	"mint/internal/notes"
)

func TestListsBreaking_ReadsTheBreakingSectionsHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body string
		want bool
	}{
		{name: "the section, under a headline", body: "Signatures use SHA-256.\n\n💥 Breaking\n- Verify with the new header.\n", want: true},
		{name: "the section's header indented", body: "  💥 Breaking  \n- Verify with the new header.\n", want: true},
		{name: "the section alone, no newline", body: "💥 Breaking", want: true},
		{name: "no such section", body: "✨ Added\n- Retries with backoff.\n"},
		{name: "the header named inside a bullet", body: "✨ Added\n- A 💥 Breaking section in the notes.\n"},
		{name: "a heading of another format", body: "## 💥 Breaking\n- Verify with the new header.\n"},
		{name: "the maintenance line", body: notes.StubBody()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := notes.ListsBreaking(tt.body); got != tt.want {
				t.Errorf("ListsBreaking(%q) = %v, want %v", tt.body, got, tt.want)
			}
		})
	}
}

// The header read is the one DefaultPrompt has the AI write: its section list holds it
// as the only line opening with it, so renaming it there, or here, fails this.
func TestListsBreaking_ReadsTheHeaderDefaultPromptLists(t *testing.T) {
	t.Parallel()

	if !notes.ListsBreaking(notes.DefaultPrompt) {
		t.Fatal("DefaultPrompt lists no section under the header ListsBreaking reads")
	}
	renamed := strings.ReplaceAll(notes.DefaultPrompt, "💥 Breaking", "💥 Breaks")
	if notes.ListsBreaking(renamed) {
		t.Error("ListsBreaking reads a header other than DefaultPrompt's 💥 Breaking")
	}
}

func TestIsMaintenanceLine_IsOneLineOnceTrimmed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		body string
		want bool
	}{
		{name: "the stub", body: notes.StubBody(), want: true},
		{name: "the stub as the AI writes it, a newline after", body: "\n" + notes.StubBody() + "\n", want: true},
		{name: "the stub with more after it", body: notes.StubBody() + "\n\n🐛 Fixed\n- A fix.\n"},
		{name: "a line in its shape, not its words", body: "Maintenance release — no user-facing changes\n", want: true},
		{name: "a headline and a section", body: "Retries come back.\n🐛 Fixed\n"},
		{name: "empty", body: ""},
		{name: "blank lines alone", body: "\n \n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := notes.IsMaintenanceLine(tt.body); got != tt.want {
				t.Errorf("IsMaintenanceLine(%q) = %v, want %v", tt.body, got, tt.want)
			}
		})
	}
}
