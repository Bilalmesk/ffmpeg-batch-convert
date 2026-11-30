package config

import "testing"

func TestHardMediaDefaults(t *testing.T) {
	cfg := Default()
	if cfg.Encoder != "auto" || !cfg.EncoderFallback || cfg.BitDepth != "auto" ||
		cfg.HDRMode != "auto" || cfg.ToneMap != "hable" ||
		cfg.AudioChannels != "auto" || !cfg.EvenDimensions {
		t.Fatalf("defaults: %+v", cfg)
	}
}

func TestHardMediaValidation(t *testing.T) {
	cfg := Default()
	bad := cfg
	bad.Encoder = "magic"
	if err := bad.Validate(); err == nil {
		t.Fatal("unknown encoder accepted")
	}
	bad = cfg
	bad.Mode = ModeEncode
	bad.HDRMode = "preserve"
	bad.BitDepth = "8"
	if err := bad.Validate(); err == nil {
		t.Fatal("preserve + 8-bit accepted")
	}
	bad = cfg
	bad.Mode = ModeRemux
	bad.HDRMode = "tonemap"
	if err := bad.Validate(); err == nil {
		t.Fatal("remux tonemap accepted")
	}
	bad = cfg
	bad.Mode = ModeRemux
	bad.AudioChannels = "stereo"
	if err := bad.Validate(); err == nil {
		t.Fatal("remux downmix accepted")
	}
}

func TestHardMediaNormalize(t *testing.T) {
	cfg := Default()
	cfg.Encoder = " QSV "
	cfg.BitDepth = "10"
	cfg.HDRMode = "TONEMAP"
	cfg.ToneMap = "MOBIUS"
	cfg.AudioChannels = "STEREO"
	cfg.Normalize()
	if cfg.Encoder != "qsv" || cfg.BitDepth != "10" || cfg.HDRMode != "tonemap" ||
		cfg.ToneMap != "mobius" || cfg.AudioChannels != "stereo" {
		t.Fatalf("normalize: %+v", cfg)
	}
}
