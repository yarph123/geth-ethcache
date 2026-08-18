// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.

package ethcache

import (
	"reflect"
	"testing"
)

func TestParseThresholds(t *testing.T) {
	got, err := ParseThresholds("1, 3,8")
	if err != nil {
		t.Fatal(err)
	}
	if want := []uint64{1, 3, 8}; !reflect.DeepEqual(got, want) {
		t.Fatalf("thresholds %v, want %v", got, want)
	}
	for _, input := range []string{"", "2,3", "1,1", "1,0", "1,x", "1,,3", "1,4,3"} {
		if _, err := ParseThresholds(input); err == nil {
			t.Errorf("ParseThresholds(%q) unexpectedly succeeded", input)
		}
	}
}

func TestConfigValidation(t *testing.T) {
	valid := Config{Mode: ModeServe, CapacityBytes: 1024, Thresholds: []uint64{1, 3}, WriteAdmission: WriteAdmissionAll}
	if err := valid.Validate(); err != nil {
		t.Fatal(err)
	}
	tests := []Config{
		{Mode: ModeDisabled, CapacityBytes: 1},
		{Mode: ModeServe},
		{Mode: ModeShadow, CapacityBytes: -1},
		{Mode: "bad", CapacityBytes: 1},
		{Mode: ModeServe, CapacityBytes: 1, Thresholds: []uint64{2}},
		{Mode: ModeServe, CapacityBytes: 1, Thresholds: []uint64{1, 1}},
		{Mode: ModeServe, CapacityBytes: 1, WriteAdmission: "bad"},
	}
	for i, config := range tests {
		if err := config.Validate(); err == nil {
			t.Errorf("invalid config %d unexpectedly succeeded: %#v", i, config)
		}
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
