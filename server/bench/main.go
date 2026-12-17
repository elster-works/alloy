// Command bench seeds a benchmark database, drives a running server with a
// fixed HTTP workload, and compares the results of two runs.
package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"strings"
)

const usage = `usage:
  go run ./bench seed --database-url <admin URL> --name alloy_bench_seed --storage <dir>
  go run ./bench run --label <name> --base-url <url> --pid <pid> --storage <dir> --out <file> [--duration 10s] [--warmup 2s] [--concurrency 64] [--only name,name] [--accept-encoding "gzip, deflate, br, zstd"] [--postgres-pid <pid>]
  go run ./bench compare before.json after.json
  go run ./bench fingerprint --storage <dir>`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	ctx := context.Background()
	var err error
	switch os.Args[1] {
	case "seed":
		err = runSeed(ctx, os.Args[2:])
	case "run":
		err = runBench(ctx, os.Args[2:])
	case "compare":
		err = runCompare(os.Args[2:])
	case "fingerprint":
		err = runFingerprint(os.Args[2:])
	case "help", "-h", "--help":
		fmt.Println(usage)
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown subcommand %q\n\n%s\n", os.Args[1], usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench:", err)
		os.Exit(1)
	}
}

func randomUUID(r *rand.Rand) string {
	var b [16]byte
	_, _ = r.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func clipStamp(id string) string {
	return strings.ReplaceAll(id, "-", "")[:12]
}
