package main

import (
	"encoding/json"
	"fmt"
	"os"
)

// runCompare prints two results files side by side, with the second as a
// ratio of the first.
func runCompare(args []string) error {
	if len(args) != 2 {
		return fmt.Errorf("compare needs exactly two results files")
	}
	before, err := readResults(args[0])
	if err != nil {
		return err
	}
	after, err := readResults(args[1])
	if err != nil {
		return err
	}
	beforeByName := scenariosByName(before)
	afterByName := scenariosByName(after)

	var order []string
	seen := map[string]bool{}
	for _, results := range []resultsFile{before, after} {
		for _, sc := range results.Scenarios {
			if !seen[sc.Name] {
				seen[sc.Name] = true
				order = append(order, sc.Name)
			}
		}
	}

	a, b := before.Label, after.Label
	fmt.Printf("### %s vs %s\n\n", a, b)
	fmt.Printf("| scenario | %[1]s rps | %[2]s rps | rps %[2]s/%[1]s | %[1]s p50 ms | %[2]s p50 ms | %[1]s p99 ms | %[2]s p99 ms | %[1]s CPU ms/req | %[2]s CPU ms/req | CPU %[2]s/%[1]s |\n", a, b)
	fmt.Println("|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|")
	for _, name := range order {
		left, hasLeft := beforeByName[name]
		right, hasRight := afterByName[name]
		if !hasLeft || !hasRight || left.Skipped || right.Skipped {
			reason := "missing"
			if hasLeft && left.Skipped {
				reason = a + " skipped"
			}
			if hasRight && right.Skipped {
				reason = b + " skipped"
			}
			fmt.Printf("| %s | - | - | - | - | - | - | - | - | - | %s |\n", name, reason)
			continue
		}
		fmt.Printf("| %s | %.0f | %.0f | %s | %.2f | %.2f | %.2f | %.2f | %.3f | %.3f | %s |\n",
			name,
			left.RequestsPerSecond, right.RequestsPerSecond, ratio(right.RequestsPerSecond, left.RequestsPerSecond),
			left.LatencyMS.P50MS, right.LatencyMS.P50MS,
			left.LatencyMS.P99MS, right.LatencyMS.P99MS,
			left.CPUMillisecondsPerRequest, right.CPUMillisecondsPerRequest,
			ratio(right.CPUMillisecondsPerRequest, left.CPUMillisecondsPerRequest),
		)
	}

	fmt.Println()
	fmt.Printf("| memory | %[1]s | %[2]s | %[2]s/%[1]s |\n", a, b)
	fmt.Println("|---|---:|---:|---:|")
	printMemoryRow("idle RSS MiB", before.Memory.IdleRSSBytes, after.Memory.IdleRSSBytes)
	printMemoryRow("peak RSS MiB", before.Memory.PeakRSSBytes, after.Memory.PeakRSSBytes)
	printMemoryRow("final RSS MiB", before.Memory.FinalRSSBytes, after.Memory.FinalRSSBytes)
	printMemoryRow("final HWM MiB", before.Memory.FinalHWMBytes, after.Memory.FinalHWMBytes)
	return nil
}

func readResults(path string) (resultsFile, error) {
	var results resultsFile
	raw, err := os.ReadFile(path)
	if err != nil {
		return results, err
	}
	if err := json.Unmarshal(raw, &results); err != nil {
		return results, fmt.Errorf("parse %s: %w", path, err)
	}
	return results, nil
}

func scenariosByName(results resultsFile) map[string]scenarioResult {
	out := make(map[string]scenarioResult, len(results.Scenarios))
	for _, sc := range results.Scenarios {
		out[sc.Name] = sc
	}
	return out
}

func ratio(numerator, denominator float64) string {
	if denominator == 0 {
		return "-"
	}
	return fmt.Sprintf("%.2fx", numerator/denominator)
}

func printMemoryRow(label string, before, after int64) {
	fmt.Printf("| %s | %.1f | %.1f | %s |\n",
		label,
		float64(before)/(1024*1024),
		float64(after)/(1024*1024),
		ratio(float64(after), float64(before)),
	)
}
