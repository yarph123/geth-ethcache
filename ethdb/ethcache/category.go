// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package ethcache

import (
	"bytes"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/rawdb"
)

type keyCategory string

const (
	categoryAccountTrie  keyCategory = "account-trie"
	categoryStorageTrie  keyCategory = "storage-trie"
	categoryAccountState keyCategory = "account-state"
	categoryStorageState keyCategory = "storage-state"
	categoryContractCode keyCategory = "contract-code"
	categoryOther        keyCategory = "other"
)

var keyCategories = []keyCategory{
	categoryAccountTrie,
	categoryStorageTrie,
	categoryAccountState,
	categoryStorageState,
	categoryContractCode,
	categoryOther,
}

func classifyKey(key []byte) keyCategory {
	switch {
	case rawdb.IsAccountTrieNode(key):
		return categoryAccountTrie
	case rawdb.IsStorageTrieNode(key):
		return categoryStorageTrie
	case bytes.HasPrefix(key, rawdb.SnapshotAccountPrefix) && len(key) == len(rawdb.SnapshotAccountPrefix)+common.HashLength:
		return categoryAccountState
	case bytes.HasPrefix(key, rawdb.SnapshotStoragePrefix) && len(key) == len(rawdb.SnapshotStoragePrefix)+2*common.HashLength:
		return categoryStorageState
	default:
		if ok, _ := rawdb.IsCodeKey(key); ok {
			return categoryContractCode
		}
		return categoryOther
	}
}
