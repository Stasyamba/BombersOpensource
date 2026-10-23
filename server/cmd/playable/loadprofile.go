//go:build loadprofile

// The loadprofile tag is for an isolated loopback load container only. It is
// absent from ordinary and preserved playable builds, so it cannot expose
// profiling endpoints on the normal listener.
package main

import (
	"log"
	"net/http"
	_ "net/http/pprof"
	"runtime"
)

func init() {
	runtime.SetMutexProfileFraction(5)
	runtime.SetBlockProfileRate(1_000_000)
	go func() {
		log.Printf("loadprofile enabled: pprof=http://127.0.0.1:6060/debug/pprof/ mutex_fraction=5 block_rate_ns=1000000")
		if err := http.ListenAndServe("127.0.0.1:6060", nil); err != nil {
			log.Printf("loadprofile pprof stopped: %v", err)
		}
	}()
}
