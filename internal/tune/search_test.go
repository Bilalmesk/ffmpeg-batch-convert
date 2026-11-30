package tune

import (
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

func TestTuneDefaults(t *testing.T) {
	if DefaultTarget(quality.MetricVMAF) != 93 || DefaultTarget(quality.MetricSSIM) != 0.95 || DefaultTarget(quality.MetricPSNR) != 40 {
		t.Fatal("metric defaults")
	}
	min, max := DefaultCRFRange("h265")
	if min != 18 || max != 38 {
		t.Fatalf("h265 range %d-%d", min, max)
	}
}
