// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.

package ethcache

import (
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
)

func TestClassifyKeyUsesCompleteSchema(t *testing.T) {
	tests := []struct {
		key  []byte
		want keyCategory
	}{
		{append([]byte(nil), rawdb.TrieNodeAccountPrefix...), categoryAccountTrie},
		{append(append([]byte(nil), rawdb.TrieNodeStoragePrefix...), make([]byte, common.HashLength)...), categoryStorageTrie},
		{append(append([]byte(nil), rawdb.SnapshotAccountPrefix...), make([]byte, common.HashLength)...), categoryAccountState},
		{append(append([]byte(nil), rawdb.SnapshotStoragePrefix...), make([]byte, 2*common.HashLength)...), categoryStorageState},
		{append(append([]byte(nil), rawdb.CodePrefix...), make([]byte, common.HashLength)...), categoryContractCode},
		{[]byte("clique-not-contract-code"), categoryOther},
		{[]byte("committee-not-contract-code"), categoryOther},
	}
	for _, test := range tests {
		if got := classifyKey(test.key); got != test.want {
			t.Errorf("classifyKey(%x)=%s, want %s", test.key, got, test.want)
		}
	}
}
