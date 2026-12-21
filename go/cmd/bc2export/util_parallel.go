package main

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// parallel calls f for every item on one goroutine per CPU; it returns when all calls are done.
func parallel(items []string, f func(item string)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for w := 0; w < runtime.NumCPU(); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= len(items) {
					return
				}
				f(items[i])
			}
		}()
	}
	wg.Wait()
}
