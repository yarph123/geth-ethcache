// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// The go-ethereum library is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Lesser General Public License for more details.
//
// You should have received a copy of the GNU Lesser General Public License
// along with the go-ethereum library. If not, see <http://www.gnu.org/licenses/>.

package core

import (
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/core/rawdb"
	"github.com/ethereum/go-ethereum/core/state"
)

func TestResolveUpperCache(t *testing.T) {
	tests := []struct {
		name      string
		config    BlockChainConfig
		wantState int
		wantErr   string
	}{
		{
			name:      "disabled preserves stock limits",
			config:    BlockChainConfig{StateScheme: rawdb.HashScheme, SnapshotLimit: 409},
			wantState: 409,
		},
		{
			name:      "path state first",
			config:    BlockChainConfig{StateScheme: rawdb.PathScheme, SnapshotLimit: 409, CodeCacheLimit: 16, UpperCacheLimit: 48},
			wantState: 32,
		},
		{
			name:      "path code first",
			config:    BlockChainConfig{StateScheme: rawdb.PathScheme, SnapshotLimit: 409, CodeCacheLimit: 48, UpperCacheLimit: 48},
			wantState: 0,
		},
		{
			name:      "three cache budget",
			config:    BlockChainConfig{StateScheme: rawdb.PathScheme, SnapshotLimit: 409, CodeCacheLimit: 40, JumpDestCacheLimit: 8, ExecutionCacheLimit: 80},
			wantState: 32,
		},
		{
			name:    "negative total",
			config:  BlockChainConfig{StateScheme: rawdb.PathScheme, CodeCacheLimit: 16, UpperCacheLimit: -1},
			wantErr: "must not be negative",
		},
		{
			name:    "negative code",
			config:  BlockChainConfig{StateScheme: rawdb.PathScheme, CodeCacheLimit: -1},
			wantErr: "must not be negative",
		},
		{
			name:    "hash scheme",
			config:  BlockChainConfig{StateScheme: rawdb.HashScheme, CodeCacheLimit: 16, UpperCacheLimit: 48},
			wantErr: "requires path state scheme",
		},
		{
			name:    "implicit code limit",
			config:  BlockChainConfig{StateScheme: rawdb.PathScheme, UpperCacheLimit: 48},
			wantErr: "requires an explicit positive code cache limit",
		},
		{
			name:    "overcommitted",
			config:  BlockChainConfig{StateScheme: rawdb.PathScheme, CodeCacheLimit: 49, UpperCacheLimit: 48},
			wantErr: "exceed cache budget",
		},
		{
			name:    "overcommitted three cache budget",
			config:  BlockChainConfig{StateScheme: rawdb.PathScheme, CodeCacheLimit: 49, JumpDestCacheLimit: 8, ExecutionCacheLimit: 56},
			wantErr: "exceed cache budget",
		},
		{
			name:    "implicit jumpdest limit",
			config:  BlockChainConfig{StateScheme: rawdb.PathScheme, CodeCacheLimit: 48, ExecutionCacheLimit: 56},
			wantErr: "requires an explicit positive jumpdest cache limit",
		},
		{
			name:    "unrealizable state share",
			config:  BlockChainConfig{StateScheme: rawdb.PathScheme, CodeCacheLimit: 48, JumpDestCacheLimit: 8, ExecutionCacheLimit: 64},
			wantErr: "below its realizable minimum",
		},
		{
			name:    "two budget modes",
			config:  BlockChainConfig{StateScheme: rawdb.PathScheme, CodeCacheLimit: 40, JumpDestCacheLimit: 8, UpperCacheLimit: 48, ExecutionCacheLimit: 56},
			wantErr: "mutually exclusive",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.config.resolveUpperCache()
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("error = %v, want substring %q", err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveUpperCache error: %v", err)
			}
			if test.config.SnapshotLimit != test.wantState {
				t.Fatalf("state cache = %d MB, want %d MB", test.config.SnapshotLimit, test.wantState)
			}
			if test.config.UpperCacheLimit > 0 && test.config.SnapshotLimit+test.config.CodeCacheLimit != test.config.UpperCacheLimit {
				t.Fatalf("state %d + code %d != total %d", test.config.SnapshotLimit, test.config.CodeCacheLimit, test.config.UpperCacheLimit)
			}
			if test.config.ExecutionCacheLimit > 0 && test.config.SnapshotLimit+test.config.CodeCacheLimit+test.config.JumpDestCacheLimit != test.config.ExecutionCacheLimit {
				t.Fatalf("state %d + code %d + jumpdest %d != total %d", test.config.SnapshotLimit, test.config.CodeCacheLimit, test.config.JumpDestCacheLimit, test.config.ExecutionCacheLimit)
			}
		})
	}
}

func TestResizeExecutionCaches(t *testing.T) {
	const mib = uint64(1024 * 1024)
	db := rawdb.NewMemoryDatabase()
	chain := &BlockChain{
		cfg: &BlockChainConfig{
			SnapshotLimit:       32,
			CodeCacheLimit:      40,
			JumpDestCacheLimit:  8,
			ExecutionCacheLimit: 80,
		},
		codedb:        state.NewCodeDBWithCache(db, 40*mib),
		jumpDestCache: NewJumpDestCacheWithCapacity(8 * mib),
	}
	if err := chain.ResizeExecutionCaches(48, 0); err != nil {
		t.Fatalf("resize to code phase: %v", err)
	}
	code := chain.codedb.CacheStats()
	jumpDest, _ := chain.JumpDestCacheStats()
	if code.Capacity != 48*mib || jumpDest.Capacity != 0 {
		t.Fatalf("code phase capacities code=%d jumpdest=%d", code.Capacity, jumpDest.Capacity)
	}
	if err := chain.ResizeExecutionCaches(40, 8); err != nil {
		t.Fatalf("resize to jumpdest phase: %v", err)
	}
	code = chain.codedb.CacheStats()
	jumpDest, _ = chain.JumpDestCacheStats()
	if code.Capacity != 40*mib || jumpDest.Capacity != 8*mib {
		t.Fatalf("jumpdest phase capacities code=%d jumpdest=%d", code.Capacity, jumpDest.Capacity)
	}
	if err := chain.ResizeExecutionCaches(8, 0); err != nil {
		t.Fatalf("resize to undercommitted elastic allocation: %v", err)
	}
	code = chain.codedb.CacheStats()
	jumpDest, _ = chain.JumpDestCacheStats()
	if code.Capacity != 8*mib || jumpDest.Capacity != 0 {
		t.Fatalf("elastic capacities code=%d jumpdest=%d", code.Capacity, jumpDest.Capacity)
	}
	if err := chain.ResizeExecutionCaches(49, 0); err == nil {
		t.Fatal("accepted allocation that exceeds the fixed ceiling")
	}
}
