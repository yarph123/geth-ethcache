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
