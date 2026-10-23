package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/Stasyamba/BombersOpensource/server/internal/lab/movement"
)

func main() {
	address := flag.String("address", "127.0.0.1:18101", "loopback address for the isolated L01 experiment")
	input := flag.String("input", "../tests/fixtures/L01/movement-lab.input.json", "expectation-free L01 experiment input")
	flag.Parse()

	err := movement.ServeExperiment(context.Background(), movement.ExperimentConfig{
		Address:   *address,
		Endpoint:  "/l01/ws",
		InputPath: *input,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "L01 lab failure:", err)
		os.Exit(1)
	}
}
