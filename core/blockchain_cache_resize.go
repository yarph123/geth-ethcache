// Copyright 2026 The go-ethereum Authors
// This file is part of the go-ethereum library.
//
// The go-ethereum library is free software: you can redistribute it and/or modify
// it under the terms of the GNU Lesser General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package core

import (
	"errors"
	"fmt"

	"github.com/ethereum/go-ethereum/log"
)

// ResizeExecutionCaches atomically validates new CodeBlob/JumpDest capacities
// against the configured execution-cache budget. The capacities may leave part
// of the budget unallocated for an elastic controller. Donors are shrunk before
// recipients grow, so the configured ceiling is never transiently exceeded.
// StateClean is intentionally fixed because its fastcache implementation cannot
// resize in place.
func (bc *BlockChain) ResizeExecutionCaches(codeMiB, jumpDestMiB int) error {
	bc.cacheResizeMu.Lock()
	defer bc.cacheResizeMu.Unlock()

	if bc.cfg == nil || bc.cfg.ExecutionCacheLimit == 0 {
		return errors.New("runtime cache resizing requires an execution cache budget")
	}
	if codeMiB <= 0 || jumpDestMiB < 0 {
		return fmt.Errorf("invalid runtime cache split code=%d MB jumpdest=%d MB", codeMiB, jumpDestMiB)
	}
	if bc.cfg.SnapshotLimit+codeMiB+jumpDestMiB > bc.cfg.ExecutionCacheLimit {
		return fmt.Errorf("runtime cache allocation state=%d code=%d jumpdest=%d MB exceeds execution budget %d MB", bc.cfg.SnapshotLimit, codeMiB, jumpDestMiB, bc.cfg.ExecutionCacheLimit)
	}
	jumpDest, ok := bc.jumpDestCache.(interface {
		Resize(uint64) int
		CacheStats() JumpDestCacheStats
	})
	if !ok {
		return errors.New("jumpdest cache does not support runtime resizing")
	}
	const mib = uint64(1024 * 1024)
	codeTarget := uint64(codeMiB) * mib
	jumpDestTarget := uint64(jumpDestMiB) * mib
	codeBefore := bc.codedb.CacheStats()
	jumpDestBefore := jumpDest.CacheStats()
	var evicted int
	// Shrink donors first to preserve the hard total throughout the change.
	if codeTarget < codeBefore.Capacity {
		evicted += bc.codedb.ResizeCache(codeTarget)
	}
	if jumpDestTarget < jumpDestBefore.Capacity {
		evicted += jumpDest.Resize(jumpDestTarget)
	}
	if codeTarget > codeBefore.Capacity {
		bc.codedb.ResizeCache(codeTarget)
	}
	if jumpDestTarget > jumpDestBefore.Capacity {
		jumpDest.Resize(jumpDestTarget)
	}
	bc.cfg.CodeCacheLimit = codeMiB
	bc.cfg.JumpDestCacheLimit = jumpDestMiB
	log.Debug("Resized execution caches", "budget", bc.cfg.ExecutionCacheLimit, "state", bc.cfg.SnapshotLimit, "code", codeMiB, "jumpdest", jumpDestMiB, "reserve", bc.cfg.ExecutionCacheLimit-bc.cfg.SnapshotLimit-codeMiB-jumpDestMiB, "evicted", evicted)
	return nil
}
