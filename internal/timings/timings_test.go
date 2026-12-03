package timings_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mint/internal/gitrepo"
	"mint/internal/timings"
)

// repoFile is the file repo's history has always been kept in.
const repoFile = "-Users-lee-Code-mint.json"

var (
	repo      = gitrepo.Releasable{Root: "/Users/lee/Code/mint"}
	otherRepo = gitrepo.Releasable{Root: "/Users/lee/Code/press"}
)

type sample struct {
	fingerprint string
	d           time.Duration
}

func historyOf(samples ...sample) *timings.History {
	h := new(timings.History)
	for _, s := range samples {
		h.Add("pre_tag", s.fingerprint, s.d)
	}
	return h
}

func seconds(fingerprint string, secs ...int) []sample {
	out := make([]sample, 0, len(secs))
	for _, s := range secs {
		out = append(out, sample{fingerprint, time.Duration(s) * time.Second})
	}
	return out
}

func TestHistory_Typical(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		samples     []sample
		fingerprint string
		want        time.Duration
		wantOK      bool
	}{
		{name: "no samples", fingerprint: "make", wantOK: false},
		{
			name:        "single sample",
			samples:     seconds("make", 42),
			fingerprint: "make",
			want:        42 * time.Second,
			wantOK:      true,
		},
		{
			name:        "odd count is the middle value",
			samples:     seconds("make", 90, 10, 30),
			fingerprint: "make",
			want:        30 * time.Second,
			wantOK:      true,
		},
		{
			name:        "even count is the mean of the two middle values",
			samples:     seconds("make", 40, 10, 100, 20),
			fingerprint: "make",
			want:        30 * time.Second,
			wantOK:      true,
		},
		{
			name: "even mean keeps the half millisecond",
			samples: []sample{
				{"make", time.Millisecond},
				{"make", 2 * time.Millisecond},
			},
			fingerprint: "make",
			want:        1500 * time.Microsecond,
			wantOK:      true,
		},
		{
			name:        "stored in whole milliseconds",
			samples:     []sample{{"make", 1999 * time.Microsecond}},
			fingerprint: "make",
			want:        time.Millisecond,
			wantOK:      true,
		},
		{
			name:        "the first twelve keep only the last ten",
			samples:     seconds("make", 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12),
			fingerprint: "make",
			want:        7500 * time.Millisecond,
			wantOK:      true,
		},
		{
			name:        "another fingerprint has no typical",
			samples:     seconds("make", 30),
			fingerprint: "make release",
			wantOK:      false,
		},
		{
			name:        "a new fingerprint drops the old samples",
			samples:     append(seconds("make", 100, 200), seconds("make release", 5)...),
			fingerprint: "make release",
			want:        5 * time.Second,
			wantOK:      true,
		},
		{
			name:        "the old fingerprint is gone after a change",
			samples:     append(seconds("make", 100, 200), seconds("make release", 5)...),
			fingerprint: "make",
			wantOK:      false,
		},
		{
			name: "changing back starts afresh",
			samples: append(append(seconds("make", 100, 200), seconds("make release", 5)...),
				seconds("make", 7)...),
			fingerprint: "make",
			want:        7 * time.Second,
			wantOK:      true,
		},
		{
			name:        "the empty fingerprint is an ordinary value",
			samples:     seconds("", 8),
			fingerprint: "",
			want:        8 * time.Second,
			wantOK:      true,
		},
		{
			name:        "the empty fingerprint differs from a set one",
			samples:     append(seconds("make", 100), seconds("", 8)...),
			fingerprint: "make",
			wantOK:      false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			h := historyOf(tt.samples...)
			got, ok := h.Typical("pre_tag", tt.fingerprint)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("Typical = (%v, %v), want (%v, %v)", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestHistory_CapDropsTheOldestAfterTypicalIsRead(t *testing.T) {
	t.Parallel()

	// The oldest sample is the largest, so a Typical that sorted the stored samples in
	// place would leave the smallest first, and the next Add would drop it instead.
	h := historyOf(seconds("make", 100, 1, 2, 3, 4, 5, 6, 7, 8, 9)...)
	if got, _ := h.Typical("pre_tag", "make"); got != 5500*time.Millisecond {
		t.Fatalf("Typical before Add = %v, want 5.5s", got)
	}

	h.Add("pre_tag", "make", 50*time.Second)

	if got, _ := h.Typical("pre_tag", "make"); got != 5500*time.Millisecond {
		t.Errorf("Typical after Add = %v, want 5.5s (the 100s sample dropped)", got)
	}
}

func TestHistory_AddThroughACopiedPointerReachesTheHistory(t *testing.T) {
	t.Parallel()

	h := new(timings.History)
	record := func(h *timings.History) { h.Add("push", "", 2*time.Second) }
	record(h)

	if d, ok := h.Typical("push", ""); d != 2*time.Second || !ok {
		t.Errorf("Typical = (%v, %v), want (2s, true)", d, ok)
	}
}

func TestHistory_SeriesAreIndependent(t *testing.T) {
	t.Parallel()

	h := new(timings.History)
	h.Add("rest", "", 3*time.Second)
	h.Add("rest-dry-run", "", time.Second)

	if got, _ := h.Typical("rest", ""); got != 3*time.Second {
		t.Errorf("rest = %v, want 3s", got)
	}
	if got, _ := h.Typical("rest-dry-run", ""); got != time.Second {
		t.Errorf("rest-dry-run = %v, want 1s", got)
	}
}

func TestStore_SaveThenLoadRoundTrips(t *testing.T) {
	t.Parallel()

	store := timings.NewStore(t.TempDir())
	h := new(timings.History)
	h.Add("pre_tag", "make", 90*time.Second)
	h.Add("pre_tag", "make", 70*time.Second)
	h.Add("rest", "", 4*time.Second)

	if err := store.Save(repo, h); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got := store.Load(repo)

	if d, ok := got.Typical("pre_tag", "make"); d != 80*time.Second || !ok {
		t.Errorf("pre_tag = (%v, %v), want (80s, true)", d, ok)
	}
	if d, ok := got.Typical("rest", ""); d != 4*time.Second || !ok {
		t.Errorf("rest = (%v, %v), want (4s, true)", d, ok)
	}
}

func TestStore_SaveWritesVersionedFileAtRepoScope(t *testing.T) {
	t.Parallel()

	base := filepath.Join(t.TempDir(), "mint", "timings")
	h := new(timings.History)
	h.Add("push", "", 2*time.Second)

	if err := timings.NewStore(base).Save(repo, h); err != nil {
		t.Fatalf("Save: %v", err)
	}

	path := filepath.Join(base, repoFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("perm = %o, want 600", perm)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	var doc struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatalf("decoding %s: %v", path, err)
	}
	if doc.Version != 1 {
		t.Errorf("version = %d, want 1", doc.Version)
	}
}

func TestStore_LoadReadsAsEmpty(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		seed func(t *testing.T, path string)
	}{
		{name: "missing file", seed: func(*testing.T, string) {}},
		{name: "corrupt file", seed: func(t *testing.T, path string) {
			writeFile(t, path, `{"version": 1, "series": {`)
		}},
		{name: "unknown version", seed: func(t *testing.T, path string) {
			writeFile(t, path, `{"version": 2, "series": {"push": {"fingerprint": "", "samples_ms": [2000]}}}`)
		}},
		{name: "no version", seed: func(t *testing.T, path string) {
			writeFile(t, path, `{"series": {"push": {"fingerprint": "", "samples_ms": [2000]}}}`)
		}},
		{name: "unreadable file", seed: func(t *testing.T, path string) {
			if err := os.Mkdir(path, 0o755); err != nil {
				t.Fatalf("seeding directory at %s: %v", path, err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			tt.seed(t, filepath.Join(base, repoFile))

			h := timings.NewStore(base).Load(repo)

			if d, ok := h.Typical("push", ""); ok {
				t.Errorf("Typical = (%v, true), want empty history", d)
			}
		})
	}
}

func TestStore_LoadSanitisesSeries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		samples string
		want    time.Duration
		wantOK  bool
	}{
		{
			name:    "keeps the newest ten",
			samples: "1000, 2000, 3000, 4000, 5000, 6000, 7000, 8000, 9000, 10000, 11000, 12000",
			want:    7500 * time.Millisecond,
			wantOK:  true,
		},
		{
			name:    "drops negative samples",
			samples: "-90000, 3000, -1000",
			want:    3 * time.Second,
			wantOK:  true,
		},
		{
			name:    "drops negatives before keeping ten",
			samples: "1000, 2000, -1, 3000, 4000, 5000, 6000, 7000, 8000, 9000, 10000, 11000",
			want:    6500 * time.Millisecond,
			wantOK:  true,
		},
		{
			name:    "only negatives leave no typical",
			samples: "-1000",
			wantOK:  false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			base := t.TempDir()
			writeFile(t, filepath.Join(base, repoFile),
				`{"version": 1, "series": {"push": {"fingerprint": "", "samples_ms": [`+tt.samples+`]}}}`)

			got, ok := timings.NewStore(base).Load(repo).Typical("push", "")

			if got != tt.want || ok != tt.wantOK {
				t.Errorf("Typical = (%v, %v), want (%v, %v)", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestStore_SaveOverwritesCorruptFile(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	writeFile(t, filepath.Join(base, repoFile), "not json")
	store := timings.NewStore(base)

	h := store.Load(repo)
	h.Add("push", "", 2*time.Second)
	if err := store.Save(repo, h); err != nil {
		t.Fatalf("Save: %v", err)
	}

	if d, ok := store.Load(repo).Typical("push", ""); d != 2*time.Second || !ok {
		t.Errorf("Typical = (%v, %v), want (2s, true)", d, ok)
	}
}

func TestStore_ReposNeverShareAFile(t *testing.T) {
	t.Parallel()

	store := timings.NewStore(t.TempDir())
	mint, press := new(timings.History), new(timings.History)
	mint.Add("push", "", time.Second)
	press.Add("push", "", 9*time.Second)

	if err := store.Save(repo, mint); err != nil {
		t.Fatalf("Save mint: %v", err)
	}
	if err := store.Save(otherRepo, press); err != nil {
		t.Fatalf("Save press: %v", err)
	}

	if d, _ := store.Load(repo).Typical("push", ""); d != time.Second {
		t.Errorf("mint push = %v, want 1s", d)
	}
	if d, _ := store.Load(otherRepo).Typical("push", ""); d != 9*time.Second {
		t.Errorf("press push = %v, want 9s", d)
	}
}

// A releasable's history is its own: never its repo's, a sibling repo's named for it, nor
// another releasable's whose folder reads the same with its slash a dash.
func TestStore_ReleasablesNeverShareAFile(t *testing.T) {
	t.Parallel()

	store := timings.NewStore(t.TempDir())
	owners := []gitrepo.Releasable{
		repo,
		{Root: repo.Root, Dir: "pipeline"},
		{Root: repo.Root + "-pipeline"},
		{Root: repo.Root, Dir: "apps/v1"},
		{Root: repo.Root, Dir: "apps-v1"},
	}
	for i, owner := range owners {
		h := new(timings.History)
		h.Add("push", "", time.Duration(i+1)*time.Second)
		if err := store.Save(owner, h); err != nil {
			t.Fatalf("Save %+v: %v", owner, err)
		}
	}

	for i, owner := range owners {
		if d, _ := store.Load(owner).Typical("push", ""); d != time.Duration(i+1)*time.Second {
			t.Errorf("%+v push = %v, want %v", owner, d, time.Duration(i+1)*time.Second)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("seeding %s: %v", path, err)
	}
}
