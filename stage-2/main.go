// Command dispatch serves the Dispatch API (spec stage 1).
package main

import (
	"log"
	"net/http"
	"os"
	"runtime"
	"time"

	"dispatch/api"
	"dispatch/engine"
)

func main() {
	if os.Getenv("GOMAXPROCS") == "" && runtime.NumCPU() > 2 {
		runtime.GOMAXPROCS(2) // the container is limited to 2 vCPU
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	dir := os.Getenv("DATA_DIR")
	if dir == "" {
		dir = "/data"
	}
	started := time.Now()
	j, recs, err := api.OpenJournal(dir)
	if err != nil {
		log.Fatalf("open journal: %v", err)
	}
	srv, err := api.New(j, recs, func() engine.Policy { return engine.NewSmart() })
	if err != nil {
		log.Fatalf("replay journal: %v", err)
	}
	log.Printf("replayed %d journal records in %v", len(recs), time.Since(started).Round(time.Millisecond))
	hs := &http.Server{
		Addr:              "0.0.0.0:" + port,
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("listening on %s", hs.Addr)
	log.Fatal(hs.ListenAndServe())
}
