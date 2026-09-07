// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.

package ethcache

import "testing"

func TestConfigValidation(t *testing.T) {
	valid := Config{Mode: ModeServe, CapacityBytes: 1024, PromotionThreshold: 3, WriteAdmission: WriteAdmissionAll}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	valid.PromotionThreshold = 1
	if err := valid.Validate(); err != nil {
		t.Fatalf("paper's N=1 configuration was rejected: %v", err)
	}
	tests := []Config{
		{Mode: ModeDisabled, CapacityBytes: 1},
		{Mode: ModeServe},
		{Mode: ModeShadow, CapacityBytes: -1},
		{Mode: "bad", CapacityBytes: 1},
		{Mode: ModeServe, CapacityBytes: 1, WriteAdmission: "bad"},
	}
	for i, config := range tests {
		if err := config.Validate(); err == nil {
			t.Errorf("invalid config %d unexpectedly succeeded: %#v", i, config)
		}
	}
}

func TestConfigDefaults(t *testing.T) {
	config := Config{Mode: ModeServe, CapacityBytes: 1}.normalized()
	if config.PromotionThreshold != 3 {
		t.Fatalf("default promotion threshold = %d, want 3", config.PromotionThreshold)
	}
	if DefaultConfig.Level1TTL != 10_000_000 {
		t.Fatalf("default L1 TTL = %d, want 10000000", DefaultConfig.Level1TTL)
	}
}

func TestReplacementConfigValidation(t *testing.T) {
	unresolved := Config{Mode: ModeServe, ReplaceUpperCaches: true}
	if err := unresolved.ValidateForStartup(); err != nil {
		t.Fatalf("unresolved replacement config rejected at startup: %v", err)
	}
	if err := unresolved.Validate(); err == nil {
		t.Fatal("unresolved replacement config passed strict validation")
	}
	resolved, err := unresolved.ResolveUpperCacheCapacity(1024)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.CapacityBytes != 1024 {
		t.Fatalf("resolved capacity %d, want 1024", resolved.CapacityBytes)
	}
	explicit := unresolved
	explicit.CapacityBytes = 1
	if _, err := explicit.ResolveUpperCacheCapacity(1024); err == nil {
		t.Fatal("replacement config accepted an explicit capacity")
	}
	for _, mode := range []Mode{ModeDisabled, ModeShadow} {
		config := Config{Mode: mode, ReplaceUpperCaches: true}
		if err := config.ValidateForStartup(); err == nil {
			t.Fatalf("replacement config with mode %q unexpectedly succeeded", mode)
		}
	}
}
