// Copyright (c) The TamaGo Authors. All Rights Reserved.
//
// Use of this source code is governed by the license
// that can be found in the LICENSE file.

package cmd

import (
	"log"
	"math"
	"math/rand"
	"runtime"
	"runtime/debug"
)

const (
	runs      = 9
	chunksMax = 50
	fillSize  = 160 * 1024 * 1024
)

func memTest() {
	var memstats runtime.MemStats

	chunks := rand.Intn(chunksMax) + 1
	chunkSize := fillSize / chunks

	// This test gets close to the end of available RAM, for this reason we
	// take advantage of Go soft memory limit to avoid running out of
	// memory.
	//
	// This is not something unique to `GOOS=tamago` but more evident as,
	// when running on bare metal, there is no swap or OS virtual memory.
	ramStart, ramEnd := memRegion()
	memoryLimit := float64(ramEnd-ramStart) * 0.90
	debug.SetMemoryLimit(int64(math.Round(memoryLimit)))

	msg("memory allocation (%d runs)", runs)

	for run := 1; run <= runs; run++ {
		log.Printf("allocating %d * %d MiB chunks (%d/%d)", chunks, chunkSize/(1024*1024), run, runs)

		buf := make([][]byte, chunks)

		for i := 0; i <= chunks-1; i++ {
			buf[i] = make([]byte, chunkSize)
		}
		runtime.GC()
	}

	runtime.ReadMemStats(&memstats)
	totalAllocated := uint64(runs) * uint64(chunks) * uint64(chunkSize)

	log.Printf("%d MiB allocated (Mallocs:%d Frees:%d HeapSys:%d NumGC:%d)",
		totalAllocated/(1024*1024), memstats.Mallocs, memstats.Frees, memstats.HeapSys, memstats.NumGC)
}
