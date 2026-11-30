package tune

import (
	"errors"
	"testing"

	"github.com/Bilalmesk/ffmpeg-batch-convert/internal/quality"
)

func TestSearchCRFChoosesHighestPassing(t *testing.T) {
	best, scores, err := searchCRF(0, 51, 90, func(crf int) (Score, error) {
		return Score{CRF: crf, Score: 100 - float64(crf)}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if best != 10 {
		t.Fatalf("best = %d", best)
	}
	if len(scores) == 0 {
		t.Fatal("no scores")
	}
}

func TestSearchCRFImpossible(t *testing.T) {
	_, _, err := searchCRF(0, 51, 99, func(crf int) (Score, error) {
		return Score{CRF: crf, Score: 50}, nil
	})
	if err == nil {
		t.Fatal("expected impossible target error")
	}
}

func TestSearchCRFRangeValidation(t *testing.T) {
	_, _, err := searchCRF(30, 20, 90, func(crf int) (Score, error) {
		t.Fatalf("evaluated %d with an invalid range", crf)
		return Score{}, nil
	})
	if err == nil {
		t.Fatal("expected range error")
	}
}

func TestSearchCRFPropagatesEvaluatorError(t *testing.T) {
	want := errors.New("sample failed")
	_, _, err := searchCRF(16, 36, 90, func(crf int) (Score, error) {
		return Score{CRF: crf}, want
	})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}

func TestCandidateScoreUsesMinimum(t *testing.T) {
	got := candidateScore([]SampleScore{{Score: 98}, {Score: 91.5}, {Score: 94}})
	if got != 91.5 {
		t.Fatalf("score = %v, want 91.5", got)
	}
	if candidateScore(nil) != 0 {
		t.Fatal("empty samples should score zero")
	}
}

func TestMeasuredScoreTreatsInfinitePSNRAsPerfect(t *testing.T) {
	if got := measuredScore(quality.Result{Infinite: true}); got != 100 {
		t.Fatalf("infinite score = %v, want 100", got)
	}
	if got := measuredScore(quality.Result{Score: 42}); got != 42 {
		t.Fatalf("finite score = %v, want 42", got)
	}
}

func TestNeedsSoftwareRerun(t *testing.T) {
	if needsSoftwareRerun(false, []Score{{Encoder: "qsv"}}) {
		t.Fatal("hardware scores without a latch should not rerun")
	}
	if !needsSoftwareRerun(true, []Score{{Encoder: "qsv"}}) {
		t.Fatal("hardware score after a latch must be re-measured")
	}
	if needsSoftwareRerun(true, []Score{{Encoder: "software"}}) {
		t.Fatal("software-only scores should not rerun")
	}
}

func TestTuneDefaults(t *testing.T) {
	if DefaultTarget(quality.MetricVMAF) != 93 || DefaultTarget(quality.MetricSSIM) != 0.95 || DefaultTarget(quality.MetricPSNR) != 40 {
		t.Fatal("metric defaults")
	}
	min, max := DefaultCRFRange("h265")
	if min != 18 || max != 38 {
		t.Fatalf("h265 range %d-%d", min, max)
	}
}
