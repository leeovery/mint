package presenter_test

import (
	"testing"
	"time"

	"mint/internal/presenter"
)

// TestProjected pins the run's projected total: the work done, each running stage's
// typical time left, each stage to come's whole, and the rest's typical time left,
// the rest done being the run's work less the stages'.
func TestProjected(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		runWork, rest time.Duration
		stages        []presenter.StageWork
		want          time.Duration
	}{
		{
			name: "at the start, every stage's typical time and the rest are to do",
			rest: secs(8),
			stages: []presenter.StageWork{
				{Typical: secs(60), ToCome: true},
				{Typical: secs(30), ToCome: true},
			},
			want: secs(98),
		},
		{
			name:    "a running stage adds what its typical time has left",
			runWork: secs(20), rest: secs(8),
			stages: []presenter.StageWork{{Typical: secs(60), Running: true, Live: secs(15)}},
			want:   secs(20 + 45 + 3),
		},
		{
			name:    "a stage running past its typical time adds nothing",
			runWork: secs(100), rest: secs(8),
			stages: []presenter.StageWork{{Typical: secs(60), Running: true, Live: secs(90)}},
			want:   secs(100),
		},
		{
			name:    "a stage over adds nothing beyond the work it did",
			runWork: secs(50), rest: secs(8),
			stages: []presenter.StageWork{{Typical: secs(60), Worked: secs(45)}},
			want:   secs(50 + 3),
		},
		{
			name:    "the rest run past its typical time adds nothing",
			runWork: secs(30), rest: secs(8),
			stages: []presenter.StageWork{{Typical: secs(60), Worked: secs(10)}},
			want:   secs(30),
		},
		{
			name:    "a stage's runs before the one running count as its work, not the rest's",
			runWork: secs(60), rest: secs(8),
			stages: []presenter.StageWork{{Typical: secs(40), Running: true, Live: secs(10), Worked: secs(45)}},
			want:   secs(60 + 30 + 3),
		},
		{
			name:    "stages measured past the run's own clock leave the rest whole, never more",
			runWork: secs(10), rest: secs(8),
			stages: []presenter.StageWork{{Typical: secs(60), Worked: secs(12)}},
			want:   secs(10 + 8),
		},
		{
			name:    "with no stage typical, the rest alone is projected",
			runWork: secs(3), rest: secs(8),
			want: secs(8),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := presenter.Projected(tt.runWork, tt.rest, tt.stages); got != tt.want {
				t.Errorf("Projected = %v, want %v", got, tt.want)
			}
		})
	}
}
